<template>
  <div ref="barEl" class="tab-bar" @dragover="onBarDragOver" @drop.prevent="onDrop">
    <!-- 新建会话(固定在左侧) -->
    <div class="tab-actions tab-actions-left">
      <button class="icon-btn" :title="t('tab.new')" @click="create">＋</button>
    </div>
    <div
      v-for="(item, index) in displayList"
      :key="item.session.id"
      class="tab"
      :data-session-id="item.session.id"
      :class="[
        { active: item.session.id === activeSessionId },
        { dragging: dragId === item.session.id },
        { 'drop-left': dropIndex === index },
        { 'drop-right': dropIndex === index + 1 && dropIndex === displayList.length },
      ]"
      draggable="true"
      :title="t('tab.dragHint')"
      @click="open(item)"
      @dragstart="onDragStart($event, item.session.id)"
      @dragend="onDragEnd"
      @pointerdown="onTabPointerDown($event, item)"
      @pointermove="onTabPointerMove"
      @pointerup="onTabPointerUp"
      @pointercancel="onTabPointerCancel"
      @contextmenu="onTabContextMenu"
    >
      <span class="state-dot" :class="stateClass(item.session)"></span>
      <span class="tab-title">{{ item.title }}</span>
      <span v-if="item.session.locked" class="tab-lock" :title="t('tab.locked')">
        <Lock :size="11" aria-hidden="true" />
      </span>
      <button class="tab-close" :title="t('tab.destroy')" @click.stop="destroy(item.session)">✕</button>
    </div>

    <!-- 右侧:网络状态 + 分享 + 端口映射 + 设置(主题/语言收纳在设置弹窗内) -->
    <div class="tab-actions">
      <button
        v-if="latency != null"
        type="button"
        class="net-status"
        :class="netClass"
        :title="t('tab.latency')"
        @click="emit('network')"
      >
        <span class="net-text">{{ latency }}ms</span>
        <span class="net-dot" aria-hidden="true"></span>
      </button>
      <button
        v-if="activeSessionId"
        class="icon-btn"
        :class="{ 'icon-btn-active': activeLocked }"
        :title="activeLocked ? t('tab.unlock') : t('tab.lock')"
        :aria-pressed="activeLocked"
        @click="toggleActiveLock"
      >
        <Lock v-if="activeLocked" :size="15" />
        <LockOpen v-else :size="15" />
      </button>
      <button
        v-if="activeSessionId"
        class="icon-btn"
        :title="t('share.open')"
        @click="emit('share')"
      >
        <Share2 :size="15" />
      </button>
      <button
        class="icon-btn"
        :title="t('forwards.open')"
        @click="emit('forwards')"
      >
        <Network :size="15" />
      </button>
      <button
        class="icon-btn"
        :title="t('settings.open')"
        @click="emit('settings')"
      >
        <Settings :size="15" />
      </button>
    </div>

    <!-- 触屏页签排序菜单:HTML5 拖拽在触屏上不触发、横向拖动又归滚动,
         长按 500ms 弹出小菜单做左移/右移/关闭。 -->
    <Teleport to="body">
      <div v-if="tabMenu" class="tab-menu-overlay" @pointerdown.self="closeTabMenu">
        <div
          class="tab-menu"
          role="menu"
          :aria-label="t('tab.menuLabel')"
          :style="{ left: tabMenu.left + 'px', top: tabMenu.top + 'px' }"
        >
          <button
            type="button"
            class="tab-menu-item"
            role="menuitem"
            data-menu="left"
            :disabled="!canMove(tabMenu.id, -1)"
            @click="moveTab(tabMenu.id, -1)"
          >{{ t('tab.moveLeft') }}</button>
          <button
            type="button"
            class="tab-menu-item"
            role="menuitem"
            data-menu="right"
            :disabled="!canMove(tabMenu.id, 1)"
            @click="moveTab(tabMenu.id, 1)"
          >{{ t('tab.moveRight') }}</button>
          <button
            type="button"
            class="tab-menu-item danger"
            role="menuitem"
            data-menu="close"
            @click="closeFromTabMenu(tabMenu.id)"
          >{{ t('tab.destroy') }}</button>
        </div>
      </div>
    </Teleport>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, onMounted, onBeforeUnmount } from 'vue'
