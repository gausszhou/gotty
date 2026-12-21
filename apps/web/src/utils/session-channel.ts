import { logger } from './logger'
import {
    MSG_INPUT,
    MSG_ATTACH,
    MSG_RESIZE,
    MSG_OUTPUT,
    MSG_PONG,
    MSG_WINDOW_TITLE,
    MSG_PREFERENCES,
    MSG_RECONNECT,
    MSG_REPLAY_DONE,
    MSG_ATTACH_OK,
    MSG_ATTACH_ERR,
    MSG_EVENT,
    MSG_CAPTURE_REQUEST,
    MSG_CAPTURE_RESULT,
    MSG_THEME,
    EVENT_PREEMPTED,
    EVENT_DESTROYED,
    EVENT_EXITED,
    SERVER_UNREACHABLE,
    saneSize,
} from './ws'
import type { TermHandle, WSHooks, WSWrapper } from './ws'
import type { Multiplexer } from './multiplexer'
import { currentTheme, onThemeChange } from './theme'
import { backoffDelay } from './backoff'

const decoder = new TextDecoder()

// 输入上行开关的兜底封顶:attach 握手完成后、重放解析完成前,最长等待这么久
// 就强制开启输入(避免极端情况下永久无法输入)。
const REPLAY_GATE_MAX_MS = 2000
// 收到 MSG_REPLAY_DONE 后,xterm 对重放字节流的解析是异步的;解析完成
// (onWriteParsed)才开启上行,此 600ms 为二次兜底。
const REPLAY_PARSE_MAX_MS = 600
// CAPTURE_CHUNK:每个 CaptureResult 帧携带的 base64 字符数。路由帧 payload
// 上限 64 KiB,留足 JSON 头余量后取 24000。
const CAPTURE_CHUNK = 24000
// 自动重连退避:即使服务端未开 --reconnect 也自动重试,首轮约 0.5s,
// 翻倍增长,上限 30s,带抖动(防止多通道同时醒来打满刚恢复的服务端)。
const RECONNECT_BASE_MS = 500
const RETRY_MAX_MS = 30_000
// Attach 等待服务端 AttachOK/AttachErr 的上界:超过就按断开处理并重试,
// 否则 WS 半开/服务端卡住时面板会永久停在 connecting。
const ATTACH_TIMEOUT_MS = 10_000

// SessionChannel 是一条逻辑会话通道的浏览器侧桥接:它绑定一个 TermHandle
// (xterm 能力),把服务端帧翻译成终端写/标题/握手事件,把终端输入/尺寸翻译成
// 路由帧经 Multiplexer 写回单条 WS。复用自移除前的 openTerminalWS 的桥接逻辑。
class SessionChannel {
    readonly sid: string
    wrapper!: WSWrapper

    private term: TermHandle
    private hooks: WSHooks
    private mux: Multiplexer

    // 输入上行开关:attach 握手 + 重放解析完成前关闭。xterm 会对重放流中
    // 的终端查询(DSR/DECRQM/OSC)自动生成应答并经 onInput 上行;握手完成前
    // 写回 PTY 等于向并不等待的程序注入陈旧应答,前台 shell 会把转义载荷
    // 显示成乱码。
    private inputEnabled = false
    private closed = false
    // 是否已经发出过 Attach 帧(决定整条 WS 重开时是否值得自动重连;首次
    // 建连失败、尚未发出 Attach 时保持 false)。
    private everAttachSent = false
    private attached = false
    // 被抢占 / close 1013 后置位:自动重连与 WS 重开时的 reattach 都必须跳过,
    // 避免抢占乒乓;只有用户手动点"重新连接"才清除并允许再试。
    private suppressAuto = false
    private reconnecting = false
    // 连续重连失败次数,用于指数退避;AttachOK 成功后清零。
    private reconnectAttempt = 0

    private gateTimer: ReturnType<typeof setTimeout> | null = null
    private reconnectTimer: ReturnType<typeof setTimeout> | null = null
    private attachTimer: ReturnType<typeof setTimeout> | null = null
    // onWriteParsed 回调的退订;重放解析完成后清理,防跨连接残留。
    private parsedUnsub: (() => void) | null = null
    // 主题订阅:源页面切换主题时立即上报当前会话,供观看页保持一致。
    private themeUnsub: (() => void) | null = null

