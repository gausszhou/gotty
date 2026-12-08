<template>
  <!-- 设置弹窗(Teleport 到 body,避免被顶部栏 overflow 裁剪):
       收纳主题切换与界面语言切换,由右上角 ⚙ 按钮打开 -->
  <Teleport to="body">
    <div
      v-if="open"
      class="settings-overlay"
      role="dialog"
      aria-modal="true"
      :aria-label="t('settings.title')"
      @mousedown.self="close"
      @keydown.esc.window="close"
    >
      <div class="settings-dialog">
        <div class="settings-header">
          <span class="settings-title">{{ t('settings.title') }}</span>
          <button class="settings-close" :title="t('settings.close')" @click="close">✕</button>
        </div>

        <div class="settings-body">
          <!-- 主题:跟随系统(默认) / 深色 / 浅色 -->
          <div class="settings-section">
            <div class="settings-label">{{ t('settings.theme') }}</div>
            <div class="settings-options">
              <button
                class="option-btn"
                :class="{ active: theme === 'system' }"
                @click="selectTheme('system')"
              >◐ {{ t('settings.system') }}</button>
              <button
                class="option-btn"
                :class="{ active: theme === 'dark' }"
                @click="selectTheme('dark')"
              >☾ {{ t('settings.dark') }}</button>
              <button
                class="option-btn"
                :class="{ active: theme === 'light' }"
                @click="selectTheme('light')"
              >☀ {{ t('settings.light') }}</button>
            </div>
          </div>

          <!-- 语言:跟随系统(默认) / 中文 / English -->
          <div class="settings-section">
            <div class="settings-label">{{ t('settings.language') }}</div>
            <div class="settings-options">
              <button
                class="option-btn"
                :class="{ active: lang === 'system' }"
                @click="selectLang('system')"
              >◐ {{ t('settings.system') }}</button>
              <button
                class="option-btn"
                :class="{ active: lang === 'zh' }"
                @click="selectLang('zh')"
              >中文</button>
              <button
                class="option-btn"
                :class="{ active: lang === 'en' }"
                @click="selectLang('en')"
              >English</button>
            </div>
          </div>

          <!-- 页面标题:部署级设置,服务端持久化,显示在浏览器标签页 -->
          <div class="settings-section">
            <div class="settings-label">{{ t('settings.pageTitle') }}</div>
            <div class="title-row">
              <input
                v-model="titleDraft"
                class="title-input"
                type="text"
                maxlength="200"
                :placeholder="t('settings.pageTitlePlaceholder')"
                @keydown.enter="saveTitle"
              />
              <button
                class="option-btn option-btn-save"
                :disabled="savingTitle"
                @click="saveTitle"
              >{{ t('settings.save') }}</button>
            </div>
            <div v-if="titleStatus" class="title-status" :class="titleStatusOk ? 'title-ok' : 'title-err'">
              {{ titleStatus }}
            </div>
          </div>

          <!-- 端口映射:部署级设置,保存后立即生效并持久化。
               每行只有两个端口;监听/目标地址是服务端常量,只读展示。 -->
          <div class="settings-section">
            <div class="settings-label">{{ t('settings.portForwarding') }}</div>
            <div class="forward-hint">
              {{ t('settings.forwardListen') }} <code>{{ forwardListenAddress }}</code>
              · {{ t('settings.forwardTarget') }} <code>{{ forwardTargetAddress }}</code>
            </div>
            <div class="forward-rows">
              <div v-for="(row, i) in forwardsDraft" :key="i" class="forward-row">
                <input
                  v-model="row.listen"
                  class="forward-input"
                  type="number"
                  min="1"
                  max="65535"
                  :placeholder="t('settings.forwardListenPort')"
                  @input="row.status = undefined"
                />
                <span class="forward-arrow">→</span>
                <input
                  v-model="row.target"
                  class="forward-input"
                  type="number"
                  min="1"
                  max="65535"
                  :placeholder="t('settings.forwardTargetPort')"
                  @input="row.status = undefined"
                />
                <button
                  class="forward-remove"
                  :title="t('settings.forwardRemove')"
                  @click="removeForward(i)"
                >✕</button>
                <div
                  v-if="row.status"
                  class="forward-status"
                  :class="row.status.active ? 'title-ok' : 'title-err'"
                >{{ forwardStatusText(row) }}</div>
              </div>
            </div>
            <div class="forward-actions">
              <button class="option-btn" @click="addForward">{{ t('settings.forwardAdd') }}</button>
              <button
                class="option-btn option-btn-save"
                :disabled="savingForwards"
                @click="saveForwards"
              >{{ t('settings.save') }}</button>
            </div>
            <div v-if="forwardsMessage" class="title-status" :class="forwardsOk ? 'title-ok' : 'title-err'">
              {{ forwardsMessage }}
            </div>
            <div class="forward-warning">{{ t('settings.forwardDeleteWarning') }}</div>
          </div>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { t } from '../utils/i18n'
