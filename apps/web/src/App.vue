<template>
  <div class="app">
    <!-- 顶部:会话页签栏 -->
    <TabBar
      :entries="entries"
      :alive="aliveSessions"
      :connected="connected"
      :active-session-id="activeSession?.id"
      :latency="activeSession ? latency : null"
      @open="openSession"
      @destroy="destroyFromTab"
      @toggle-lock="toggleSessionLock"
      @create="createNewSession"
      @changed="refreshStatus"
      @settings="settingsOpen = true"
      @forwards="forwardsOpen = true"
      @share="shareOpen = true"
      @network="networkOpen = true"
    />

    <!-- 网络信息弹窗:点击顶部延迟徽标打开(延迟/抖动/上下行速度/流量) -->
    <NetworkInfoModal v-if="networkOpen" @close="networkOpen = false" />

    <!-- 分享弹窗:复制当前会话的只读观看链接 -->
    <ShareModal
      :open="shareOpen"
      :session-id="activeSession?.id ?? ''"
      :title="activeSession?.title"
      @close="shareOpen = false"
    />

    <!-- 设置抽屉(收纳主题 + 语言 + 页面标题)。抽屉在挂载时拉标题草稿、
         卸载时丢弃,所以用 v-if 而不是传 open。 -->
    <SettingsDrawer
      v-if="settingsOpen"
      :theme="themePref"
      :lang="langPref"
      :font-size="fontSizePref"
      @close="settingsOpen = false"
      @theme="onThemeSelect"
      @lang="onLangSelect"
      @font-size="onFontSizeSelect"
      @title-saved="onPageTitleSaved"
    />

    <!-- 端口映射抽屉(独立入口:顶部栏 Network 图标)。抽屉在挂载时拉数据、
         卸载时丢弃草稿,所以这里用 v-if 控制,而不是传 open。 -->
    <PortForwardingDrawer
      v-if="forwardsOpen"
      @close="forwardsOpen = false"
    />

    <!-- 内容区:常驻视图(每会话一个,懒创建,v-show 显隐,连接保持) -->
    <div class="content">
      <TerminalPane
        v-for="v in openedViews"
        v-show="activeSession?.id === v.id"
        :key="v.id"
        :session-id="v.id"
        :active="activeSession?.id === v.id"
        @close="closeView(v.id)"
        @latency="onLatency(v.id, $event)"
        @conn="onConn(v.id, $event)"
        @tab-title="(t) => onTabTitle(v.id, t)"
        @gone="onSessionGone(v.id)"
      />
      <div v-if="!openedViews.length" class="content-empty">
        <div v-if="bootError" class="empty-error">{{ bootError }}</div>
        <!-- boot 进行中:显示连接占位,避免"创建终端会话"卡片一闪而过 -->
        <div v-else-if="booting" class="empty-loading">
          <span class="spinner" aria-hidden="true"></span>
          <span class="empty-loading-text">{{ t('empty.loading') }}</span>
        </div>
        <!-- 空态:居中小卡片(仅当确认没有可打开的会话时),点击直接创建终端会话 -->
        <button v-else class="empty-card" @click="createNewSession">
          <span class="empty-card-icon">＋</span>
          <span class="empty-card-title">{{ t('empty.title') }}</span>
          <span class="empty-card-hint">{{ t('empty.hint') }}</span>
        </button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount } from 'vue'
import TabBar from './components/TabBar.vue'
import TerminalPane from './components/TerminalPane.vue'
import SettingsDrawer from './components/SettingsDrawer.vue'
import PortForwardingDrawer from './components/PortForwardingDrawer.vue'
import ShareModal from './components/ShareModal.vue'
import NetworkInfoModal from './components/NetworkInfoModal.vue'
import { createSession, checkSessions, getPageTitle, setSessionLocked, type SessionInfo } from './utils/api'
import { jitterDelay } from './utils/backoff'
import { applyTheme, currentThemePref, notifyThemeChange, type ThemePref } from './utils/theme'
import { applyLang, currentLangPref, notifyLangChange, t, type LangPref } from './utils/i18n'
import { applyFontSizePref, currentFontSizePref, notifyFontSizeChange, type FontSize } from './utils/fontSize'
import {
    loadManifest, upsertManifest, touchManifest, removeFromManifest, generateSessionID, findManifestEntry,
    type ManifestEntry,
} from './utils/manifest'
import { logger } from './utils/logger'