    constructor(sid: string, term: TermHandle, hooks: WSHooks, mux: Multiplexer) {
        this.sid = sid
        this.term = term
        this.hooks = hooks
        this.mux = mux
        // 终端回调只绑定一次(通道生命周期内复用同一 term),避免重连后
        // 一次按键被多次上行(旧代码 inputBound 的同源问题)。
        this.bindTerminal()
        this.themeUnsub = onThemeChange((theme) => {
            if (!this.closed) this.mux.send(this.sid, MSG_THEME, theme)
        })
        // 网络恢复 / 页面回到前台时立即唤醒退避中的重连并复位计数;
        // 页面隐藏期间不主动发请求。
        window.addEventListener('online', this.onOnline)
        document.addEventListener('visibilitychange', this.onVisibilityChange)
    }

    // bindTerminal:把 xterm 的输入/尺寸事件桥接到本通道的路由发送。
    private bindTerminal(): void {
        this.term.onInput((input) => {
            if (this.inputEnabled && !this.closed) {
                this.mux.send(this.sid, MSG_INPUT, input)
            }
        })
        this.term.onResize((columns, rows) => {
            if (saneSize(columns, rows) && !this.closed) {
                this.mux.send(this.sid, MSG_RESIZE, JSON.stringify({ columns, rows }))
            }
        })
    }

    // startGate:重置输入门控(每次新附着/重附着都调用)。
    startGate(): void {
        this.inputEnabled = false
        if (this.gateTimer) {
            clearTimeout(this.gateTimer)
            this.gateTimer = null
        }
        this.gateTimer = setTimeout(() => {
            this.gateTimer = null
            this.inputEnabled = true
        }, REPLAY_GATE_MAX_MS)
    }

    // reattach:(重)附着本通道:重置门控、发送 Attach 帧并启动 ack 超时。
    // 超时后由 mux 结清 pending 并让本通道走断开/退避重试。
    reattach(): void {
        if (this.closed || this.suppressAuto) return
        this.everAttachSent = true
        this.clearReconnectTimer()
        this.clearAttachTimer()
        this.startGate()
        this.mux.send(this.sid, MSG_ATTACH)
        this.attachTimer = setTimeout(() => {
            this.attachTimer = null
            this.onAttachTimeout()
        }, ATTACH_TIMEOUT_MS)
    }

    // onTransportOpen:整条 WS (重)开时由 Multiplexer 调用。不要直接把所有
    // 通道盲目 reattach:先走一遍 resolveSession 三态探测(保留 gone 时重建
    // 语义),也不复活已被抢占/抑制的通道。首次 attach 尚未发过的通道跳过,
    // 由 Multiplexer.attach 自己在 ensureConnected 之后发送。
    onTransportOpen(): void {
        if (this.closed || this.suppressAuto) return
        if (!this.everAttachSent) return
        if (this.attached || this.reconnecting) return
        this.clearReconnectTimer()
        void this.reconnect()
    }

    // reportLatency:连接级 RTT 测量的回调入口(Multiplexer 广播给所有通道)。
    reportLatency(ms: number | null): void {
        this.hooks.onLatency?.(ms)
    }

    // onAttached:服务端确认 Attach(AttachOK)。触发组件 onConnect,并补发
    // 一次初始尺寸(PTY 据此从服务端默认尺寸切换到客户端真实尺寸)。
    onAttached(): void {
        if (this.closed || this.suppressAuto) return
        this.clearAttachTimer()
        this.clearReconnectTimer()
        const firstOrRecovered = !this.attached
        this.attached = true
        this.everAttachSent = true
        // 附着成功 = 本轮断线结束:清掉落后的退避计数。
        this.reconnectAttempt = 0
        if (firstOrRecovered) this.hooks.onConnect?.()
        const { columns, rows } = this.term.info()
        if (saneSize(columns, rows)) {
            this.mux.send(this.sid, MSG_RESIZE, JSON.stringify({ columns, rows }))
        }
        // 附着(含重连)时补报当前主题:观看页可能还没收到过源页面的主题。
        this.mux.send(this.sid, MSG_THEME, currentTheme())
    }