import { getForwards, getPageTitle, setForwards, setPageTitle } from '../utils/api'
import type { ForwardSpec, ForwardStatus } from '../utils/api'
import type { ThemePref } from '../utils/theme'
import type { LangPref } from '../utils/i18n'

const props = defineProps<{
    // 弹窗是否可见(由 App 控制)
    open: boolean
    // 当前主题偏好(dark/light/system,驱动选项高亮;实际应用由 App 完成并回传)
    theme: ThemePref
    // 当前语言偏好(zh/en/system)。注意是**偏好**不是解析后的语言 ——
    // 高亮"跟随系统"需要它,解析后的语言由 i18n 的 lang ref 提供。
    lang: LangPref
}>()

const emit = defineEmits<{
    (e: 'close'): void
    // 请求切换主题偏好,App 负责 applyTheme + notifyThemeChange
    (e: 'theme', theme: ThemePref): void
    // 请求切换语言偏好,App 负责 applyLang + notifyLangChange
    (e: 'lang', lang: LangPref): void
    // 页面标题已保存(服务端规范化后的值),App 负责应用 document.title
    (e: 'title-saved', title: string): void
}>()

function close() {
    emit('close')
}

// 选择主题偏好:与当前不同才上报(避免无谓重渲染)
function selectTheme(theme: ThemePref) {
    if (theme !== props.theme) emit('theme', theme)
}

// 选择语言偏好:同样只在与当前不同时上报。
// 注意比较的是**偏好**不是解析后的语言:偏好为 system 且系统就是中文时,
// 点"跟随系统"应当没有变化,而点"中文"应当变成显式偏好(此后不再跟随)。
function selectLang(l: LangPref) {
    if (l !== props.lang) emit('lang', l)
}

// ── 页面标题 ──
const titleDraft = ref('')
const savingTitle = ref(false)
const titleStatus = ref('')
const titleStatusOk = ref(true)

// 每次打开弹窗时拉取服务端当前值作为草稿;拉取失败静默(按未设置处理)
watch(
    () => props.open,
    async (open) => {
        if (!open) return
        titleDraft.value = ''
        titleStatus.value = ''
        forwardsMessage.value = ''
        try {
            titleDraft.value = await getPageTitle()
        } catch {
            // 服务端不可用/旧版本:忽略
        }
        try {
            const info = await getForwards()
            forwardListenAddress.value = info.listen_address
            forwardTargetAddress.value = info.target_address
            forwardsDraft.value = info.forwards.map((f) => ({
                listen: String(f.listen_port),
                target: String(f.target_port),
                status: f,
            }))
        } catch {
            // 服务端不可用/旧版本:保留空列表
            forwardsDraft.value = []
        }
    },
)

// 保存:PUT 到服务端(部署级持久化),成功后上报 App 应用 document.title
async function saveTitle() {
    if (savingTitle.value) return
    savingTitle.value = true
    titleStatus.value = ''
    try {
        const saved = await setPageTitle(titleDraft.value.trim())
        emit('title-saved', saved)
        titleStatusOk.value = true
        titleStatus.value = t('settings.saved')
    } catch {
        titleStatusOk.value = false
        titleStatus.value = t('settings.saveFailed')
    } finally {
        savingTitle.value = false
    }
}

