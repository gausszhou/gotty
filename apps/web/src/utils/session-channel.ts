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
    SERVER_UNREACHABLE,
    saneSize,
} from './ws'
import type { TermHandle, WSHooks, WSWrapper } from './ws'
import type { Multiplexer } from './multiplexer'
import { currentTheme, onThemeChange } from './theme'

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
// RETRY_MAX_MS:探测不到服务端时的退避上限。会话状态未知只能重试,但退避
// 要有上界,否则长时间断网会攒下一堆定时器同时醒来。
const RETRY_MAX_MS = 30_000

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
    private reconnectSeconds = 0
    // 连续"探测不到服务端"的次数,用于指数退避;成功附着后清零。
    private reconnectAttempt = 0

    private gateTimer: ReturnType<typeof setTimeout> | null = null
    private reconnectTimer: ReturnType<typeof setTimeout> | null = null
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
            this.inputEnabled = true
        }, REPLAY_GATE_MAX_MS)
    }

    // reattach:(重)附着本通道:重置门控并发送 Attach 帧。
    reattach(): void {
        this.startGate()
        this.mux.send(this.sid, MSG_ATTACH)
    }

    // reportLatency:连接级 RTT 测量的回调入口(Multiplexer 广播给所有通道)。
    reportLatency(ms: number | null): void {
        this.hooks.onLatency?.(ms)
    }

    // onAttached:服务端确认 Attach(AttachOK)。触发组件 onConnect,并补发
    // 一次初始尺寸(PTY 据此从服务端默认尺寸切换到客户端真实尺寸)。
    onAttached(): void {
        this.hooks.onConnect?.()
        // 附着成功 = 本轮断线结束:清掉落后的退避计数。
        this.reconnectAttempt = 0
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
                this.reconnectSeconds = Number(decoder.decode(payload)) || 0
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
        if (status === EVENT_DESTROYED) {
            this.hooks.onGone?.()
        } else {
            // 被抢占(0x01)或未知事件:显示断开弹窗。刻意不自动重连,
            // 避免两个客户端来回抢占死循环(设计稿 §3.2)。
            const msg =
                status === EVENT_PREEMPTED
                    ? 'Session is already attached by another client'
                    : 'Session ended'
            this.hooks.onDisconnect?.(msg)
        }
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

    // onConnClose:底层 WS 整体断开(网络/服务重启)。通知组件、安排重连。
    onConnClose(message: string): void {
        this.clearTimers()
        this.inputEnabled = false
        this.term.deactivate()
        this.hooks.onDisconnect?.(message)
        if (this.reconnectSeconds > 0 && !this.closed) {
            this.reconnectTimer = setTimeout(() => {
                void this.reconnect()
            }, this.reconnectSeconds * 1000)
        }
    }

    // reconnect:重连(自动定时器或弹窗"重连"按钮)。第一步永远先探测会话
    // 是否还在,三态决定下一步:
    //   alive       —— 重置终端并重附着
    //   gone        —— onGone(会话确实没了,重建也失败)
    //   unreachable —— 服务端暂时问不到(重启中/断网):保持"已断开"并退避
    //                  重试。这里绝不能判成 gone:那会把一次服务重启变成
    //                  不可恢复的终态,而会话其实还在服务端跑着。
    async reconnect(): Promise<void> {
        this.clearTimers()
        if (this.closed) return
        const res = await this.hooks.resolveSession?.()
        // 探测是异步的:期间视图可能已被关闭(通道 unregister),此时不该再
        // 回调或排重试。
        if (this.closed) return
        // 没有探测钩子(不常见):无法判断,直接尝试重附着。
        if (!res || res.kind === 'alive') {
            this.reconnectAttempt = 0
            this.term.reset()
            this.mux.reconnectNow(this.sid)
            return
        }
        if (res.kind === 'gone') {
            this.hooks.onGone?.()
            return
        }
        // 探测失败:把视图从"connecting"拉回"disconnected",否则用户点了
        // 重连后弹窗消失、只剩一块黑屏,而服务端可能几十秒都还没回来。
        this.hooks.onDisconnect?.(SERVER_UNREACHABLE)
        this.scheduleReconnectRetry()
    }

    // scheduleReconnectRetry:探测不到服务端时退避重试(1s 起、翻倍、上限
    // 30s)。自动重连与手动重连都走这里 —— 用户点过一次"重连"就意味着
    // 他希望接上,服务端恢复后自动接上比让他反复点更合理。
    private scheduleReconnectRetry(): void {
        if (this.closed) return
        this.reconnectAttempt++
        const base = Math.max(1, this.reconnectSeconds || 1) * 1000
        // 2^n 最多 32 倍,再被 RETRY_MAX_MS 兜住,避免 n 很大时溢出。
        const exp = Math.min(this.reconnectAttempt - 1, 5)
        const delay = Math.min(base * 2 ** exp, RETRY_MAX_MS)
        logger.info(
            'mux',
            'session probe unreachable (sid=%s), retry #%d in %dms',
            this.sid,
            this.reconnectAttempt,
            delay,
        )
        this.reconnectTimer = setTimeout(() => {
            void this.reconnect()
        }, delay)
    }

    // unregister:通道级释放(Detach/AttachErr)。摘除终端回调、标记关闭。
    // 注意:从路由表删除由调用方(Multiplexer.detach / dispatch)负责。
    unregister(): void {
        this.closed = true
        this.clearTimers()
        this.parsedUnsub?.()
        this.parsedUnsub = null
        this.themeUnsub?.()
        this.themeUnsub = null
        this.term.deactivate()
    }

    private clearTimers(): void {
        if (this.gateTimer) {
            clearTimeout(this.gateTimer)
            this.gateTimer = null
        }
        if (this.reconnectTimer) {
            clearTimeout(this.reconnectTimer)
            this.reconnectTimer = null
        }
    }
}

export { SessionChannel }
