import { logger } from './logger'
import {
    WS_PROTOCOLS,
    MSG_PING,
    MSG_PONG,
    MSG_ATTACH,
    MSG_DETACH,
    MSG_ATTACH_OK,
    MSG_ATTACH_ERR,
    encodeRoute,
    decodeRoute,
    isConnLevel,
    disconnectMessage,
} from './ws'
import type { TermHandle, WSHooks, WSWrapper } from './ws'
import { SessionChannel } from './session-channel'
import { meanAbsDelta, type NetworkSnapshot } from './network'

// 多路复用收发层:整个页面只有"一条" WebSocket 连接,连接内按 session id
// 路由出 N 个逻辑会话通道(见 docs/design/ws-multiplex.md)。
//
// - 连接级消息(sid 全 0):Ping/Pong 保活 + RTT 测量,RTT 广播给所有通道。
// - 会话级消息:[sid][type][len][payload] 解码后投递到对应 SessionChannel。
//
// 多个 TerminalPane / CaptureView 共享同一个 multiplexer 单例;某条通道关闭
// (视图 ✕)仅发 Detach 释放该通道,不关闭底层连接;连接整体断开时所有通道
// 收 onDisconnect,各视图弹"连接已断开"。
//
// 连接级 sid:16 个 '\u0000'。encodeRoute 会把空 sid 编码成 16 字节零,
// decodeRoute 解码回全零,sid 经 isConnLevel 判定为连接级。
const CONN_LEVEL_SID = '\u0000'.repeat(16)

// PING_INTERVAL_MS:连接级心跳周期(保活 + RTT 测量)。与 docs/design/
// ws-multiplex.md §2.3/§2.4 的 5 秒保持一致 —— 改这里也要改文档。
// 为什么不更频繁:终端输入本身在持续产生流量,心跳只需兜住"完全空闲的
// 连接不被中间设备悄悄回收";5s 对 RTT 展示也够用。
const PING_INTERVAL_MS = 5000

// PONG_MISS_LIMIT:连续"发出但没收到回应"的心跳数上限,达到即判定连接已死
// (半开 / 黑洞路由),主动断开走正常 onClose 路径。
//
// 为什么用计数而不是"多久没收到 Pong"的墙钟判断:后台标签页的定时器会被
// 浏览器节流(5s 可能变成 1min 级),墙钟差值会把一个**健康但被节流**的连接
// 误判成半开 —— 因为期间本来就没发心跳,自然也没有 Pong。计数只在"发了没回"
// 时增长,节流下增长得更慢而已。
//
// 取 3:偶发丢一两个包不误杀,而前台场景下最多 ~15s 就能发现死连接。
const PONG_MISS_LIMIT = 3

// WS_OPEN_TIMEOUT_MS:首次握手/重连建连的上界。浏览器 WebSocket 在黑洞网络
// 下可能长时间停在 CONNECTING,没有超时会让 connectPromise 永远挂着,
// 视图停在 connecting 且不会重试。
const WS_OPEN_TIMEOUT_MS = 10_000

// Multiplexer 拥有单条 WebSocket,并维护 sid -> SessionChannel 的路由表。
class Multiplexer {
    private ws: WebSocket | null = null
    private connectPromise: Promise<void> | null = null

    private channels = new Map<string, SessionChannel>()
    private pending = new Map<string, (wrapper: WSWrapper) => void>()

    private pingTimer: ReturnType<typeof setInterval> | null = null
    private pendingPingAt: number | null = null
    // 自上次收到 Pong 以来已发出、尚未被回应的心跳数(存活判定,见 PONG_MISS_LIMIT)。
    private pingsSincePong = 0

