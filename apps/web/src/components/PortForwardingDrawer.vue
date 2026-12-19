<template>
  <!-- 端口映射:右侧抽屉(顶部栏 Network 图标打开),部署级设置;保存即应用 + 持久化。
       只做静态 TCP 映射,所以界面也只保留这条路径:头部(仅标题 + 关闭)、
       工具栏(搜索/状态筛选/新建 + 监听地址行)、规则表格、底部保存条。
       没有页签、协议列、来源列——那些字段在单协议/无白名单时是死控件。
       遮罩/焦点陷阱/Esc/宽度断点在 SideDrawer;这里只放抽屉内容。 -->
  <SideDrawer :label="t('forwards.dialogTitle')" @close="close" @escape="onEsc">
    <!-- ── 头部:按抽屉规范只放标题 + 关闭,不放地址/复制等操作与信息 ── -->
    <div class="forwards-header">
      <span class="forwards-title">{{ t('forwards.dialogTitle') }}</span>
      <button class="forwards-close" :title="t('forwards.close')" @click="close">✕</button>
    </div>

    <!-- ── 工具栏:第一行搜索/筛选/新建,第二行是列表上下文(监听地址 + 复制) ── -->
    <div class="toolbar">
      <div class="toolbar-row">
        <div class="search-box">
          <Search :size="13" />
          <input v-model="query" data-autofocus :placeholder="t('forwards.search')" />
        </div>
        <label class="filter">
          <span>{{ t('forwards.filterStatus') }}</span>
          <select v-model="statusFilter">
            <option value="all">{{ t('forwards.filterAll') }}</option>
            <option value="active">{{ t('forwards.active') }}</option>
            <option value="failed">{{ t('forwards.failed') }}</option>
          </select>
        </label>
        <button class="primary-btn" @click="startNew">
          <Plus :size="13" />
          {{ t('forwards.new') }}
        </button>
      </div>
      <div class="list-meta">
        <span class="meta-label">{{ t('forwards.listenAddr') }}</span>
        <code class="meta-addr">{{ listenAddress }}</code>
        <template v-if="showTarget">
          <span class="meta-arrow" aria-hidden="true">→</span>
          <span class="meta-label">{{ t('forwards.targetHost') }}</span>
          <code class="meta-addr">{{ targetHost }}</code>
        </template>
        <button class="text-btn meta-copy" :title="t('forwards.copy')" @click="copyAddress">
          <Copy :size="12" />
          {{ copied ? t('forwards.copied') : t('forwards.copy') }}
        </button>
      </div>
    </div>

    <!-- ── 规则表格 ── -->
    <div ref="tableWrap" class="table-wrap">
      <table class="forwards-table">
        <thead>
          <tr>
            <th class="col-status">{{ t('forwards.colStatus') }}</th>
            <th class="col-name">{{ t('forwards.colName') }}</th>
            <th class="col-port">{{ t('forwards.colPort') }}</th>
            <th class="col-actions">{{ t('forwards.colActions') }}</th>
          </tr>
        </thead>
        <tbody>
          <template v-for="entry in visibleRows" :key="entry.i">
            <!-- 行内编辑(新建或修改) -->
            <tr v-if="entry.i === editing" class="edit-row">
              <td class="col-status"><span class="state-dot unsaved"></span></td>
              <td class="col-name">
                <input
                  v-model="editDraft.name"
                  class="field field-name"
                  type="text"
                  maxlength="64"
                  :placeholder="t('forwards.namePlaceholder')"
                />
              </td>
              <td class="mono col-port">
                <input
                  v-model="editDraft.listen"
                  class="field field-port"
                  type="number"
                  min="1"
                  max="65535"
                  :placeholder="t('forwards.listenPort')"
                />
                <span class="arrow">→</span>
                <input
                  v-model="editDraft.target"
                  class="field field-port"
                  type="number"
                  min="1"
                  max="65535"
                  :placeholder="t('forwards.targetPort')"
                />
              </td>
              <td class="col-actions">
                <div class="edit-actions">
                  <button class="text-btn primary" @click="commitEdit">{{ t('forwards.confirm') }}</button>
                  <button class="text-btn" @click="cancelEdit">{{ t('forwards.cancel') }}</button>
                </div>
              </td>
            </tr>

            <!-- 展示行 -->
            <tr v-else>
              <td class="col-status">
                <span class="state-dot" :class="stateOf(entry.row)" :title="stateTitle(entry.row)"></span>
              </td>
              <td class="col-name">
                <span class="row-name" :class="{ muted: !entry.row.name.trim() }">{{ nameOf(entry.row) }}</span>
                <span v-if="riskLabel(entry.row)" class="risk-flag" :title="t('forwards.riskTip')">!</span>
              </td>
              <td class="mono col-port">
                {{ portToText(entry.row.listen)
                }}<span class="arrow">→</span>{{ portToText(entry.row.target) }}
              </td>
              <td class="col-actions">
                <button
                  class="row-btn"
                  :disabled="!entry.row.status || !entry.row.status.active"
                  :title="t('forwards.test')"
                  @click="testRow(entry.i)"
                >
                  <Activity :size="13" :class="{ spin: testing === entry.i }" />
                </button>
                <a
                  v-if="entry.row.status?.active"
                  class="row-btn"
                  :href="httpURL(entry.row.status.listen_port)"
                  target="_blank"
                  rel="noopener noreferrer"
                  :title="linkTitle(entry.row.status.listen_port)"
                >
                  <ExternalLink :size="13" />
                </a>
                <button
                  class="row-btn"
                  :title="t('forwards.edit')"
                  @click="startEdit(entry.i)"
                >
                  <Pencil :size="13" />
                </button>
                <button
                  class="row-btn danger"
                  :title="t('forwards.delete')"
                  @click="removeRow(entry.i)"
                >
                  <Trash2 :size="13" />
                </button>
              </td>
            </tr>
          </template>

          <tr v-if="visibleRows.length === 0">
            <td colspan="4" class="empty-cell">
              <div class="empty-title">{{ emptyTitle }}</div>
              <div class="empty-hint">{{ emptyHint }}</div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <!-- ── 底部:消息 + 未保存提示 + 保存 ── -->
    <div class="forwards-footer drawer-footer">
      <div class="footer-msg" :class="messageClass">{{ message }}</div>
      <span v-if="dirty" class="dirty">{{ t('forwards.dirty') }}</span>
      <button class="secondary-btn" @click="cancelAll">{{ t('forwards.cancel') }}</button>
      <button class="primary-btn" :disabled="saving || !dirty" @click="save">
        <Save :size="13" />
        {{ t('forwards.save') }}
      </button>
    </div>
  </SideDrawer>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import { Activity, Copy, ExternalLink, Pencil, Plus, Save, Search, Trash2 } from 'lucide-vue-next'
