// GoTTY 浏览器级 e2e —— 只读分享:分享按钮 → 观看链接 → 多人观看 → 全保真渲染(颜色)
// → 不抢占/不改尺寸 → 结束态。
//
// 前置(与 scripts/e2e/ 其它场景一致):
//   ./build/gotty serve --address 127.0.0.1 --port 8080 --permit-write &
//   google-chrome --headless=new --no-sandbox --disable-dev-shm-usage \
//     --disable-webgl --remote-debugging-port=9222 \
//     --user-data-dir=.tmp/e2e/chrome --window-size=1280,720 about:blank &
// 运行:node scripts/e2e/watch-share.mjs
//
// 场景:
//   S0 主页面注入本设备清单 → 顶栏出现分享按钮 → 弹窗链接形如 #/watch/<sid>
//   S1 新标签打开观看页:只读徽标、正在观看、尺寸与会话一致、屏幕含 marker,
//      且带 SGR 颜色的输出真的按 ANSI 红渲染(mode=viewer 的原始字节)
//   S2 第二个观众同时打开:同样渲染 marker(观看通道不抢占、不互斥)
//   S3 改视口 700×500 → 1500×900:会话 cols/rows 不变(观众绝不发 resize)
//   S4 销毁会话:观看页切到"会话已结束"
//   S5 驱动者进程自行退出(非 DELETE):同样切到"会话已结束",不会无限重连
const APP = process.env.E2E_APP || 'http://127.0.0.1:8080/'
const CDP = process.env.E2E_CDP || 'http://127.0.0.1:9222'
const MARKER = 'WATCH-E2E-OK'

const sleep = (ms) => new Promise((r) => setTimeout(r, ms))

async function connect(wsURL) {
    const ws = new WebSocket(wsURL)
    await new Promise((res, rej) => {
        ws.onopen = res
        ws.onerror = rej
    })
    let seq = 0
    const pending = new Map()
    ws.onmessage = (e) => {
        const m = JSON.parse(e.data)
        if (m.id && pending.has(m.id)) {
            pending.get(m.id)(m)
            pending.delete(m.id)
        }
    }
    const send = (method, params = {}) =>
        new Promise((res) => {
            const i = ++seq
            pending.set(i, res)
            ws.send(JSON.stringify({ id: i, method, params }))
        })
    const evalJS = async (expr) => {
        const r = await send('Runtime.evaluate', { expression: expr, returnByValue: true, awaitPromise: true })
        return r.result?.result?.value
    }
    return { ws, send, evalJS }
}

async function thenable(fn, what) {
    for (let i = 0; i < 40; i++) {
        const v = await fn()
        if (v) return v
        await sleep(250)
    }
    throw new Error(`timeout waiting for ${what}`)
}

const fail = (msg) => {
    console.error(`FAIL: ${msg}`)
    process.exit(1)
}

// ── 前置:服务端可用 ──
const created = await fetch(`${APP}api/sessions`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
        command: 'sh',
        args: ['-c', `printf "\\033[31m${MARKER}\\033[0m\\n"; sleep 120`],
        width: 80,
        height: 24,
    }),
}).then((r) => r.json())
const sid = created.id
if (!sid) fail(`create session: ${JSON.stringify(created)}`)

const list = await fetch(`${CDP}/json`).then((r) => r.json())
const page = list.find((t) => t.type === 'page')
if (!page) fail('no page target at CDP')
const main = await connect(page.webSocketDebuggerUrl)
await main.send('Page.enable')
await main.send('Runtime.enable')
await main.send('Network.enable')
await main.send('Network.setCacheDisabled', { cacheDisabled: true })

// ── S0 分享入口与链接 ──
await main.send('Page.navigate', { url: `${APP}` })
await sleep(400)
await main.evalJS(
    `localStorage.setItem('gotty.sessions', JSON.stringify([{id:${JSON.stringify(sid)},command:'sh',args:[],createdAt:Date.now(),lastSeen:Date.now()}]))`,
)
await main.send('Page.reload', { ignoreCache: true })
await thenable(() => main.evalJS(`!!document.querySelector('.tab')`), 'session tab')

