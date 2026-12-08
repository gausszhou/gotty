<template>
  <!-- 端口映射:独立弹窗(顶部栏图标打开),部署级设置;保存即应用 + 持久化。
       每行只有两个端口;监听/目标地址由服务端决定,只读展示。 -->
  <Teleport to="body">
    <div
      v-if="open"
      class="forwards-overlay"
      role="dialog"
      aria-modal="true"
      :aria-label="t('forwards.title')"
      @mousedown.self="close"
      @keydown.esc.window="close"
    >
      <div class="forwards-dialog">
        <div class="forwards-header">
          <span class="forwards-title">{{ t('forwards.title') }}</span>
          <button class="forwards-close" :title="t('forwards.close')" @click="close">✕</button>
        </div>

        <div class="forwards-body">
          <div class="forward-hint">
            {{ t('forwards.listen') }} <code>{{ listenAddress }}</code>
            · {{ t('forwards.target') }} <code>{{ targetAddress }}</code>
          </div>

          <div class="forward-rows">
            <div v-for="(row, i) in drafts" :key="i" class="forward-row">
              <input
                v-model="row.listen"
                class="forward-input"
                type="number"
                min="1"
                max="65535"
                :placeholder="t('forwards.listenPort')"
                @input="row.status = undefined"
              />
              <span class="forward-arrow">→</span>
              <input
                v-model="row.target"
                class="forward-input"
                type="number"
                min="1"
                max="65535"
                :placeholder="t('forwards.targetPort')"
                @input="row.status = undefined"
              />
              <button
                class="forward-remove"
                :title="t('forwards.remove')"
                @click="remove(i)"
              >✕</button>
              <div v-if="row.status" class="forward-status">
                <span :class="row.status.active ? 'ok' : 'err'">{{ statusText(row) }}</span>
                <a
                  v-if="row.status.active"
                  class="forward-link"
                  :href="httpURL(row.status.listen_port)"
                  target="_blank"
                  rel="noopener noreferrer"
                  :title="linkTitle(row.status.listen_port)"
                >
                  {{ httpURL(row.status.listen_port) }}
                  <ExternalLink :size="12" />
                </a>
              </div>
            </div>
          </div>

          <div class="forward-actions">
            <button class="icon-btn" :title="t('forwards.add')" @click="add">
              <Plus :size="15" />
            </button>
            <button
              class="icon-btn"
              :title="t('forwards.save')"
              :disabled="saving"
              @click="save"
            >
              <Save :size="15" />
            </button>
          </div>

          <div v-if="message" class="forward-message" :class="ok ? 'ok' : 'err'">
            {{ message }}
          </div>
          <div class="forward-warning">{{ t('forwards.deleteWarning') }}</div>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { ExternalLink, Plus, Save } from 'lucide-vue-next'
import { t } from '../utils/i18n'
import { getForwards, setForwards } from '../utils/api'
import type { ForwardSpec, ForwardStatus } from '../utils/api'

const props = defineProps<{
    // 弹窗是否可见(由 App 控制)
    open: boolean
}>()

const emit = defineEmits<{
    (e: 'close'): void
}>()

function close() {
    emit('close')
}

interface ForwardDraft {
    // type=number v-model 会把值转成 number,这里两种都接受(见 parsePort)。
    listen: string | number
    target: string | number
    status?: ForwardStatus
}

const drafts = ref<ForwardDraft[]>([])
const listenAddress = ref('127.0.0.1')
const targetAddress = ref('127.0.0.1')
const saving = ref(false)
const message = ref('')
const ok = ref(true)

// 每次打开时拉取服务端当前值;失败按空列表处理(旧服务端/暂时不可达)。
watch(
    () => props.open,
    async (open) => {
        if (!open) return
        message.value = ''
        try {
            const info = await getForwards()
            listenAddress.value = info.listen_address
            targetAddress.value = info.target_address
            drafts.value = info.forwards.map((f) => ({
                listen: String(f.listen_port),
                target: String(f.target_port),
                status: f,
            }))
        } catch {
            drafts.value = []
        }
    },
)

function add() {
    drafts.value.push({ listen: '', target: '' })
}

function remove(index: number) {
    drafts.value.splice(index, 1)
}

// parsePort 只接受十进制整数;整行留空由 save 单独忽略。
// v-model 在 type=number 上会给出 number,所以这里先统一成字符串。
function parsePort(value: string | number): number | null {
    const text = String(value).trim()
    if (!/^\d{1,5}$/.test(text)) return null
    const port = Number(text)
    return port >= 1 && port <= 65535 ? port : null
}

function statusText(row: ForwardDraft): string {
    if (!row.status) return ''
    if (row.status.active) {
        return `${t('forwards.active')} · ${row.status.connections} ${t('forwards.connections')}`
    }
    return row.status.error || t('forwards.failed')
}

// httpURL 构造映射端口的浏览器地址。通配监听地址回退到当前页面的
// hostname(浏览器访问 0.0.0.0 没有意义);IPv6 需要方括号。
function httpHost(): string {
    let host = listenAddress.value
    if (!host || host === '0.0.0.0' || host === '::' || host === '[::]') {
        host = window.location.hostname
    }
    host = host.replace(/^\[|\]$/g, '')
    return host.includes(':') ? `[${host}]` : host
}

function httpURL(port: number): string {
    return `http://${httpHost()}:${port}/`
}

function linkTitle(port: number): string {
    return `${t('forwards.openLink')}: ${httpURL(port)}`
}