import { t } from '../utils/i18n'
import { getForwards, setForwards, testForward } from '../utils/api'
import SideDrawer from './SideDrawer.vue'
import type { ForwardSpec, ForwardStatus } from '../utils/api'

const emit = defineEmits<{
    (e: 'close'): void
}>()

// 编辑态里要聚焦的名称输入框。点击"编辑"会让行重新渲染、原按钮被移除,
// 焦点默认掉到 body;不主动接管的话键盘用户要重新 Tab 一整圈。
// 注意:编辑行在 v-for 里,`ref="nameInput"` 会被收集成数组(不可 focus),
// 所以在表格容器上按选择器取。
const tableWrap = ref<HTMLElement | null>(null)

// 端口草稿一律用字符串保存:输入框的中间态(空串、"22a")也要能表示,
// 提交时再统一 parsePort 校验。
interface ForwardDraft {
    name: string
    listen: string
    target: string
    status?: ForwardStatus
}

interface EditDraft {
    name: string
    listen: string
    target: string
}

// 映射到敏感服务的端口:这些是"把内网管理面暴露到网络上"的典型例子,
// 高危暴露统计用它们给出可读的名字(SSH 22 这种),而不是只报数字。
const SENSITIVE_PORTS: Record<number, string> = {
    22: 'SSH',
    23: 'Telnet',
    445: 'SMB',
    3306: 'MySQL',
    3389: 'RDP',
    5432: 'PostgreSQL',
    5900: 'VNC',
}

