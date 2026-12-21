<template>
  <div ref="paneEl" class="terminal-pane" @focusin="onFocusIn" @focusout="onFocusOut" @pointerdown="onPanePointerDown">
    <div class="pane-body">
      <!-- 纯净的 xterm:无头部、无边框、无任何修饰 -->
      <Terminal
          ref="terminalRef"
          class="pane-terminal"
          :session-id="sessionId"
          :modifiers="mods"
          @title="onProgramTitle"
          @image-paste="onImagePaste"
          @selection="hasSelection = $event"
          @link-copied="onLinkCopied"
      />

      <!-- 图片粘贴/复制结果的短暂状态提示;不拦截终端输入 -->
      <div
          v-if="notice"
          class="image-paste-notice"
          :class="{ 'image-paste-notice--error': notice.kind === 'error' }"
          role="status"
      >{{ notice.text }}</div>

      <!-- 断开 / 会话消失:VSCode 风格弹窗(异常态提示,正常态不出现) -->
      <div
        v-if="connState === 'disconnected' || connState === 'gone'"
        class="pane-overlay"
        @mousedown.stop
        @contextmenu.prevent.stop
      >
        <div class="vsc-dialog">
          <div class="dialog-title">{{ connState === 'gone' ? t('dialog.gone') : t('dialog.lost') }}</div>
          <div class="dialog-message">{{ overlayMessage }}</div>
          <div class="dialog-actions">
            <button
              v-if="connState === 'disconnected'"
              class="btn-primary"
              @click="reconnect"
            > {{ t('dialog.reconnect') }}</button>
            <button class="btn-secondary" @click="close">{{ t('dialog.close') }}</button>
          </div>
        </div>
      </div>

      <!-- 非安全上下文(局域网 http)的粘贴兜底:系统剪贴板读取 API 不可用,
           只能让用户在原生 textarea 里用系统菜单粘贴,再插入终端。 -->
      <div v-if="pasteOpen" class="paste-overlay" @pointerdown.self="closePaste()">
        <div
          ref="pasteDialog"
          class="paste-dialog"
          role="dialog"
          aria-modal="true"
          :aria-label="t('keybar.pasteTitle')"
        >
          <div class="paste-title">{{ t('keybar.pasteTitle') }}</div>
          <p class="paste-hint">{{ t('keybar.pasteHint') }}</p>
          <textarea
            ref="pasteInput"
            v-model="pasteDraft"
            class="paste-textarea"
            rows="3"
            :placeholder="t('keybar.pastePlaceholder')"
            @paste="onPasteAreaPaste"
          ></textarea>
          <div class="paste-actions">
            <button type="button" class="secondary-btn" @click="closePaste()">{{ t('settings.cancel') }}</button>
            <button type="button" class="primary-btn" :disabled="!pasteDraft" @click="insertPasted">{{ t('keybar.insert') }}</button>
          </div>
        </div>
      </div>
    </div>

    <!-- 触控按键栏:终端聚焦或有选区时显示(coarse pointer 才渲染,桌面不出现) -->
    <MobileKeyBar
      v-if="keybarVisible"
      :ctrl="mods.ctrl"
      :alt="mods.alt"
      :has-selection="hasSelection"
      :copied="copied"
      @command="onKeybarCommand"
    />
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, computed, watch, nextTick, onMounted, onBeforeUnmount } from 'vue'
import Terminal from './Terminal.vue'
import MobileKeyBar from './MobileKeyBar.vue'
import { SERVER_UNREACHABLE, type TermHandle, type SessionResolution, type WSWrapper } from '../utils/ws'
import { multiplexer } from '../utils/multiplexer'
import { probeSession, createSession, APIError } from '../utils/api'
import { backoffDelay } from '../utils/backoff'
import { t } from '../utils/i18n'
import { findManifestEntry, upsertManifest } from '../utils/manifest'
import { logger } from '../utils/logger'
import { copyToClipboard } from '../utils/clipboard'
import { clipboardImageFiles, type ImagePasteStatus } from '../utils/image-paste'
import type { KeybarCommand } from '../utils/keybar'

const props = defineProps<{
    sessionId: string
    // v-show 常驻视图:是否当前可见(可见时重新 fit 终端)
    active?: boolean
}>()