import { Lock, LockOpen, Network, Settings, Share2 } from 'lucide-vue-next'
import { destroySession, type SessionInfo } from '../utils/api'
import { removeFromManifest, type ManifestEntry } from '../utils/manifest'
import { loadTabOrder, saveTabOrder } from '../utils/tabOrder'
import { t } from '../utils/i18n'
import { logger } from '../utils/logger'

const props = defineProps<{
    // 设备会话清单(localStorage)
    entries: ManifestEntry[]
    // 清单中服务端存活的会话(status 轮询结果)
    alive: SessionInfo[]
    // 本设备各打开视图的 WS 连接状态(id → 已附着),圆点即时变绿
    connected?: Record<string, boolean>
    activeSessionId?: string
    // 当前激活会话的实测 RTT(毫秒),展示在标题栏(顶部栏)右侧,颜色按延迟分级。
    latency?: number | null
}>()

// 延迟颜色分级:绿(<30ms) / 黄(30~100ms) / 红(≥100ms)
const netClass = computed(() => {
    const l = props.latency
    if (l == null) return ''
    if (l < 30) return 'net-good'
    if (l < 100) return 'net-fair'
    return 'net-bad'
})

const emit = defineEmits<{
    (e: 'open', detail: { session: SessionInfo; title: string }): void
    (e: 'destroy', session: SessionInfo): void
    // 请求新建会话(创建逻辑在上层 App 统一,顶部 ＋ 与空态卡片共用)
    (e: 'create'): void
    // 请求打开设置弹窗(主题 + 语言,由 App 统一管理)
    (e: 'settings'): void
    // 请求打开端口映射弹窗(独立入口,由 App 统一管理)
    (e: 'forwards'): void
    // 请求打开分享弹窗(只读观看链接,由 App 统一管理)
    (e: 'share'): void
    // 锁定/解锁当前活动会话(豁免空闲淘汰)
    (e: 'toggle-lock', session: SessionInfo): void
    // 点击延迟徽标:打开网络信息弹窗(由 App 统一管理)
    (e: 'network'): void
    // 清单/存活状态已改变,请求上层重新拉取
    (e: 'changed'): void
}>()

const entryById = computed(() => new Map(props.entries.map((e) => [e.id, e])))

// 当前活动会话及其锁定状态(服务端 status 返回的 locked)。
const activeSession = computed(() => props.alive.find((s) => s.id === props.activeSessionId))
const activeLocked = computed(() => activeSession.value?.locked === true)

function toggleActiveLock() {
    const s = activeSession.value
    if (s) emit('toggle-lock', s)
}

// commandBasename 取命令名作为默认标题(如 /bin/bash → "bash")。
function commandBasename(command: string): string {
    const base = command.split('/').pop() || ''
    return base || command
}

// 页签标题 = 程序最近设置的标题(OSC 0/2,Gnome-Shell 风格自动命名);
// 无程序标题时回退命令名。旧版遗留的 "会话N" 编号视为无标题。
function displayTitle(entry: ManifestEntry | undefined, command: string): string {
    const t = entry?.title
    if (t && !/^会话\d+$/.test(t)) return t
    return commandBasename(command)
}

// 页签 = 清单中存活的会话;默认按服务端 created_at 升序,
// 用户拖拽过的顺序(tab order,localStorage)优先生效,新会话追加在末尾。
const tabOrder = ref<string[]>(loadTabOrder())
const displayList = computed(() => {
    const alive = [...props.alive].sort((a, b) => (a.created_at > b.created_at ? 1 : -1))
    const known = alive
        .filter((s) => tabOrder.value.includes(s.id))
        .sort((a, b) => tabOrder.value.indexOf(a.id) - tabOrder.value.indexOf(b.id))
    const unknown = alive.filter((s) => !tabOrder.value.includes(s.id))
    return [...known, ...unknown].map((session) => {
        const entry = entryById.value.get(session.id)
        return { session, title: displayTitle(entry, session.command) }
    })
})

// ── 拖拽排序 ──
// dragId:正在拖拽的会话 id;dropIndex:当前悬停插入位置(0..displayList.length)。
// drag 结束后浏览器会在原处补发 click,用时间窗吞掉它,避免误切换页签。
const dragId = ref<string | null>(null)
const dropIndex = ref<number | null>(null)
let suppressClickUntil = 0