const rows = ref<ForwardDraft[]>([])
const listenAddress = ref('127.0.0.1')
const targetAddress = ref('127.0.0.1')

const query = ref('')
const statusFilter = ref<'all' | 'active' | 'failed'>('all')

const editing = ref<number | null>(null)
const editDraft = ref<EditDraft>({ name: '', listen: '', target: '' })

const saving = ref(false)
const testing = ref<number | null>(null)
const message = ref('')
const ok = ref(true)
const copied = ref(false)
const savedSnapshot = ref('')

let copyTimer: number | undefined

const targetHost = computed(() => displayHost(targetAddress.value))
// 通配地址下服务端把目标回退到 127.0.0.1:监听与目标不同时,在监听地址旁补
// "→ 目标 x" —— 说明"实际 dial 的不是监听地址"。相同(绝大多数部署)时不显示。
const showTarget = computed(() => targetAddress.value !== listenAddress.value)

// 抽屉由 App 在打开时挂载、关闭即卸载,所以"每次打开"就等于"每次挂载":
// 在 onMounted 里拉服务端当前值,失败按空列表处理(旧服务端/暂时不可达)。
onMounted(async () => {
    try {
        const info = await getForwards()
        applyInfo(info.forwards, info.listen_address, info.target_address)
    } catch {
        rows.value = []
        savedSnapshot.value = snapshot()
    }
})

function applyInfo(forwards: ForwardStatus[], listen: string, target: string) {
    listenAddress.value = listen
    targetAddress.value = target
    rows.value = forwards.map(toDraft)
    savedSnapshot.value = snapshot()
}

function toDraft(status: ForwardStatus): ForwardDraft {
    return {
        name: status.name || '',
        listen: String(status.listen_port),
        target: String(status.target_port),
        status,
    }
}

// snapshot 是"是否还有未保存改动"的比较基准:只比较可编辑的三列,
// 运行状态(active/connections)变化不算改动。
function snapshot(): string {
    return JSON.stringify(
        rows.value
            .map((row) => [row.name.trim(), String(row.listen).trim(), String(row.target).trim()] as const)
            .filter(([name, listen, target]) => name !== '' || listen !== '' || target !== ''),
    )
}

const dirty = computed(() => snapshot() !== savedSnapshot.value)

const emptyTitle = computed(() =>
    rows.value.length === 0 ? t('forwards.empty') : t('forwards.noMatches'),
)
const emptyHint = computed(() =>
    rows.value.length === 0 ? t('forwards.emptyHint') : '',
)

const messageClass = computed(() => (message.value ? (ok.value ? 'ok' : 'err') : ''))

// visibleRows:搜索 + 状态筛选;正在编辑的行永远保留(即使被筛掉),
// 否则用户输入到一半的行会从表格里消失。
const visibleRows = computed(() => {
    const q = query.value.trim().toLowerCase()
    const out: { row: ForwardDraft; i: number }[] = []
    rows.value.forEach((row, i) => {
        if (i !== editing.value && !matchesFilter(row, q)) return
        out.push({ row, i })
    })
    return out
})

function matchesFilter(row: ForwardDraft, q: string): boolean {
    if (statusFilter.value === 'active' && !row.status?.active) return false
    if (statusFilter.value === 'failed' && !(row.status && !row.status.active)) return false
    if (!q) return true
    const haystack = [
        row.name,
        String(row.listen),
        String(row.target),
        String(row.status?.listen_port ?? ''),
        String(row.status?.target_port ?? ''),
    ]
        .join(' ')
        .toLowerCase()
    return haystack.includes(q)
}

// parsePort 只接受十进制整数;整行留空由 save 单独忽略。
// type=number 的 v-model 会给出 number,所以这里先统一成字符串。
function parsePort(value: string | number): number | null {
    const text = String(value).trim()
    if (!/^\d{1,5}$/.test(text)) return null
    const port = Number(text)
    return port >= 1 && port <= 65535 ? port : null
}