const emit = defineEmits<{
    (e: 'close'): void
    // 会话已确定结束(退出/销毁/不存在):上层立即清理清单与常驻视图,
    // 不再等下一次 status 轮询(全视图已附着时轮询会被拉长)。
    (e: 'gone'): void
    // 实测 RTT(毫秒),由上层展示在页签标题旁
    (e: 'latency', ms: number | null): void
    // WS 连接状态(connected = 本设备已成功附着),圆点即时变绿
    (e: 'conn', connected: boolean): void
    // 程序设置的终端标题(OSC 0/2),由上层更新页签标题
    (e: 'tab-title', title: string): void
}>()

// onProgramTitle:程序标题 → 上层(App 写入清单,页签随之更新)
function onProgramTitle(title: string) {
    emit('tab-title', title)
}

type ConnState = 'connecting' | 'connected' | 'disconnected' | 'gone'

const paneEl = ref<HTMLElement>()
const terminalRef = ref<InstanceType<typeof Terminal>>()
const connState = ref<ConnState>('connecting')
const overlayMessage = ref('')

// ── 移动端按键栏 / 粘贴 / 选区状态 ──
const hasSelection = ref(false)
const focused = ref(false)
// 粗指针(手机/平板触控):桌面鼠标环境不渲染按键栏,保证桌面外观不变。
const coarse = ref(false)
let coarseMq: MediaQueryList | null = null
// 粘滞修饰键(按键栏点亮、Terminal 消费后复位);传给 Terminal 共享同一对象,
// 父组件不再读取子组件内部状态。
const mods = reactive({ ctrl: false, alt: false })
// 粘贴兜底弹窗状态(声明提前:keybarVisible 依赖 pasteOpen)
const pasteOpen = ref(false)
const pasteDraft = ref('')
const pasteInput = ref<HTMLTextAreaElement>()
const pasteDialog = ref<HTMLElement>()
let pasteReturnFocus: HTMLElement | null = null
// 按键栏:仅触控设备 + (终端持有焦点 或 有选区)时显示;粘贴弹窗打开时收起。
// 选区例外是必要的:长按选字通常不聚焦终端,但"复制"按钮必须在栏上。
const keybarVisible = computed(
    () =>
        coarse.value &&
        connState.value === 'connected' &&
        !pasteOpen.value &&
        (focused.value || hasSelection.value),
)

let wsWrapper: WSWrapper | null = null

// 图片粘贴/复制状态提示:上传中 / 成功 / 失败。失败必须可见,成功短暂显示。
const notice = ref<{ kind: 'info' | 'error'; text: string } | null>(null)
let noticeTimer: ReturnType<typeof setTimeout> | null = null

function showNotice(kind: 'info' | 'error', text: string, ttl: number) {
    if (noticeTimer) {
        clearTimeout(noticeTimer)
        noticeTimer = null
    }
    notice.value = { kind, text }
    if (ttl > 0) {
        noticeTimer = setTimeout(() => {
            notice.value = null
            noticeTimer = null
        }, ttl)
    }
}

function onImagePaste(status: ImagePasteStatus) {
    if (status.kind === 'uploading') {
        showNotice('info', t('image.uploading'), 0)
        return
    }
    if (status.kind === 'done') {
        showNotice('info', t('image.pasted'), 1500)
        return
    }
    let key = 'image.failed'
    switch (status.reason) {
        case 'too-many':
            key = 'image.tooMany'
            break
        case 'too-large':
            key = 'image.tooLarge'
            break
        case 'not-found':
            key = 'image.notFound'
            break
        case 'forbidden':
            key = 'image.forbidden'
            break
    }
    showNotice('error', t(key), 4000)
}

function onLinkCopied(status: 'copied' | 'failed') {
    if (status === 'copied') {
        showNotice('info', t('link.copied'), 1500)
        return
    }
    showNotice('error', t('link.copyFailed'), 3000)
}

function onFocusIn() {
    focused.value = true
}

function onFocusOut(e: FocusEvent) {
    const next = e.relatedTarget as Node | null
    // 焦点在 pane 内部移动(例如输入法候选/按键栏)不视为失焦
    if (!next || !paneEl.value?.contains(next)) focused.value = false
}

