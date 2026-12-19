<template>
  <!-- 设置抽屉(右上角 ⚙ 按钮打开):
       收纳主题切换、界面语言与页面标题;模态机制(遮罩/焦点陷阱/Esc)在 SideDrawer -->
  <SideDrawer :label="t('settings.title')" width="440px" @close="close" @escape="close">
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
            :class="{ active: draftTheme === 'system' }"
            data-autofocus
            @click="selectTheme('system')"
          >◐ {{ t('settings.system') }}</button>
          <button
            class="option-btn"
            :class="{ active: draftTheme === 'dark' }"
            @click="selectTheme('dark')"
          >☾ {{ t('settings.dark') }}</button>
          <button
            class="option-btn"
            :class="{ active: draftTheme === 'light' }"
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
            :class="{ active: draftLang === 'system' }"
            @click="selectLang('system')"
          >◐ {{ t('settings.system') }}</button>
          <button
            class="option-btn"
            :class="{ active: draftLang === 'zh' }"
            @click="selectLang('zh')"
          >中文</button>
          <button
            class="option-btn"
            :class="{ active: draftLang === 'en' }"
            @click="selectLang('en')"
          >English</button>
        </div>
      </div>

      <!-- 终端字号:12/14/16px,默认 14。写 localStorage 偏好 + --term-font-size;
           确定后由 App 广播,各终端立即更新字号并重新 fit。 -->
      <div class="settings-section">
        <div class="settings-label">{{ t('settings.fontSize') }}</div>
        <div class="settings-options">
          <button
            v-for="size in FONT_SIZES"
            :key="size"
            class="option-btn"
            :class="{ active: draftFontSize === size }"
            @click="selectFontSize(size)"
          >{{ size }}px</button>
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
            @keydown.enter="confirm"
          />
        </div>
        <div v-if="titleStatus" class="title-status" :class="titleStatusOk ? 'title-ok' : 'title-err'">
          {{ titleStatus }}
        </div>
      </div>
    </div>

    <!-- 底部动作条:确定才提交(主题/语言/标题),取消丢弃全部草稿 -->
    <div class="drawer-footer">
      <button class="secondary-btn" @click="close">{{ t('settings.cancel') }}</button>
      <button class="primary-btn" :disabled="saving" @click="confirm">{{ t('settings.confirm') }}</button>
    </div>
  </SideDrawer>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { t } from '../utils/i18n'
import { getPageTitle, setPageTitle } from '../utils/api'
import type { ThemePref } from '../utils/theme'
import type { LangPref } from '../utils/i18n'
import { FONT_SIZES, type FontSize } from '../utils/fontSize'
import SideDrawer from './SideDrawer.vue'

const props = defineProps<{
    // 当前主题偏好(dark/light/system,驱动选项高亮;实际应用由 App 完成并回传)
    theme: ThemePref
    // 当前语言偏好(zh/en/system)。注意是**偏好**不是解析后的语言 ——
    // 高亮"跟随系统"需要它,解析后的语言由 i18n 的 lang ref 提供。
    lang: LangPref
    // 终端字号偏好(12/14/16px)
    fontSize: FontSize
}>()

const emit = defineEmits<{
    (e: 'close'): void
    // 请求切换主题偏好,App 负责 applyTheme + notifyThemeChange
    (e: 'theme', theme: ThemePref): void
    // 请求切换语言偏好,App 负责 applyLang + notifyLangChange
    (e: 'lang', lang: LangPref): void
    // 请求切换终端字号,App 负责 applyFontSizePref + notifyFontSizeChange
    (e: 'font-size', size: FontSize): void
    // 页面标题已保存(服务端规范化后的值),App 负责应用 document.title
    (e: 'title-saved', title: string): void
}>()

function close() {
    emit('close')
}

// 主题/语言先在本地草稿里选,点"确定"才上报 —— 这样"取消"能整体丢弃,
// 不会出现"主题已经变了但点了取消"的半提交状态。
const draftTheme = ref<ThemePref>(props.theme)
const draftLang = ref<LangPref>(props.lang)
const draftFontSize = ref<FontSize>(props.fontSize)

function selectTheme(theme: ThemePref) {
    draftTheme.value = theme
}

// 选择语言偏好:同样先存草稿,确定时再上报。比较的是**偏好**不是解析后的语言 ——
// 偏好为 system 且系统就是中文时,点"跟随系统"没有变化;点"中文"会变成显式偏好
// (此后不再跟随系统)。
function selectLang(l: LangPref) {
    draftLang.value = l
}

function selectFontSize(size: FontSize) {
    draftFontSize.value = size
}

// ── 页面标题 ──
const titleDraft = ref('')
// 服务端当前的标题(用于判断"有没有改过"):没改就不发 PUT,避免无谓写盘。
const initialTitle = ref('')
const saving = ref(false)
const titleStatus = ref('')
const titleStatusOk = ref(true)

// 抽屉由 App 在打开时挂载、关闭即卸载,所以"每次打开"就是"每次挂载":
// 拉取服务端当前标题作为草稿;失败静默(按未设置处理)。
onMounted(async () => {
    titleDraft.value = ''
    initialTitle.value = ''
    titleStatus.value = ''
    try {
        const current = await getPageTitle()
        titleDraft.value = current
        initialTitle.value = current
    } catch {
        // 服务端不可用/旧版本:忽略
    }
})

// 确定:标题有改动才写服务端(失败留在抽屉里显示原因,不关闭),
// 主题/语言草稿有变化才上报,全部成功后再关闭。
async function confirm() {
    if (saving.value) return
    const nextTitle = titleDraft.value.trim()
    if (nextTitle !== initialTitle.value) {
        saving.value = true
        titleStatus.value = ''
        try {
            const saved = await setPageTitle(nextTitle)
            emit('title-saved', saved)
        } catch {
            titleStatusOk.value = false
            titleStatus.value = t('settings.saveFailed')
            return
        } finally {
            saving.value = false
        }
    }
    if (draftTheme.value !== props.theme) emit('theme', draftTheme.value)
    if (draftLang.value !== props.lang) emit('lang', draftLang.value)
    if (draftFontSize.value !== props.fontSize) emit('font-size', draftFontSize.value)
    close()
}

</script>

<style scoped>
/* 遮罩/定位/宽度/断点/动画在 SideDrawer;这里只有抽屉内部内容样式。 */

.settings-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 12px 16px;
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
    padding: 16px 16px 18px;
    /* 抽屉固定占满视口高度;窗口很矮时正文自己滚动,标题栏保持可见 */
    flex: 1 1 auto;
    min-height: 0;
    overflow: auto;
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

@media (max-width: 640px), (pointer: coarse) {
    .settings-close {
        display: inline-flex;
        align-items: center;
        justify-content: center;
        min-width: var(--tap-min);
        min-height: var(--tap-min);
        padding: 0;
    }

    .option-btn {
        min-height: var(--tap-min);
        padding: 10px 0;
    }

    .title-input {
        height: var(--btn-h);
    }
}
</style>
