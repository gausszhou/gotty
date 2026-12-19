// GoTTY 浏览器级 e2e —— 移动端展示与交互(docs/feat/0014-mobile-ui.md)
//
// 前置(与 scripts/e2e/ 其它场景一致):
//   ./build/gotty serve --address 127.0.0.1 --port 8080 --permit-write \
//     --forwards-file .tmp/e2e/forwards.json --session-file .tmp/e2e/sessions.json \
//     --title-file .tmp/e2e/title.json &
//   google-chrome --headless=new --no-sandbox --disable-dev-shm-usage \
//     --remote-debugging-port=9222 --user-data-dir=.tmp/e2e/chrome about:blank &
// 运行:node scripts/e2e/mobile-ui.mjs
//
// 在同一个 CDP 会话里启用 390×844 移动视口 + 触控模拟(断开会清掉 Emulation
// 覆盖,所以不能像旧脚本那样反复连接),断言全部走 DOM / 服务端 screen API,
// 不用目检截图。iOS Safari 的真实软键盘行为无法由 Chrome 模拟,见文档的手工清单。
const APP = process.env.E2E_APP || 'http://127.0.0.1:8080'
const CDP = process.env.E2E_CDP || 'http://127.0.0.1:9222'
const VW = 390
const VH = 844

const sleep = (ms) => new Promise((r) => setTimeout(r, ms))

function newId() {
    return (Date.now().toString(36) + Math.random().toString(36).slice(2)).slice(0, 16).padEnd(16, '0')
}

const targets = await fetch(`${CDP}/json`).then((r) => r.json())
const page = targets.find((t) => t.type === 'page' && t.url.startsWith(APP)) ?? targets.find((t) => t.type === 'page')
if (!page) {
    console.error('no page target; start headless chrome with --remote-debugging-port=' + CDP)
    process.exit(1)
}

const ws = new WebSocket(page.webSocketDebuggerUrl)
let seq = 0
const pending = new Map()
const events = []
ws.onmessage = (e) => {
    const m = JSON.parse(e.data)
    if (m.id && pending.has(m.id)) {
        pending.get(m.id)(m)
        pending.delete(m.id)
    } else if (m.method) {
        events.push(m)
    }
}
await new Promise((res, rej) => {
    ws.onopen = res
    ws.onerror = rej
})
const send = (method, params = {}) =>
    new Promise((res, rej) => {
        const i = ++seq
        pending.set(i, (m) => {
            if (m.error) rej(new Error(`${method}: ${m.error.message}`))
            else res(m.result)
        })
        ws.send(JSON.stringify({ id: i, method, params }))
    })
const evalJS = async (expression) => {
    const r = await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true })
    if (r.exceptionDetails) throw new Error('eval failed: ' + JSON.stringify(r.exceptionDetails).slice(0, 300))
    return r.result?.value
}
const waitFor = async (desc, cond, timeoutMs = 10000) => {
    const end = Date.now() + timeoutMs
    while (Date.now() < end) {
        try {
            const v = await evalJS(cond)
            if (v) return v
        } catch {
            /* navigation in flight */
        }
        await sleep(120)
    }
    throw new Error('timeout waiting: ' + desc)
}

let failed = 0
const check = (ok, msg, detail = '') => {
    console.log(`${ok ? 'PASS' : 'FAIL'}  ${msg}${detail ? ' — ' + detail : ''}`)
    if (!ok) failed++
}

// ── 服务端 API 辅助 ──
async function api(method, path, body) {
    const res = await fetch(`${APP}${path}`, {
        method,
        headers: body ? { 'Content-Type': 'application/json' } : undefined,
        body: body ? JSON.stringify(body) : undefined,
    })
    const text = await res.text()
    try {
        return { status: res.status, data: JSON.parse(text) }
    } catch {
        return { status: res.status, data: text }
    }
}
const createSession = async (req) => {
    const r = await api('POST', '/api/sessions', req)
    if (r.status !== 200 && r.status !== 201) throw new Error('create session failed: ' + JSON.stringify(r))
    return r.data
}
const destroySession = (id) => api('DELETE', `/api/sessions/${id}`)
const screenOf = async (id) => {
    const r = await api('GET', `/api/sessions/${id}/screen?format=json`)
    return r.data
}
const waitScreen = async (id, re, timeoutMs = 8000) => {
    const end = Date.now() + timeoutMs
    let last = null
    while (Date.now() < end) {
        const s = await screenOf(id)
        last = s?.text ?? ''
        if (re.test(last)) return s
        await sleep(120)
    }
    throw new Error(`screen of ${id} did not match ${re}; last=${JSON.stringify(last)}`)
}