const activeSession = ref<SessionInfo | null>(null)
// 当前会话的实测 RTT(毫秒),展示在标题栏右侧(颜色分级)
const latency = ref<number | null>(null)
const bootError = ref('')
// boot 进行中:内容区显示连接占位,避免空态卡片在恢复会话前一闪而过
const booting = ref(true)
// 当前主题偏好(dark/light/system,默认 system 跟随系统);main.ts 已在 mount 前
// 应用,这里用 currentThemePref() 同步初值,供设置弹窗高亮当前项。
const themePref = ref<ThemePref>(currentThemePref())
// 当前语言偏好(zh/en/system,默认 system 跟随系统/浏览器语言)。同上,
// main.ts 已在 mount 前 applyLang;这里同步初值只为高亮"跟随系统"那一项。
const langPref = ref<LangPref>(currentLangPref())
// 终端字号偏好(12/14/16px,默认 14)。main.ts 已在 mount 前写入 --term-font-size;
// 这里同步初值供设置抽屉高亮当前项。
const fontSizePref = ref<FontSize>(currentFontSizePref())
// 设置弹窗可见性(右上角 ⚙ 打开,收纳主题 + 语言切换)
const settingsOpen = ref(false)
// 端口映射弹窗可见性(顶部栏 Network 图标,独立于设置)
const forwardsOpen = ref(false)
// 分享弹窗可见性(右上角分享按钮打开,复制只读观看链接)
const shareOpen = ref(false)
// 网络信息弹窗可见性(点击顶部延迟徽标打开,数据来自连接级统计)
const networkOpen = ref(false)

// 主题切换:设置弹窗选择偏好,解析成实际主题 → 写 CSS 变量 → 广播给 xterm
function onThemeSelect(pref: ThemePref) {
    themePref.value = pref
    notifyThemeChange(applyTheme(pref))
}

// 语言切换:设置弹窗选择偏好,解析成实际语言 → 更新全局 lang ref → 广播。
// 文案重渲染靠 i18n 的响应式 ref,不需要广播;广播是留给需要"知道语言变了"的
// 非模板消费者(与主题保持同一套形状)。
function onLangSelect(pref: LangPref) {
    langPref.value = pref
    notifyLangChange(applyLang(pref))
}

// 字号选择:写 --term-font-size + localStorage,再广播让各终端更新字号并 refit。
function onFontSizeSelect(size: FontSize) {
    fontSizePref.value = size
    notifyFontSizeChange(applyFontSizePref(size))
}

// 页面标题:设置弹窗保存成功后应用为浏览器标签页标题;
// 空值恢复默认(index.html 的 <title>GoTTY</title>)。
function onPageTitleSaved(title: string) {
    document.title = title || 'GoTTY'
}

function resetLatency() {
    latency.value = null
}

// ── 会话清单(设备本地事实来源)+ 存活轮询 ──
// entries:localStorage 清单;aliveSessions:服务端存活的清单 id。
const entries = ref<ManifestEntry[]>([])
const aliveSessions = ref<SessionInfo[]>([])
// connected:各打开视图的 WS 连接状态(id → 是否已成功附着)。
// 页签圆点据此即时变绿,不等 status 轮询。
const connected = ref<Record<string, boolean>>({})

// onConn 记录/清除某视图的连接状态,并按最新连接情况重排轮询节奏
// (全部视图已连接时 15s,任一断开立即回到 2s 档)。
function onConn(viewId: string, isConnected: boolean) {
    if (connected.value[viewId] === isConnected) return
    connected.value = { ...connected.value, [viewId]: isConnected }
    reschedulePoll()
}