// 页签栏元素(dragover 冒泡到容器统一计算插入位,避免逐页签绑定)。
const barEl = ref<HTMLElement | null>(null)

function onDragStart(e: DragEvent, id: string) {
    // 从关闭按钮发起的"拖动"不视为页签拖拽:取消本次 dragstart,
    // 点击关闭仍走 click(已在关闭按钮上 @click.stop)。
    if ((e.target as HTMLElement).closest('.tab-close')) {
        e.preventDefault()
        return
    }
    if (!e.dataTransfer) return
    dragId.value = id
    e.dataTransfer.effectAllowed = 'move'
    // Firefox 要求 dragstart 中写入 data,否则不进入拖拽
    e.dataTransfer.setData('text/plain', id)
    logger.info('tab', 'drag start session=%s', id)
}

// 容器统一 dragover:计算鼠标所在的插入位(0..n),仅活动拖拽时响应
function onBarDragOver(e: DragEvent) {
    if (dragId.value === null || !e.dataTransfer) return
    const target = e.target as HTMLElement
    // 新建按钮/右侧操作区不参与拖拽落点
    if (target.closest('.tab-actions')) return
    e.preventDefault()
    e.dataTransfer.dropEffect = 'move'
    const bar = barEl.value
    const tabs = bar ? Array.from(bar.querySelectorAll('.tab')) : []
    const x = e.clientX
    let idx = tabs.length
    for (let i = 0; i < tabs.length; i++) {
        const rect = tabs[i].getBoundingClientRect()
        if (x < rect.left) {
            idx = i
            break
        }
        if (x <= rect.right) {
            idx = x < rect.left + rect.width / 2 ? i : i + 1
            break
        }
    }
    dropIndex.value = idx
    // 边缘自动滚动:接近左右边界时滚动页签栏,露出更多页签
    if (bar && x < bar.getBoundingClientRect().left + 20) {
        bar.scrollLeft -= 12
    } else if (bar && x > bar.getBoundingClientRect().right - 20) {
        bar.scrollLeft += 12
    }
}

// 落点:把拖拽会话移动到 dropIndex 处,持久化顺序
function onDrop(e: DragEvent) {
    e.preventDefault()
    const id = dragId.value
    const to = dropIndex.value
    // drop 后浏览器会补发 click,时间窗内吞掉,避免误切换页签
    suppressClickUntil = Date.now() + 350
    if (id === null || to === null) return resetDrag()
    const ids = displayList.value.map((d) => d.session.id)
    const from = ids.indexOf(id)
    if (from === -1 || from === to) return resetDrag() // 无效/原位放下,不变
    const next = [...ids]
    next.splice(from, 1)
    next.splice(from < to ? to - 1 : to, 0, id)
    tabOrder.value = next
    saveTabOrder(next)
    logger.info('tab', 'dragged session=%s %d -> %d, order=%s', id, from, to, next.join(','))
    resetDrag()
}

function onDragEnd() {
    // 拖拽取消/完成都清理状态;dragend 后同样可能补发 click
    suppressClickUntil = Date.now() + 350
    resetDrag()
}

// ── 触屏:长按页签弹出操作菜单 ──
// 鼠标按下不启动定时器(桌面仍是 HTML5 拖拽,长按鼠标不会意外弹菜单)。
const TAB_LONG_PRESS_MS = 500
const TAB_MOVE_CANCEL_PX = 8
const tabMenu = ref<{ id: string; left: number; top: number } | null>(null)
let longPressTimer: number | null = null
let longPressId: string | null = null
let longPressX = 0
let longPressY = 0
let lastTouchAt = 0

function clearTabLongPress() {
    if (longPressTimer !== null) {
        window.clearTimeout(longPressTimer)
        longPressTimer = null
    }
    longPressId = null
}

