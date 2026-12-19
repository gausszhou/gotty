<template>
  <!-- 只读观看页(#/watch/<sid>):独立路由,无 TabBar/清单/轮询。
       数据源是服务端只读 viewer 通道(GET /ws?...&mode=viewer):与驱动者
       收到同一份原始 PTY 字节(颜色/光标/图形),但不是 attach —— 观众不抢占
       驱动者、不写 PTY、不发送 resize。 -->
  <div class="watch-page">
    <header class="watch-bar">
      <span class="watch-dot" :class="statusClass" aria-hidden="true"></span>
      <span class="watch-badge">{{ t('watch.badge') }}</span>
      <span class="watch-title" :title="title || sid">{{ title || sid }}</span>
      <span class="watch-status">{{ statusText }}</span>
      <span v-if="cols > 0" class="watch-size" :title="t('watch.size')">{{ cols }}×{{ rows }}</span>
      <span class="watch-spacer"></span>
      <button
        class="watch-btn watch-copy"
        :class="{ copied }"
        :title="copied ? t('share.copied') : t('watch.copyLink')"
        :aria-label="copied ? t('share.copied') : t('watch.copyLink')"
        @click="copyLink"
      >
        <Check v-if="copied" :size="14" aria-hidden="true" />
        <Copy v-else :size="14" aria-hidden="true" />
      </button>
      <a class="watch-btn watch-btn-link" href="#/">{{ t('watch.openOwn') }}</a>
    </header>

    <div
      class="watch-body"
      @touchstart.capture="onBodyTouch"
      @touchmove.capture="onBodyTouch"
    >
      <div class="watch-terminal">
        <Terminal ref="termRef" mode="watch" @title="onTerminalTitle" />
      </div>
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
import { Check, Copy } from 'lucide-vue-next'
import Terminal from './Terminal.vue'
import { probeSession } from '../utils/api'
import { copyToClipboard } from '../utils/clipboard'
import { t } from '../utils/i18n'
import { logger } from '../utils/logger'
import { applyThemeOverride, clearThemeOverride, type Theme } from '../utils/theme'

// 与服务端 internal/terminal/protocol.go 的帧类型保持一致(S→C)。
const FRAME_OUTPUT = '1'.charCodeAt(0)
const FRAME_TITLE = '3'.charCodeAt(0)
const FRAME_GEOMETRY = 'G'.charCodeAt(0)
const FRAME_THEME = 'T'.charCodeAt(0)

interface ViewerGeometry {
    cols: number
    rows: number
}

const route = useRoute()
const sid = String(route.params.sid || '')

const termRef = ref<InstanceType<typeof Terminal> | null>(null)
const title = ref('')
const cols = ref(0)
const rows = ref(0)
const copied = ref(false)

// connecting(首连) / reconnecting(断线重试) / live / ended / invalid
const phase = ref<'connecting' | 'reconnecting' | 'live' | 'ended' | 'invalid'>('connecting')

let ws: WebSocket | null = null
let disposed = false
let attempt = 0
let retryTimer: number | null = null
let copiedTimer: number | null = null
let resizeTimer: number | null = null
let narrowMq: MediaQueryList | null = null

// 窄屏观看页:画面放不下时由 .watch-terminal 自己做双轴平移。xterm 的
// viewport 会监听 touchstart/touchmove 并取消默认行为(滚动回滚),会在
// 这里把它挡在捕获阶段,让浏览器原生平移滚动容器而不是被 xterm 吞掉。
function onBodyTouch(e: TouchEvent) {
    if (window.matchMedia?.('(max-width: 640px)').matches) e.stopPropagation()
}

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
            return 'dot-warn'
        default:
            return 'dot-ended'
    }
})

const notice = computed(() => {
    switch (phase.value) {
        case 'invalid':
            return t('watch.invalid')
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
        case 'ended':
            return t('watch.endedMsg')
        default:
            return ''
    }
})

function watchURL(): string {
    const scheme = location.protocol === 'https:' ? 'wss:' : 'ws:'
    return `${scheme}//${location.host}/ws?session_id=${encodeURIComponent(sid)}&mode=viewer`
}

function setTitle(next: string) {
    if (!next) return
    title.value = next
    document.title = `${next} · GoTTY`
}

function onTerminalTitle(next: string) {
    // 程序通过 OSC 0/2 改标题时同步观看页标题(与页签自动命名同源)。
    setTitle(next)
}

function applyGeometry(geom: ViewerGeometry) {
    if (!Number.isFinite(geom.cols) || !Number.isFinite(geom.rows)) return
    if (geom.cols <= 0 || geom.rows <= 0) return
    cols.value = geom.cols
    rows.value = geom.rows
    // 只缩放本地字号到容器内,几何始终跟随驱动者。
    void termRef.value?.fitToGeometry(geom.cols, geom.rows)
}