    // handleFrame:处理一条会话级帧(路由头已解开,传入内层的 type/payload)。
    handleFrame(type: number, payload: Uint8Array): void {
        switch (type) {
            case MSG_OUTPUT:
                // 复制一份:payload 是路由帧的子视图,避免底层缓冲被复用导致串数据。
                this.term.write(payload.slice())
                break
            case MSG_PONG:
                // 连接级 Pong 由 Multiplexer 处理,会话级不会到达;忽略。
                break
            case MSG_WINDOW_TITLE:
                this.term.setWindowTitle(decoder.decode(payload))
                break
            case MSG_PREFERENCES:
                // xterm 构造参数已配置,无需动态应用。
                break
            case MSG_RECONNECT:
                // 兼容旧服务端的 SetReconnect 帧。弱网 P0 后断线自动重连不再由
                // --reconnect 授权(固定从 0.5s 退避重试),这里仅消费帧不再生效。
                break
            case MSG_REPLAY_DONE:
                this.onReplayDone()
                break
            case MSG_ATTACH_OK:
                this.onAttached()
                break
            case MSG_ATTACH_ERR:
                this.onAttachErr(payload)
                break
            case MSG_EVENT:
                this.onEvent(payload)
                break
            case MSG_CAPTURE_REQUEST:
                this.onCaptureRequest()
                break
            default:
                logger.debug('mux', 'unhandled session frame 0x%s (sid=%s)', type.toString(16), this.sid)
        }
    }

    // onReplayDone:重放字节已全部交给 xterm,但解析是异步的;等 onWriteParsed
    // (重放解析完成)再开启上行,600ms 兜底防卡。同时触发 onReady(CaptureView 截图驱动)。
    private onReplayDone(): void {
        this.hooks.onReady?.()
        if (this.gateTimer) {
            clearTimeout(this.gateTimer)
            this.gateTimer = null
        }
        this.parsedUnsub?.()
        let opened = false
        const open = () => {
            if (opened) return
            opened = true
            this.inputEnabled = true
            this.parsedUnsub?.()
            this.parsedUnsub = null
        }
        this.parsedUnsub = this.term.onWriteParsed(open) ?? null
        this.gateTimer = setTimeout(() => {
            if (!opened) {
                this.inputEnabled = true
                opened = true
                this.parsedUnsub?.()
                this.parsedUnsub = null
            }
        }, REPLAY_PARSE_MAX_MS)
    }

    private onAttachErr(payload: Uint8Array): void {
        const msg = decoder.decode(payload)
        logger.warn('mux', 'attach rejected (sid=%s): %s', this.sid, msg)
        this.unregister()
        this.hooks.onGone?.()
    }

    private onEvent(payload: Uint8Array): void {
        const status = payload.length > 0 ? payload[0] : 0
        if (status === EVENT_DESTROYED || status === EVENT_EXITED) {
            // 已销毁/进程退出是终态:从通道表摘除并 unregister,未来整条
            // WS 重开也不会把它 reattach 复活,也不排任何自动重试。
            this.mux.releaseChannel(this)
            this.unregister()
            this.hooks.onGone?.()
            return
        }
        if (status === EVENT_PREEMPTED) {
            // 被抢占:禁止自动重连与 WS 重开时的 reattach(避免两客户端互相抢占
            // 死循环),但保留手动"重新连接"按钮的入口(manualReconnect 会清标记)。
            this.suppressAuto = true
            this.attached = false
            this.inputEnabled = false
            this.clearTimers()
            this.term.deactivate()
            this.mux.settlePendingAttach(this.sid, this)
            this.hooks.onDisconnect?.('Session is already attached by another client')
            return
        }
        // 未知事件:按既有断开语义显示弹窗(不额外抑制自动重连)。
        this.hooks.onDisconnect?.('Session ended')
    }