// ── 触控辅助(CDP Input.dispatchTouchEvent) ──
const touchPoint = (x, y) => ({ x: Math.round(x), y: Math.round(y), id: 1, radiusX: 2, radiusY: 2, force: 1 })
async function touchStart(x, y) {
    await send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [touchPoint(x, y)] })
}
async function touchMove(x, y) {
    await send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: [touchPoint(x, y)] })
}
async function touchEnd(x, y) {
    await send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] })
}
async function tap(x, y, hold = 40) {
    await touchStart(x, y)
    await sleep(hold)
    await touchEnd(x, y)
    await sleep(120)
}
const center = async (selector) => {
    const box = await evalJS(`(() => {
      const el = document.querySelector(${JSON.stringify(selector)})
      if (!el) return null
      const r = el.getBoundingClientRect()
      return { x: r.left + r.width / 2, y: r.top + r.height / 2, w: r.width, h: r.height }
    })()`)
    if (!box) throw new Error('no element for tap: ' + selector)
    return box
}
async function tapEl(selector) {
    const b = await center(selector)
    await tap(b.x, b.y)
    return b
}
const keyPress = async (key, code, vk, text) => {
    await send('Input.dispatchKeyEvent', {
        type: 'keyDown',
        key,
        code,
        windowsVirtualKeyCode: vk,
        nativeVirtualKeyCode: vk,
        text,
        unmodifiedText: text,
    })
    await send('Input.dispatchKeyEvent', { type: 'keyUp', key, code, windowsVirtualKeyCode: vk, nativeVirtualKeyCode: vk })
    await sleep(120)
}

// ── 清理登记 ──
const createdIds = []
let forwardsBefore = null
let forwardsChanged = false