async function save() {
    if (saving.value) return
    message.value = ''

    const specs: ForwardSpec[] = []
    const seen = new Set<number>()
    for (const row of drafts.value) {
        if (String(row.listen).trim() === '' && String(row.target).trim() === '') continue
        const listen = parsePort(row.listen)
        const target = parsePort(row.target)
        if (listen === null || target === null) {
            ok.value = false
            message.value = t('forwards.invalidPort')
            return
        }
        if (seen.has(listen)) {
            ok.value = false
            message.value = t('forwards.duplicatePort')
            return
        }
        seen.add(listen)
        specs.push({ listen_port: listen, target_port: target })
    }

    saving.value = true
    try {
        const info = await setForwards(specs)
        listenAddress.value = info.listen_address
        targetAddress.value = info.target_address
        drafts.value = info.forwards.map((f) => ({
            listen: String(f.listen_port),
            target: String(f.target_port),
            status: f,
        }))
        const failed = info.forwards.filter((f) => !f.active).length
        ok.value = failed === 0
        message.value = failed === 0 ? t('forwards.saved') : t('forwards.savedWithFailures')
    } catch (err) {
        ok.value = false
        message.value = err instanceof Error ? err.message : t('forwards.saveFailed')
    } finally {
        saving.value = false
    }
}
</script>

<style scoped>
/* ── 覆盖层与对话框:与设置弹窗同一套视觉语言 ── */
.forwards-overlay {
    position: fixed;
    inset: 0;
    z-index: 1000;
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--overlay);
}

.forwards-dialog {
    width: 360px;
    max-width: calc(100vw - 32px);
    background: var(--bg-dialog);
    border: 1px solid var(--border-dialog);
    border-radius: var(--radius-lg);
    box-shadow: var(--shadow-overlay);
    display: flex;
    flex-direction: column;
    overflow: hidden;
}

.forwards-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 12px 14px;
    border-bottom: 1px solid var(--border-dialog);
}

.forwards-title {
    font-size: 14px;
    font-weight: 600;
    line-height: 1.4;
    color: var(--fg-bright);
}

.forwards-close {
    background: none;
    border: none;
    color: var(--fg-2);
    font-size: var(--font-size-md);
    line-height: 1;
    padding: 3px 6px;
    border-radius: var(--radius-sm);
    cursor: pointer;
}

.forwards-close:hover {
    background: var(--hover-toolbar);
    color: var(--fg-bright);
}

.forwards-body {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding: 16px 14px 18px;
}

/* ── 端口行 ── */
.forward-hint {
    font-size: var(--font-size-sm);
    line-height: 1.4;
    color: var(--fg-3);
}

.forward-hint code {
    color: var(--fg-2);
    font-family: inherit;
}

.forward-rows {
    display: flex;
    flex-direction: column;
    gap: 6px;
}

.forward-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
}

.forward-input {
    width: 76px;
    height: 30px;
    padding: 0 6px;
    background: var(--bg-input);
    border: 1px solid var(--border-input);
    border-radius: var(--radius-md);
    color: var(--fg);
    font-size: var(--font-size-md);
    font-family: inherit;
    line-height: 1.4;
    transition: border-color var(--transition-fast) linear;
    /* 端口是整数,隐藏数字输入框的步进按钮以节省宽度 */
    appearance: textfield;
    -moz-appearance: textfield;
}

.forward-input::-webkit-outer-spin-button,
.forward-input::-webkit-inner-spin-button {
    -webkit-appearance: none;
    margin: 0;
}

.forward-input::placeholder {
    color: var(--fg-placeholder);
}

.forward-input:focus {
    outline: none;
    border-color: var(--accent);
}

.forward-arrow {
    color: var(--fg-3);
    font-size: var(--font-size-md);
}

.forward-remove {
    background: none;
    border: none;
    color: var(--fg-2);
    font-size: var(--font-size-sm);
    line-height: 1;
    padding: 4px 6px;
    border-radius: var(--radius-sm);
    cursor: pointer;
}

.forward-remove:hover {
    background: var(--hover-toolbar);
    color: var(--fg-bright);
}

.forward-status {
    flex-basis: 100%;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    font-size: var(--font-size-sm);
    line-height: 1.4;
    padding-left: 2px;
    /* 失败原因是服务端的英文原文,允许换行而不是撑破弹窗 */
    overflow-wrap: anywhere;
}

.forward-link {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    color: var(--accent);
    text-decoration: none;
    overflow-wrap: anywhere;
}

.forward-link:hover {
    text-decoration: underline;
}

.forward-status .ok,
.forward-message.ok {
    color: var(--net-good);
}

.forward-status .err,
.forward-message.err {
    color: var(--net-bad);
}

.forward-actions {
    display: flex;
    gap: 4px;
    margin-top: 2px;
}

.icon-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 28px;
    height: 28px;
    padding: 0 6px;
    background: none;
    border: none;
    color: var(--fg);
    cursor: pointer;
    line-height: 1;
    border-radius: var(--radius-md);
}

.icon-btn:hover {
    background: var(--hover-toolbar);
    color: var(--fg-bright);
}

.icon-btn:disabled {
    color: var(--fg-disabled);
    cursor: default;
    background: none;
}

.forward-message {
    font-size: var(--font-size-sm);
    line-height: 1.4;
}

.forward-warning {
    font-size: var(--font-size-sm);
    line-height: 1.4;
    color: var(--fg-3);
}
</style>