const buttons = await main.evalJS(
    `[...document.querySelectorAll('.tab-actions .icon-btn')].map(b => b.title)`,
)
if (!buttons.some((t) => t.includes('分享') || t.includes('Share'))) {
    fail(`share button missing, buttons=${JSON.stringify(buttons)}`)
}
await main.evalJS(`(() => {
    const b = [...document.querySelectorAll('.tab-actions .icon-btn')]
        .find(x => x.title.includes('分享') || x.title.includes('Share'))
    b.click()
})()`)
await thenable(() => main.evalJS(`!!document.querySelector('#share-link')`), 'share modal link')
const link = await main.evalJS(`document.querySelector('#share-link').value`)
const wantPath = `#/watch/${sid}`
if (!link.endsWith(wantPath)) fail(`share link = ${link}, want suffix ${wantPath}`)

// 复制链接是图标按钮:没有文字标签,图标本身承担反馈(已复制 = 对勾)。
const copyBefore = await main.evalJS(`(() => {
  const b = document.querySelector('.share-copy')
  return b ? { text: b.innerText.trim(), title: b.title, aria: b.getAttribute('aria-label'), svg: !!b.querySelector('svg') } : null
})()`)
if (!copyBefore) fail('share copy button missing')
if (copyBefore.text) fail(`share copy button must be icon-only, got text ${JSON.stringify(copyBefore.text)}`)
if (!copyBefore.svg) fail('share copy button must render an SVG icon')
if (!copyBefore.title || !copyBefore.aria) fail(`share copy button needs title + aria-label: ${JSON.stringify(copyBefore)}`)

// 桩掉 Clipboard API:headless 下没有剪贴板授权,这里只验"已复制"的图标反馈。
await main.evalJS(
  `Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async () => {}, readText: async () => '' } })`,
)
await main.evalJS(`document.querySelector('.share-copy').click()`)
await thenable(
  () => main.evalJS(`document.querySelector('.share-copy').classList.contains('copied')`),
  'share copy feedback',
)
const copyAfter = await main.evalJS(`(() => {
  const b = document.querySelector('.share-copy')
  return { text: b.innerText.trim(), title: b.title, svg: !!b.querySelector('svg') }
})()`)
if (copyAfter.text) fail(`copied state must stay icon-only, got text ${JSON.stringify(copyAfter.text)}`)
if (!copyAfter.svg) fail('copied state must still render an icon')
if (copyAfter.title === copyBefore.title) fail('copied state must update its title/label')
console.log(`PASS S0 share link: ${link} (icon-only copy button)`)

// ── S1 第一个观众 ──
async function openWatch(url = link) {
    const browser = await fetch(`${CDP}/json/version`).then((r) => r.json())
    const bws = await connect(browser.webSocketDebuggerUrl)
    await bws.send('Target.createTarget', { url })
    await sleep(1200)
    const targets = await fetch(`${CDP}/json`).then((r) => r.json())
    // 精确匹配本次 createTarget 的 URL:多个观看标签页并存时,模糊匹配会
    // 连到最早那个标签页,测试就变成自己连自己。
    const target = targets.find((t) => t.type === 'page' && t.url === url && t.id !== page.id)
    if (!target) fail('watch target not found')
    const viewer = await connect(target.webSocketDebuggerUrl)
    await viewer.send('Page.enable')
    await viewer.send('Runtime.enable')
    // hash 导航不会重新加载 bundle:显式 reload 一次,保证跑的是当前构建。
    await viewer.send('Page.reload', { ignoreCache: true })
    return { viewer, targetId: target.id }
}

const v1 = await openWatch()
await thenable(
    async () => (await v1.viewer.evalJS(`document.querySelector('.xterm-screen')?.innerText || ''`)).includes(MARKER),
    'first viewer screen',
)
// mode=viewer 送的是原始 PTY 字节,ANSI 红必须真的被 xterm 解析渲染
// (--disable-webgl 时走 DOM 渲染器,颜色落在 span.xterm-fg-1 上)。
const red = await v1.viewer.evalJS(`(() => {
  const el = document.querySelector('.xterm-rows .xterm-fg-1')
  return el ? getComputedStyle(el).color : ''
})()`)
if (red !== 'rgb(205, 49, 49)') fail(`ANSI red not rendered by the viewer (got ${JSON.stringify(red)})`)

// 观看页顶栏的复制链接同样是图标按钮(无文字)。
const watchCopy = await v1.viewer.evalJS(`(() => {
  const b = document.querySelector('.watch-copy')
  return b ? { text: b.innerText.trim(), title: b.title, svg: !!b.querySelector('svg') } : null
})()`)
if (!watchCopy) fail('watch page copy button missing')
if (watchCopy.text) fail(`watch copy button must be icon-only, got text ${JSON.stringify(watchCopy.text)}`)
if (!watchCopy.svg || !watchCopy.title) fail(`watch copy button must be an icon with a title: ${JSON.stringify(watchCopy)}`)