function onTabPointerDown(e: PointerEvent, item: { session: SessionInfo }) {
    if (e.pointerType === 'mouse') return
    // 关闭按钮上的按下不当作长按排序
    if ((e.target as HTMLElement).closest('.tab-close')) return
    lastTouchAt = Date.now()
    longPressX = e.clientX
    longPressY = e.clientY
    clearTabLongPress()
    longPressId = item.session.id
    longPressTimer = window.setTimeout(() => {
        longPressTimer = null
        const id = longPressId
        longPressId = null
        if (!id) return
        // 长按结束后浏览器会补发 click:吞掉它,避免误切页签
        suppressClickUntil = Date.now() + 800
        openTabMenu(id)
    }, TAB_LONG_PRESS_MS)
}

function onTabPointerMove(e: PointerEvent) {
    if (longPressTimer === null) return
    if (Math.hypot(e.clientX - longPressX, e.clientY - longPressY) > TAB_MOVE_CANCEL_PX) clearTabLongPress()
}

function onTabPointerUp() {
    // tap 结束:没到长按时间就取消;长按已触发时 longPressTimer 已是 null
    if (tabMenu.value) suppressClickUntil = Date.now() + 400
    clearTabLongPress()
}

function onTabPointerCancel() {
    clearTabLongPress()
}

function onTabContextMenu(e: MouseEvent) {
    // 长按(触屏)产生的系统菜单不弹出;鼠标右键保持原生行为
    if (Date.now() - lastTouchAt < 800) {
        e.preventDefault()
        e.stopPropagation()
    }
}

function openTabMenu(id: string) {
    const bar = barEl.value
    const tabEl = (bar?.querySelector(`.tab[data-session-id="${id}"]`) as HTMLElement | null) ?? null
    const rect = tabEl?.getBoundingClientRect() ?? { left: 8, bottom: 40 }
    const MENU_W = 176
    const MENU_H = 3 * 44 + 10
    const left = Math.max(8, Math.min(rect.left, window.innerWidth - MENU_W - 8))
    const top = Math.max(8, Math.min(rect.bottom + 4, window.innerHeight - MENU_H - 8))
    tabMenu.value = { id, left, top }
}

function closeTabMenu() {
    tabMenu.value = null
}

function canMove(id: string, dir: -1 | 1): boolean {
    const ids = displayList.value.map((d) => d.session.id)
    const from = ids.indexOf(id)
    if (from < 0) return false
    const to = from + dir
    return to >= 0 && to < ids.length
}

// moveTab 把页签左/右移一位:写 localStorage 顺序(与桌面拖拽同一份数据)。
function moveTab(id: string, dir: -1 | 1) {
    const ids = displayList.value.map((d) => d.session.id)
    const from = ids.indexOf(id)
    const to = from + dir
    if (from < 0 || to < 0 || to >= ids.length) {
        closeTabMenu()
        return
    }
    ids.splice(from, 1)
    ids.splice(to, 0, id)
    tabOrder.value = ids
    saveTabOrder(ids)
    logger.info('tab', 'menu move session=%s %d -> %d', id, from, to)
    closeTabMenu()
}

function closeFromTabMenu(id: string) {
    const item = displayList.value.find((d) => d.session.id === id)
    closeTabMenu()
    if (item) void destroy(item.session)
}

function onWindowTabMenuKey(e: KeyboardEvent) {
    if (e.key === 'Escape' && tabMenu.value) {
        e.stopPropagation()
        closeTabMenu()
    }
}

onMounted(() => {
    window.addEventListener('keydown', onWindowTabMenuKey)
})

function resetDrag() {
    dragId.value = null
    dropIndex.value = null
}

onBeforeUnmount(() => {
    dragId.value = null
    dropIndex.value = null
    clearTabLongPress()
    window.removeEventListener('keydown', onWindowTabMenuKey)
})

function open(item: { session: SessionInfo; title: string }) {
    if (tabMenu.value || Date.now() < suppressClickUntil) return // 吞掉拖拽/长按后的补发 click
    if (item.session.state === 'destroyed' || item.session.exited) return
    emit('open', { session: item.session, title: item.title })
}

// 新建:交由上层 App(生成 id + 创建 + 写清单 + 打开)
function create() {
    logger.info('tab', 'create request → app')
    emit('create')
}

// 销毁:服务端销毁(记录保留,可凭 id 复活)+ 本设备清单移除
async function destroy(s: SessionInfo) {
    logger.info('tab', 'destroy session=%s (record kept, manifest entry removed)', s.id)
    await destroySession(s.id)
    removeFromManifest(s.id)
    emit('destroy', s)
    emit('changed')
}