// 触屏/鼠标按下终端区域即视为聚焦:不依赖 focusin 时序(程序化 focus
// 在无头/后台页签里不派发 focus 事件),同时窗口级捕获在点外部时清掉。
function onPanePointerDown(e: PointerEvent) {
    const target = e.target as HTMLElement | null
    if (target?.closest('.paste-overlay, .pane-overlay')) return
    focused.value = true
}

function onWindowPointerDown(e: PointerEvent) {
    if (!paneEl.value?.contains(e.target as Node)) focused.value = false
}

// focusTerminal 交焦点给 xterm,并在下一帧按 activeElement 同步 focused,
// 保证无 focus 事件的环境里按键栏状态也正确。
function focusTerminal() {
    terminalRef.value?.focus()
    requestAnimationFrame(() => {
        focused.value = !!paneEl.value?.contains(document.activeElement)
    })
}

// ── 按键栏动作 ──
function onKeybarCommand(cmd: KeybarCommand) {
    switch (cmd) {
        case 'ctrl':
            mods.ctrl = !mods.ctrl
            break
        case 'alt':
            mods.alt = !mods.alt
            break
        case 'copy':
            void copySelection()
            break
        case 'paste':
            void pasteFromKeybar()
            break
        default:
            terminalRef.value?.sendKey(cmd)
    }
}

const copied = ref(false)
let copiedTimer: ReturnType<typeof setTimeout> | null = null

async function copySelection() {
    const text = terminalRef.value?.getSelectionText() ?? ''
    if (!text) return
    const ok = await copyToClipboard(text)
    if (!ok) {
        showNotice('error', t('keybar.copyFailed'), 2500)
        return
    }
    copied.value = true
    if (copiedTimer) clearTimeout(copiedTimer)
    copiedTimer = setTimeout(() => {
        copied.value = false
        copiedTimer = null
    }, 1500)
}

// ── 粘贴:安全上下文直接读剪贴板;非安全上下文(局域网 http)弹兜底输入框 ──
function openPasteModal() {
    pasteReturnFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
    pasteDraft.value = ''
    pasteOpen.value = true
    void nextTick(() => {
        pasteInput.value?.focus()
    })
}

// closePaste 关闭弹窗;默认把焦点归还给打开前聚焦的元素(取消/Esc/点遮罩),
// insertPasted 等"继续输入"路径传 false 后由调用方 focusTerminal()。
function closePaste(returnFocus = true) {
    if (!pasteOpen.value) return
    pasteOpen.value = false
    pasteDraft.value = ''
    const target = pasteReturnFocus
    pasteReturnFocus = null
    if (returnFocus) {
        if (target && target !== document.body && target.isConnected) target.focus()
        requestAnimationFrame(() => {
            focused.value = !!paneEl.value?.contains(document.activeElement)
        })
    }
}

// onPasteKeyDown 窗级键盘处理:Esc 关闭(不依赖焦点停在元素上)、Tab 在弹窗
// 内部循环(焦点陷阱,不逃到被遮住的终端/顶栏)。
function onPasteKeyDown(e: KeyboardEvent) {
    if (!pasteOpen.value) return
    if (e.key === 'Escape') {
        e.preventDefault()
        e.stopPropagation()
        closePaste()
        return
    }
    if (e.key !== 'Tab') return
    const list = Array.from(
        pasteDialog.value?.querySelectorAll<HTMLElement>('button:not([disabled]), textarea:not([disabled])') ?? [],
    )
    if (list.length === 0) {
        e.preventDefault()
        return
    }
    const first = list[0]
    const last = list[list.length - 1]
    const active = document.activeElement as HTMLElement | null
    const inside = !!active && !!pasteDialog.value?.contains(active)
    if (e.shiftKey && (active === first || !inside)) {
        e.preventDefault()
        last.focus()
    } else if (!e.shiftKey && (active === last || !inside)) {
        e.preventDefault()
        first.focus()
    }
}

watch(pasteOpen, (open) => {
    if (open) window.addEventListener('keydown', onPasteKeyDown, true)
    else window.removeEventListener('keydown', onPasteKeyDown, true)
})

async function pasteFromKeybar() {
    if (window.isSecureContext && navigator.clipboard?.readText) {
        try {
            const text = await navigator.clipboard.readText()
            if (text) {
                terminalRef.value?.pasteText(text)
                return
            }
            // 读到空剪贴板:没有可粘贴内容,不打断用户
            return
        } catch {
            // 权限被拒/接口不可用:退回手工粘贴框
        }
    }
    openPasteModal()
}