    // ── 网络信息统计(连接级,见 utils/network.ts)──────────────────────
    // 字节数只累计应用层帧(路由头 + 载荷),不含 TCP/IP 头:这是能把
    // "上下行流量"落在可解释口径上的最小成本做法,弹窗里也如实标注。
    private bytesIn = 0
    private bytesOut = 0
    // rttSamples 是最近若干次 RTT(连接级 Ping/Pong),供抖动计算。
    // 连接断开时清空:旧连接的抖动对"当前网络"没有意义。
    private rttSamples: number[] = []
    // probeIntervalMs 是 RTT 采样周期:默认恒等于心跳周期,网络信息弹窗
    // 打开时由 setProbeInterval(1000) 临时加快;关窗后恢复。
    private probeIntervalMs = PING_INTERVAL_MS

    // attach 绑定一条逻辑通道到会话 sid。确保底层 WS 已连接后注册通道并
    // 发送 Attach 帧;服务端回 AttachOK 时 resolve 出 WSWrapper(并触发
    // 组件的 onConnect),回 AttachErr 时触发 onGone(会话已销毁/不存在)。
    async attach(sid: string, term: TermHandle, hooks: WSHooks): Promise<WSWrapper> {
        const existing = this.channels.get(sid)
        if (existing) return existing.wrapper

        const channel = new SessionChannel(sid, term, hooks, this)
        this.channels.set(sid, channel)
        const wrapper = this.makeWrapper(channel)
        channel.wrapper = wrapper

        try {
            await this.ensureConnected()
        } catch (err) {
            // 传输层在握手前就失败/超时:open() 已统一 teardown 通知通道并排重试,
            // 这里仍把 wrapper 交给组件,让它能挂上状态/手动重连入口。
            logger.warn('mux', 'connect failed (sid=%s): %s', sid, err)
            return wrapper
        }
        // 等待连接期间通道可能已被关闭/释放(例如组件卸载或测试清理),
        // 或连接刚好又断开(已由 onConnClose 排重试):此时不再挂 pending。
        if (this.channels.get(sid) !== channel) return wrapper
        if (!this.ws || this.ws.readyState !== WebSocket.OPEN) return wrapper

        return new Promise<WSWrapper>((resolve) => {
            this.pending.set(sid, resolve)
            channel.reattach()
        })
    }

    // detach 显式释放一条逻辑通道(视图关闭):发送 Detach 帧,服务端保留会话,
    // 仅释放该通道;底层 WS 不动(其他通道仍在使用)。
    detach(sid: string): void {
        const ch = this.channels.get(sid)
        if (!ch) return
        this.send(sid, MSG_DETACH)
        this.channels.delete(sid)
        this.settlePendingAttach(sid, ch)
        ch.unregister()
    }

    // settlePendingAttach 结清某个 sid 上等待 AttachOK 的首次 attach Promise
    // (超时/断线/ detach 时调用),保证组件不会永久 connecting;重复调用安全。
    settlePendingAttach(sid: string, channel: SessionChannel): void {
        const resolve = this.pending.get(sid)
        if (!resolve) return
        this.pending.delete(sid)
        resolve(channel.wrapper)
    }

    // releaseChannel 把通道从路由表摘除并结清 pending(销毁/确认 gone 时):
    // 之后整条 WS 重开也不会再走到它,杜绝被销毁会话被 reattach 复活。
    releaseChannel(channel: SessionChannel): void {
        if (this.channels.get(channel.sid) !== channel) return
        this.channels.delete(channel.sid)
        this.settlePendingAttach(channel.sid, channel)
    }

    // reconnectNow 在 WS 已开时仅重附着该 sid;WS 未开则(重)开连接并在
    // 建连成功后重附着。连接失败由 open() 的统一失败路径通知通道排重试。
    async reconnectNow(sid: string): Promise<void> {
        const channel = this.channels.get(sid)
        if (!channel) return
        if (this.ws && this.ws.readyState === WebSocket.OPEN) {
            channel.reattach()
            return
        }
        try {
            await this.ensureConnected()
        } catch {
            return
        }
        if (this.channels.get(sid) !== channel) return
        if (this.ws && this.ws.readyState === WebSocket.OPEN) channel.reattach()
    }

