<template>
  <!-- 右侧抽屉壳层:portal + 遮罩 + 焦点陷阱 + Esc。
       只放"模态机制",不放任何业务策略:标题、内容、关闭按钮都由使用方提供。
       关闭动画不做(见下方 T1 注释):关闭即卸载,焦点归还与草稿丢弃保持同步语义。 -->
  <Teleport to="body">
    <Transition name="side-drawer" appear>
      <div
        class="side-overlay"
        :style="{ '--drawer-width': width }"
        @mousedown.self="emit('close')"
      >
        <aside ref="panel" class="side-drawer" role="dialog" aria-modal="true" :aria-label="label" @keydown="onTabKey">
          <slot />
        </aside>
      </div>
    </Transition>
  </Teleport>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, nextTick, ref } from 'vue'

const props = withDefaults(
    defineProps<{
        // 可访问名称:抽屉没有可见标题时也要有 role=dialog 的名字。
        label: string
        // 宽屏下的宽度(窄屏统一 100vw,见样式里的 900px 断点)。
        width?: string
    }>(),
    { width: '560px' },
)

const emit = defineEmits<{
    (e: 'close'): void
    // Esc 单独上报,由使用方决定是否真的关闭(例如端口映射在编辑态要
    // 先取消编辑)。壳层只管收键,不替业务做决定。
    (e: 'escape'): void
}>()

const panel = ref<HTMLElement | null>(null)
// 打开前聚焦的元素:关闭后还给它。可能是顶栏按钮,也可能已被销毁
// (例如会话被删),所以归还前要再查一次 isConnected。
let lastActive: HTMLElement | null = null

// Esc 必须挂在 window 上:`.window` 不是 Vue 的事件修饰符(它会被当成
// withModifiers 的未知项忽略),写成 `@keydown.esc.window` 实际只绑在
// 元素上——焦点一旦跑到抽屉外(行内编辑重渲染按钮后焦点会落到 body),
// Esc 就收不到了。
function onWindowKey(e: KeyboardEvent) {
    if (e.key === 'Escape') emit('escape')
}

function restoreFocus() {
    if (lastActive?.isConnected) lastActive.focus()
    lastActive = null
}

// focusables:抽屉内实际可见的可聚焦元素。用 getClientRects 而不是
// offsetParent,因为 position:fixed 的祖先会让 offsetParent 恒为 null。
function focusables(): HTMLElement[] {
    const root = panel.value
    if (!root) return []
    const list = root.querySelectorAll<HTMLElement>(
        'a[href],button:not([disabled]),input:not([disabled]),select:not([disabled]),textarea:not([disabled]),[tabindex]:not([tabindex="-1"])',
    )
    return Array.from(list).filter((el) => el.getClientRects().length > 0)
}

// Tab 循环:焦点走到最后一个再 Tab 回到第一个,反向同理;焦点意外跑到
// 抽屉外(理论上不该发生)时也拉回来,避免落到被遮罩盖住的后台控件上。
function onTabKey(e: KeyboardEvent) {
    if (e.key !== 'Tab') return
    const list = focusables()
    if (list.length === 0) {
        e.preventDefault()
        return
    }
    const first = list[0]
    const last = list[list.length - 1]
    const active = document.activeElement as HTMLElement | null
    const inside = active ? (panel.value?.contains(active) ?? false) : false
    if (e.shiftKey && (active === first || !inside)) {
        e.preventDefault()
        last.focus()
    } else if (!e.shiftKey && (active === last || !inside)) {
        e.preventDefault()
        first.focus()
    }
}

// 打开时优先聚焦使用方标记 [data-autofocus] 的元素(通常是主输入框),
// 其次是第一个可聚焦元素;关闭(卸载)时归还焦点。
onMounted(async () => {
    lastActive = document.activeElement as HTMLElement | null
    window.addEventListener('keydown', onWindowKey)
    await nextTick()
    const preferred = panel.value?.querySelector<HTMLElement>('[data-autofocus]')
    ;(preferred ?? focusables()[0])?.focus()
})

onBeforeUnmount(() => {
    window.removeEventListener('keydown', onWindowKey)
    restoreFocus()
})
</script>

<style scoped>
/* 遮罩比居中弹窗更浅:抽屉的收益就是"终端还看得见",55% 黑会把它抵消。
   见 style/index.css 的 --overlay-side。 */
.side-overlay {
    position: fixed;
    inset: 0;
    z-index: var(--z-overlay);
    display: flex;
    justify-content: flex-end;
    background: var(--overlay-side);
}

.side-drawer {
    /* 宽屏 560px;留出 40px 可见遮罩边,点击它即可关闭。 */
    width: min(var(--drawer-width, 560px), calc(100vw - 40px));
    height: 100%;
    /* 软键盘弹出时收缩到键盘上沿(utils/viewport.ts);桌面回退 100dvh。
       横屏刘海在左右两侧,内边距让内容避开。 */
    height: 100dvh;
    height: var(--app-h, 100dvh);
    max-height: 100%;
    padding-left: var(--safe-left);
    padding-right: var(--safe-right);
    background: var(--bg-dialog);
    border-left: 1px solid var(--border-dialog);
    box-shadow: var(--shadow-overlay);
    display: flex;
    flex-direction: column;
    overflow: hidden;
}

/* T1:只做进入动画(遮罩淡入 + 抽屉滑入),关闭即时卸载。
   Vue 的 enter-from 只挂在根节点上,子节点的初始位移用后代选择器给。 */
.side-drawer-enter-active {
    transition: opacity 150ms linear;
}

.side-drawer-enter-active .side-drawer {
    transition: transform 200ms cubic-bezier(0.2, 0, 0, 1);
}

.side-drawer-enter-from {
    opacity: 0;
}

.side-drawer-enter-from .side-drawer {
    transform: translateX(100%);
}

/* R2:≤900px 全屏,不留遮罩边。此时没有"点外部关闭"这条路,
   关闭只能靠标题栏的 ✕ 或 Esc(两者都在使用方提供的头部里)。 */
@media (max-width: 900px) {
    .side-drawer {
        width: 100vw;
        border-left: none;
        box-shadow: none;
    }
}

@media (prefers-reduced-motion: reduce) {
    .side-drawer-enter-active,
    .side-drawer-enter-active .side-drawer {
        transition: none;
    }

    .side-drawer-enter-from .side-drawer {
        transform: none;
    }
}
</style>