function insertPasted() {
    if (!pasteDraft.value) return
    terminalRef.value?.pasteText(pasteDraft.value)
    closePaste(false)
    focusTerminal()
}

// 兜底输入框里的原生粘贴若携带图片文件,走现有图片上传路径。
function onPasteAreaPaste(e: ClipboardEvent) {
    const files = clipboardImageFiles(e.clipboardData)
    if (files.length === 0) return
    e.preventDefault()
    closePaste(false)
    terminalRef.value?.pasteImages(files)
    focusTerminal()
}

// resolveSession 确认绑定会话是否仍在,返回三态结果(见 ws.ts 的
// SessionResolution):
//   alive       —— 直接附着
//   gone        —— 凭清单记录重建同 id(服务端复活),重建被拒才算消失
//   unreachable —— 探测本身失败:会话状态未知,交给上层退避重试
const resolveSession = async (): Promise<SessionResolution> => {
    const probe = await probeSession(props.sessionId)
    if (probe.kind === 'alive') return { kind: 'alive', id: probe.session.id }
    if (probe.kind === 'unreachable') return { kind: 'unreachable' }
    return rebuildSession()
}

// rebuildSession:凭清单中的 command/args 重新创建同 id 会话。
// 服务端有记录则复活(记录命令,run_count+1);无清单条目时用默认命令。
// 重建成功后把会话加回本设备清单(可能已被轮询清理),保持清单一致。
//
// 失败要分两类:服务端给出错误响应(命令非法等)说明复活真的不可行 →
// gone;连不上服务端 → unreachable —— 会话本身可能还在,不能判死。
async function rebuildSession(): Promise<SessionResolution> {
    const entry = findManifestEntry(props.sessionId)
    logger.info('attach', 'session %s gone, rebuilding (command=%s)', props.sessionId, entry?.command ?? '(default)')
    try {
        const s = await createSession(entry?.command ?? '', entry?.args ?? [], {
            id: props.sessionId,
        })
        upsertManifest({
            id: s.id,
            command: s.command,
            args: s.args,
            createdAt: entry?.createdAt ?? Date.now(),
            lastSeen: Date.now(),
        })
        logger.info('attach', 'session rebuilt: %s', s.id)
        return { kind: 'alive', id: s.id }
    } catch (err) {
        if (!(err instanceof APIError)) {
            logger.warn('attach', 'rebuild failed (server unreachable?) session=%s: %s', props.sessionId, err)
            return { kind: 'unreachable' }
        }
        logger.warn('attach', 'failed to rebuild session=%s: %s', props.sessionId, err)
        return { kind: 'gone' }
    }
}

// xterm 组件暴露的能力,直接映射给收发层
const termHandle: TermHandle = {
    info: () => terminalRef.value!.info(),
    write: (data) => terminalRef.value!.write(data),
    setWindowTitle: () => {},
    reset: () => terminalRef.value!.reset(),
    deactivate: () => terminalRef.value!.deactivate(),
    onInput: (cb) => terminalRef.value!.onInput(cb),
    onResize: (cb) => terminalRef.value!.onResize(cb),
    onWriteParsed: (cb) => terminalRef.value!.onWriteParsed(cb),
    // attached 截图引擎:把终端视图合成为 PNG(见 Terminal.vue capture)。
    capture: () => terminalRef.value!.capture(),
}

// ── 附着期退避重试(服务端暂不可达时) ────────────────────────────────
// 与 session-channel / App 轮询同一策略:0.5s 起、翻倍、上限 30s,带抖动。
// 只管"还没建立通道"的首次附着(包括 resolveSession unreachable);
// 通道已存在后的断线重连由 channel 自己退避。
const RETRY_BASE_MS = 500
const RETRY_MAX_MS = 30_000
let retryTimer: ReturnType<typeof setTimeout> | null = null
let retryAttempt = 0
// 组件卸载后不能再排重试/写状态(异步 attach 可能晚于 unmount 返回)。
let disposed = false

function clearRetryTimer() {
    if (retryTimer) {
        clearTimeout(retryTimer)
        retryTimer = null
    }
}