// onTabTitle:程序设置的标题(OSC 0/2)写入清单,页签随 entries 响应式更新;
// 标题归属"自动命名/程序更新"(GNOME-Shell 风格),不再支持手动重命名。
function onTabTitle(sessionId: string, title: string) {
    if (!title) return
    const entry = findManifestEntry(sessionId)
    if (entry) {
        upsertManifest({ ...entry, title })
        entries.value = loadManifest()
    }
}

// createNewSession:生成客户端 id → 创建(幂等/复活语义)→ 写清单 → 打开。
// 顶部 ＋ 按钮与空态卡片共用此入口(统一创建逻辑);有活动页签时让服务端
// 继承其当前工作目录(与终端"新建标签页"的交互一致)。
async function createNewSession() {
    logger.info('app', 'create new session (default command)')
    const id = generateSessionID()
    const s = await createSession('', [], {
        id,
        inheritCwdFrom: activeSession.value?.id,
    })
    upsertManifest({
        id: s.id,
        command: s.command,
        args: s.args,
        createdAt: Date.now(),
        lastSeen: Date.now(),
    })
    openSession({ session: s, title: '' })
    await refreshStatus()
}

const POLL_PERIOD_MS = 2000
// 所有清单会话都有已连接的常驻视图时放慢轮询:进程退出会由 WS 'E'
// EventExited 立即通知,空闲淘汰只作用于未附着会话,不再需要 2s 兜底。
const POLL_PERIOD_ALL_ATTACHED_MS = 15_000
// 单次 status 请求的最长等待:弱网下不设上界会让 single-flight 永远卡在
// in-flight,后续轮询/手动刷新全部被吞掉。
const STATUS_TIMEOUT_MS = 8000
// 连续失败时的退避档位(约 2s → 4s → 8s → 15s → 30s),实际延迟再叠加 ±20% 抖动。
const STATUS_BACKOFF_MS = [2000, 4000, 8000, 15000, 30000]
// focus 只在数据明显过期时补一次刷新,避免鼠标来回切窗口刷请求。
const FOCUS_STATUS_STALE_MS = 10_000

let pollStarted = false
let pollDisposed = false
let pollTimer: ReturnType<typeof setTimeout> | null = null
let statusRunning = false
let statusQueuedManual = false
let statusAbort: AbortController | null = null
let statusManualWaiters: Array<() => void> = []
let statusFailures = 0
let lastStatusOkAt = 0

function clearPollTimer() {
    if (pollTimer) {
        clearTimeout(pollTimer)
        pollTimer = null
    }
}

function resolveStatusWaiters() {
    const waiters = statusManualWaiters
    statusManualWaiters = []
    for (const resolve of waiters) resolve()
}

function nextPollDelay(): number {
    if (statusFailures === 0) {
        return allManifestViewsAttached() ? POLL_PERIOD_ALL_ATTACHED_MS : POLL_PERIOD_MS
    }
    const slot = STATUS_BACKOFF_MS[Math.min(statusFailures - 1, STATUS_BACKOFF_MS.length - 1)]
    return jitterDelay(slot)
}

// allManifestViewsAttached 判断是否每个清单条目都有已连接的常驻视图。
// 满足时退出事件由 WS 即时送达,status 只需低频核验(防服务端重启等漏网)。
function allManifestViewsAttached(): boolean {
    if (entries.value.length === 0) return false
    return entries.value.every((e) => openedIds.has(e.id) && connected.value[e.id] === true)
}

// reschedulePoll 在视图集合/连接状态改变后按当前节奏重排下一次轮询。
function reschedulePoll() {
    if (!pollStarted || pollDisposed || document.hidden || statusRunning) return
    scheduleNextPoll(nextPollDelay())
}

// scheduleNextPoll 用自恢复的 setTimeout 代替 setInterval:失败退避时只排下一次,
// 页面隐藏时干脆不排;每次请求结束再排下一次,天然不会重叠。
function scheduleNextPoll(delay: number) {
    clearPollTimer()
    if (pollDisposed || !pollStarted || document.hidden) return
    pollTimer = setTimeout(() => {
        pollTimer = null
        if (pollDisposed || !pollStarted || document.hidden) return
        if (!statusRunning) startStatusCycle()
    }, delay)
}

