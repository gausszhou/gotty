<template>
  <!-- 分享弹窗(Teleport 到 body,与设置弹窗同一套交互):
       只提供只读观看链接 —— 可交互链接会抢占当前附着者,本版本不提供。 -->
  <Teleport to="body">
    <div
      v-if="open"
      class="share-overlay"
      role="dialog"
      aria-modal="true"
      :aria-label="t('share.title')"
      @mousedown.self="emit('close')"
      @keydown.esc.window="emit('close')"
    >
      <div class="share-dialog">
        <div class="share-header">
          <span class="share-title">{{ t('share.title') }}</span>
          <button class="share-close" :title="t('settings.close')" @click="emit('close')">✕</button>
        </div>

        <div class="share-body">
          <p class="share-session">{{ title || sessionId }}</p>
          <p class="share-hint">{{ t('share.hint') }}</p>

          <label class="share-label" for="share-link">{{ t('share.linkLabel') }}</label>
          <div class="share-link-row">
            <input
              id="share-link"
              class="share-link"
              type="text"
              readonly
              :value="link"
              @focus="($event.target as HTMLInputElement).select()"
            />
            <button
              class="share-copy"
              :class="{ copied }"
              :title="copied ? t('share.copied') : t('share.copy')"
              :aria-label="copied ? t('share.copied') : t('share.copy')"
              @click="copy"
            >
              <Check v-if="copied" :size="14" aria-hidden="true" />
              <Copy v-else :size="14" aria-hidden="true" />
            </button>
          </div>

          <p class="share-note">{{ t('share.note') }}</p>
          <p v-if="copyFailed" class="share-error" role="alert">{{ t('share.copyFailed') }}</p>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Check, Copy } from 'lucide-vue-next'
import { copyToClipboard } from '../utils/clipboard'
import { t } from '../utils/i18n'

const props = defineProps<{
    open: boolean
    sessionId: string
    title?: string
}>()

const emit = defineEmits<{
    (e: 'close'): void
}>()

const copied = ref(false)
const copyFailed = ref(false)
let copiedTimer: number | null = null

const link = computed(() => {
    if (!props.sessionId) return ''
    // 只用 hash 路由携带会话 id:服务端页面与静态资源路径不变,刷新也能直达。
    return `${location.href.split('#')[0]}#/watch/${props.sessionId}`
})

// 弹窗每次打开都回到"未复制"初始态,避免显示上一次的反馈。
watch(
    () => props.open,
    (open) => {
        if (open) {
            copied.value = false
            copyFailed.value = false
        }
    },
)

async function copy() {
    if (!link.value) return
    const ok = await copyToClipboard(link.value)
    copied.value = ok
    copyFailed.value = !ok
    if (copiedTimer != null) window.clearTimeout(copiedTimer)
    if (!ok) return
    copiedTimer = window.setTimeout(() => {
        copied.value = false
    }, 2000)
}
</script>

<style scoped>
.share-overlay {
    position: fixed;
    inset: 0;
    z-index: var(--z-overlay);
    display: flex;
    align-items: center;
    justify-content: center;
    padding: calc(16px + var(--safe-top)) calc(16px + var(--safe-right))
        calc(16px + var(--safe-bottom)) calc(16px + var(--safe-left));
    background: var(--overlay);
}

.share-dialog {
    width: 440px;
    max-width: 100%;
    background: var(--bg-dialog, #252526);
    color: var(--fg, #cccccc);
    border: 1px solid var(--border, #3c3c3c);
    border-radius: 6px;
    box-shadow: var(--shadow-overlay);
    display: flex;
    flex-direction: column;
    overflow: hidden;
}

.share-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 10px 14px;
    border-bottom: 1px solid var(--border, #3c3c3c);
}

.share-title {
    font-size: 13px;
    font-weight: 600;
}

.share-close {
    border: none;
    background: transparent;
    color: var(--fg-muted, #b0b0b0);
    cursor: pointer;
    font-size: 14px;
    padding: 2px 6px;
    border-radius: 3px;
}

.share-close:hover {
    background: var(--bg-hover, #37373d);
}

.share-body {
    padding: 14px;
    display: flex;
    flex-direction: column;
    gap: 10px;
}

.share-session {
    margin: 0;
    font-size: 12px;
    color: var(--fg-muted, #b0b0b0);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
}

.share-hint,
.share-note {
    margin: 0;
    font-size: 12px;
    line-height: 1.6;
    color: var(--fg-muted, #b0b0b0);
}

.share-label {
    font-size: 12px;
    color: var(--fg, #cccccc);
}

.share-link-row {
    display: flex;
    gap: 8px;
}

.share-link {
    flex: 1;
    min-width: 0;
    padding: 6px 8px;
    font-size: 12px;
    font-family: var(--font-mono, monospace);
    color: var(--fg, #cccccc);
    background: var(--bg-input, #3c3c3c);
    border: 1px solid var(--border, #3c3c3c);
    border-radius: 3px;
}

/* 复制链接是一个图标按钮(文字标签太长,把输入框挤窄):与输入框同高、
   方形,图标本身承担"复制 / 已复制"的反馈。 */
.share-copy {
    flex: none;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 34px;
    min-height: 30px;
    padding: 0;
    color: var(--fg-on-accent, #ffffff);
    background: var(--accent, #0e639c);
    border: none;
    border-radius: var(--radius-sm, 3px);
    cursor: pointer;
}

.share-copy:hover {
    background: var(--accent-hover, #1177bb);
}

/* 已复制:换成对勾图标 + 成功色,标题同步为"已复制" */
.share-copy.copied {
    background: var(--term-ansi-green, #0dbc79);
}

.share-error {
    margin: 0;
    font-size: 12px;
    color: #f14c4c;
}

@media (max-width: 640px), (pointer: coarse) {
    .share-close {
        display: inline-flex;
        align-items: center;
        justify-content: center;
        min-width: var(--tap-min);
        min-height: var(--tap-min);
        padding: 0;
    }

    .share-copy {
        width: var(--tap-min);
        min-height: var(--tap-min);
    }

    .share-link {
        min-height: var(--tap-min);
    }
}

@media (max-width: 640px) {
    .share-dialog {
        width: 100%;
    }
}
</style>