function scheduleAttachRetry() {
    if (disposed) return
    retryAttempt++
    const delay = backoffDelay(retryAttempt, RETRY_BASE_MS, RETRY_MAX_MS)
    logger.info('attach', 'server unreachable, retry #%d in %dms (session=%s)', retryAttempt, delay, props.sessionId)
    clearRetryTimer()
    retryTimer = setTimeout(() => {
        retryTimer = null
        if (!disposed) void attach(true)
    }, delay)
}

// online / 页面回到可见:若正在等首次附着重试,立即重试并复位退避。
// (通道已存在时由 SessionChannel 自己的监听器负责。)
function wakeAttachRetry() {
    if (disposed || document.hidden) return
    if (!retryTimer) return
    retryAttempt = 0
    clearRetryTimer()
    void attach(true)
}

function onWindowOnline() {
    wakeAttachRetry()
}

function onVisibilityChange() {
    wakeAttachRetry()
}

// attach 建立(或重建)通道。silent=true 时不重置连接态与弹窗文案 ——
// 退避重试的每次尝试都不该让"已断开"弹窗闪一下再消失。
function attach(silent = false) {
    if (disposed) return
    if (!silent) {
        // 用户手动点击/首次挂载:收起此前排的退避重试,避免两条重试链并存。
        clearRetryTimer()
        connState.value = 'connecting'
        overlayMessage.value = ''
    }
    logger.info('attach', 'attach session=%s', props.sessionId)

    void (async () => {
        const res = await resolveSession()
        if (disposed) return
        if (res.kind === 'unreachable') {
            // 服务端暂时不可达(启动中/重启中):会话状态未知,不能判死,
            // 保持"已断开"并退避重试,服务端恢复后自动接上。
            logger.warn('attach', 'server unreachable (session=%s)', props.sessionId)
            connState.value = 'disconnected'
            overlayMessage.value = t('dialog.unreachable')
            emit('latency', null)
            scheduleAttachRetry()
            return
        }
        if (res.kind === 'gone') {
            logger.warn('attach', 'session gone (session=%s)', props.sessionId)
            connState.value = 'gone'
            overlayMessage.value = t('dialog.goneMsg')
            emit('latency', null)
            return
        }
        logger.info('attach', 'session resolved ok (session=%s)', res.id)

        let wrapper: WSWrapper
        try {
            wrapper = await multiplexer.attach(res.id, termHandle, {
                onConnect: () => {
                    if (disposed) return
                    logger.info('attach', 'connected (session=%s)', props.sessionId)
                    clearRetryTimer()
                    retryAttempt = 0
                    connState.value = 'connected'
                },
                onDisconnect: (message) => {
                    if (disposed) return
                    logger.warn('attach', 'disconnected (session=%s): %s', props.sessionId, message)
                    connState.value = 'disconnected'
                    // 服务端暂时不可达是标记而非文案:换成当前语言的提示
                    overlayMessage.value = message === SERVER_UNREACHABLE ? t('dialog.unreachable') : message
                    emit('latency', null)
                },
                onGone: () => {
                    if (disposed) return
                    logger.warn('attach', 'gone (session=%s)', props.sessionId)
                    connState.value = 'gone'
                    overlayMessage.value = t('dialog.goneMsg')
                    emit('latency', null)
                    emit('gone')
                },
                onLatency: (ms) => {
                    if (!disposed) emit('latency', ms)
                },
                resolveSession,
            })
        } catch (err) {
            if (disposed) return
            logger.warn('attach', 'multiplexer attach failed (session=%s): %s', props.sessionId, err)
            connState.value = 'disconnected'
            overlayMessage.value = t('dialog.unreachable')
            emit('latency', null)
            scheduleAttachRetry()
            return
        }
        if (disposed) {
            // 组件在等待 attach ack 期间卸载:释放刚建好的通道。
            wrapper.close()
            return
        }
        wsWrapper = wrapper
    })()
}

function reconnect() {
    retryAttempt = 0
    clearRetryTimer()
    connState.value = 'connecting'
    overlayMessage.value = ''
    if (wsWrapper) {
        wsWrapper.reconnect()
    } else {
        attach()
    }
}

function close() {
    wsWrapper?.close()
    emit('close')
}