function portToText(value: string | number): string {
    const port = parsePort(value)
    return port === null ? '—' : String(port)
}

function nameOf(row: ForwardDraft): string {
    return row.name.trim() || t('forwards.unnamed')
}

function stateOf(row: ForwardDraft): string {
    if (!row.status) return 'unsaved'
    return row.status.active ? 'active' : 'failed'
}

function stateTitle(row: ForwardDraft): string {
    if (!row.status) return t('forwards.dirty')
    if (row.status.active) {
        return `${t('forwards.active')} · ${row.status.connections} ${t('forwards.connectionsShort')}`
    }
    return row.status.error || t('forwards.failed')
}

// riskLabel 给出这一行的高危原因(监听特权端口 / 映射到敏感服务),
// 只做提示,不阻止保存:暴露是用户的选择,提醒是弹窗的职责。
function riskLabel(row: ForwardDraft): string | null {
    const listen = parsePort(row.listen) ?? row.status?.listen_port ?? null
    if (listen !== null && listen < 1024) return `:${listen}`
    const target = parsePort(row.target) ?? row.status?.target_port ?? null
    if (target !== null && SENSITIVE_PORTS[target]) return `${SENSITIVE_PORTS[target]} ${target}`
    return null
}

// displayHost:监听地址是具体地址就原样展示(部署事实),通配地址显示为
// 0.0.0.0/:: 以说明"所有网卡可达";构造链接时才回退到当前页面 hostname。
function displayHost(host: string): string {
    return host || '0.0.0.0'
}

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

function close() {
    emit('close')
}

// 底部"取消"是整张抽屉的放弃:草稿只存在本地,关闭即丢弃,不写服务端。
function cancelAll() {
    close()
}

function onEsc() {
    if (editing.value !== null) {
        cancelEdit()
        return
    }
    close()
}

async function copyAddress() {
    const text = listenAddress.value
    let done = false
    try {
        // 局域网 http 不是安全上下文,clipboard API 在这里直接不存在/被拒绝。
        await navigator.clipboard.writeText(text)
        done = true
    } catch {
        done = legacyCopy(text)
    }
    if (!done) {
        fail(t('forwards.copyFailed'))
        return
    }
    copied.value = true
    window.clearTimeout(copyTimer)
    copyTimer = window.setTimeout(() => (copied.value = false), 1200)
}

// legacyCopy 是 http 下的兜底:临时 textarea + execCommand("copy")。
// 已在淘汰中,但它是非安全上下文唯一还能用的复制路径。
function legacyCopy(text: string): boolean {
    try {
        const area = document.createElement('textarea')
        area.value = text
        area.setAttribute('readonly', '')
        area.style.position = 'fixed'
        area.style.opacity = '0'
        document.body.appendChild(area)
        area.select()
        const copiedOK = document.execCommand('copy')
        document.body.removeChild(area)
        return copiedOK
    } catch {
        return false
    }
}

function startNew() {
    if (!commitPendingEdit()) return
    // 新建行的输入框要和筛选条件无关,否则刚建的行可能立刻被筛掉。
    query.value = ''
    statusFilter.value = 'all'
    rows.value.push({ name: '', listen: '', target: '' })
    editing.value = rows.value.length - 1
    editDraft.value = { name: '', listen: '', target: '' }
    message.value = ''
    focusDraftName()
}

function startEdit(index: number) {
    if (editing.value !== null && editing.value !== index && !commitPendingEdit()) return
    const row = rows.value[index]
    if (!row) return
    query.value = ''
    statusFilter.value = 'all'
    editing.value = index
    editDraft.value = { name: row.name, listen: String(row.listen), target: String(row.target) }
    message.value = ''
    focusDraftName()
}

function focusDraftName() {
    void nextTick(() => tableWrap.value?.querySelector<HTMLInputElement>('.edit-row .field-name')?.focus())
}

// 切换编辑行时,先把上一行已填好的内容落到草稿里,避免输入丢失。
// 上一行填得不合法时返回 false,调用方应当放弃切换而不是丢掉输入。
function commitPendingEdit(): boolean {
    if (editing.value === null) return true
    commitEdit()
    return editing.value === null
}

