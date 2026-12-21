// 轻量国际化:偏好为 zh / en / system(默认,跟随系统/浏览器语言),
// 持久化在 localStorage("gotty.lang"),设置弹窗内可手动切换。
// 不引入 vue-i18n 依赖:一个 reactive lang ref + 字典即可满足界面文案。
//
// 与 utils/theme.ts 是同一套结构(pref → resolve → 写 DOM → 广播 → 跟随系统变化),
// 两者的差别只在信号源:语言是 navigator.language / languagechange,
// 主题是 matchMedia('(prefers-color-scheme)')。改一边时另一边通常也要改。
import { ref } from 'vue'
import { logger } from './logger'

// Lang:实际生效的语言,只有两种(供 t() 与 <html lang> 使用)。
export type Lang = 'zh' | 'en'
// LangPref:用户在设置里的选择,比 Lang 多一个"跟随系统"。
export type LangPref = Lang | 'system'

const LANG_KEY = 'gotty.lang'
const LANG_EVENT = 'gotty:lang'
// 默认跟随系统:没存过偏好的用户(首次访问/清空 localStorage)按系统语言走。
const DEFAULT_PREF: LangPref = 'system'
const LANG_PREFS: readonly string[] = ['zh', 'en', 'system']

const messages: Record<Lang, Record<string, string>> = {
    zh: {
        'tab.new': '新建会话',
        'tab.destroy': '销毁会话',
        'tab.dragHint': '拖拽调整顺序',
        'tab.lock': '锁定会话(禁止空闲淘汰)',
        'tab.unlock': '解锁会话(允许空闲淘汰)',
        'tab.locked': '已锁定,不会被空闲淘汰',
        'tab.latency': '连接的往返延迟(RTT),点击查看网络详情;与当前页签无关',
        'tab.moveLeft': '← 左移',
        'tab.moveRight': '右移 →',
        'tab.menuLabel': '页签操作',
        'settings.fontSize': '终端字号',
        'keybar.label': '终端输入按键',
        'keybar.esc': 'Esc 键',
        'keybar.tab': 'Tab 键',
        'keybar.ctrl': 'Ctrl 粘滞键:点亮后作用于下一个输入',
        'keybar.alt': 'Alt 粘滞键:点亮后作用于下一个输入',
        'keybar.left': '左方向键',
        'keybar.up': '上方向键',
        'keybar.down': '下方向键',
        'keybar.right': '右方向键',
        'keybar.copy': '复制选区',
        'keybar.copied': '已复制',
        'keybar.copyFailed': '复制失败',
        'keybar.paste': '粘贴',
        'keybar.pasteTitle': '粘贴到终端',
        'keybar.pasteHint': '长按下面的输入框选择“粘贴”,或直接输入文本后点“插入”。',
        'keybar.pastePlaceholder': '在此粘贴或输入文本…',
        'keybar.insert': '插入',
        'link.copied': '已复制链接',
        'link.copyFailed': '复制链接失败',
        'net.title': '网络信息',
        'net.connected': '已连接',
        'net.disconnected': '未连接',
        'net.latency': '延迟',
        'net.jitter': '抖动',
        'net.upSpeed': '上行速度',
        'net.downSpeed': '下行速度',
        'net.upTraffic': '上行流量',
        'net.downTraffic': '下行流量',
        'net.hint': '统计本页与服务端之间的 WebSocket 连接:流量只含应用层字节(不含 TCP/IP 头),速度取最近约 2 秒,抖动为相邻 RTT 差值的平均。',
        'settings.open': '打开设置',
        'settings.close': '关闭',
        'settings.title': '设置',
        'settings.theme': '主题',
        'settings.system': '跟随系统',
        'settings.dark': '深色',
        'settings.light': '浅色',
        'settings.language': '语言',
        'settings.pageTitle': '页面标题',
        'settings.pageTitlePlaceholder': '浏览器标签页标题,留空恢复默认',
        'settings.confirm': '确定',
        'settings.cancel': '取消',
        'settings.saveFailed': '保存失败',
        'forwards.open': '端口映射',
        'forwards.title': '端口映射',
        'forwards.close': '关闭',
        'forwards.listen': '监听地址',
        'forwards.target': '目标地址',
        'forwards.targetHost': '目标',
        'forwards.listenPort': '监听端口',
        'forwards.targetPort': '目标端口',
        'forwards.add': '添加映射',
        'forwards.remove': '删除映射',
        'forwards.openLink': '在浏览器打开',
        'forwards.active': '正常',
        'forwards.failed': '失败',
        'forwards.connections': '个连接',
        'forwards.invalidPort': '端口必须是 1–65535 的整数',
        'forwards.duplicatePort': '监听端口不能重复',
        'forwards.savedWithFailures': '已保存,但部分映射未生效',
        'forwards.deleteWarning': '删除映射会中断该端口上的连接;保存后立即生效。',
        'forwards.save': '保存',
        'forwards.saved': '已保存',
        'forwards.saveFailed': '保存失败',
        'forwards.dialogTitle': '端口映射管理',
        'forwards.listenAddr': '监听地址',
        'forwards.copy': '复制',
        'forwards.copied': '已复制',
        'forwards.copyFailed': '复制失败，请手动选择',
        'forwards.riskTip': '监听特权端口（<1024）或映射到敏感服务（SSH 22、RDP 3389 等）',
        'forwards.search': '搜索规则名、IP 或端口…',
        'forwards.filterStatus': '状态',
        'forwards.filterAll': '全部',
        'forwards.new': '新建映射规则',
        'forwards.colStatus': '状态',
        'forwards.colName': '规则名称',
        'forwards.colPort': '外部入口 → 内网端口',
        'forwards.colActions': '操作',
        'forwards.unnamed': '未命名规则',
        'forwards.namePlaceholder': '规则名称（可选）',
        'forwards.test': '测试目标端口',
        'forwards.testing': '测试中…',
        'forwards.testOK': '可达',
        'forwards.testFail': '不可达',
        'forwards.edit': '编辑',
        'forwards.delete': '删除',
        'forwards.confirm': '确定',
        'forwards.cancel': '取消',
        'forwards.connectionsShort': '连接',
        'forwards.dirty': '有未保存的更改',
        'forwards.empty': '还没有映射规则',
        'forwards.emptyHint': '点击"新建映射规则"添加一条，保存后立即生效。',
        'forwards.noMatches': '没有匹配的规则',
        'empty.title': '创建终端会话',
        'empty.hint': '点击新建一个终端',
        'empty.loading': '正在连接…',
        'dialog.gone': '会话已销毁',
        'dialog.lost': '连接已断开',
        'dialog.goneMsg': '该会话已被销毁或不存在',
        'dialog.unreachable': '无法连接服务端,正在自动重试…',
        'dialog.reconnect': '重新连接',
        'dialog.close': '关闭',
        'share.open': '分享会话',
        'share.title': '分享终端',
        'share.hint': '任何拿到链接的人都能实时只读观看这个终端。画面可能包含密钥或日志，请只发给信任的人。',
        'share.linkLabel': '只读观看链接',
        'share.copy': '复制链接',
        'share.copied': '已复制',
        'share.copyFailed': '复制失败，请手动选择链接复制',
        'share.note': '只读：对方不能操作终端，只能看到终端画面（含正常的输入回显）；可以多人同时观看。',
        'watch.badge': '只读观看',
        'watch.live': '正在观看',
        'watch.connecting': '连接中…',
        'watch.reconnecting': '正在重连…',
        'watch.ended': '会话已结束',
        'watch.endedMsg': '终端会话已结束或已被销毁。',
        'watch.invalid': '链接无效',
        'watch.invalidMsg': '会话不存在。请确认链接完整，或让对方重新分享。',
        'watch.openOwn': '打开我的终端',
        'watch.copyLink': '复制链接',
        'watch.size': '终端尺寸',
        'image.uploading': '正在粘贴图片…',
        'image.pasted': '图片路径已粘贴',
        'image.tooMany': '一次最多粘贴 32 张图片',
        'image.tooLarge': '图片总大小不能超过 20 MB',
        'image.notFound': '会话已结束，无法粘贴图片',
        'image.forbidden': '服务端未开启写入权限，无法粘贴图片',
        'image.failed': '图片粘贴失败',
    },
    en: {
        'tab.new': 'New session',
        'tab.destroy': 'Destroy session',
        'tab.dragHint': 'Drag to reorder',
        'tab.lock': 'Lock session (keep alive when idle)',
        'tab.unlock': 'Unlock session (allow idle cleanup)',
        'tab.locked': 'Locked: exempt from idle eviction',
        'tab.latency': 'Connection round-trip latency (RTT); click for network details. Independent of the active tab',
        'tab.moveLeft': '← Move left',
        'tab.moveRight': 'Move right →',
        'tab.menuLabel': 'Tab actions',
        'settings.fontSize': 'Terminal font size',
        'keybar.label': 'Terminal input keys',
        'keybar.esc': 'Esc key',
        'keybar.tab': 'Tab key',
        'keybar.ctrl': 'Ctrl (sticky: applies to the next input)',
        'keybar.alt': 'Alt (sticky: applies to the next input)',
        'keybar.left': 'Left arrow',
        'keybar.up': 'Up arrow',
        'keybar.down': 'Down arrow',
        'keybar.right': 'Right arrow',
        'keybar.copy': 'Copy selection',
        'keybar.copied': 'Copied',
        'keybar.copyFailed': 'Copy failed',
        'keybar.paste': 'Paste',
        'keybar.pasteTitle': 'Paste into terminal',
        'keybar.pasteHint': 'Long-press the box below and choose Paste, or type text and tap Insert.',
        'keybar.pastePlaceholder': 'Paste or type text here…',
        'keybar.insert': 'Insert',
        'link.copied': 'Link copied',
        'link.copyFailed': 'Failed to copy link',
        'net.title': 'Network',
        'net.connected': 'Connected',
        'net.disconnected': 'Disconnected',
        'net.latency': 'Latency',
        'net.jitter': 'Jitter',
        'net.upSpeed': 'Upload',
        'net.downSpeed': 'Download',
        'net.upTraffic': 'Uploaded',
        'net.downTraffic': 'Downloaded',
        'net.hint': 'Stats cover this page\'s WebSocket connection: traffic counts application bytes only (no TCP/IP headers), speed is averaged over the last ~2s, and jitter is the mean absolute RTT delta.',
        'settings.open': 'Open settings',
        'settings.close': 'Close',
        'settings.title': 'Settings',
        'settings.theme': 'Theme',
        'settings.system': 'System',
        'settings.dark': 'Dark',
        'settings.light': 'Light',
        'settings.language': 'Language',
        'settings.pageTitle': 'Page title',
        'settings.pageTitlePlaceholder': 'Browser tab title; empty restores default',
        'settings.confirm': 'OK',
        'settings.cancel': 'Cancel',
        'settings.saveFailed': 'Failed to save',
        'forwards.open': 'Port forwarding',
        'forwards.title': 'Port forwarding',
        'forwards.close': 'Close',
        'forwards.listen': 'Listen',
        'forwards.target': 'Target',
        'forwards.targetHost': 'Target',
        'forwards.listenPort': 'Listen port',
        'forwards.targetPort': 'Target port',
        'forwards.add': 'Add mapping',
        'forwards.remove': 'Remove mapping',
        'forwards.openLink': 'Open in browser',
        'forwards.active': 'Active',
        'forwards.failed': 'Failed',
        'forwards.connections': 'conn(s)',
        'forwards.invalidPort': 'Port must be an integer between 1 and 65535',
        'forwards.duplicatePort': 'Listen ports must be unique',
        'forwards.savedWithFailures': 'Saved, but some mappings are inactive',
        'forwards.deleteWarning': 'Removing a mapping drops its connections; saving applies immediately.',
        'forwards.save': 'Save',
        'forwards.saved': 'Saved',
        'forwards.saveFailed': 'Failed to save',
        'forwards.dialogTitle': 'Port forwarding',
        'forwards.listenAddr': 'Listen address',
        'forwards.copy': 'Copy',
        'forwards.copied': 'Copied',
        'forwards.copyFailed': 'Copy failed; select the text and copy it manually',
        'forwards.riskTip': 'Listening on a privileged port (<1024) or mapping a sensitive service (SSH 22, RDP 3389, …)',
        'forwards.search': 'Search name, IP or port…',
        'forwards.filterStatus': 'Status',
        'forwards.filterAll': 'All',
        'forwards.new': 'New mapping',
        'forwards.colStatus': 'Status',
        'forwards.colName': 'Rule name',
        'forwards.colPort': 'External → internal port',
        'forwards.colActions': 'Actions',
        'forwards.unnamed': 'Unnamed rule',
        'forwards.namePlaceholder': 'Rule name (optional)',
        'forwards.test': 'Test target port',
        'forwards.testing': 'Testing…',
        'forwards.testOK': 'Reachable',
        'forwards.testFail': 'Unreachable',
        'forwards.edit': 'Edit',
        'forwards.delete': 'Delete',
        'forwards.confirm': 'Apply',
        'forwards.cancel': 'Cancel',
        'forwards.connectionsShort': 'conn',
        'forwards.dirty': 'Unsaved changes',
        'forwards.empty': 'No mappings yet',
        'forwards.emptyHint': 'Click "New mapping" to add one; saving applies it immediately.',
        'forwards.noMatches': 'No matching rules',
        'empty.title': 'Create terminal session',
        'empty.hint': 'Click to open a new terminal',
        'empty.loading': 'Connecting…',
        'dialog.gone': 'Session closed',
        'dialog.lost': 'Connection lost',
        'dialog.goneMsg': 'This session has been destroyed or does not exist',
        'dialog.unreachable': 'Cannot reach the server, retrying automatically…',
        'dialog.reconnect': 'Reconnect',
        'dialog.close': 'Close',
        'share.open': 'Share session',
        'share.title': 'Share terminal',
        'share.hint': 'Anyone with the link can watch this terminal live in read-only mode. The screen may contain secrets or logs; share it only with people you trust.',
        'share.linkLabel': 'Read-only watch link',
        'share.copy': 'Copy link',
        'share.copied': 'Copied',
        'share.copyFailed': 'Copy failed; select the link and copy it manually',
        'share.note': 'Read-only: the viewer cannot type into the terminal and only sees what the terminal displays (including the normal echo of your input); several people can watch at once.',
        'watch.badge': 'Read-only',
        'watch.live': 'Watching',
        'watch.connecting': 'Connecting…',
        'watch.reconnecting': 'Reconnecting…',
        'watch.ended': 'Session ended',
        'watch.endedMsg': 'This terminal session has ended or was destroyed.',
        'watch.invalid': 'Invalid link',
        'watch.invalidMsg': 'This session does not exist. Check the link or ask the owner to share it again.',
        'watch.openOwn': 'Open my terminal',
        'watch.copyLink': 'Copy link',
        'watch.size': 'Terminal size',
        'image.uploading': 'Pasting image…',
        'image.pasted': 'Image path pasted',
        'image.tooMany': 'At most 32 images can be pasted at once',
        'image.tooLarge': 'Images cannot exceed 20 MB in total',
        'image.notFound': 'This session has ended; image cannot be pasted',
        'image.forbidden': 'Write access is disabled on the server',
        'image.failed': 'Unable to paste image',
    },
}