// fetchStatusOnce 执行一轮真正的 status 查询。成功/失败都通过返回值表达,
// 不向调用方抛异常;失败时保留旧 aliveSessions,不清理清单。
async function fetchStatusOnce(): Promise<boolean> {
    entries.value = loadManifest()
    const ids = entries.value.map((e) => e.id)
    if (ids.length === 0) {
        // 清单为空不发请求(既有无请求语义);同时清空旧的存活列表
        aliveSessions.value = []
        return true
    }
    const controller = new AbortController()
    statusAbort = controller
    const timer = setTimeout(() => controller.abort(), STATUS_TIMEOUT_MS)
    try {
        const alive = await checkSessions(ids, controller.signal)
        if (pollDisposed) return false
        aliveSessions.value = alive
        // 同步活动会话对象(status 可能带回 locked 等最新字段)。
        if (activeSession.value) {
            const activeId = activeSession.value.id
            const fresh = alive.find((s) => s.id === activeId)
            if (fresh) activeSession.value = fresh
        }
        const aliveIds = new Set(alive.map((s) => s.id))
        const stale = entries.value.filter((e) => !aliveIds.has(e.id))
        if (stale.length > 0) {
            for (const e of stale) removeFromManifest(e.id)
            entries.value = loadManifest()
            // 会话已从服务端消失(进程退出 / 被销毁 / 空闲淘汰):页签会自行
            // 从栏里消失,但常驻视图与 activeSession 不归 TabBar 管,必须在这里
            // 一起摘掉 —— 否则内容区停在已退出的终端上,且没有任何页签被选中
            // (典型场景:tab 里执行 exit,页签没了却没切到别的页签)。
            let activeGone = false
            for (const e of stale) activeGone = dropView(e.id) || activeGone
            if (activeGone) activateMostRecent()
        }
        return true
    } catch (err) {
        // 服务端不可用/超时:保留旧存活列表,不清理;退避由调用方排期
        if (!pollDisposed) logger.warn('app', 'status poll failed: %s', err)
        return false
    } finally {
        clearTimeout(timer)
        if (statusAbort === controller) statusAbort = null
    }
}

// startStatusCycle 是 single-flight 的唯一入口:同一时刻最多一个 status 请求。
// 期间再次手动触发只置一个"补跑一次"标志,当前请求结束后立刻再跑一轮 ——
// 新建/销毁后即使刚好撞上在途轮询,状态也会及时收敛;多次手动合并成一次。
function startStatusCycle() {
    if (pollDisposed || statusRunning) return
    if (pollStarted && document.hidden) {
        // 隐藏页面不发 status;等待 visibilitychange 可见时再刷新
        resolveStatusWaiters()
        return
    }
    statusRunning = true
    clearPollTimer()
    void (async () => {
        try {
            while (!pollDisposed) {
                statusQueuedManual = false
                const ok = await fetchStatusOnce()
                if (pollDisposed) break
                if (ok) {
                    statusFailures = 0
                    lastStatusOkAt = Date.now()
                } else {
                    statusFailures = Math.min(statusFailures + 1, STATUS_BACKOFF_MS.length)
                    logger.warn('app', 'status poll failure #%d, retry in ~%dms', statusFailures, nextPollDelay())
                }
                if (!statusQueuedManual) break
                if (pollStarted && document.hidden) {
                    statusQueuedManual = false
                    break
                }
            }
        } finally {
            statusRunning = false
            resolveStatusWaiters()
            if (!pollDisposed && pollStarted && !document.hidden) {
                scheduleNextPoll(nextPollDelay())
            }
        }
    })()
}

// refreshStatus 从清单 + 服务端 status 拉取最新状态(TabBar 变更后/启动/轮询)。
// 所有调用都走 single-flight;返回的 Promise 在包含本次请求的结果落地后 resolve。
// 已无历史入口:服务端不再存活的清单条目(销毁/空闲淘汰/进程退出)
// 自动从本设备清单移除,清单始终 = "这台设备当前存活的会话"。
function refreshStatus(): Promise<void> {
    if (pollDisposed) return Promise.resolve()
    return new Promise<void>((resolve) => {
        statusManualWaiters.push(resolve)
        statusQueuedManual = true
        if (!statusRunning) startStatusCycle()
    })
}