function cancelEdit() {
    const index = editing.value
    editing.value = null
    if (index === null) return
    const row = rows.value[index]
    // 新建未提交的空行在取消时直接丢掉,不留一行空壳。
    if (row && !row.status && !row.name && !String(row.listen).trim() && !String(row.target).trim()) {
        rows.value.splice(index, 1)
    }
}

function commitEdit() {
    const index = editing.value
    if (index === null) return
    const listen = parsePort(editDraft.value.listen)
    const target = parsePort(editDraft.value.target)
    if (listen === null || target === null) {
        fail(t('forwards.invalidPort'))
        return
    }
    const duplicate = rows.value.some((row, i) => i !== index && parsePort(row.listen) === listen)
    if (duplicate) {
        fail(t('forwards.duplicatePort'))
        return
    }
    const previous = rows.value[index]
    // 只改名称时保留运行状态:否则改个标签就让链接和"测试"按钮消失,
    // 直到再点保存为止。端口变了状态才失效,保存后由服务端重新给出。
    const portsUnchanged =
        previous?.status?.listen_port === listen && previous?.status?.target_port === target
    rows.value[index] = {
        name: editDraft.value.name.trim(),
        listen: String(listen),
        target: String(target),
        status: portsUnchanged ? previous.status : undefined,
    }
    editing.value = null
    message.value = ''
}

function removeRow(index: number) {
    // 删除按钮只出现在展示行上,这里仍防御"正在编辑的行被删"的情况:
    // cancelEdit 可能已经移除了这条空草稿,不能跟着再 splice 一次。
    if (editing.value === index) {
        editing.value = null
        rows.value.splice(index, 1)
        return
    }
    // 删掉前面的行会让编辑行下标前移,否则输入框会挂到另一条规则上。
    if (editing.value !== null && editing.value > index) editing.value -= 1
    rows.value.splice(index, 1)
}

async function testRow(index: number) {
    const row = rows.value[index]
    if (!row?.status) return
    testing.value = index
    message.value = ''
    try {
        const result = await testForward(row.status.listen_port)
        ok.value = result.ok
        message.value = result.ok
            ? `${nameOf(row)}: ${t('forwards.testOK')} · ${result.latency_ms} ms`
            : `${nameOf(row)}: ${t('forwards.testFail')} · ${result.error || row.status.listen_port}`
    } catch (err) {
        ok.value = false
        message.value = err instanceof Error ? err.message : t('forwards.testFail')
    } finally {
        testing.value = null
    }
}

function fail(text: string) {
    ok.value = false
    message.value = text
}

async function save() {
    if (saving.value) return
    if (!commitPendingEdit()) return
    message.value = ''

    const specs: ForwardSpec[] = []
    const seen = new Set<number>()
    for (const row of rows.value) {
        const name = row.name.trim()
        const listenText = String(row.listen).trim()
        const targetText = String(row.target).trim()
        if (!name && !listenText && !targetText) continue
        const listen = parsePort(listenText)
        const target = parsePort(targetText)
        if (listen === null || target === null) {
            fail(t('forwards.invalidPort'))
            return
        }
        if (seen.has(listen)) {
            fail(t('forwards.duplicatePort'))
            return
        }
        seen.add(listen)
        specs.push({ name: name || undefined, listen_port: listen, target_port: target })
    }

    saving.value = true
    try {
        const info = await setForwards(specs)
        applyInfo(info.forwards, info.listen_address, info.target_address)
        const failed = info.forwards.filter((f) => !f.active).length
        ok.value = failed === 0
        message.value = failed === 0 ? t('forwards.saved') : t('forwards.savedWithFailures')
    } catch (err) {
        fail(err instanceof Error ? err.message : t('forwards.saveFailed'))
    } finally {
        saving.value = false
    }
}
</script>

<style scoped>
/* 遮罩/定位/宽度/断点/动画都在 SideDrawer;这里只有抽屉内部的内容样式。 */

/* ── 头部:只有标题与关闭(抽屉规范) ── */
.forwards-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 11px 16px;
    border-bottom: 1px solid var(--border-dialog);
}

