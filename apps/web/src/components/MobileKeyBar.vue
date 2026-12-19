<template>
  <!-- 移动端触控按键栏:软键盘没有 Esc/Tab/Ctrl/Alt/方向键,这里补齐。
       仅在终端聚焦或有选区时由 TerminalPane 挂载;按下按钮不抢终端焦点
       (pointerdown.prevent),否则软键盘会收起。 -->
  <div class="keybar" role="toolbar" :aria-label="t('keybar.label')" @contextmenu.prevent>
    <div class="keybar-scroll">
      <button
        type="button"
        class="kb-key"
        data-cmd="esc"
        :title="t('keybar.esc')"
        @pointerdown.prevent
        @click="emit('command', 'esc')"
      >Esc</button>
      <button
        type="button"
        class="kb-key"
        data-cmd="tab"
        :title="t('keybar.tab')"
        @pointerdown.prevent
        @click="emit('command', 'tab')"
      >Tab</button>
      <button
        type="button"
        class="kb-key"
        :class="{ on: ctrl }"
        data-cmd="ctrl"
        :aria-pressed="ctrl"
        :title="t('keybar.ctrl')"
        @pointerdown.prevent
        @click="emit('command', 'ctrl')"
      >Ctrl</button>
      <button
        type="button"
        class="kb-key"
        :class="{ on: alt }"
        data-cmd="alt"
        :aria-pressed="alt"
        :title="t('keybar.alt')"
        @pointerdown.prevent
        @click="emit('command', 'alt')"
      >Alt</button>
      <button
        type="button"
        class="kb-key kb-icon"
        data-cmd="left"
        :title="t('keybar.left')"
        @pointerdown.prevent
        @click="emit('command', 'left')"
      >←</button>
      <button
        type="button"
        class="kb-key kb-icon"
        data-cmd="up"
        :title="t('keybar.up')"
        @pointerdown.prevent
        @click="emit('command', 'up')"
      >↑</button>
      <button
        type="button"
        class="kb-key kb-icon"
        data-cmd="down"
        :title="t('keybar.down')"
        @pointerdown.prevent
        @click="emit('command', 'down')"
      >↓</button>
      <button
        type="button"
        class="kb-key kb-icon"
        data-cmd="right"
        :title="t('keybar.right')"
        @pointerdown.prevent
        @click="emit('command', 'right')"
      >→</button>
      <button
        v-if="hasSelection"
        type="button"
        class="kb-key kb-icon"
        :class="{ on: copied }"
        data-cmd="copy"
        :title="copied ? t('keybar.copied') : t('keybar.copy')"
        :aria-label="copied ? t('keybar.copied') : t('keybar.copy')"
        @pointerdown.prevent
        @click="emit('command', 'copy')"
      >
        <Check v-if="copied" :size="16" aria-hidden="true" />
        <Copy v-else :size="16" aria-hidden="true" />
      </button>
      <button
        type="button"
        class="kb-key kb-icon"
        data-cmd="paste"
        :title="t('keybar.paste')"
        :aria-label="t('keybar.paste')"
        @pointerdown.prevent
        @click="emit('command', 'paste')"
      >
        <ClipboardPaste :size="16" aria-hidden="true" />
      </button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { Check, ClipboardPaste, Copy } from 'lucide-vue-next'
import { t } from '../utils/i18n'
import type { KeybarCommand } from '../utils/keybar'

defineProps<{
    ctrl: boolean
    alt: boolean
    hasSelection: boolean
    copied: boolean
}>()

const emit = defineEmits<{
    (e: 'command', cmd: KeybarCommand): void
}>()
</script>

<style scoped>
.keybar {
    flex: 0 0 auto;
    background: var(--bg-bar);
    border-top: 1px solid var(--bg-bar-border);
    /* 底部 Home 条安全区:键盘收起时按键栏不贴进手势区 */
    padding-bottom: var(--safe-bottom);
    user-select: none;
    -webkit-user-select: none;
    -webkit-touch-callout: none;
}

/* 横向滚动:不折行、不挤出屏幕;隐藏滚动条(纯手势滑动)。 */
.keybar-scroll {
    display: flex;
    align-items: center;
    gap: 2px;
    height: var(--tap-lg);
    padding: 2px 4px;
    overflow-x: auto;
    overflow-y: hidden;
    overscroll-behavior-x: contain;
    touch-action: pan-x;
    scrollbar-width: none;
    -webkit-overflow-scrolling: touch;
}

.keybar-scroll::-webkit-scrollbar {
    display: none;
}

.kb-key {
    flex: 0 0 auto;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: var(--tap-min);
    height: var(--tap-min);
    padding: 0 9px;
    background: var(--bg-btn-secondary);
    border: 1px solid var(--border-btn);
    border-radius: var(--radius-md);
    color: var(--fg);
    font-family: var(--font-ui);
    font-size: var(--font-size-sm);
    line-height: 1;
    cursor: pointer;
    -webkit-tap-highlight-color: transparent;
}

.kb-key:active {
    background: var(--hover-toolbar);
    color: var(--fg-bright);
}

.kb-icon {
    padding: 0;
}

.kb-key.on {
    background: var(--bg-selected);
    border-color: var(--accent);
    color: var(--fg-selected);
}

.kb-key:focus-visible {
    outline: 1px solid var(--accent);
    outline-offset: -1px;
}
</style>
