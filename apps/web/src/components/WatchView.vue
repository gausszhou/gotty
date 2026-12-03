<template>
  <!-- 只读观看页(#/watch/<sid>):独立路由,无 TabBar/清单/轮询。
       数据源是服务端屏幕镜像(GET /ws?...&mode=mirror),不是 attach ——
       观众不抢占驱动者、不写 PTY、不发送 resize。 -->
  <div class="watch-page">
    <header class="watch-bar">
      <span class="watch-dot" :class="statusClass" aria-hidden="true"></span>
      <span class="watch-badge">{{ t('watch.badge') }}</span>
      <span class="watch-title" :title="title || sid">{{ title || sid }}</span>
      <span class="watch-status">{{ statusText }}</span>
      <span v-if="cols > 0" class="watch-size" :title="t('watch.size')">{{ cols }}×{{ rows }}</span>
      <span class="watch-spacer"></span>
      <button class="watch-btn" @click="copyLink">{{ copied ? t('share.copied') : t('watch.copyLink') }}</button>
      <a class="watch-btn watch-btn-link" href="#/">{{ t('watch.openOwn') }}</a>
    </header>

    <div class="watch-body">
      <div ref="terminalEl" class="watch-terminal" aria-hidden="true"></div>
      <div v-if="notice" class="watch-notice" role="alert">
        <p class="watch-notice-title">{{ notice }}</p>
        <p v-if="noticeDetail" class="watch-notice-detail">{{ noticeDetail }}</p>
        <a class="watch-btn watch-btn-link" href="#/">{{ t('watch.openOwn') }}</a>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { Terminal as XTerminal } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import { getSession } from '../utils/api'
import { copyToClipboard } from '../utils/clipboard'
import { t } from '../utils/i18n'
import { logger } from '../utils/logger'

// 与服务端 internal/terminal/protocol.go 的 MirrorDiffFrame / MirrorDiffLine 对齐。
interface MirrorLine {
    row: number
    text: string
}
interface MirrorCursor {
    row: number
    col: number
    visible: boolean
}
interface MirrorFrame {
    session_id: string
    version: number
    cols: number
    rows: number
    full: boolean
    cursor: MirrorCursor
    lines: MirrorLine[]
}

// MirrorDiff 帧类型('7',与服务端 terminal.MirrorDiff 一致):1 字节类型 + JSON。
const FRAME_MIRROR_DIFF = 0x37
const MAX_FONT = 16
const MIN_FONT = 6
const BASE_FONT = 14

const route = useRoute()
const sid = String(route.params.sid || '')

const terminalEl = ref<HTMLElement>()
const title = ref('')
const cols = ref(0)
const rows = ref(0)
const copied = ref(false)

// connecting(首连) / reconnecting(断线重试) / live / ended / invalid / no-mirror
const phase = ref<'connecting' | 'reconnecting' | 'live' | 'ended' | 'invalid' | 'no-mirror'>('connecting')

let term: XTerminal | null = null
let ws: WebSocket | null = null
let disposed = false
let attempt = 0
let retryTimer: number | null = null
let copiedTimer: number | null = null
let fitSeq = 0
let resizeTimer: number | null = null

const statusText = computed(() => {
    switch (phase.value) {
        case 'connecting':
            return t('watch.connecting')
        case 'reconnecting':
            return t('watch.reconnecting')
        case 'live':
            return t('watch.live')
        case 'invalid':
            return t('watch.invalid')
        case 'no-mirror':
            return t('watch.noMirror')
        default:
            return t('watch.ended')
    }
})

const statusClass = computed(() => {
    switch (phase.value) {
        case 'live':
            return 'dot-live'
        case 'connecting':
        case 'reconnecting':
            return 'dot-pending'
        case 'invalid':
        case 'no-mirror':
            return 'dot-warn'
        default:
            return 'dot-ended'
    }
})

const notice = computed(() => {
    switch (phase.value) {
        case 'invalid':
            return t('watch.invalid')
        case 'no-mirror':
            return t('watch.noMirror')
        case 'ended':
            return t('watch.ended')
        default:
            return ''
    }
})

const noticeDetail = computed(() => {
    switch (phase.value) {
        case 'invalid':
            return t('watch.invalidMsg')
        case 'no-mirror':
            return t('watch.noMirrorMsg')
        case 'ended':
            return t('watch.endedMsg')
        default:
            return ''
    }
})

function cssVar(name: string, fallback: string): string {
    const v = getComputedStyle(document.documentElement).getPropertyValue(name).trim()
    return v || fallback
}

// 配色取 index.css 的 CSS 变量(与日常终端同一真源),只读页不引入第二套主题。
function terminalTheme(): Record<string, string> {
    return {
        background: cssVar('--bg-terminal', '#1f1f1f'),
        foreground: cssVar('--term-fg', '#cccccc'),
        cursor: cssVar('--term-cursor', '#cccccc'),
        cursorAccent: cssVar('--term-cursor-accent', '#1f1f1f'),
        selectionBackground: cssVar('--term-selection-bg', '#264f78'),
        black: cssVar('--term-ansi-black', '#000000'),
        red: cssVar('--term-ansi-red', '#cd3131'),
        green: cssVar('--term-ansi-green', '#0dbc79'),
        yellow: cssVar('--term-ansi-yellow', '#e5e510'),
        blue: cssVar('--term-ansi-blue', '#2472c8'),
        magenta: cssVar('--term-ansi-magenta', '#bc3fbc'),
        cyan: cssVar('--term-ansi-cyan', '#11a8cd'),
        white: cssVar('--term-ansi-white', '#e5e5e5'),
        brightBlack: cssVar('--term-ansi-bright-black', '#666666'),
        brightRed: cssVar('--term-ansi-bright-red', '#f14c4c'),
        brightGreen: cssVar('--term-ansi-bright-green', '#23d18b'),
        brightYellow: cssVar('--term-ansi-bright-yellow', '#f5f543'),
        brightBlue: cssVar('--term-ansi-bright-blue', '#3b8eea'),
        brightMagenta: cssVar('--term-ansi-bright-magenta', '#d670d6'),
        brightCyan: cssVar('--term-ansi-bright-cyan', '#29b8db'),
        brightWhite: cssVar('--term-ansi-bright-white', '#e5e5e5'),
    }
}

function watchURL(): string {
    const scheme = location.protocol === 'https:' ? 'wss:' : 'ws:'
    return `${scheme}//${location.host}/ws?session_id=${encodeURIComponent(sid)}&mode=mirror&fps=15`
}

// ── 渲染:把 mirror 的纯文本行画到本地只读终端 ──
//
// 每行绝对定位(ESC[r;1H + 清行)而不是顺序输出,增量帧只覆盖变化的行;
// full 帧先清屏再全量画。服务端在尺寸变化后必发 full 帧,所以客户端不需要
// 自己维护"哪些行可能过期"。
function drawFrame(frame: MirrorFrame) {
    if (!term || disposed) return
    if (frame.cols <= 0 || frame.rows <= 0) return
    const resized = frame.cols !== term.cols || frame.rows !== term.rows
    if (resized) {
        term.resize(frame.cols, frame.rows)
        scheduleFit()
    }
    // 尺寸展示与"是否真的 resize"无关:首帧即使与初始 80×24 相同也要显示。
    cols.value = frame.cols
    rows.value = frame.rows

    let out = ''
    if (frame.full) out += '\x1b[0m\x1b[2J'
    for (const line of frame.lines) {
        if (line.row < 0 || line.row >= frame.rows) continue
        out += `\x1b[${line.row + 1};1H\x1b[2K${line.text}`
    }
    if (frame.cursor) {
        if (frame.cursor.visible) {
            out += `\x1b[?25h\x1b[${frame.cursor.row + 1};${frame.cursor.col + 1}H`
        } else {
            out += '\x1b[?25l'
        }
    }
    term.write(out)
}

function nextFrame(): Promise<void> {
    return new Promise((resolve) => requestAnimationFrame(() => resolve()))
}

// 字号自适应:只缩放本地字号让整屏可见,绝不向服务端发 resize —— 观众
// 的窗口大小不能改变驱动者的 PTY 尺寸。
async function fitFont() {
    const seq = ++fitSeq
    const host = terminalEl.value
    if (!host || !term) return
    const screen = host.querySelector('.xterm-screen') as HTMLElement | null
    if (!screen) return
    const availW = host.clientWidth - 8
    const availH = host.clientHeight - 8
    if (availW <= 0 || availH <= 0) return

    let size = MAX_FONT
    for (let i = 0; i < 3; i++) {
        term.options.fontSize = size
        await nextFrame()
        if (seq !== fitSeq || disposed) return
        const r = screen.getBoundingClientRect()
        if (!r.width || !r.height) return
        const scale = Math.min(availW / r.width, availH / r.height, 1)
        if (scale >= 0.98) break
        const next = Math.max(MIN_FONT, Math.floor(size * scale))
        if (next === size) break
        size = next
    }
    term.options.fontSize = size
}

function scheduleFit() {
    if (resizeTimer != null) window.clearTimeout(resizeTimer)
    resizeTimer = window.setTimeout(() => {
        resizeTimer = null
        void fitFont()
    }, 120)
}

// ── 连接与状态 ──
function connect() {
    if (disposed) return
    phase.value = attempt === 0 ? 'connecting' : 'reconnecting'
    ws = new WebSocket(watchURL())
    ws.binaryType = 'arraybuffer'

    ws.onopen = () => {
        if (disposed) return
        attempt = 0
        phase.value = 'live'
    }
    ws.onmessage = (ev) => {
        if (disposed || !(ev.data instanceof ArrayBuffer)) return
        const bytes = new Uint8Array(ev.data)
        if (bytes.length < 2 || bytes[0] !== FRAME_MIRROR_DIFF) return
        try {
            const frame = JSON.parse(new TextDecoder().decode(bytes.subarray(1))) as MirrorFrame
            drawFrame(frame)
        } catch (err) {
            logger.warn('watch', 'bad mirror frame: %s', err)
        }
    }
    ws.onclose = (ev) => {
        ws = null
        if (disposed) return
        // 1003:会话没有屏幕镜像(--mirror=false),重试没有意义。
        if (ev.code === 1003) {
            phase.value = 'no-mirror'
            return
        }
        // 1001 "session destroyed":会话被销毁。
        if (ev.code === 1001 && (ev.reason || '').toLowerCase().includes('destroyed')) {
            phase.value = 'ended'
            return
        }
        void scheduleRetry()
    }
    ws.onerror = () => {
        // 统一走 onclose 的重试逻辑
    }
}

// mirrorDisabled 探测服务端是否关掉了屏幕镜像。
//
// 为什么不能只靠 WebSocket close code:无镜像的会话在 upgrade 之后立刻被
// 1003 关闭,但浏览器在连接尚未稳定时常常只上报 1006(拿不到 close 帧),
// 于是界面会误显示"正在重连"。GET /screen 对无镜像会话稳定返回 503,
// 用它做权威判断。
async function mirrorDisabled(): Promise<boolean> {
    try {
        const resp = await fetch(`/api/sessions/${encodeURIComponent(sid)}/screen`, {
            cache: 'no-store',
        })
        if (resp.status !== 503) return false
        const body = await resp.text()
        return body.includes('mirror disabled')
    } catch {
        return false
    }
}

async function scheduleRetry() {
    if (disposed) return
    // 重连前确认会话还在:进程退出/被销毁后不该无限重试。
    try {
        const s = await getSession(sid)
        if (disposed) return
        if (!s || s.state === 'destroyed') {
            phase.value = 'ended'
            return
        }
        if (s.title) {
            title.value = s.title
            document.title = `${s.title} · GoTTY`
        }
    } catch {
        // 服务端不可用:继续退避重试
    }
    if (await mirrorDisabled()) {
        phase.value = 'no-mirror'
        return
    }
    const delay = Math.min(5000, 500 * 2 ** Math.min(attempt, 4))
    attempt += 1
    phase.value = 'reconnecting'
    retryTimer = window.setTimeout(() => {
        retryTimer = null
        connect()
    }, delay)
}

async function copyLink() {
    const ok = await copyToClipboard(shareLink())
    copied.value = ok
    if (copiedTimer != null) window.clearTimeout(copiedTimer)
    copiedTimer = window.setTimeout(() => {
        copied.value = false
    }, 2000)
}

function shareLink(): string {
    return `${location.href.split('#')[0]}#/watch/${sid}`
}

onMounted(async () => {
    if (!sid) {
        phase.value = 'invalid'
        return
    }

    term = new XTerminal({
        cols: 80,
        rows: 24,
        fontFamily: cssVar('--font-mono', 'Menlo, Monaco, Consolas, monospace'),
        fontSize: BASE_FONT,
        // 只读契约:不接受键盘/输入法,不启用光标闪烁。
        disableStdin: true,
        cursorBlink: false,
        scrollback: 0,
        theme: terminalTheme(),
    })
    term.open(terminalEl.value!)
    window.addEventListener('resize', scheduleFit)

    // 先确认会话存在:链接拼错/会话已销毁时给出明确状态,而不是空白终端。
    try {
        const s = await getSession(sid)
        if (disposed) return
        if (!s) {
            phase.value = 'invalid'
            return
        }
        title.value = s.title || s.command || sid
        document.title = `${title.value} · GoTTY`
        if (s.state === 'destroyed') {
            phase.value = 'ended'
            return
        }
    } catch {
        // 服务端暂时不可用:让 WS 侧的重试负责
    }
    if (disposed) return
    connect()
})

onBeforeUnmount(() => {
    disposed = true
    if (retryTimer != null) window.clearTimeout(retryTimer)
    if (copiedTimer != null) window.clearTimeout(copiedTimer)
    if (resizeTimer != null) window.clearTimeout(resizeTimer)
    window.removeEventListener('resize', scheduleFit)
    ws?.close()
    ws = null
    term?.dispose()
    term = null
    document.title = 'GoTTY'
})
</script>

<style scoped>
.watch-page {
    position: fixed;
    inset: 0;
    display: flex;
    flex-direction: column;
    background: var(--bg-terminal, #1f1f1f);
}

.watch-bar {
    display: flex;
    align-items: center;
    gap: 10px;
    height: 34px;
    padding: 0 12px;
    background: var(--bg-tabbar, #252526);
    border-bottom: 1px solid var(--border, #3c3c3c);
    color: var(--fg, #cccccc);
    font-size: 12px;
    flex: none;
    white-space: nowrap;
    overflow: hidden;
}

.watch-dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--fg-muted, #8a8a8a);
    flex: none;
}
.watch-dot.dot-live {
    background: #2ea043;
}
.watch-dot.dot-pending {
    background: #d29922;
}
.watch-dot.dot-warn {
    background: #da3633;
}
.watch-dot.dot-ended {
    background: #6e6e6e;
}

.watch-badge {
    padding: 1px 6px;
    border-radius: 3px;
    background: var(--bg-hover, #37373d);
    color: var(--fg-muted, #b0b0b0);
    font-size: 11px;
    flex: none;
}

.watch-title {
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
}

.watch-status,
.watch-size {
    color: var(--fg-muted, #8a8a8a);
    flex: none;
}

.watch-spacer {
    flex: 1;
}

.watch-btn {
    padding: 3px 10px;
    border: 1px solid var(--border, #3c3c3c);
    border-radius: 3px;
    background: transparent;
    color: inherit;
    font-size: 12px;
    cursor: pointer;
    flex: none;
    text-decoration: none;
}

.watch-btn:hover {
    background: var(--bg-hover, #37373d);
}

.watch-body {
    position: relative;
    flex: 1;
    min-height: 0;
    overflow: hidden;
}

.watch-terminal {
    position: absolute;
    inset: 8px;
    overflow: hidden;
}

.watch-notice {
    position: absolute;
    inset: 0;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 8px;
    padding: 24px;
    background: color-mix(in srgb, var(--bg-terminal, #1f1f1f) 82%, transparent);
    color: var(--fg, #cccccc);
    text-align: center;
}

.watch-notice-title {
    margin: 0;
    font-size: 15px;
    font-weight: 600;
}

.watch-notice-detail {
    margin: 0;
    max-width: 46ch;
    font-size: 13px;
    color: var(--fg-muted, #b0b0b0);
    line-height: 1.5;
}
</style>