    // onCaptureRequest:attached 截图引擎的服务端请求(capture-design.md §8)。
    // 合成当前终端视图并回传;失败必须显式回 error,否则服务端只能等到超时。
    //
    // 路由帧 payload 上限 64 KiB,整屏 PNG 的 base64 往往远超它,所以按
    // CAPTURE_CHUNK 切片,服务端按 seq 顺序拼接后解码。
    private onCaptureRequest(): void {
        if (this.closed) {
            return
        }
        let png: string | null = null
        try {
            png = this.term.capture()
        } catch (e) {
            logger.warn('mux', 'capture failed (sid=%s): %s', this.sid, String(e))
        }
        if (!png) {
            this.mux.send(
                this.sid,
                MSG_CAPTURE_RESULT,
                JSON.stringify({ error: 'capture unavailable (no WebGL canvas; DOM renderer cannot be composited)' }),
            )
            return
        }
        const { columns, rows } = this.term.info()
        const total = Math.max(1, Math.ceil(png.length / CAPTURE_CHUNK))
        for (let seq = 0; seq < total; seq++) {
            const data = png.slice(seq * CAPTURE_CHUNK, (seq + 1) * CAPTURE_CHUNK)
            this.mux.send(
                this.sid,
                MSG_CAPTURE_RESULT,
                JSON.stringify({ seq, total, data, cols: columns, rows }),
            )
        }
    }

    // onConnClose:底层 WS 整体断开(网络/服务重启/握手失败)。通知组件、
    // 清理定时器,并按指数退避自动重连(即使未开 --reconnect)。
    // retryable=false 用于 close 1013(被抢占):只弹窗、不重试也不允许 WS
    // 重开后自动 reattach。
    onConnClose(message: string, retryable = true): void {
        if (this.closed) return
        this.clearTimers()
        this.attached = false
        this.inputEnabled = false
        this.term.deactivate()
        // 连接已断:首次 attach 还在等 ack 的 Promise 必须结清,否则组件
        // 会一直停在 connecting(等待后续超时兜底也不该拖 10s)。
        this.mux.settlePendingAttach(this.sid, this)
        if (!retryable) {
            this.suppressAuto = true
            this.hooks.onDisconnect?.(message)
            return
        }
        if (this.suppressAuto) return
        this.hooks.onDisconnect?.(message)
        this.scheduleReconnectRetry()
    }

    // onAttachTimeout:Attach 帧发出后 10s 内没等到 AttachOK/AttachErr。
    // 清理 pending 让首次 attach 的 Promise 返回、触发断开态并进入自动重试,
    // 避免 TerminalPane 永久停在 connecting;服务端晚到的 ack 仍会被 dispatch
    // 接收(此时 pending 已清,promise 不会重复 resolve)。
    private onAttachTimeout(): void {
        if (this.closed) return
        this.mux.settlePendingAttach(this.sid, this)
        if (this.suppressAuto) return
        logger.warn('mux', 'attach timeout (sid=%s)', this.sid)
        this.attached = false
        this.inputEnabled = false
        this.term.deactivate()
        this.hooks.onDisconnect?.(SERVER_UNREACHABLE)
        this.scheduleReconnectRetry()
    }

    // manualReconnect:用户点弹窗"重新连接"。允许从被抢占的抑制态恢复,
    // 并复位退避后立即走一次三态探测。
    manualReconnect(): void {
        if (this.closed) return
        this.suppressAuto = false
        this.reconnectAttempt = 0
        this.clearReconnectTimer()
        if (this.reconnecting) return
        void this.reconnect()
    }