try {
    // ── 建会话:主会话 A 先打印一行,然后进入逐字节 hex 回显;副会话 C 用来测页签排序 ──
    const A = newId()
    const C = newId()
    const ddScript =
        `printf 'ALPHA BETA GAMMA\\n'; stty -icanon -echo -isig -ixon min 1 time 0; ` +
        `while :; do dd bs=1 count=1 status=none 2>/dev/null | od -An -tx1; done`
    await createSession({ id: A, command: 'sh', args: ['-c', ddScript], width: 80, height: 24 })
    createdIds.push(A)
    await createSession({ id: C, command: 'sh', args: ['-c', 'sleep 300'], width: 80, height: 24 })
    createdIds.push(C)

    // ── 进入移动视口与触控模拟(必须与后续 reload 共用同一 CDP 连接) ──
    await send('Page.enable')
    await send('Runtime.enable')
    await send('Emulation.setDeviceMetricsOverride', {
        width: VW,
        height: VH,
        deviceScaleFactor: 2,
        mobile: true,
        screenWidth: VW,
        screenHeight: VH,
    })
    await send('Emulation.setTouchEmulationEnabled', { enabled: true, maxTouchPoints: 5 })

    // 先在源上写 localStorage:固定语言 zh、清字号偏好、清单含 A/C、tabOrder 固定 A,C
    await send('Page.navigate', { url: APP + '/' })
    await waitFor('origin ready', `location.origin === ${JSON.stringify(APP)} && document.readyState === 'complete'`)
    await evalJS(`(() => {
      localStorage.setItem('gotty.lang', 'zh')
      localStorage.removeItem('gotty.fontSize')
      localStorage.removeItem('gotty.tabOrder')
      localStorage.setItem('gotty.tabOrder', JSON.stringify([${JSON.stringify(A)}, ${JSON.stringify(C)}]))
      localStorage.setItem('gotty.sessions', JSON.stringify([
        { id: ${JSON.stringify(A)}, command: 'sh', args: [], createdAt: Date.now() - 1000, lastSeen: Date.now() },
        { id: ${JSON.stringify(C)}, command: 'sh', args: [], createdAt: Date.now() - 500, lastSeen: Date.now() - 500 },
      ]))
      return true
    })()`)
    await send('Page.reload', { ignoreCache: true })
    await waitFor('app boot', `document.querySelector('.tab-bar') && document.querySelectorAll('.tab').length === 2`)
    await waitFor('terminal mounted', `document.querySelector('.xterm-screen') && document.querySelector('.terminal-pane')`)

    // ── 1. 视口元信息、粗指针、40px 顶栏、页面无横向溢出 ──
    await waitFor('keybar visible', `!!document.querySelector('.keybar')`, 8000)
    const env = await evalJS(`(() => {
      const cs = getComputedStyle(document.documentElement)
      const app = document.querySelector('.app').getBoundingClientRect()
      const bar = document.querySelector('.tab-bar')
      const icon = document.querySelector('.tab-actions .icon-btn').getBoundingClientRect()
      const tabClose = document.querySelector('.tab .tab-close').getBoundingClientRect()
      const net = document.querySelector('.net-status')
      const netText = getComputedStyle(net.querySelector('.net-text')).display
      const netDot = getComputedStyle(net.querySelector('.net-dot')).display
      return {
        coarse: matchMedia('(pointer: coarse)').matches,
        innerW: innerWidth, innerH: innerHeight,
        vvH: visualViewport ? visualViewport.height : null,
        appH: cs.getPropertyValue('--app-h').trim(),
        appBottom: Math.round(app.bottom),
        barH: Math.round(bar.getBoundingClientRect().height),
        iconW: Math.round(icon.width), iconH: Math.round(icon.height),
        tabCloseW: Math.round(tabClose.width), tabCloseH: Math.round(tabClose.height),
        netText, netDot,
        overflow: document.documentElement.scrollWidth - innerWidth,
        bodyOverflow: document.body.scrollWidth - innerWidth,
        meta: document.querySelector('meta[name="viewport"]')?.content || '',
      }
    })()`)
    check(env.coarse, '移动模拟下 pointer: coarse 生效')
    check(env.meta.includes('width=device-width') && env.meta.includes('viewport-fit=cover') && env.meta.includes('interactive-widget=resizes-content'), 'viewport meta 含移动/安全区/键盘声明', env.meta)
    check(env.appH === `${VH}px`, '触控设备写入 --app-h = 可视高度', `${env.appH} vs innerH ${env.innerH}, vvH ${env.vvH}`)
    check(env.barH === 40, '窄屏/粗指针顶栏高度 40px', String(env.barH))
    check(env.iconW >= 40 && env.iconH >= 40, '顶栏图标触控目标 ≥40px', `${env.iconW}x${env.iconH}`)
    check(env.tabCloseW >= 40 && env.tabCloseH >= 40, '页签关闭按钮触控目标 ≥40px', `${env.tabCloseW}x${env.tabCloseH}`)
    check(env.netText === 'none' && env.netDot !== 'none', '延迟文字收为分级色点', `${env.netText}/${env.netDot}`)
    check(env.overflow <= 0 && env.bodyOverflow <= 0, '页面无横向溢出', `doc=${env.overflow} body=${env.bodyOverflow}`)

    // ── 2. 按键栏包含约定按键,桌面(非 coarse)不出现 ──
    const keys = await evalJS(`JSON.stringify([...document.querySelectorAll('.keybar .kb-key')].map(b => ({ cmd: b.dataset.cmd, h: Math.round(b.getBoundingClientRect().height), w: Math.round(b.getBoundingClientRect().width) })))`)
    const parsedKeys = JSON.parse(keys)
    const cmds = parsedKeys.map((k) => k.cmd)
    check(['esc', 'tab', 'ctrl', 'alt', 'left', 'up', 'down', 'right'].every((c) => cmds.includes(c)), '按键栏含 Esc/Tab/Ctrl/Alt/方向键', cmds.join(','))
    check(parsedKeys.every((k) => k.h >= 40 && k.w >= 40), '按键栏按钮触控目标 ≥40px', JSON.stringify(parsedKeys))

    // ── 3. 长按页签 → 菜单 → 右移持久化 ──
    const tabBefore = await evalJS(`JSON.stringify([...document.querySelectorAll('.tab')].map(t => t.dataset.sessionId))`)
    check(tabBefore === JSON.stringify([A, C]), '初始页签顺序按 tabOrder', tabBefore)
    const tabBox = await evalJS(`(() => { const r = document.querySelectorAll('.tab')[0].getBoundingClientRect(); return { x: r.left + r.width / 2 - 8, y: r.top + r.height / 2 } })()`)
    await touchStart(tabBox.x, tabBox.y)
    await sleep(650)
    await touchEnd(tabBox.x, tabBox.y)
    await waitFor('tab menu open', `!!document.querySelector('.tab-menu')`)
    const menu = await evalJS(`(() => {
      const items = [...document.querySelectorAll('.tab-menu-item')]
      return items.map(b => ({ text: b.textContent.trim(), disabled: b.disabled, h: Math.round(b.getBoundingClientRect().height) }))
    })()`)
    check(menu.length === 3 && menu[0].text.includes('左移') && menu[0].disabled && !menu[1].disabled, '长按菜单:左移(禁用)/右移(可用)/销毁', JSON.stringify(menu))
    check(menu.every((m) => m.h >= 44), '页签菜单项触控高度 ≥44px', JSON.stringify(menu.map((m) => m.h)))
    await tapEl('.tab-menu-item[data-menu="right"]')
    await waitFor('tab reordered', `JSON.stringify([...document.querySelectorAll('.tab')].map(t => t.dataset.sessionId)) === ${JSON.stringify(JSON.stringify([C, A]))}`)
    check(await evalJS(`!!document.querySelector('.tab-menu')`) === false, '选择菜单项后菜单关闭')
    check(await evalJS(`localStorage.getItem('gotty.tabOrder')`) === JSON.stringify([C, A]), '页签新顺序写入 localStorage')

    // ── 4. 长按终端选字 → 复制按钮 → 复制 ──
    // 等待 A 的输出出现在镜像屏幕(挂载时终端被 fit 到手机宽度)
    const scr = await waitScreen(A, /ALPHA BETA GAMMA/)
    const cols = scr.cols
    const rows = scr.rows
    check(cols > 20 && rows > 5, '镜像几何跟随手机容器', `${cols}x${rows}`)
    const screenBox = await evalJS(`(() => { const r = document.querySelector('.xterm-screen').getBoundingClientRect(); return { left: r.left, top: r.top, width: r.width, height: r.height } })()`)
    const cellW = screenBox.width / cols
    const cellH = screenBox.height / rows
    const cellCenter = (col, row) => ({ x: screenBox.left + (col + 0.5) * cellW, y: screenBox.top + (row + 0.5) * cellH })
    const from = cellCenter(0, 0)
    const to = cellCenter(9, 0) // "ALPHA BETA"
    await touchStart(from.x, from.y)
    await sleep(650)
    await touchMove(to.x, to.y)
    await sleep(60)
    await touchEnd(to.x, to.y)
    await waitFor('copy button appears', `!!document.querySelector('.keybar [data-cmd="copy"]')`)
    check(true, '长按拖动选出范围后出现复制按钮')
    // 复制并读取剪贴板(授予权限；失败时至少检查复制按钮的已复制态)
    let clipboardOK = false
    try {
        await send('Browser.grantPermissions', {
            origin: APP,
            permissions: ['clipboardReadWrite', 'clipboardSanitizedWrite'],
        })
        clipboardOK = true
    } catch {
        clipboardOK = false
    }
    await tapEl('.keybar [data-cmd="copy"]')
    await sleep(250)
    const copiedState = await evalJS(`document.querySelector('.keybar [data-cmd="copy"]')?.classList.contains('on') === true`)
    check(copiedState, '点复制后按钮进入已复制态')
    if (clipboardOK) {
        const clip = await evalJS(`navigator.clipboard.readText().catch(e => 'ERR:' + e.name)`)
        check(clip === 'ALPHA BETA', '剪贴板内容为选区文本', JSON.stringify(clip))
    } else {
        console.log('SKIP  剪贴板读取校验(浏览器未授予权限)')
    }
    // 点别处取消选区 → 复制按钮消失
    const elsewhere = cellCenter(3, 6)
    await tap(elsewhere.x, elsewhere.y)
    await waitFor('copy button gone', `!document.querySelector('.keybar [data-cmd="copy"]')`)
    check(true, '点击别处取消选区(复制按钮消失)')

    // ── 5. 双击选词 ──
    const word = cellCenter(13, 0) // GAMMA 中间的 M
    await tap(word.x, word.y, 30)
    await sleep(70)
    await tap(word.x, word.y, 30)
    await waitFor('word selected', `!!document.querySelector('.keybar [data-cmd="copy"]')`)
    if (clipboardOK) {
        await tapEl('.keybar [data-cmd="copy"]')
        await sleep(250)
        const clip2 = await evalJS(`navigator.clipboard.readText().catch(e => 'ERR:' + e.name)`)
        check(clip2 === 'GAMMA', '双击选中整词', JSON.stringify(clip2))
    } else {
        check(true, '双击选词出现复制按钮')
    }
    // 清掉选区,恢复空选区状态
    const clearPt = cellCenter(3, 6)
    await tap(clearPt.x, clearPt.y)

    // ── 6. 按键栏发送字节:Esc / Tab / 方向键 / Ctrl 粘滞 / Alt 粘滞 ──
    // 先保证终端聚焦且按键栏可见
    await tapEl('.xterm-screen')
    await waitFor('keybar visible after tap', `!!document.querySelector('.keybar')`)
    await tapEl('.keybar [data-cmd="esc"]')
    await waitScreen(A, /(^|\n)\s*1b(\s|$)/)
    check(true, 'Esc 发送 0x1b')
    await tapEl('.keybar [data-cmd="tab"]')
    await waitScreen(A, /(^|\n)\s*09(\s|$)/)
    check(true, 'Tab 发送 0x09')
    await tapEl('.keybar [data-cmd="up"]')
    await waitScreen(A, /(^|\n)\s*1b\s*\n?\s*5b\s*\n?\s*41(\s|$)/)
    check(true, '↑ 发送 ESC [ A(默认光标模式)')
    // Ctrl 粘滞 + 软键盘 c → 0x03
    await tapEl('.keybar [data-cmd="ctrl"]')
    check(await evalJS(`document.querySelector('.keybar [data-cmd="ctrl"]').classList.contains('on')`), 'Ctrl 粘滞键点亮')
    await keyPress('c', 'KeyC', 67, 'c')
    await waitScreen(A, /(^|\n)\s*03(\s|$)/)
    check(await evalJS(`!document.querySelector('.keybar [data-cmd="ctrl"]').classList.contains('on')`), 'Ctrl 粘滞输入后自动复位')
    // Alt 粘滞 + x → ESC x
    await tapEl('.keybar [data-cmd="alt"]')
    await keyPress('x', 'KeyX', 88, 'x')
    await waitScreen(A, /(^|\n)\s*1b\s*\n?\s*78(\s|$)/)
    check(true, 'Alt 粘滞 + x 发送 ESC x')

    // ── 7. 粘贴兜底:强制 Clipboard API 不可用 → 弹输入框 → 插入 ──
    const stubbed = await evalJS(`(() => {
      try {
        Object.defineProperty(navigator, 'clipboard', {
          configurable: true,
          value: { readText: () => Promise.reject(new DOMException('denied', 'NotAllowedError')) },
        })
        return true
      } catch { return false }
    })()`)
    check(stubbed, '可模拟非安全上下文(禁用 clipboard.readText)')
    await tapEl('.keybar [data-cmd="paste"]')
    await waitFor('paste dialog open', `!!document.querySelector('.paste-dialog')`)
    check(await evalJS(`document.activeElement?.classList.contains('paste-textarea')`), '粘贴弹窗自动聚焦输入框')
    // 焦点陷阱:连续 Tab 不逃出弹窗;Esc 为窗级关闭并把焦点归还终端
    for (const n of [1, 2, 3]) {
        await keyPress('Tab', 'Tab', 9)
        check(await evalJS(`!!document.activeElement?.closest('.paste-dialog')`), `粘贴弹窗 Tab 焦点不逃逸(#${n})`)
    }
    await keyPress('Escape', 'Escape', 27)
    await waitFor('paste dialog closed by esc', `!document.querySelector('.paste-dialog')`)
    check(
        await evalJS(`document.activeElement?.classList.contains('xterm-helper-textarea')`),
        'Esc 关闭粘贴弹窗后焦点归还终端',
    )
    await waitFor('keybar visible after esc', `!!document.querySelector('.keybar')`)
    await tapEl('.keybar [data-cmd="paste"]')
    await waitFor('paste dialog reopen', `!!document.querySelector('.paste-dialog')`)
    await send('Input.insertText', { text: 'hi' })
    await sleep(150)
    check(await evalJS(`!document.querySelector('.paste-dialog .primary-btn').disabled`), '输入文本后插入按钮可用')
    await tapEl('.paste-dialog .primary-btn')
    await waitFor('paste dialog closed', `!document.querySelector('.paste-dialog')`)
    await waitScreen(A, /(^|\n)\s*68\s*(?:\n|$)/)
    await waitScreen(A, /(^|\n)\s*69\s*(?:\n|$)/)
    check(true, '兜底输入框内容粘贴进终端(0x68 0x69)')

    // ── 8. 设置抽屉:字号偏好 16px 立即生效 ──
    const cellBefore = await evalJS(`parseFloat(getComputedStyle(document.documentElement).getPropertyValue('--term-cell-w')) || 0`)
    await tapEl('.tab-actions .icon-btn[title="打开设置"]')
    await waitFor('settings drawer open', `!!document.querySelector('.side-drawer')`)
    await sleep(300) // 等抽屉滑入动画结束(约 200ms),避免量到移动中的坐标
    const settings = await evalJS(`(() => {
      const d = document.querySelector('.side-drawer').getBoundingClientRect()
      const opts = [...document.querySelectorAll('.settings-section')].map(s => s.querySelector('.settings-label')?.textContent.trim())
      const btns = [...document.querySelectorAll('.option-btn')].map(b => ({ text: b.textContent.trim(), h: Math.round(b.getBoundingClientRect().height) }))
      const close = document.querySelector('.settings-close').getBoundingClientRect()
      return { drawerH: Math.round(d.height), labels: opts, btns, closeW: Math.round(close.width), closeH: Math.round(close.height) }
    })()`)
    check(settings.drawerH === VH, '抽屉高度跟随可见视口', `${settings.drawerH} vs ${VH}`)
    check(settings.labels.includes('终端字号'), '设置抽屉新增"终端字号"', JSON.stringify(settings.labels))
    const sizeBtns = settings.btns.filter((b) => /^(12|14|16)px$/.test(b.text))
    check(sizeBtns.length === 3 && sizeBtns.every((b) => b.h >= 40), '字号选项 12/14/16px 且触控高度 ≥40px', JSON.stringify(sizeBtns))
    check(settings.closeW >= 40 && settings.closeH >= 40, '设置抽屉关闭按钮触控区 ≥40px', `${settings.closeW}x${settings.closeH}`)
    await tapEl('.settings-body .settings-section:nth-child(3) .option-btn:nth-child(3)') // 16px
    await tapEl('.drawer-footer .primary-btn')
    await waitFor('settings closed', `!document.querySelector('.side-drawer')`)
    await waitFor('font pref persisted', `localStorage.getItem('gotty.fontSize') === '16'`)
    await sleep(350)
    const fontState = await evalJS(`({ css: getComputedStyle(document.documentElement).getPropertyValue('--term-font-size').trim(), cell: parseFloat(getComputedStyle(document.documentElement).getPropertyValue('--term-cell-w')) || 0 })`)
    check(fontState.css === '16px', '字号偏好写入 --term-font-size', fontState.css)
    check(fontState.cell > cellBefore, '终端字号变化后重新 fit/更新格子宽', `${cellBefore} → ${fontState.cell}`)

    // ── 9. 端口映射抽屉:窄屏表格变卡片 ──
    // 临时 PUT 一条规则(前后恢复),避免空表测不到卡片布局
    forwardsBefore = (await api('GET', '/api/forwards')).data?.forwards ?? []
    const tmpPort = 39481
    const putRes = await api('PUT', '/api/forwards', { forwards: [{ name: '移动端卡片', listen_port: tmpPort, target_port: tmpPort + 1 }] })
    if (putRes.status === 200) forwardsChanged = true
    await tapEl('.tab-actions .icon-btn[title="端口映射"]')
    await waitFor('forwards drawer open', `!!document.querySelector('.side-drawer')`)
    await sleep(300) // 等滑入动画结束
    await waitFor('rule row rendered', `document.querySelectorAll('.forwards-table tbody tr').length >= 1`)
    const cards = await evalJS(`(() => {
      const wrap = document.querySelector('.table-wrap')
      const thead = document.querySelector('.forwards-table thead')
      const row = document.querySelector('.forwards-table tbody tr')
      const tds = [...row.querySelectorAll('td')]
      const btns = [...row.querySelectorAll('.row-btn')].map(b => b.getBoundingClientRect())
      const rowR = row.getBoundingClientRect()
      const wrapR = wrap.getBoundingClientRect()
      return {
        theadDisplay: getComputedStyle(thead).display,
        rowDisplay: getComputedStyle(row).display,
        rowH: Math.round(rowR.height),
        rowWithin: rowR.right <= wrapR.right + 1 && rowR.left >= wrapR.left - 1,
        portCellW: Math.round(row.querySelector('td.col-port').getBoundingClientRect().width),
        rowW: Math.round(rowR.width),
        scrollOverflow: wrap.scrollWidth - wrap.clientWidth,
        btnSizes: btns.map(r => [Math.round(r.width), Math.round(r.height)]),
        tdDisplays: tds.map(td => getComputedStyle(td).display),
        editBtnTitle: row.querySelector('.row-btn[title="编辑"]')?.title || '',
        close: (() => { const r = document.querySelector('.forwards-close').getBoundingClientRect(); return [Math.round(r.width), Math.round(r.height)] })(),
        pageOverflow: document.documentElement.scrollWidth - innerWidth,
        toolbarStacked: (() => {
          const tr = document.querySelector('.toolbar-row')
          const kids = [...tr.children].map(c => c.getBoundingClientRect())
          const trW = tr.getBoundingClientRect().width
          return kids.length === 3 &&
            kids.every((k, i) => i === 0 || k.top >= kids[i - 1].bottom - 1) &&
            kids.every(k => k.width >= trW - 2)
        })(),
      }
    })()`)
    check(cards.theadDisplay === 'none' && cards.rowDisplay === 'grid', '窄屏端口映射表头隐藏、规则行变网格卡片', `${cards.theadDisplay}/${cards.rowDisplay}`)
    check(cards.rowWithin && cards.scrollOverflow <= 1, '卡片不产生横向溢出', JSON.stringify({ within: cards.rowWithin, scroll: cards.scrollOverflow }))
    check(cards.portCellW >= cards.rowW * 0.8, '端口列跨两列铺满卡片(规则命中 .col-port)', `${cards.portCellW}/${cards.rowW}`)
    check(cards.toolbarStacked, '工具栏搜索/筛选/新建逐行纵向堆叠')
    check(cards.btnSizes.length > 0 && cards.btnSizes.every(([w, h]) => w >= 40 && h >= 40), '行操作按钮触控目标 ≥40px', JSON.stringify(cards.btnSizes))
    check(cards.close[0] >= 40 && cards.close[1] >= 40, '端口映射关闭按钮触控区 ≥40px', JSON.stringify(cards.close))
    check(cards.pageOverflow <= 0, '抽屉打开时页面无横向溢出', String(cards.pageOverflow))
    // 进入行内编辑:名称输入框 + 两个端口输入框竖排铺开,字体 16px
    await tapEl('.forwards-table .row-btn[title="编辑"]')
    await waitFor('edit row', `!!document.querySelector('.edit-row')`)
    const editRow = await evalJS(`(() => {
      const row = document.querySelector('.edit-row')
      const name = row.querySelector('.field-name').getBoundingClientRect()
      const ports = [...row.querySelectorAll('.field-port')].map(i => i.getBoundingClientRect())
      const fs = getComputedStyle(row.querySelector('.field-name')).fontSize
      const rowR = row.getBoundingClientRect()
      const inputH = Math.round(row.querySelector('.field-name').getBoundingClientRect().height)
      return {
        nameW: Math.round(name.width),
        portWs: ports.map(r => Math.round(r.width)),
        portSameRow: ports.length === 2 && Math.abs(ports[0].top - ports[1].top) < 1,
        fs,
        inputH,
        fits: name.right <= rowR.right + 1 && ports.every(r => r.right <= rowR.right + 1 && r.left >= rowR.left - 1),
        inCard: Math.abs(rowR.left - (rowR.left)) >= 0,
      }
    })()`)
    check(editRow.fits && editRow.nameW >= 100 && editRow.portWs.every((w) => w >= 100), '编辑态字段竖排且不溢出卡片', JSON.stringify(editRow))
    check(editRow.portSameRow, '编辑态两个端口输入框并排铺满一行', JSON.stringify(editRow.portWs))
    check(editRow.fs === '16px' && editRow.inputH >= 40, '窄屏输入框 16px 且高度 ≥40px', `${editRow.fs}/${editRow.inputH}`)
    // 取消编辑 + 关闭抽屉
    await evalJS(`document.querySelector('.edit-row .text-btn:not(.primary)').click()`)
    await sleep(150)
    await tapEl('.forwards-close')
    await waitFor('forwards drawer closed', `!document.querySelector('.side-drawer')`)

    // ── 10. 旋转重排:切到横屏尺寸,app 高度/顶栏/抽屉跟随,恢复后回到竖屏 ──
    await send('Emulation.setDeviceMetricsOverride', {
        width: VH,
        height: VW,
        deviceScaleFactor: 2,
        mobile: true,
        screenWidth: VH,
        screenHeight: VW,
    })
    await sleep(450)
    const landscape = await evalJS(`(() => {
      const app = document.querySelector('.app').getBoundingClientRect()
      return { appH: Math.round(app.height), appW: Math.round(app.width), barH: Math.round(document.querySelector('.tab-bar').getBoundingClientRect().height), vv: visualViewport ? Math.round(visualViewport.height) : null }
    })()`)
    check(landscape.appH === VW && landscape.appW === VH, '旋转后布局尺寸跟随可视视口', JSON.stringify(landscape))
    check(landscape.barH === 40, '横屏粗指针顶栏仍为 40px', String(landscape.barH))
    await send('Emulation.setDeviceMetricsOverride', {
        width: VW,
        height: VH,
        deviceScaleFactor: 2,
        mobile: true,
        screenWidth: VW,
        screenHeight: VH,
    })
    await sleep(450)
    // 同宽高度骤降(模拟 Android resizes-content 软键盘):data-kb 置位,收起清除
    await send('Emulation.setDeviceMetricsOverride', {
        width: VW,
        height: 520,
        deviceScaleFactor: 2,
        mobile: true,
        screenWidth: VW,
        screenHeight: VH,
    })
    await sleep(450)
    const kbOn = await evalJS(`({ kb: document.documentElement.dataset.kb === '1', appH: Math.round(document.querySelector('.app').getBoundingClientRect().height), vv: Math.round(visualViewport.height) })`)
    check(kbOn.kb && kbOn.appH === 520, '同宽高度骤降判定软键盘打开并置 data-kb', JSON.stringify(kbOn))
    await send('Emulation.setDeviceMetricsOverride', {
        width: VW,
        height: VH,
        deviceScaleFactor: 2,
        mobile: true,
        screenWidth: VW,
        screenHeight: VH,
    })
    await sleep(450)
    const kbOff = await evalJS(`({ kb: document.documentElement.dataset.kb === '1', appH: Math.round(document.querySelector('.app').getBoundingClientRect().height) })`)
    check(!kbOff.kb && kbOff.appH === VH, '高度恢复后清除 data-kb', JSON.stringify(kbOff))

    // ── 11. 只读观看页:窄屏按宽度适配、最小 8px、可双向滚动、不裁剪 ──
    const B = newId()
    const longLine = 'WATCH-' + '0123456789abcdefghijklmnopqrstuvwxyz'.repeat(3)
    await createSession({ id: B, command: 'sh', args: ['-c', `printf '%s\\n' '${longLine}'; sleep 120`], width: 120, height: 40 })
    createdIds.push(B)
    await waitScreen(B, /WATCH-0/)
    // 用 SPA hash 路由进观看页(保留同一 CDP 会话与 Emulation)
    await evalJS(`location.hash = '#/watch/${B}'`)
    await waitFor('watch page live', `document.querySelector('.watch-page') && document.querySelector('.xterm-screen')`, 10000)
    await sleep(500)
    const watch = await evalJS(`(() => {
      const body = document.querySelector('.watch-terminal')
      const screen = document.querySelector('.xterm-screen').getBoundingClientRect()
      const container = document.querySelector('.terminal-container').getBoundingClientRect()
      const badge = document.querySelector('.watch-badge')
      const size = document.querySelector('.watch-size')
      const copyBtn = document.querySelector('.watch-copy').getBoundingClientRect()
      const own = document.querySelector('.watch-btn-link').getBoundingClientRect()
      const cs = getComputedStyle(body)
      return {
        overflowX: cs.overflowX, overflowY: cs.overflowY,
        screenW: Math.round(screen.width), containerW: Math.round(container.width),
        scrollW: body.scrollWidth, clientW: body.clientWidth,
        scrollH: body.scrollHeight, clientH: body.clientHeight,
        badge: getComputedStyle(badge).display, size: getComputedStyle(size).display,
        copy: [Math.round(copyBtn.width), Math.round(copyBtn.height)],
        own: [Math.round(own.width), Math.round(own.height)],
        pageOverflow: document.documentElement.scrollWidth - innerWidth,
        watchRect: body.getBoundingClientRect().toJSON(),
      }
    })()`)
    check(watch.overflowX === 'auto' && watch.overflowY === 'auto', '窄屏观看页容器可双向滚动', `${watch.overflowX}/${watch.overflowY}`)
    check(watch.scrollW > watch.clientW, '120 列画面宽于手机宽度,横向可平移查看(不裁剪)', `${watch.scrollW} > ${watch.clientW}`)
    check(watch.screenW > watch.clientW, '终端栅格保持按宽度适配后的实际宽度', `${watch.screenW} vs ${watch.clientW}`)
    check(watch.badge === 'none' && watch.size === 'none', '窄屏观看条隐藏只读徽标与尺寸', `${watch.badge}/${watch.size}`)
    check(watch.copy[0] >= 40 && watch.copy[1] >= 40, '观看页复制按钮触控目标 ≥40px', JSON.stringify(watch.copy))
    check(watch.own[0] >= 40 && watch.own[1] >= 40, '观看页"打开我的终端"按钮高度 ≥40px', JSON.stringify(watch.own))
    check(watch.pageOverflow <= 0, '观看页无页面级横向溢出', String(watch.pageOverflow))

    // ── 12. 桌面回归:清掉触控模拟后,外观与尺寸保持原样(无按键栏、30px 顶栏、26px 图标) ──
    await send('Emulation.setDeviceMetricsOverride', {
        width: 1280,
        height: 720,
        deviceScaleFactor: 1,
        mobile: false,
    })
    await send('Emulation.setTouchEmulationEnabled', { enabled: false })
    await send('Page.navigate', { url: APP + '/' })
    await waitFor('desktop app boot', `document.querySelector('.tab-bar') && document.querySelector('.terminal-pane')`, 10000)
    await sleep(500)
    const desktop = await evalJS(`(() => {
      const bar = document.querySelector('.tab-bar').getBoundingClientRect()
      const icon = document.querySelector('.tab-actions .icon-btn').getBoundingClientRect()
      return {
        coarse: matchMedia('(pointer: coarse)').matches,
        touch: navigator.maxTouchPoints,
        barH: Math.round(bar.height),
        iconW: Math.round(icon.width),
        keybar: !!document.querySelector('.keybar'),
        netText: getComputedStyle(document.querySelector('.net-status .net-text') || document.querySelector('.net-status')).display,
      }
    })()`)
    check(!desktop.coarse && desktop.touch === 0, '清除触控模拟后不再匹配粗指针', JSON.stringify({ coarse: desktop.coarse, touch: desktop.touch }))
    check(desktop.barH === 30, '桌面上顶栏保持 30px', String(desktop.barH))
    check(desktop.iconW <= 26, '桌面上顶栏图标保持 26px 命中区', String(desktop.iconW))
    check(desktop.keybar === false, '桌面不渲染触控按键栏')
} catch (err) {
    failed++
    console.error('FAIL  e2e aborted: ' + (err?.stack || err))
} finally {
    // ── 清理:恢复端口映射、销毁测试会话 ──
    if (forwardsChanged) {
        try {
            await api('PUT', '/api/forwards', { forwards: forwardsBefore })
        } catch (err) {
            console.error('cleanup forwards failed: ' + err)
        }
    }
    for (const id of createdIds) {
        try {
            await destroySession(id)
        } catch {
            /* ignore */
        }
    }
    ws.close()
}

if (failed > 0) {
    console.error(`\n${failed} check(s) failed`)
    process.exit(1)
}
console.log('\nall mobile-ui checks passed')