.forwards-title {
    font-size: 14px;
    font-weight: 600;
    line-height: 1.4;
    color: var(--fg-bright);
}

.text-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 4px;
    /* 与行操作图标同高(24px),编辑行的两条按钮和上下行按钮才能对齐 */
    height: 24px;
    padding: 0 8px;
    background: none;
    border: 1px solid var(--border-btn);
    border-radius: var(--radius-md);
    color: var(--fg-2);
    font-family: inherit;
    font-size: var(--font-size-xs);
    line-height: 1;
    white-space: nowrap;
    cursor: pointer;
    transition: background var(--transition-fast) linear,
        border-color var(--transition-fast) linear,
        color var(--transition-fast) linear;
}

.text-btn:hover {
    background: var(--hover-toolbar);
    color: var(--fg-bright);
}

.text-btn:focus-visible {
    outline: 1px solid var(--accent);
    outline-offset: 1px;
}

/* 确定:编辑行里唯一的主操作。实心 accent 让它和"取消"及右侧图标按钮
   一眼可分;悬停时整体加深而不是只换文字颜色。 */
.text-btn.primary {
    background: var(--accent);
    border-color: var(--accent);
    color: var(--fg-on-accent);
    font-weight: 600;
}

.text-btn.primary:hover {
    background: var(--accent-hover);
    border-color: var(--accent-hover);
    color: var(--fg-on-accent);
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

/* ── 工具栏 ── */
.toolbar {
    display: flex;
    flex-direction: column;
    align-items: stretch;
    gap: 8px;
    padding: 10px 16px;
    border-bottom: 1px solid var(--border-dialog);
}

.toolbar-row {
    display: flex;
    align-items: center;
    gap: 8px;
}

/* 列表上下文:监听地址(通配地址时补真实目标)+ 复制;不是操作区,只是表格的注脚 */
.list-meta {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
}

.meta-label {
    font-size: var(--font-size-xs);
    line-height: 1.4;
    color: var(--fg-3);
    white-space: nowrap;
}

.meta-addr {
    font-family: var(--font-mono);
    font-size: var(--font-size-xs);
    color: var(--fg-2);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
}

.meta-arrow {
    font-size: var(--font-size-xs);
    color: var(--fg-3);
}

.meta-copy {
    margin-left: auto;
}

.search-box {
    flex: 1 1 220px;
    display: flex;
    align-items: center;
    gap: 6px;
    height: 28px;
    padding: 0 8px;
    background: var(--bg-input);
    border: 1px solid var(--border-input);
    border-radius: var(--radius-md);
    color: var(--fg-3);
}

.search-box:focus-within {
    border-color: var(--accent);
}

.search-box input {
    flex: 1;
    min-width: 0;
    height: 100%;
    background: none;
    border: none;
    outline: none;
    color: var(--fg);
    font-family: inherit;
    font-size: var(--font-size-sm);
}

.search-box input::placeholder {
    color: var(--fg-placeholder);
}

.filter {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: var(--font-size-xs);
    color: var(--fg-3);
    white-space: nowrap;
}

.filter select {
    height: 28px;
    padding: 0 6px;
    background: var(--bg-input);
    border: 1px solid var(--border-input);
    border-radius: var(--radius-md);
    color: var(--fg);
    font-family: inherit;
    font-size: var(--font-size-sm);
}

/* ── 表格 ── */
.table-wrap {
    flex: 1 1 auto;
    min-height: 0;
    overflow: auto;
}

.forwards-table {
    width: 100%;
    border-collapse: collapse;
    font-size: var(--font-size-sm);
}

.forwards-table th {
    position: sticky;
    top: 0;
    z-index: 1;
    padding: 6px 8px;
    background: var(--bg-dialog);
    border-bottom: 1px solid var(--border-dialog);
    color: var(--fg-3);
    font-size: var(--font-size-xs);
    font-weight: 500;
    text-align: left;
    white-space: nowrap;
}

.forwards-table td {
    padding: 6px 8px;
    border-bottom: 1px solid var(--border-dialog);
    color: var(--fg);
    vertical-align: middle;
    white-space: nowrap;
}

.forwards-table tbody tr:hover td {
    background: var(--bg-list-hover);
}

.col-status {
    width: 34px;
    padding-left: 12px !important;
}

.col-actions {
    width: 132px;
    text-align: right !important;
}

/* 名称列吃掉剩余宽度;端口列按内容收紧并右对齐,`19081 → 19081` 贴近操作列。 */
.col-name {
    width: 100%;
    min-width: 120px;
}

.col-port {
    white-space: nowrap;
    text-align: right !important;
    padding-right: 12px !important;
}

.state-dot {
    display: inline-block;
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: var(--fg-3);
}

.state-dot.active {
    background: var(--dot-running);
}

.state-dot.failed {
    background: var(--error);
}

.row-name {
    color: var(--fg-bright);
}

.muted {
    color: var(--fg-3);
}

.risk-flag {
    display: inline-block;
    margin-left: 5px;
    padding: 0 4px;
    border-radius: var(--radius-sm);
    background: var(--warning);
    color: #1f1f1f;
    font-size: 10px;
    font-weight: 700;
    line-height: 14px;
    vertical-align: 1px;
    cursor: help;
}

.mono {
    font-family: var(--font-mono);
    font-size: var(--font-size-xs);
}

.arrow {
    margin: 0 6px;
    color: var(--fg-3);
    font-size: var(--font-size-sm);
}

/* ── 行操作按钮 ── */
.row-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 24px;
    height: 24px;
    padding: 0;
    background: none;
    border: none;
    border-radius: var(--radius-sm);
    color: var(--fg-2);
    cursor: pointer;
    text-decoration: none;
    vertical-align: middle;
}