// 常驻视图:打开过的会话各保留一个 TerminalPane(v-show 显隐,连接不断)
const openedViews = ref<SessionInfo[]>([])
const openedIds = new Set<string>()
// 最近使用顺序(MRU,最近的在前)。页签从栏里消失(进程退出/被销毁/空闲淘汰)
// 或用户手动关闭时,用它挑"最近一个可用页签"接管内容区 —— 与浏览器、VSCode
// 关页签的行为一致,而不是把内容区留在已关闭的终端上。
const recentViewIds = ref<string[]>([])

function openView(s: SessionInfo) {
    if (openedIds.has(s.id)) return
    openedIds.add(s.id)
    openedViews.value.push(s)
}

function removeView(id: string) {
    openedIds.delete(id)
    openedViews.value = openedViews.value.filter((v) => v.id !== id)
}

function markRecent(id: string) {
    recentViewIds.value = [id, ...recentViewIds.value.filter((x) => x !== id)]
}

// dropView 摘掉常驻视图及其连接/延迟/MRU 记录;返回它是否为当前激活视图。
// 会话在服务端消失时也必须调用:否则视图还在,内容区就停在死终端上。
function dropView(id: string): boolean {
    if (openedIds.has(id)) {
        removeView(id)
        if (id in connected.value) {
            const next = { ...connected.value }
            delete next[id]
            connected.value = next
        }
        recentViewIds.value = recentViewIds.value.filter((x) => x !== id)
    }
    return activeSession.value?.id === id
}

// activateMostRecent 让最近使用的仍打开视图接管;没有候选就回到空态。
function activateMostRecent() {
    const candidate =
        recentViewIds.value.find((id) => openedIds.has(id)) ??
        openedViews.value[openedViews.value.length - 1]?.id
    activeSession.value = candidate
        ? openedViews.value.find((v) => v.id === candidate) ?? null
        : null
    if (activeSession.value) {
        // 接管者成为最近使用:连续关/退页签时,下一次仍按"刚看过谁"选。
        markRecent(activeSession.value.id)
        touchManifest(activeSession.value.id)
    }
}

// 打开一个会话:懒创建常驻视图并激活(已打开的只切换)
function openSession(detail: { session: SessionInfo; title: string }) {
    const s = detail.session
    if (s.state === 'destroyed' || s.exited) return
    logger.info('app', 'open session=%s title=%s', s.id, detail.title)
    openView(s)
    activeSession.value = s
    markRecent(s.id)
    touchManifest(s.id) // 更新 lastSeen:boot 按最近打开恢复
}

// onLatency 汇总各视图上报的 RTT。
//
// RTT 是**连接级**指标:页面只有一条多路复用 WebSocket,Multiplexer 每次
// Pong 都把同一个值广播给所有通道。所以"当前页签的延迟"其实等于"这条连接
// 的延迟",任何视图测到的都算数——不能像以前那样只收激活视图的:那样每次
// 切页签都要丢掉旧值、等下一个 5s 心跳,顶栏的 ms 就会消失几秒。
//
// null 只由当前视图上报时才采纳(会话退出/连接断开),后台页签的会话结束
// 不该把仍然有效的连接 RTT 抹掉。
function onLatency(viewId: string, ms: number | null) {
    if (ms === null) {
        if (activeSession.value?.id === viewId) resetLatency()
        return
    }
    latency.value = ms
}

// closeView 关闭某视图(仅解除视图,会话在服务端与清单中保留)。
// 关掉的是当前页签时切到最近使用的另一个页签,而不是把内容区留空。
function closeView(id: string) {
    logger.info('app', 'close view session=%s (session stays server-side)', id)
    if (dropView(id)) activateMostRecent()
    reschedulePoll()
}

