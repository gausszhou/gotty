// GoTTY 浏览器级 e2e —— 退出切换:tab 里执行 exit 后,内容区应自动切到
// "最近一个可用页签"(MRU),而不是停在已退出的终端上、且没有任何页签被选中。
//
// 回归的 bug:exit 后会话从服务端消失,页签会自行从栏里消失(它渲染 status 的
// 存活列表),但 App 的常驻视图与 activeSession 不归 TabBar 管,旧代码不清理,
// 于是内容区停在死终端上、activeSession 指向已退出的会话。
//
// 前置:服务 8080;headless Chrome CDP 9222(--disable-webgl,否则 .xterm-rows
// 不存在,DOM 断言无从读取)。与 scripts/e2e/ 其它场景相同的启动方式:
//   ./build/gotty serve --address 127.0.0.1 --port 8080 &
//   google-chrome --headless=new --no-sandbox --disable-dev-shm-usage \
//     --disable-webgl --remote-debugging-port=9222 \
//     --user-data-dir=.tmp/e2e/chrome --window-size=1280,720 about:blank
// 运行:node scripts/e2e/exit-switch.mjs
//
// 场景:S1 两页签在第二个 exit → 切回第一个;S2 三页签 exit"最早打开但刚切回来"
// 的那个 → 切到最近用过的(MRU,不是相邻页签);S3 继续 exit 到只剩一个;
// S4 最后一个 exit → 空态卡片,无残留 pane。
const APP = process.env.E2E_APP || 'http://127.0.0.1:8080/'
const CDP = process.env.E2E_CDP || 'http://127.0.0.1:9222'

const list = await fetch(`${CDP}/json`).then((r) => r.json())
const page = list.find((t) => t.type === 'page')
if (!page) {
    console.error('no page target')
    process.exit(1)
}
const ws = new WebSocket(page.webSocketDebuggerUrl)
let seq = 0
const pending = new Map()
ws.onmessage = (e) => {
    const m = JSON.parse(e.data)
    if (m.id && pending.has(m.id)) {
        pending.get(m.id)(m)
        pending.delete(m.id)
    }
}
await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej })
const send = (method, params = {}) =>
    new Promise((res, rej) => {
        const i = ++seq
        const guard = setTimeout(() => { pending.delete(i); rej(new Error(`timeout ${method}`)) }, 15000)
        pending.set(i, (m) => { clearTimeout(guard); res(m) })
        ws.send(JSON.stringify({ id: i, method, params }))
    })
const sleep = (ms) => new Promise((r) => setTimeout(r, ms))
const evalJS = async (expression) => {
    const r = await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true })
    if (r.result?.exceptionDetails) throw new Error('eval failed: ' + JSON.stringify(r.result.exceptionDetails).slice(0, 300))
    return r.result?.result?.value
}
const waitFor = async (desc, cond, timeoutMs = 15000) => {
    const end = Date.now() + timeoutMs
    while (Date.now() < end) {
        const v = await evalJS(cond)
        if (v) return v
        await sleep(200)
    }
    throw new Error('timeout waiting: ' + desc)
}

// 这样输入才干净:逐字符 dispatchKeyEvent 会被 xterm 误判(见 screenshot-record.mjs)
async function typeText(text) {
    const ok = await evalJS(`(() => {
        const p = [...document.querySelectorAll('.terminal-pane')].find(el => el.style.display !== 'none');
        const ta = p ? p.querySelector('.xterm-helper-textarea') : null;
        if (ta) ta.focus();
        return !!ta;
    })()`)
    if (!ok) throw new Error('no visible xterm textarea')
    for (const ch of text) {
        await send('Input.insertText', { text: ch })
        await sleep(30)
    }
}
const pressEnter = async () => {
    const k = { key: 'Enter', code: 'Enter', windowsVirtualKeyCode: 13, nativeVirtualKeyCode: 13 }
    await send('Input.dispatchKeyEvent', { type: 'keyDown', ...k })
    await send('Input.dispatchKeyEvent', { type: 'keyUp', ...k })
}
const tabs = () => evalJS(`[...document.querySelectorAll('.tab')].map(el => el.dataset.sessionId)`)
const activeTab = () => evalJS(`document.querySelector('.tab.active')?.dataset.sessionId ?? null`)
const visibleRows = () => evalJS(`(() => {
    const p = [...document.querySelectorAll('.terminal-pane')].find(el => el.style.display !== 'none');
    return p ? [...p.querySelectorAll('.xterm-rows > div')].map(r => r.textContent).join('\\n') : '';
})()`)
const paneCount = () => evalJS(`document.querySelectorAll('.terminal-pane').length`)