function stateClass(s: SessionInfo): string {
    // 本设备已成功附着 → 即时绿(不等 status 轮询)
    if (props.connected?.[s.id]) return 'dot-running'
    if (s.exited || s.state === 'destroyed') return 'dot-dead'
    if (s.state === 'running') return 'dot-running'
    return 'dot-idle'
}
</script>

<style scoped>
.tab-bar {
    display: flex;
    align-items: stretch;
    height: var(--bar-h);
    flex: 0 0 auto;
    background: var(--bg-bar);
    border-bottom: 1px solid var(--bg-bar-border);
    overflow-x: auto;
    overflow-y: hidden;
    position: relative;
    user-select: none;
}

/* 取值全部对齐 VSCode Dark/Light Modern 的 tab.* 与 editorGroupHeader.tabs*:
   非活动页签与页签栏同色,活动页签与内容区同色,靠底色区分而不是靠边框。 */
.tab {
    display: flex;
    align-items: center;
    gap: var(--gap-sm);
    max-width: 200px;
    min-width: 100px;
    padding: 0 var(--gap-md);
    background: var(--bg-tab);              /* tab.inactiveBackground */
    color: var(--fg-tab);                   /* tab.inactiveForeground */
    border-right: 1px solid var(--border-tab); /* tab.border */
    /* 非活动页签没有顶条。用 transparent 而不是不写,是为了让活动页签的
       1px 强调条不改变文字基线(fit 模式下所有页签等高)。 */
    border-top: 1px solid transparent;
    font-size: var(--font-size-md);
    cursor: grab;
    white-space: nowrap;
    flex: 0 0 auto;
    /* box-shadow 不能叠加,只能整体覆盖;把"额外阴影"抽成变量,
       让 drop 指示线与活动页签底部盖线能共存。 */
    --tab-extra-shadow: 0 0 transparent;
    box-shadow: var(--tab-extra-shadow), inset 0 -1px 0 transparent;
    transition: background-color var(--transition-fast) linear;
}

.tab:hover {
    background: var(--bg-tab-hover);        /* tab.hoverBackground */
}

/* 拖拽中的页签:半透明 + 抓取指针(VSCode 没有这种拖拽视觉,产品自有) */
.tab.dragging {
    opacity: 0.45;
    cursor: grabbing;
}

.tab.active {
    background: var(--bg-tab-active);
    color: var(--fg-bright);                /* tab.activeForeground */
    border-top-color: var(--accent);        /* tab.activeBorderTop */
    /* tab.activeBorder(= 页签自身底色):盖掉页签栏的下边线,
       让活动页签与内容区连成一体。 */
    box-shadow: var(--tab-extra-shadow), inset 0 -1px 0 var(--bg-tab-active);
}

/* ── 拖拽插入指示:在插入位置的页签边缘画一条 2px 强调线 ── */
.tab.drop-left {
    --tab-extra-shadow: inset 2px 0 0 var(--accent);
}

.tab.drop-right {
    --tab-extra-shadow: inset -2px 0 0 var(--accent);
}

.tab-title {
    flex: 1 1 auto;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
}

/* ── 网络状态(延迟,颜色分级) ── */
/* 延迟徽标同时是网络信息入口:reset 掉 button 默认外观,只保留文字色
   (net-good/fair/bad)与悬停背景,点击后由 App 打开网络信息弹窗。 */
.net-status {
    display: flex;
    align-items: center;
    gap: var(--gap-xs);
    font-family: var(--font-mono);
    font-size: var(--font-size-sm);
    padding: 2px 8px;
    border: none;
    background: transparent;
    cursor: pointer;
    border-radius: var(--radius-sm);
    white-space: nowrap;
    flex: 0 0 auto;
}

.net-text {
    display: inline;
}

/* 窄屏/粗指针下延迟文字收成一个分级色点(点击仍打开网络信息弹窗) */
.net-dot {
    display: none;
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: currentColor;
}

.net-status:hover {
    background: var(--hover-toolbar);
}

.net-good {
    color: var(--net-good); /* 绿:<30ms */
}

.net-fair {
    color: var(--net-fair); /* 黄:30~100ms */
}