function handleFrame(frame: Uint8Array) {
    if (frame.length < 1) return
    const payload = frame.subarray(1)
    switch (frame[0]) {
        case FRAME_OUTPUT:
            termRef.value?.write(payload)
            break
        case FRAME_TITLE: {
            const next = new TextDecoder().decode(payload)
            if (next) setTitle(next)
            break
        }
        case FRAME_GEOMETRY:
            try {
                const geom = JSON.parse(new TextDecoder().decode(payload)) as ViewerGeometry
                applyGeometry(geom)
            } catch (err) {
                logger.warn('watch', 'bad geometry frame: %s', err)
            }
            break
        case FRAME_THEME: {
            const next = new TextDecoder().decode(payload)
            if (next === 'dark' || next === 'light') {
                applyThemeOverride(next as Theme)
            }
            break
        }
        default:
            // 4(preferences)/6(replay done)等:观看页没有上行输入,无需处理。
            break
    }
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
        handleFrame(new Uint8Array(ev.data))
    }
    ws.onclose = (ev) => {
        ws = null
        if (disposed) return
        // 1001:会话被销毁(REST DELETE)或进程自行退出 —— 两者都是终态。
        const reason = (ev.reason || '').toLowerCase()
        if (ev.code === 1001 && (reason.includes('destroyed') || reason.includes('exited'))) {
            phase.value = 'ended'
            return
        }
        // 1008 "session not found":链接里的会话不存在(过期/拼错)。
        if (ev.code === 1008) {
            phase.value = 'invalid'
            return
        }
        void scheduleRetry()
    }
    ws.onerror = () => {
        // 统一走 onclose 的重试逻辑
    }
}

async function scheduleRetry() {
    if (disposed) return
    // 重连前用三态探测确认会话还在:destroyed/exited 是终态;探测失败
    // (断网、服务重启中)只说明"没问到",必须继续退避重试,不能判死 ——
    // 否则一次网络抖动就会把仍在运行的会话显示成"已结束"。
    const probe = await probeSession(sid)
    if (disposed) return
    if (probe.kind === 'gone') {
        phase.value = 'ended'
        return
    }
    if (probe.kind === 'alive' && probe.session.title) setTitle(probe.session.title)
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

function scheduleFit() {
    if (resizeTimer != null) window.clearTimeout(resizeTimer)
    resizeTimer = window.setTimeout(() => {
        resizeTimer = null
        if (cols.value > 0) void termRef.value?.fitToGeometry(cols.value, rows.value)
    }, 120)
}

onMounted(async () => {
    if (!sid) {
        phase.value = 'invalid'
        return
    }
    window.addEventListener('resize', scheduleFit)
    try {
        narrowMq = window.matchMedia('(max-width: 640px)')
        narrowMq.addEventListener?.('change', scheduleFit)
    } catch {
        narrowMq = null
    }

    // 先确认会话存在:链接拼错 → invalid;已销毁/进程已退出 → ended;
    // 探测失败只说明服务端暂时不可达,照常连 WS(失败后按退避重试)。
    const probe = await probeSession(sid)
    if (disposed) return
    if (probe.kind === 'gone') {
        phase.value = probe.reason === 'not-found' ? 'invalid' : 'ended'
        return
    }
    if (probe.kind === 'alive') {
        setTitle(probe.session.title || probe.session.command || sid)
    }
    connect()
})

onBeforeUnmount(() => {
    disposed = true
    if (retryTimer != null) window.clearTimeout(retryTimer)
    if (copiedTimer != null) window.clearTimeout(copiedTimer)
    if (resizeTimer != null) window.clearTimeout(resizeTimer)
    window.removeEventListener('resize', scheduleFit)
    narrowMq?.removeEventListener?.('change', scheduleFit)
    ws?.close()
    ws = null
    clearThemeOverride()
    document.title = 'GoTTY'
})
</script>

<style scoped>
.watch-page {
    position: fixed;
    inset: 0;
    display: flex;
    flex-direction: column;
    padding: var(--safe-top) var(--safe-right) var(--safe-bottom) var(--safe-left);
    background: var(--bg-terminal, #1f1f1f);
}

.watch-bar {
    display: flex;
    align-items: center;
    gap: 10px;
    height: var(--bar-h);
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

/* 复制链接是图标按钮:与旁边的文本按钮同高,图标兼作"已复制"反馈。 */
.watch-copy {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    padding: 3px 6px;
}

.watch-copy.copied {
    color: var(--term-ansi-green, #0dbc79);
}

.watch-body {
    position: relative;
    flex: 1;
    min-height: 0;
    overflow: hidden;
}

.watch-terminal {
    position: absolute;
    /* 与源页面 .terminal-pane 的内容盒完全一致:四边都是半个字符格,
       右边 0(见 TerminalPane.vue 的说明)。这样同一会话在观看页里的
       网格起点与可用尺寸都与源页相同 —— 盒子不再小 8px,也就不会仅仅
       因为盒子略小就触发降字号,同一窗口尺寸下两页的字符格完全一致。 */
    inset: calc(var(--term-cell-w) / 2) 0 calc(var(--term-cell-w) / 2) calc(var(--term-cell-w) / 2);
    overflow: hidden;
}

/* 窄屏(≤640px):不裁剪,整屏字号下限 8px;放不下的部分双轴平移查看。
   由 Terminal.fitToGeometry 把终端铺到栅格尺寸,这里只负责滚动与手势。 */
@media (max-width: 640px) {
    .watch-terminal {
        overflow: auto;
        overscroll-behavior: contain;
        -webkit-overflow-scrolling: touch;
        touch-action: pan-x pan-y;
        scrollbar-width: thin;
    }

    .watch-badge,
    .watch-size {
        display: none;
    }

    .watch-bar {
        gap: 6px;
        padding: 0 8px;
    }
}

/* 触控目标:复制图标按钮与"打开我的终端"至少 40px 高/宽。 */
@media (max-width: 640px), (pointer: coarse) {
    .watch-btn {
        display: inline-flex;
        align-items: center;
        justify-content: center;
        min-height: var(--tap-min);
        padding: 0 12px;
    }

    .watch-copy {
        min-width: var(--tap-min);
        padding: 0;
    }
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