// onSessionGone 由常驻视图上报:WS 已确认会话结束(进程退出/被销毁/
// AttachErr/重建失败),立即摘掉清单条目与视图,不等待 status 轮询。
function onSessionGone(id: string) {
    logger.info('app', 'session gone session=%s (removed from manifest/view)', id)
    removeFromManifest(id)
    aliveSessions.value = aliveSessions.value.filter((s) => s.id !== id)
    entries.value = loadManifest()
    if (dropView(id)) activateMostRecent()
    reschedulePoll()
}

// 页签销毁(服务端已删,记录保留,清单保留 → 落入历史可重跑)
function destroyFromTab(s: SessionInfo) {
    closeView(s.id)
}

// toggleSessionLock 乐观更新本地状态并写服务端;失败回滚。
// 锁定只豁免空闲淘汰,不影响手动销毁与进程自然退出。
async function toggleSessionLock(s: SessionInfo) {
    const next = !s.locked
    const apply = (locked: boolean) => {
        aliveSessions.value = aliveSessions.value.map((x) => (x.id === s.id ? { ...x, locked } : x))
        if (activeSession.value?.id === s.id) {
            activeSession.value = { ...activeSession.value, locked }
        }
    }
    apply(next)
    logger.info('app', 'toggle session lock session=%s locked=%s', s.id, next)
    try {
        apply(await setSessionLocked(s.id, next))
    } catch (err) {
        apply(!next)
        logger.warn('app', 'toggle session lock failed session=%s: %s', s.id, err)
    }
}

// 页面隐藏暂停轮询;回到前台/网络恢复立即刷新并复位退避。
// focus 只在数据已过期时补一次,避免频繁切窗口造成请求风暴。
function onVisibilityChange() {
    if (!pollStarted || pollDisposed) return
    if (document.hidden) {
        clearPollTimer()
        return
    }
    statusFailures = 0
    clearPollTimer()
    void refreshStatus()
}

function onWindowOnline() {
    if (!pollStarted || pollDisposed) return
    statusFailures = 0
    if (document.hidden) {
        clearPollTimer()
        return
    }
    clearPollTimer()
    void refreshStatus()
}

function onWindowFocus() {
    if (!pollStarted || pollDisposed || document.hidden || statusRunning) return
    if (Date.now() - lastStatusOkAt < FOCUS_STATUS_STALE_MS) return
    void refreshStatus()
}

// 启动:读清单 → status 批量查 → 打开最近存活(lastSeen 最大);
// 清单为空(新设备/已被清空)不自动创建会话,停在空态卡片,由用户点击创建。
onMounted(async () => {
    // 监听器在 boot 最前面注册:空清单分支会直接 return(只启动轮询)、
    // getPageTitle/首次 status 还有 await,提前注册才不会漏掉这期间的
    // online/可见性事件;是否触发刷新由 pollStarted 门控,不会在轮询开始前误触发。
    document.addEventListener('visibilitychange', onVisibilityChange)
    window.addEventListener('online', onWindowOnline)
    window.addEventListener('focus', onWindowFocus)

    // 应用服务端保存的部署级页面标题(浏览器标签页);与首轮 status 并行,
    // 不阻塞首屏恢复。失败静默(旧版本服务端无此接口或暂不可用)。
    void getPageTitle()
        .then((title) => {
            if (title && !pollDisposed) document.title = title
        })
        .catch(() => {
            // 忽略:标题不是首屏关键路径
        })

    try {
        entries.value = loadManifest()

        if (entries.value.length === 0) {
            logger.info('app', 'boot: empty manifest (no auto-create, waiting for user)')
            startPolling()
            return
        }

        logger.info('app', 'boot: manifest entries=%d', entries.value.length)
        await refreshStatus()
        if (pollDisposed) return

        // 最近存活的清单条目(按 lastSeen 降序)
        const aliveById = new Map(aliveSessions.value.map((s) => [s.id, s]))
        const recent = [...entries.value]
            .sort((a, b) => b.lastSeen - a.lastSeen)
            .find((e) => aliveById.has(e.id))
        if (recent) {
            openSession({ session: aliveById.get(recent.id)!, title: recent.title || '' })
        }
        // 无存活会话:留在空态,由用户新建(卡片在 booting=false 后显示)

        startPolling()
    } catch (err) {
        bootError.value = err instanceof Error ? err.message : String(err)
    } finally {
        booting.value = false
    }
})