onMounted(() => {
    disposed = false
    // 首次附着若因服务端不可达在退避,online/回到可见时立即补一次。
    window.addEventListener('online', onWindowOnline)
    document.addEventListener('visibilitychange', onVisibilityChange)
    attach()
    // 粗指针媒体查询:触屏设备才渲染按键栏(桌面外观保持不变)。
    try {
        coarseMq = window.matchMedia('(pointer: coarse)')
        coarse.value = coarseMq.matches
        coarseMq.addEventListener?.('change', onCoarseChange)
    } catch {
        coarse.value = false
    }
    // 新建会话的 pane 挂载即激活:props.active 初始为 true,下方 watcher
    // 只在值变化时回调,不会触发;这里补一次 fit + 聚焦(子 Terminal
    // 已 open,光标直接落到新终端,无需点击)。
    window.addEventListener('pointerdown', onWindowPointerDown, true)
    if (props.active) {
        requestAnimationFrame(() => {
            terminalRef.value?.fit()
            focusTerminal()
        })
    }
})

function onCoarseChange(e: MediaQueryListEvent) {
    coarse.value = e.matches
}

// 连接状态变化 → 上报上层(页签圆点即时变色)
watch(connState, (v) => emit('conn', v === 'connected'))

// v-show 从隐藏切回可见时,容器尺寸恢复,重新 fit 终端;
// 同时把键盘焦点交给 xterm —— 新建/切换会话后无需点击即可直接输入。
watch(
    () => props.active,
    (visible) => {
        if (visible) {
            requestAnimationFrame(() => {
                terminalRef.value?.fit()
                focusTerminal()
            })
        }
    },
)

onBeforeUnmount(() => {
    disposed = true
    logger.info('attach', 'detach/unmount (session=%s)', props.sessionId)
    clearRetryTimer()
    window.removeEventListener('online', onWindowOnline)
    document.removeEventListener('visibilitychange', onVisibilityChange)
    if (noticeTimer) {
        clearTimeout(noticeTimer)
        noticeTimer = null
    }
    if (copiedTimer) {
        clearTimeout(copiedTimer)
        copiedTimer = null
    }
    coarseMq?.removeEventListener?.('change', onCoarseChange)
    window.removeEventListener('pointerdown', onWindowPointerDown, true)
    window.removeEventListener('keydown', onPasteKeyDown, true)
    if (wsWrapper) {
        wsWrapper.close()
        wsWrapper = null
    } else {
        // 首次 attach 还在等待 ack/握手时组件就卸载了:按 sid 直接释放通道,
        // 不留下 10s attach 定时器或在途 pending。
        multiplexer.detach(props.sessionId)
    }
    emit('latency', null)
})
</script>

<style scoped>
.terminal-pane {
    position: relative;
    flex: 1 1 0%;
    width: 100%;
    height: 100%;
    min-width: 0;
    min-height: 0;
    display: flex;
    flex-direction: column;
    background: var(--bg-terminal); /* 与内容区同色 */
    overflow: hidden;
}

/* 终端面:原来 .terminal-pane 同时承担终端区和半字符内边距;现在 pane 还要
   容纳底部按键栏,所以半字符内边距/文字尺寸只作用于 .pane-body。 */
.pane-body {
    position: relative;
    flex: 1 1 auto;
    min-height: 0;
    min-width: 0;
    /* 半个字符的内边距:字符网格不再贴着页签栏与窗口边缘。
       用的是 --term-cell-w —— Terminal.vue 用 xterm 的真实几何写回的格子宽,
       所以这里正好是半个字符格。**不要**写成 0.5ch:ch 量的是字体 "0" 的步进宽度,
       与 xterm 取整后的格子宽差约 10%(实测 7.70px vs 7.00px),会变成 0.55 个格子。
       下面那行 font-family/font-size 只是 --term-cell-w 还没写回时的首帧兜底。
       内边距区域由背景补齐,与终端面同色,所以看上去是"留白"而非"边框"。
       fit() 的安全性:FitAddon 量的是 .terminal-container 的 computed 尺寸,
       这里的 padding 会被自动扣掉。 */
    font-family: var(--font-mono);
    font-size: var(--term-font-size);
    padding: calc(var(--term-cell-w) / 2);
    padding-right: 0;
}

.pane-terminal {
    width: 100%;
    height: 100%;
}