// systemLang 读系统/浏览器语言。
//
// 网页**无法**直接读操作系统 locale,`navigator.language` 是唯一可用的信号:
// 它默认等于操作系统语言,但用户可以在浏览器里单独改(那种情况下跟随的是浏览器设置,
// 不是 OS —— 这是 Web 的固有限制,不是本实现的取舍)。
// 取 languages[0](首选语言)而不是 language,语义相同但对多语言偏好的浏览器更明确。
//
// 字典只有 zh / en 两套,所以这里做的是"是不是中文":`zh*`(zh-CN/zh-TW/zh-Hans…)
// 一律归 zh,其余(ja/de/fr…)一律归 en。加第三种语言时这里要跟着改。
export function systemLang(): Lang {
    try {
        const preferred = navigator.languages?.[0] || navigator.language || ''
        return preferred.toLowerCase().startsWith('zh') ? 'zh' : 'en'
    } catch {
        // 极老环境没有 navigator.languages:与旧版 detectLang 一致,兜底 en
        return 'en'
    }
}

// resolveLang 把用户偏好解析成实际生效的语言。
export function resolveLang(pref: LangPref): Lang {
    return pref === 'system' ? systemLang() : pref
}

// currentLangPref 读取持久化偏好。
// 兼容旧版本:那时存的是**已解析**的 'zh'/'en',现在按"显式偏好"读 ——
// 用户当时手点过切换,继续固定在他选的语言才是他想要的,所以不需要迁移。
export function currentLangPref(): LangPref {
    try {
        const v = localStorage.getItem(LANG_KEY)
        if (v !== null && LANG_PREFS.includes(v)) return v as LangPref
    } catch {
        // localStorage 不可用时静默降级
    }
    return DEFAULT_PREF
}