const header = await v1.viewer.evalJS(`document.querySelector('.watch-bar')?.innerText || ''`)
if (!header.includes('只读观看') && !header.includes('Read-only')) fail(`badge missing: ${header}`)
// 主页面附着时会把会话 fit 成视口尺寸,所以这里与会话 API 的当前几何比对,
// 而不是写死创建时的 80×24。
const geom = await fetch(`${APP}api/sessions/${sid}`).then((r) => r.json())
if (!header.includes(`${geom.cols}×${geom.rows}`)) fail(`geometry badge missing: ${header}`)
console.log(`PASS S1 first viewer renders ${MARKER} with ANSI color`)

// ── S2 第二个观众(并行观看) ──
const v2 = await openWatch()
await thenable(
    async () => (await v2.viewer.evalJS(`document.querySelector('.xterm-screen')?.innerText || ''`)).includes(MARKER),
    'second viewer screen',
)
const bothAlive = await Promise.all([
    v1.viewer.evalJS(`!!document.querySelector('.watch-bar')`),
    v2.viewer.evalJS(`!!document.querySelector('.watch-bar')`),
])
if (!bothAlive.every(Boolean)) fail('a viewer dropped the other (preemption?)')
console.log('PASS S2 two viewers watch concurrently')

// ── S3 观众改视口不影响会话几何 ──
const geomBefore = await fetch(`${APP}api/sessions/${sid}`).then((r) => r.json())
await v1.viewer.send('Emulation.setDeviceMetricsOverride', { width: 700, height: 500, deviceScaleFactor: 1, mobile: false })
await sleep(600)
await v1.viewer.send('Emulation.setDeviceMetricsOverride', { width: 1500, height: 900, deviceScaleFactor: 1, mobile: false })
await sleep(600)
const geomAfter = await fetch(`${APP}api/sessions/${sid}`).then((r) => r.json())
if (geomBefore.cols !== geomAfter.cols || geomBefore.rows !== geomAfter.rows) {
    fail(`viewer resized the session: ${geomBefore.cols}x${geomBefore.rows} -> ${geomAfter.cols}x${geomAfter.rows}`)
}
console.log(`PASS S3 session geometry unchanged (${geomAfter.cols}x${geomAfter.rows})`)

// ── S4 会话销毁 → 结束态 ──
await fetch(`${APP}api/sessions/${sid}`, { method: 'DELETE' })
await thenable(
    async () => {
        const notice = await v1.viewer.evalJS(`document.querySelector('.watch-notice')?.innerText || ''`)
        return notice.includes('会话已结束') || notice.includes('Session ended')
    },
    'ended notice',
)
console.log('PASS S4 watch page shows session ended')

// ── S5 进程自行退出(不是 DELETE)→ 结束态 ──
const shortLived = await fetch(`${APP}api/sessions`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
        command: 'sh',
        // 4s 后自行退出:先让观众连上并看到输出,再验证"退出 → 结束态"。
        args: ['-c', 'printf "bye\\n"; sleep 4'],
        width: 80,
        height: 24,
    }),
}).then((r) => r.json())
if (!shortLived.id) fail(`create short-lived session: ${JSON.stringify(shortLived)}`)
const exitViewer = await openWatch(new URL(`#/watch/${shortLived.id}`, APP).href)
await thenable(
    async () => (await exitViewer.viewer.evalJS(`document.querySelector('.xterm-screen')?.innerText || ''`)).includes('bye'),
    'short-lived session screen',
)
await thenable(
    async () => {
        const notice = await exitViewer.viewer.evalJS(`document.querySelector('.watch-notice')?.innerText || ''`)
        return notice.includes('会话已结束') || notice.includes('Session ended')
    },
    'ended notice after natural exit',
)
console.log('PASS S5 natural exit ends the watch page')

// ── 清理:关闭观众标签页 ──
const browser = await fetch(`${CDP}/json/version`).then((r) => r.json())
const bws = await connect(browser.webSocketDebuggerUrl)
for (const id of [v1.targetId, v2.targetId, exitViewer.targetId]) {
    await bws.send('Target.closeTarget', { targetId: id })
}
bws.ws.close()
main.ws.close()
v1.viewer.ws.close()
v2.viewer.ws.close()
exitViewer.viewer.ws.close()
console.log('PASS watch-share e2e')
// CDP 的 WebSocket 关闭是异步的;显式退出避免脚本挂在事件循环上。
process.exit(0)