function startPolling() {
    if (pollStarted || pollDisposed) return
    pollStarted = true
    scheduleNextPoll(nextPollDelay())
}

onBeforeUnmount(() => {
    pollDisposed = true
    clearPollTimer()
    document.removeEventListener('visibilitychange', onVisibilityChange)
    window.removeEventListener('online', onWindowOnline)
    window.removeEventListener('focus', onWindowFocus)
    statusAbort?.abort()
    statusQueuedManual = false
    resolveStatusWaiters()
})
</script>

<style>
html, body, #app {
    margin: 0;
    padding: 0;
    height: 100%;
    width: 100%;
    background: var(--bg-app);
}

/* VSCode 风格字体栈 */
body {
    font-family: var(--font-ui);
    color: var(--fg);
}

* {
    box-sizing: border-box;
}
</style>

<style scoped>
.app {
    display: flex;
    flex-direction: column;
    height: 100vh;
    height: 100dvh;
    /* 移动端软键盘避让:utils/viewport.ts 写入实际可见高度;桌面回退 100dvh。 */
    height: var(--app-h, 100dvh);
    width: 100%;
    /* 刘海/Home 条安全区:内容不贴进不可点击区域。 */
    padding: var(--safe-top) var(--safe-right) var(--safe-bottom) var(--safe-left);
    background: var(--bg-app);
    overflow: hidden;
}

.content {
    flex: 1 1 auto;
    min-height: 0;
    display: flex;
    background: var(--bg-app);
    padding: 0; /* 内容区无修饰,纯 xterm */
}

.content-empty {
    flex: 1;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: var(--gap-md);
    color: var(--fg-2);
}

/* boot 连接占位:避免空态卡片一闪而过 */
.empty-loading {
    display: flex;
    align-items: center;
    gap: var(--gap-lg);
    color: var(--fg-2);
    font-size: var(--font-size-md);
}

.empty-loading-text {
    color: var(--fg-2);
}

/* 简易旋转指示器 */
.spinner {
    width: var(--icon-size);
    height: var(--icon-size);
    border: 2px solid var(--border-tab);
    border-top-color: var(--accent);
    border-radius: 50%;
    animation: spin 0.8s linear infinite;
    flex: 0 0 auto;
}

@keyframes spin {
    to {
        transform: rotate(360deg);
    }
}

/* 空态居中小卡片:点击创建终端会话(VSCode 欢迎页卡片的简化版) */
.empty-card {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: var(--gap-sm);
    padding: 28px 44px;
    /* 中英文宽度一致:以较宽的英文文案定宽(实测 en 247.6px),避免切换语言时卡片跳动 */
    min-width: 248px;
    background: var(--bg-dialog);
    border: 1px dashed var(--border-tab);
    border-radius: var(--radius-xl);
    color: var(--fg);
    cursor: pointer;
    font-family: inherit;
    transition: border-color var(--transition-fast) linear,
        background-color var(--transition-fast) linear;
}

.empty-card:hover {
    border-color: var(--fg-2);
    background: var(--bg-list-hover); /* list.hoverBackground */
}

.empty-card-icon {
    font-size: 26px;
    line-height: 1;
    color: var(--fg-2);
}

.empty-card:hover .empty-card-icon {
    color: var(--fg-bright);
}

.empty-card-title {
    font-size: var(--font-size-lg);
    /* 固定行高:中文字体的默认行高(normal)大于拉丁字体,不加会导致两种语言卡片高度不一致 */
    line-height: 1.4;
    color: var(--fg-bright);
}

.empty-card-hint {
    font-size: var(--font-size-sm);
    line-height: 1.4;
    color: var(--fg-3);
}

.empty-error {
    max-width: 320px;
    padding: 10px 16px;
    color: var(--error); /* errorForeground */
    font-size: var(--font-size-md);
    text-align: center;
    line-height: 1.6;
}
</style>