.row-btn:hover {
    background: var(--hover-toolbar);
    color: var(--fg-bright);
}

.row-btn:disabled {
    color: var(--fg-disabled);
    cursor: default;
    background: none;
}

.row-btn.danger:hover {
    color: var(--error);
}

.spin {
    animation: forwards-spin 0.9s linear infinite;
}

@keyframes forwards-spin {
    to {
        transform: rotate(360deg);
    }
}

/* ── 行内编辑 ── */
.edit-actions {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: 6px;
}

.edit-row td {
    background: var(--bg-list-hover);
}

.field {
    height: 26px;
    padding: 0 6px;
    background: var(--bg-input);
    border: 1px solid var(--border-input);
    border-radius: var(--radius-md);
    color: var(--fg);
    font-family: inherit;
    font-size: var(--font-size-sm);
    line-height: 1.4;
    appearance: textfield;
    -moz-appearance: textfield;
}

.field:focus {
    outline: none;
    border-color: var(--accent);
}

.field::placeholder {
    color: var(--fg-placeholder);
}

.field::-webkit-outer-spin-button,
.field::-webkit-inner-spin-button {
    -webkit-appearance: none;
    margin: 0;
}

.field-name {
    width: 100%;
    min-width: 100px;
}

.field-port {
    width: 68px;
}

/* ── 空态 ── */
.empty-cell {
    padding: 34px 16px !important;
    text-align: center;
    white-space: normal !important;
}

.empty-title {
    color: var(--fg-2);
    font-size: var(--font-size-md);
    line-height: 1.5;
}

.empty-hint {
    margin-top: 4px;
    color: var(--fg-3);
    font-size: var(--font-size-sm);
    line-height: 1.5;
}

.footer-msg {
    flex: 1;
    min-width: 0;
    font-size: var(--font-size-sm);
    line-height: 1.4;
    color: var(--fg-3);
    overflow-wrap: anywhere;
}

.footer-msg.ok {
    color: var(--net-good);
}

.footer-msg.err {
    color: var(--net-bad);
}

.dirty {
    color: var(--warning);
    font-size: var(--font-size-xs);
    white-space: nowrap;
}