// ── 端口映射(部署级设置,保存即应用 + 持久化) ──
interface ForwardDraft {
    // type=number v-model 会把值转成 number,这里两种都接受(见 parsePort)。
    listen: string | number
    target: string | number
    status?: ForwardStatus
}

const forwardsDraft = ref<ForwardDraft[]>([])
const forwardListenAddress = ref('127.0.0.1')
const forwardTargetAddress = ref('127.0.0.1')
const savingForwards = ref(false)
const forwardsMessage = ref('')
const forwardsOk = ref(true)

function addForward() {
    forwardsDraft.value.push({ listen: '', target: '' })
}

function removeForward(index: number) {
    forwardsDraft.value.splice(index, 1)
}

// parsePort 只接受十进制整数;空串由调用方单独处理(整行留空 = 忽略)。
// v-model 在 type=number 上会给出 number,所以这里先统一成字符串。
function parsePort(value: string | number): number | null {
    const text = String(value).trim()
    if (!/^\d{1,5}$/.test(text)) return null
    const port = Number(text)
    return port >= 1 && port <= 65535 ? port : null
}

function forwardStatusText(row: ForwardDraft): string {
    if (!row.status) return ''
    if (row.status.active) {
        return `${t('settings.forwardActive')} · ${row.status.connections} ${t('settings.forwardConnections')}`
    }
    return row.status.error || t('settings.forwardFailed')
}

async function saveForwards() {
    if (savingForwards.value) return
    forwardsMessage.value = ''

    const specs: ForwardSpec[] = []
    const seen = new Set<number>()
    for (const row of forwardsDraft.value) {
        if (String(row.listen).trim() === '' && String(row.target).trim() === '') continue
        const listen = parsePort(row.listen)
        const target = parsePort(row.target)
        if (listen === null || target === null) {
            forwardsOk.value = false
            forwardsMessage.value = t('settings.forwardInvalidPort')
            return
        }
        if (seen.has(listen)) {
            forwardsOk.value = false
            forwardsMessage.value = t('settings.forwardDuplicatePort')
            return
        }
        seen.add(listen)
        specs.push({ listen_port: listen, target_port: target })
    }

    savingForwards.value = true
    try {
        const info = await setForwards(specs)
        forwardListenAddress.value = info.listen_address
        forwardTargetAddress.value = info.target_address
        forwardsDraft.value = info.forwards.map((f) => ({
            listen: String(f.listen_port),
            target: String(f.target_port),
            status: f,
        }))
        const failed = info.forwards.filter((f) => !f.active).length
        forwardsOk.value = failed === 0
        forwardsMessage.value = failed === 0 ? t('settings.saved') : t('settings.forwardSavedWithFailures')
    } catch (err) {
        forwardsOk.value = false
        forwardsMessage.value = err instanceof Error ? err.message : t('settings.saveFailed')
    } finally {
        savingForwards.value = false
    }
}
</script>

<style scoped>
/* ── 覆盖层:点击空白处关闭 ── */
.settings-overlay {
    position: fixed;
    inset: 0;
    z-index: 1000;
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--overlay);
}

/* ── 对话框(仿 VSCode 风格,与断开弹窗一致) ── */
.settings-dialog {
    width: 360px;
    max-width: calc(100vw - 32px);
    background: var(--bg-dialog);      /* editorWidget.background */
    border: 1px solid var(--border-dialog); /* widget.border */
    border-radius: var(--radius-lg);
    box-shadow: var(--shadow-overlay); /* widget.shadow */
    display: flex;
    flex-direction: column;
    overflow: hidden;
}

.settings-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 12px 14px;
    border-bottom: 1px solid var(--border-dialog);
}

.settings-title {
    font-size: 14px;
    font-weight: 600;
    /* 固定行高:中文字体默认行高(normal)大于拉丁字体,
       不固定会导致切换中英文时弹窗高度/位置跳动 */
    line-height: 1.4;
    color: var(--fg-bright);
}

.settings-close {
    background: none;
    border: none;
    color: var(--fg-2);
    font-size: var(--font-size-md);
    line-height: 1;
    padding: 3px 6px;
    border-radius: var(--radius-sm);
    cursor: pointer;
}