/* ── 图片粘贴/复制状态提示 ── */
.image-paste-notice {
    position: absolute;
    left: 50%;
    bottom: var(--gap-lg);
    transform: translateX(-50%);
    max-width: 70%;
    padding: var(--gap-sm) var(--gap-lg);
    background: var(--bg-dialog);
    border: 1px solid var(--border-dialog);
    border-radius: var(--radius-sm);
    box-shadow: var(--shadow-overlay);
    color: var(--fg);
    font-family: var(--font-ui);
    font-size: var(--font-size-sm);
    line-height: 1.4;
    pointer-events: none;
    z-index: var(--z-notice);
}

.image-paste-notice--error {
    border-color: var(--error);
    color: var(--error);
}

/* ── 断开弹窗(仿 VSCode 模态框,仅异常态) ── */
.pane-overlay {
    position: absolute;
    inset: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--overlay);
    z-index: var(--z-pane-overlay);
    /* 上面的等宽字体只是为了让 0.5ch 量得准,不该传染给弹窗文字 */
    font-family: var(--font-ui);
}

.vsc-dialog {
    min-width: 320px;
    max-width: 420px;
    padding: 16px;
    background: var(--bg-dialog); /* VSCode 对话框背景 editorWidget.background */
    border: 1px solid var(--border-dialog); /* widget.border */
    border-radius: var(--radius-lg);
    box-shadow: var(--shadow-overlay); /* widget.shadow */
    display: flex;
    flex-direction: column;
    gap: var(--gap-lg);
}

.dialog-title {
    font-size: var(--font-size-lg);
    font-weight: 600;
    color: var(--fg-bright);
}

.dialog-message {
    font-size: var(--font-size-md);
    color: var(--fg);
    line-height: 1.5;
    word-break: break-word;
}

.dialog-actions {
    display: flex;
    justify-content: flex-end;
    gap: var(--gap-md);
    margin-top: 4px;
}

.btn-primary {
    height: 26px;
    padding: 0 14px;
    background: var(--accent); /* button.background */
    border: none;
    border-radius: var(--radius-sm);
    color: var(--fg-on-accent); /* button.foreground */
    font-size: var(--font-size-sm);
    cursor: pointer;
    transition: background-color var(--transition-fast) linear;
}

.btn-primary:hover {
    background: var(--accent-hover); /* button.hoverBackground */
}

.btn-secondary {
    height: 26px;
    padding: 0 14px;
    background: var(--bg-btn-secondary); /* button.secondaryBackground */
    border: 1px solid var(--border-btn); /* button.border */
    border-radius: var(--radius-sm);
    color: var(--fg); /* button.secondaryForeground */
    font-size: var(--font-size-sm);
    cursor: pointer;
    transition: background-color var(--transition-fast) linear;
}

.btn-secondary:hover {
    background: var(--bg-btn-secondary-hover); /* button.secondaryHoverBackground */
}

/* ── 粘贴兜底弹窗(非安全上下文) ── */
.paste-overlay {
    position: absolute;
    inset: 0;
    z-index: var(--z-paste);
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 16px;
    background: var(--overlay);
    font-family: var(--font-ui);
}

.paste-dialog {
    width: 380px;
    max-width: 100%;
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 14px;
    background: var(--bg-dialog);
    border: 1px solid var(--border-dialog);
    border-radius: var(--radius-lg);
    box-shadow: var(--shadow-overlay);
    color: var(--fg);
}

.paste-title {
    font-size: var(--font-size-md);
    font-weight: 600;
    color: var(--fg-bright);
    line-height: 1.4;
}

.paste-hint {
    margin: 0;
    font-size: var(--font-size-sm);
    line-height: 1.5;
    color: var(--fg-2);
}

.paste-textarea {
    width: 100%;
    min-height: 72px;
    padding: 8px;
    background: var(--bg-input);
    border: 1px solid var(--border-input);
    border-radius: var(--radius-md);
    color: var(--fg);
    font-family: inherit;
    line-height: 1.5;
    resize: vertical;
}

.paste-textarea:focus {
    outline: none;
    border-color: var(--accent);
}

.paste-textarea::placeholder {
    color: var(--fg-placeholder);
}

.paste-actions {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
}

/* ── 移动端触控目标放大 ── */
@media (max-width: 640px), (pointer: coarse) {
    .vsc-dialog {
        min-width: 0;
        width: calc(100% - 32px);
        max-width: 420px;
    }

    .btn-primary,
    .btn-secondary {
        height: var(--tap-min);
        padding: 0 16px;
    }
}
</style>