    // send 包裹路由头写一帧到共享 WS。WS 未就绪时静默丢弃(重附着后会重发尺寸)。
    send(sid: string, type: number, payload?: string | Uint8Array): void {
        if (!this.ws || this.ws.readyState !== WebSocket.OPEN) return
        try {
            const frame = encodeRoute(sid, type, payload)
            this.bytesOut += frame.byteLength
            this.ws.send(frame)
        } catch (err) {
            logger.warn('mux', 'send failed (sid=%s): %s', sid, err)
        }
    }

    // ── 内部:连接生命周期 ────────────────────────────────────────────────

    private ensureConnected(): Promise<void> {
        if (this.ws && this.ws.readyState === WebSocket.OPEN) return Promise.resolve()
        if (this.connectPromise) return this.connectPromise
        const promise = this.open()
        this.connectPromise = promise
        const clear = () => {
            if (this.connectPromise === promise) this.connectPromise = null
        }
        promise.then(clear, clear)
        return promise
    }

    private open(): Promise<void> {
        return new Promise<void>((resolve, reject) => {
            const scheme = window.location.protocol === 'https:' ? 'wss://' : 'ws://'
            const url = `${scheme}${window.location.host}/ws`
            let ws: WebSocket
            try {
                ws = new WebSocket(url, WS_PROTOCOLS)
            } catch (err) {
                const message = 'Connection failed'
                logger.warn('mux', 'websocket constructor failed: %s', err)
                // 构造即失败也要走统一 teardown,通知已注册通道进入退避重试。
                this.teardown(message, 1006)
                reject(new Error(message))
                return
            }
            // 关键:二进制消息必须以 ArrayBuffer 到达,默认 Blob 会被丢弃。
            ws.binaryType = 'arraybuffer'
            this.ws = ws

            let settled = false
            let openTimer: ReturnType<typeof setTimeout> | null = null

            const failSocket = (message: string, code: number) => {
                // 已经不是当前连接(超时后重连替换了旧 socket):旧事件整段忽略。
                if (this.ws !== ws) return
                if (openTimer) {
                    clearTimeout(openTimer)
                    openTimer = null
                }
                // 先摘引用并通知通道(teardown 会清 connectPromise),再关旧 socket;
                // 旧 socket 迟到的 open/close/message 会被 this.ws !== ws 守卫丢弃。
                this.teardown(message, code)
                try {
                    ws.close()
                } catch {
                    // 已 CLOSING/CLOSED:忽略
                }
                if (!settled) {
                    settled = true
                    reject(new Error(message))
                }
            }

            openTimer = setTimeout(() => {
                if (this.ws !== ws) return
                logger.warn('mux', 'websocket open timed out after %dms', WS_OPEN_TIMEOUT_MS)
                failSocket('Connection timed out', 1006)
            }, WS_OPEN_TIMEOUT_MS)

            ws.onopen = () => {
                if (this.ws !== ws) return
                if (openTimer) {
                    clearTimeout(openTimer)
                    openTimer = null
                }
                settled = true
                this.connectPromise = null
                this.startPing()
                logger.info('mux', 'websocket open')
                resolve()
                // 整条连接恢复:让所有曾经附着过的通道各自走三态探测后重附着
                // (被抢占抑制/已销毁的通道已在 onTransportOpen 内跳过)。
                for (const ch of [...this.channels.values()]) ch.onTransportOpen()
            }
            ws.onmessage = (ev) => {
                if (this.ws !== ws) return
                this.onMessage(ev)
            }
            ws.onclose = (ev) => {
                // 同 onopen:stale socket 的 close 既不能清掉新连接的心跳,
                // 也不能把通道误报成"已断开"。
                if (this.ws !== ws) return
                const message = disconnectMessage(ev.code, ev.reason)
                if (!settled) {
                    failSocket(message, ev.code)
                } else {
                    if (openTimer) {
                        clearTimeout(openTimer)
                        openTimer = null
                    }
                    this.teardown(message, ev.code)
                }
            }
            ws.onerror = () => {
                if (this.ws !== ws) return
                // error 后 onclose 通常紧跟;这里直接走统一失败路径,避免只有
                // error 没有 close 时干等 10s 超时才触发重连。
                failSocket(disconnectMessage(1006, ''), 1006)
            }
        })
    }