async function newSession() {
    const before = (await tabs()).length
    if (before === 0) {
        await evalJS(`document.querySelector('.empty-card').click(); true`)
    } else {
        await evalJS(`document.querySelector('.tab-actions-left .icon-btn').click(); true`)
    }
    await waitFor(`tab count ${before + 1}`, `document.querySelectorAll('.tab').length === ${before + 1}`)
    await waitFor('pane rows', `(() => {
        const p = [...document.querySelectorAll('.terminal-pane')].find(el => el.style.display !== 'none');
        return !!p && p.querySelectorAll('.xterm-rows > div').length > 0;
    })()`)
    await sleep(600)
    return activeTab()
}

async function runInPane(cmd, marker) {
    await typeText(cmd)
    await sleep(150)
    await pressEnter()
    await waitFor(`output ${marker}`, `(() => {
        const p = [...document.querySelectorAll('.terminal-pane')].find(el => el.style.display !== 'none');
        return !!p && p.textContent.includes(${JSON.stringify(marker)});
    })()`)
}

const checks = []
function check(name, ok, detail = '') {
    checks.push({ name, ok })
    console.log(`${ok ? 'PASS' : 'FAIL'} ${name}${detail ? ' — ' + detail : ''}`)
    if (!ok) process.exitCode = 1
}

// ── 准备:干净空态 ──
await send('Page.enable')
await send('Page.navigate', { url: APP })
await waitFor('app loaded', `document.readyState === 'complete' && !!document.querySelector('#app')`)
await evalJS(`localStorage.clear(); sessionStorage.clear(); true`)
await send('Page.reload', { ignoreCache: true })
await waitFor('empty card', `!!document.querySelector('.empty-card')`)

// ── S1:两个页签,在第二个里 exit → 切回第一个 ──
const a = await newSession()
await runInPane('echo A_MARK', 'A_MARK')
const b = await newSession()
await runInPane('echo B_MARK', 'B_MARK')
await typeText('exit')
await sleep(150)
await pressEnter()
await waitFor('S1 tabs=1', `document.querySelectorAll('.tab').length === 1`, 20000)
await sleep(300)
check('S1 页签数回到 1', (await tabs()).length === 1)
check('S1 激活的是另一个页签', (await activeTab()) === a, `active=${await activeTab()} want=${a}`)
check('S1 内容区显示另一个页签的输出', (await visibleRows()).includes('A_MARK'))
check('S1 死视图已移除(只剩 1 个 pane)', (await paneCount()) === 1, `panes=${await paneCount()}`)

// ── S2:三个页签,退出"最近使用"的那个 → 切到上一个用过的(MRU,不是左边邻居) ──
const b2 = await newSession()
await runInPane('echo B2_MARK', 'B2_MARK')
const c2 = await newSession()
await runInPane('echo C2_MARK', 'C2_MARK')
// 切回最早那个页签 a:此时 MRU = [a, c2, b2]。a 退出后应激活 c2(最近用过),
// 而不是页签栏里的相邻页签 b2 —— 这两种语义在这里结果不同,正好区分。
await evalJS(`[...document.querySelectorAll('.tab')].find(el => el.dataset.sessionId === ${JSON.stringify(a)}).click(); true`)
await sleep(800)
check('S2 前置:点击切换成功', (await activeTab()) === a)
await typeText('exit')
await sleep(150)
await pressEnter()
await waitFor('S2 tabs=2', `document.querySelectorAll('.tab').length === 2`, 20000)
await sleep(300)
check('S2 页签数回到 2', (await tabs()).length === 2)
check('S2 切到最近使用的页签(不是左边邻居)', (await activeTab()) === c2, `active=${await activeTab()} want=${c2}`)
check('S2 内容区是新激活页签的输出', (await visibleRows()).includes('C2_MARK'))
check('S2 pane 数 = 2', (await paneCount()) === 2, `panes=${await paneCount()}`)

// ── S3:在 active 页签退出到只剩一个 ──
await typeText('exit')
await sleep(150)
await pressEnter()
await waitFor('S3 tabs=1', `document.querySelectorAll('.tab').length === 1`, 20000)
await sleep(300)
check('S3 切到 b2', (await activeTab()) === b2, `active=${await activeTab()} want=${b2}`)
check('S3 内容区是 b2 的输出', (await visibleRows()).includes('B2_MARK'))

// ── S4:最后一个页签 exit → 空态卡片,没有残留 pane ──
await typeText('exit')
await sleep(150)
await pressEnter()
await waitFor('S4 tabs=0', `document.querySelectorAll('.tab').length === 0`, 20000)
await waitFor('S4 empty card', `!!document.querySelector('.empty-card')`)
await sleep(300)
check('S4 回到空态卡片', await evalJS(`!!document.querySelector('.empty-card')`))
check('S4 没有残留 pane', (await paneCount()) === 0, `panes=${await paneCount()}`)

const failed = checks.filter((c) => !c.ok)
console.log(`\n${checks.length - failed.length}/${checks.length} checks passed`)
ws.close()
process.exit(failed.length ? 1 : 0)