/* ── 触控尺寸(平板/手机):行内按钮与输入框放大到触控目标尺寸 ── */
@media (pointer: coarse) {
    .forwards-close {
        display: inline-flex;
        align-items: center;
        justify-content: center;
        min-width: var(--tap-min);
        min-height: var(--tap-min);
        padding: 0;
    }

    .row-btn {
        width: var(--tap-min);
        height: var(--tap-min);
    }

    .text-btn {
        height: var(--tap-min);
        padding: 0 12px;
        font-size: var(--font-size-sm);
    }

    .field {
        height: var(--tap-min);
    }

    .search-box {
        height: var(--tap-min);
    }

    .filter select {
        height: var(--tap-min);
    }

    .toolbar-row > .primary-btn {
        height: var(--tap-min);
        padding: 0 12px;
    }

    .col-actions {
        width: auto;
    }
}

/* ── 窄屏(≤640px):4 列表格改成每规则一张竖排卡片 ──
   名称行(name + 状态点)/ 监听→目标行 / 操作行;编辑态同样竖排,
   两个端口输入框并排铺满一行。 */
@media (max-width: 640px) {
    .forwards-header {
        padding: 8px 12px;
    }

    .forwards-close {
        display: inline-flex;
        align-items: center;
        justify-content: center;
        min-width: var(--tap-min);
        min-height: var(--tap-min);
        padding: 0;
    }

    .toolbar {
        padding: 10px 12px;
    }

    .toolbar-row {
        flex-direction: column;
        align-items: stretch;
    }

    .search-box {
        flex: 1 1 auto;
        height: var(--tap-min);
    }

    .filter {
        width: 100%;
        min-width: 0;
    }

    .filter select {
        flex: 1 1 auto;
        min-width: 0;
        height: var(--tap-min);
    }

    .toolbar-row > .primary-btn {
        width: 100%;
        height: var(--tap-min);
        padding: 0 12px;
    }

    .list-meta {
        flex-wrap: wrap;
        row-gap: 4px;
    }

    .meta-addr {
        white-space: normal;
        overflow-wrap: anywhere;
    }

    .table-wrap {
        padding: 10px 12px;
    }

    .forwards-table {
        display: block;
    }

    .forwards-table thead {
        display: none;
    }

    .forwards-table tbody {
        display: block;
    }

    .forwards-table tr {
        display: grid;
        grid-template-columns: minmax(0, 1fr) auto;
        grid-template-areas:
            'name status'
            'port port'
            'actions actions';
        align-items: start;
        gap: 6px 8px;
        margin: 0 0 10px;
        padding: 10px 12px;
        background: var(--bg-dialog);
        border: 1px solid var(--border-dialog);
        border-radius: var(--radius-md);
    }

    .forwards-table td {
        display: block;
        padding: 0 !important;
        border: none;
        white-space: normal;
    }

    .forwards-table tbody tr:hover td {
        background: transparent;
    }

    .forwards-table tbody tr:hover {
        background: var(--bg-list-hover);
    }

    .edit-row td {
        background: transparent;
    }

    .col-status {
        grid-area: status;
        width: auto;
        justify-self: end;
        padding-top: 4px !important;
    }

    .col-name {
        grid-area: name;
        width: auto;
        min-width: 0;
        overflow-wrap: anywhere;
    }

    .col-port {
        grid-area: port;
        text-align: left !important;
        white-space: normal;
        padding-right: 0 !important;
    }

    .col-actions {
        grid-area: actions;
        width: auto;
        display: flex;
        align-items: center;
        gap: 8px;
        flex-wrap: wrap;
        text-align: left !important;
    }

    .row-btn {
        width: var(--tap-min);
        height: var(--tap-min);
    }

    .text-btn {
        height: var(--tap-min);
        padding: 0 12px;
        font-size: var(--font-size-sm);
    }

    .field {
        height: var(--tap-min);
    }

    .field-name {
        min-width: 0;
    }

    .edit-row .col-port {
        display: flex;
        align-items: center;
        gap: 6px;
    }

    .edit-row .field-port {
        flex: 1 1 0;
        width: auto;
        min-width: 0;
    }

    .edit-actions {
        width: 100%;
    }

    .edit-actions .text-btn {
        flex: 1 1 0;
    }

    .empty-cell {
        grid-column: 1 / -1;
        padding: 24px 8px !important;
    }
}
</style>