    private onMessage(ev: MessageEvent): void {
        const data = ev.data
        if (!(data instanceof ArrayBuffer)) {
            logger.warn('mux', 'skip non-binary message (%s)', typeof data)
            return
        }
        this.bytesIn += data.byteLength
        let decoded
        try {
            decoded = decodeRoute(new Uint8Array(data))
        } catch (err) {
            logger.warn('mux', 'bad route frame: %s', err)
            return
        }
        const { sid, type, payload } = decoded
        if (isConnLevel(sid)) {
            this.handleConnLevel(type)
            return
        }
        this.dispatch(sid, type, payload)
    }

    private handleConnLevel(type: number): void {
        // 连接级 '2' 在协议里两个方向共用同一个字节(C→S Ping / S→C Pong),
        // 所以这里**只能**按"服务端 Pong"处理:服务端从不主动 Ping(见
        // internal/api/ws_handler.go 的连接级分支,只做 Ping→Pong)。
        //
        // 绝不能在这里回 Pong:服务端把任何连接级 '2' 都当 Ping 并回一个
        // Pong,于是"收到 Pong → 回 Pong → 又收到 Pong"会无限反射 —— 实测
        // 一个回包就把单连接打到每秒数千帧,直到连接被自己打满。此前这里
        // 用 `type === MSG_PING` 判断(而 MSG_PING 与 MSG_PONG 都是 0x32),
        // 正好踩中:既在回 Pong,又让 RTT 的 else 分支成了死代码。
        if (type !== MSG_PONG) {
            logger.warn('mux', 'unexpected connection-level frame 0x%s', type.toString(16))
            return
        }
        // 收到回应 = 连接活着:清零未回应心跳计数。
        this.pingsSincePong = 0
        if (this.pendingPingAt === null) return
        const rtt = Math.round(performance.now() - this.pendingPingAt)
        this.pendingPingAt = null
        // 只保留最近 20 个样本:抖动看的是"当前链路",太久远的历史反而
        // 把一次网络切换抹平。
        this.rttSamples.push(rtt)
        if (this.rttSamples.length > 20) this.rttSamples.shift()
        for (const ch of this.channels.values()) ch.reportLatency(rtt)
    }

    private dispatch(sid: string, type: number, payload: Uint8Array): void {
        const channel = this.channels.get(sid)
        if (!channel) {
            logger.debug('mux', 'frame for unknown sid %s (type 0x%s)', sid, type.toString(16))
            return
        }
        if (type === MSG_ATTACH_OK) {
            const resolve = this.pending.get(sid)
            this.pending.delete(sid)
            channel.onAttached()
            resolve?.(channel.wrapper)
            return
        }
        if (type === MSG_ATTACH_ERR) {
            const resolve = this.pending.get(sid)
            this.pending.delete(sid)
            this.channels.delete(sid) // 会话已销毁/不存在:摘除通道
            channel.handleFrame(type, payload) // 内部触发 onGone
            resolve?.(channel.wrapper)
            return
        }
        channel.handleFrame(type, payload)
    }

    // teardown:连接失效的统一收敛点(真实 close、握手失败/超时、心跳超时共用)。
    // 必须把 this.ws 摘成 null:浏览器 WebSocket 没有 terminate(),close() 在
    // 半开连接上可能迟迟不回调 onclose。先摘引用并自己收尾,才能保证"界面
    // 立刻显示断开、重连立刻能建新连接",而旧 socket 迟到的事件会被 open()
    // 里的 `this.ws !== ws` 守卫丢弃。
    private teardown(message: string, code: number): void {
        this.clearPing()
        // 旧连接的 RTT 采样不再代表"当前网络":清空,重连后重新积累。
        // 累计字节数保留(页面级流量),断线重连不清零。
        this.rttSamples = []
        this.connectPromise = null
        this.ws = null
        logger.info('mux', 'connection down code=%d msg=%s', code, message)
        // 连接整体断开:所有通道收 onConnClose,按退避自动重试(close 1013
        // 被抢占除外)。通道保持注册(被抢占/销毁的另行摘除或抑制),重连后
        // 通过 onTransportOpen 走三态探测再重附着。
        const retryable = code !== 1013
        for (const ch of [...this.channels.values()]) ch.onConnClose(message, retryable)
    }