// lang 为全局响应式状态:切换后所有使用 t() 的模板自动重渲染。
// 注意它存的是**解析后**的语言,不是偏好 —— "跟随系统"的偏好存在 localStorage 里。
export const lang = ref<Lang>(resolveLang(currentLangPref()))

// 初始化同步 <html lang>(供字体选择、拼写检查、无障碍朗读使用)。
document.documentElement.lang = lang.value

// t 返回当前语言文案;未知 key 原样返回(便于发现遗漏)。
export function t(key: string): string {
    return messages[lang.value][key] ?? key
}

// applyLang 应用偏好:解析成 zh/en 写 lang ref 与 <html lang>,再持久化**偏好本身**。
// 持久化偏好而不是解析结果,是"跟随系统"能跨刷新存活的关键 —— 存结果的话,
// 刷新后读到的就是 'zh',再也回不到跟随状态了。
// 顺序与 applyTheme 一致:先写状态,订阅者读到的才是新值。
export function applyLang(pref: LangPref = currentLangPref()): Lang {
    const resolved = resolveLang(pref)
    lang.value = resolved
    document.documentElement.lang = resolved
    try {
        localStorage.setItem(LANG_KEY, pref)
    } catch {
        // localStorage 不可用时静默降级
    }
    logger.info('i18n', 'applied pref=%s lang=%s', pref, resolved)
    return resolved
}

// notifyLangChange 广播语言变化(与 notifyThemeChange 同构,便于调用方统一处理)。
export function notifyLangChange(resolved: Lang) {
    window.dispatchEvent(new CustomEvent<Lang>(LANG_EVENT, { detail: resolved }))
}

// onLangChange 订阅语言变化,返回退订函数。
export function onLangChange(cb: (lang: Lang) => void): () => void {
    const handler = (e: Event) => cb((e as CustomEvent<Lang>).detail)
    window.addEventListener(LANG_EVENT, handler)
    return () => window.removeEventListener(LANG_EVENT, handler)
}

// watchSystemLang 订阅系统/浏览器语言变化:仅当偏好仍是 system 时重新解析并广播。
// 事件名是 HTML 规范的 window 'languagechange',Chrome/Edge/Firefox/Safari 都支持。
// 它在实际使用中很少触发(用户去改浏览器语言),但补上它,"跟随系统"才是完整的。
export function watchSystemLang() {
    window.addEventListener('languagechange', () => {
        if (currentLangPref() !== 'system') return
        logger.info('i18n', 'system language changed → %s', systemLang())
        notifyLangChange(applyLang('system'))
    })
}