.settings-close:hover {
    background: var(--hover-toolbar); /* toolbar.hoverBackground */
    color: var(--fg-bright);
}

.settings-body {
    display: flex;
    flex-direction: column;
    gap: 18px;
    padding: 16px 14px 18px;
}

.settings-label {
    font-size: var(--font-size-sm);
    /* 固定行高:避免中英文切换时行盒高度不同(同 .settings-title) */
    line-height: 1.4;
    color: var(--fg-3);
    margin-bottom: 8px;
}

/* ── 分段选项(当前项高亮) ── */
.settings-options {
    display: flex;
    gap: var(--gap-md);
}

.option-btn {
    flex: 1 1 0;
    padding: 6px 0;
    background: var(--bg-btn-secondary); /* button.secondaryBackground */
    border: 1px solid var(--border-btn); /* button.border */
    border-radius: var(--radius-md);
    color: var(--fg);                    /* button.secondaryForeground */
    font-size: var(--font-size-md);
    font-family: inherit;
    cursor: pointer;
    line-height: 1.4;
    transition: background-color var(--transition-fast) linear,
        border-color var(--transition-fast) linear;
}

.option-btn:hover {
    background: var(--bg-btn-secondary-hover); /* button.secondaryHoverBackground */
    color: var(--fg-bright);
}

.option-btn.active {
    background: var(--bg-selected); /* list.activeSelectionBackground */
    border-color: var(--accent);    /* focusBorder */
    color: var(--fg-selected);      /* list.activeSelectionForeground */
}

.option-btn:disabled {
    /* VSCode 用 disabledForeground 表示禁用,而不是整体降透明度 */
    color: var(--fg-disabled);
    cursor: default;
}

/* ── 页面标题:输入框 + 保存 ── */
.title-row {
    display: flex;
    gap: var(--gap-md);
}

.title-input {
    flex: 1 1 auto;
    min-width: 0;
    height: 30px;
    padding: 0 8px;
    background: var(--bg-input);        /* input.background */
    border: 1px solid var(--border-input); /* input.border */
    border-radius: var(--radius-md);
    color: var(--fg);                   /* input.foreground */
    font-size: var(--font-size-md);
    font-family: inherit;
    line-height: 1.4;
    transition: border-color var(--transition-fast) linear;
}

.title-input::placeholder {
    color: var(--fg-placeholder); /* input.placeholderForeground */
}

/* 焦点用边框表示(VSCode 的输入框就是 focusBorder 描边),
   所以这里显式去掉外环——去掉之后仍有可见的焦点指示。 */
.title-input:focus {
    outline: none;
    border-color: var(--accent);
}

.option-btn-save {
    flex: 0 0 auto;
    height: 30px;
    padding: 0 14px;
}

.title-status {
    font-size: var(--font-size-sm);
    /* 固定行高:避免中英文切换时弹窗高度/位置跳动 */
    line-height: 1.4;
    margin-top: 6px;
}

.title-ok {
    color: var(--net-good);
}

.title-err {
    color: var(--net-bad);
}

/* ── 端口映射:每行两个端口 + 状态 ── */
.forward-hint {
    font-size: var(--font-size-sm);
    line-height: 1.4;
    color: var(--fg-3);
    margin-bottom: 8px;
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
    background: var(--bg-input);           /* input.background */
    border: 1px solid var(--border-input); /* input.border */
    border-radius: var(--radius-md);
    color: var(--fg);                      /* input.foreground */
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
    color: var(--fg-placeholder); /* input.placeholderForeground */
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
    font-size: var(--font-size-sm);
    line-height: 1.4;
    padding-left: 2px;
    /* 失败原因是服务端的英文原文,允许换行而不是撑破弹窗 */
    overflow-wrap: anywhere;
}

.forward-actions {
    display: flex;
    gap: var(--gap-md);
    margin-top: 8px;
}

.forward-actions .option-btn {
    flex: 0 0 auto;
    height: 30px;
    padding: 0 12px;
}

.forward-warning {
    font-size: var(--font-size-sm);
    line-height: 1.4;
    color: var(--fg-3);
    margin-top: 6px;
}
</style>