    // reconnect:重连(自动定时器或弹窗"重连"按钮)。第一步永远先探测会话
    // 是否还在,三态决定下一步:
    //   alive       —— 重置终端并重附着
    //   gone        —— onGone(会话确实没了,重建也失败)
    //   unreachable —— 服务端暂时问不到(重启中/断网):保持"已断开"并退避
    //                  重试。这里绝不能判成 gone:那会把一次服务重启变成
    //                  不可恢复的终态,而会话其实还在服务端跑着。
    async reconnect(): Promise<void> {
        if (this.closed || this.suppressAuto || this.reconnecting) return
        this.reconnecting = true
        this.clearReconnectTimer()
        this.clearAttachTimer()
        try {
            const res = await this.hooks.resolveSession?.()
            if (this.closed) return
            // 探测期间服务端晚到的 ack 可能已经恢复附着;此时不再重复重连。
            if (this.attached) return
            // 没有探测钩子(不常见):无法判断,直接尝试重附着。
            if (!res || res.kind === 'alive') {
                this.term.reset()
                await this.mux.reconnectNow(this.sid)
                return
            }
            if (res.kind === 'gone') {
                this.markGone()
                return
            }
            // 探测失败:把视图从"connecting"拉回"disconnected",否则用户点了
            // 重连后弹窗消失、只剩一块黑屏,而服务端可能几十秒都还没回来。
            this.hooks.onDisconnect?.(SERVER_UNREACHABLE)
            this.scheduleReconnectRetry()
        } catch (err) {
            // resolveSession 约定不抛;兜底仍按 unreachable 退避,绝不判 gone。
            logger.warn('mux', 'reconnect failed (sid=%s): %s', this.sid, err)
            if (!this.closed && !this.suppressAuto) {
                this.hooks.onDisconnect?.(SERVER_UNREACHABLE)
                this.scheduleReconnectRetry()
            }
        } finally {
            this.reconnecting = false
        }
    }

    // markGone:确认会话已不存在(AttachErr / probe gone / 重建被拒)。
    // 摘除通道并 unregister,防止未来整条 WS 重开时被 reattach 复活。
    private markGone(): void {
        this.mux.releaseChannel(this)
        this.unregister()
        this.hooks.onGone?.()
    }

    // scheduleReconnectRetry:探测不到服务端/连接断开时退避重试
    // (0.5s 起、翻倍、上限 30s,带抖动)。
    private scheduleReconnectRetry(): void {
        if (this.closed || this.suppressAuto) return
        this.clearReconnectTimer()
        this.reconnectAttempt++
        const delay = backoffDelay(this.reconnectAttempt, RECONNECT_BASE_MS, RETRY_MAX_MS)
        logger.info(
            'mux',
            'reconnect scheduled (sid=%s) attempt #%d in %dms',
            this.sid,
            this.reconnectAttempt,
            delay,
        )
        this.reconnectTimer = setTimeout(() => {
            this.reconnectTimer = null
            void this.reconnect()
        }, delay)
    }

    // wakeReconnect:online / 页面回到可见时立即补一次重试并复位退避。
    // 只在已有退避重试待执行的通道上触发:既覆盖曾经附着过的通道,也覆盖
    // 首次建连失败(尚未发出 Attach)却已排定重试的通道;正在首次握手/附着
    // (没有重试定时器)时不插队,避免重复 Attach。
    private wakeReconnect(): void {
        if (this.closed || this.suppressAuto || this.attached || this.reconnecting) return
        if (!this.reconnectTimer) return
        this.reconnectAttempt = 0
        this.clearReconnectTimer()
        void this.reconnect()
    }

    private readonly onOnline = () => {
        if (document.hidden) return
        this.wakeReconnect()
    }

    private readonly onVisibilityChange = () => {
        if (document.hidden) return
        this.wakeReconnect()
    }

    // unregister:通道级释放(Detach/AttachErr/销毁)。摘除终端回调、标记关闭。
    // 注意:从路由表删除由调用方(Multiplexer.detach / dispatch / markGone)负责。
    unregister(): void {
        this.closed = true
        this.clearTimers()
        this.parsedUnsub?.()
        this.parsedUnsub = null
        this.themeUnsub?.()
        this.themeUnsub = null
        window.removeEventListener('online', this.onOnline)
        document.removeEventListener('visibilitychange', this.onVisibilityChange)
        this.term.deactivate()
    }

    private clearReconnectTimer(): void {
        if (this.reconnectTimer) {
            clearTimeout(this.reconnectTimer)
            this.reconnectTimer = null
        }
    }

    private clearAttachTimer(): void {
        if (this.attachTimer) {
            clearTimeout(this.attachTimer)
            this.attachTimer = null
        }
    }

    private clearGateTimer(): void {
        if (this.gateTimer) {
            clearTimeout(this.gateTimer)
            this.gateTimer = null
        }
    }

    private clearTimers(): void {
        this.clearGateTimer()
        this.clearAttachTimer()
        this.clearReconnectTimer()
    }
}

export { SessionChannel }