.net-bad {
    color: var(--net-bad); /* 红:≥100ms */
}

.state-dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    flex: 0 0 auto;
}

.dot-idle {
    background: var(--dot-idle);
}

.dot-running {
    background: var(--dot-running);
}

.dot-dead {
    background: var(--dot-dead);
}

.tab-close {
    background: none;
    border: none;
    color: var(--fg-2);
    font-size: var(--font-size-xs);
    line-height: 1;
    padding: 2px 4px;
    border-radius: var(--radius-sm);
    cursor: pointer;
    flex: 0 0 auto;
    /* 常驻显示:VSCode 默认 tab.closeButton 也是常驻(不依赖 hover) */
}

.tab-close:hover {
    background: var(--hover-toolbar); /* toolbar.hoverBackground */
    color: var(--fg-bright);
}

.tab-actions {
    display: flex;
    align-items: center;
    gap: var(--gap-xs);
    margin-left: auto;
    padding: 0 var(--gap-sm);
    flex: 0 0 auto;
    position: sticky;
    right: 0;
    background: var(--bg-bar);
}

/* 新建会话固定在左侧,滚动时保持可见 */
.tab-actions-left {
    margin-left: 0;
    position: sticky;
    left: 0;
    z-index: 2;
}

/* 工具按钮:设置入口改用 lucide 图标(原来是一个 "⚙" 文本字符 —— 字形与笔画
   随字体走,在部分字体里又细又小,和旁边的延迟徽标同为灰色时很难被发现)。
   按钮几何与悬停反馈对齐 gossh 页签栏的工具按钮。 */
.icon-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: var(--tap-min);
    height: var(--tap-min);
    padding: 0 6px;
    background: none;
    border: none;
    color: var(--fg); /* icon.foreground */
    font-size: var(--font-size-sm);
    cursor: pointer;
    line-height: 1;
    border-radius: var(--radius-md);
}

.icon-btn:hover {
    background: var(--hover-toolbar);
    color: var(--fg-bright);
}

.icon-btn-active {
    color: var(--accent);
}

.tab-lock {
    display: inline-flex;
    align-items: center;
    color: var(--accent);
    flex: 0 0 auto;
}

/* ── 移动端(窄屏或粗指针):40px 触控目标 + 紧凑页签 ── */
@media (max-width: 640px), (pointer: coarse) {
    .tab {
        padding: 0 4px;
        gap: 2px;
        min-width: 100px;
        max-width: 160px;
    }

    .tab-close {
        display: inline-flex;
        align-items: center;
        justify-content: center;
        min-width: var(--tap-min);
        min-height: var(--tap-min);
        padding: 0;
    }

    .tab-actions {
        padding: 0 2px;
        gap: 0;
    }

    .net-status {
        justify-content: center;
        min-width: var(--tap-min);
        height: var(--tap-min);
        padding: 0 6px;
    }

    .net-text {
        display: none;
    }

    .net-dot {
        display: inline-block;
    }
}

/* ── 触屏长按页签的排序菜单(Teleport 到 body,不受页签栏 overflow 裁剪) ── */
.tab-menu-overlay {
    position: fixed;
    inset: 0;
    z-index: var(--z-menu);
    background: transparent;
}

.tab-menu {
    position: fixed;
    width: 176px;
    padding: 4px;
    display: flex;
    flex-direction: column;
    gap: 2px;
    background: var(--bg-dialog);
    border: 1px solid var(--border-dialog);
    border-radius: var(--radius-md);
    box-shadow: var(--shadow-overlay);
}

.tab-menu-item {
    display: flex;
    align-items: center;
    height: var(--tap-lg);
    padding: 0 12px;
    background: none;
    border: none;
    border-radius: var(--radius-sm);
    color: var(--fg);
    font-family: var(--font-ui);
    font-size: var(--font-size-md);
    line-height: 1.4;
    text-align: left;
    white-space: nowrap;
    cursor: pointer;
}

.tab-menu-item:hover:not(:disabled),
.tab-menu-item:active:not(:disabled) {
    background: var(--bg-list-hover);
    color: var(--fg-bright);
}

.tab-menu-item:disabled {
    color: var(--fg-disabled);
    cursor: default;
}

.tab-menu-item.danger {
    color: var(--error);
}
</style>