    // markDead:连续 PONG_MISS_LIMIT 个心跳没有回应 → 判定连接已死(半开/黑洞)。
    // 不主动断开的话,这个"已死"的连接会让界面一直显示已连接、重连也不会发生,
    // 而服务端会话会停在 StateRunning,--timeout 的空闲淘汰对它永远不生效。
    private markDead(): void {
        const ws = this.ws
        logger.warn('mux', 'heartbeat lost (%d pings without pong), dropping connection', this.pingsSincePong)
        this.teardown(disconnectMessage(1006, ''), 1006)
        try {
            // 尽力关闭底层连接(半开时可能只走到 CLOSING/CLOSED),让服务端
            // 读循环报错并释放这条连接上的逻辑通道。
            ws?.close()
        } catch {
            // 已经 CLOSING/CLOSED:忽略
        }
    }

    // ── 网络信息(给网络信息弹窗)─────────────────────────────────────

    // networkSnapshot 返回当前连接的网络统计快照。latency/jitter 只在
    // 连接 OPEN 时给值:断开后展示"上次的延迟"会误导。
    networkSnapshot(): NetworkSnapshot {
        const connected = !!this.ws && this.ws.readyState === WebSocket.OPEN
        const last = this.rttSamples.length ? this.rttSamples[this.rttSamples.length - 1] : null
        return {
            connected,
            latencyMs: connected ? last : null,
            jitterMs: connected ? meanAbsDelta(this.rttSamples) : null,
            bytesIn: this.bytesIn,
            bytesOut: this.bytesOut,
            samples: this.rttSamples.length,
        }
    }

    // setProbeInterval 调整 RTT 采样周期(毫秒,null 恢复默认)。弹窗打开时
    // 调到 1s 让抖动有足够样本;关闭时恢复 5s,不额外占用带宽。
    setProbeInterval(ms: number | null): void {
        const next = ms == null ? PING_INTERVAL_MS : ms
        if (next === this.probeIntervalMs) return
        this.probeIntervalMs = next
        if (this.ws && this.ws.readyState === WebSocket.OPEN) this.startPing()
    }

    private startPing(): void {
        this.clearPing()
        // 立即测一次延迟(不等首个周期),之后每 PING_INTERVAL_MS 心跳保活 + 刷新 RTT。
        this.pingsSincePong = 1
        this.pendingPingAt = performance.now()
        this.send(CONN_LEVEL_SID, MSG_PING)
        this.pingTimer = setInterval(() => {
            // 存活判定放在发新包之前:连续没回应就直接断开,不再往黑洞里灌帧。
            if (this.pingsSincePong >= PONG_MISS_LIMIT) {
                this.markDead()
                return
            }
            this.pingsSincePong++
            this.pendingPingAt = performance.now()
            this.send(CONN_LEVEL_SID, MSG_PING)
        }, this.probeIntervalMs)
    }

    private clearPing(): void {
        if (this.pingTimer) {
            clearInterval(this.pingTimer)
            this.pingTimer = null
        }
        this.pendingPingAt = null
        this.pingsSincePong = 0
    }

    private makeWrapper(channel: SessionChannel): WSWrapper {
        return {
            close: () => this.detach(channel.sid),
            reconnect: () => {
                // 手动重连:允许从被抢占抑制态恢复,与自动重连路径区分。
                channel.manualReconnect()
            },
        }
    }
}

// 全局唯一 Multiplexer:每页一条 WS,多个常驻视图共享。
export const multiplexer = new Multiplexer()
export type { Multiplexer }
