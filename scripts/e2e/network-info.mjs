// GoTTY 浏览器级 e2e —— 网络信息:延迟徽标可点击 → 弹窗展示延迟 / 抖动 /
// 上下行速度 / 上下行流量,且数值随连接级统计刷新。
//
// 前置(与 scripts/e2e/ 其它场景一致):
//   ./build/gotty serve --address 127.0.0.1 --port 8080 --permit-write &
//   google-chrome --headless=new --no-sandbox --disable-dev-shm-usage \
//     --disable-webgl --remote-debugging-port=9222 \
//     --user-data-dir=.tmp/e2e/chrome --window-size=1280,720 about:blank &
// 运行:node scripts/e2e/network-info.mjs
//
// 场景:
//   S0 延迟徽标是 <button>,带 title;点击后弹出网络信息弹窗
//   S1 弹窗有 6 项(延迟/抖动/上行速度/下行速度/上行流量/下行流量)
//   S2 抖动在 1s 探测周期下积累到非空值(默认 5s 心跳要等更久)
//   S3 流量/速度格式合法(带单位),关闭按钮能收起弹窗
const APP = process.env.E2E_APP || 'http://127.0.0.1:8080/'
const CDP = process.env.E2E_CDP || 'http://127.0.0.1:9222'
const MARKER = 'NET-INFO-E2E'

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
        if (r.result?.exceptionDetails) throw new Error(JSON.stringify(r.result.exceptionDetails))
        return r.result?.result?.value
    }
    return { ws, send, evalJS }
}

async function thenable(fn, what, tries = 80) {
    for (let i = 0; i < tries; i++) {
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

// ── 前置:一条真实会话 + 页面 ──
const created = await fetch(`${APP}api/sessions`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
        command: 'sh',
        args: ['-c', `printf "\\033[32m${MARKER}\\033[0m\\n"; sleep 300`],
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
await main.send('Page.navigate', { url: APP })
await sleep(400)
// 固定中文:断言文案不依赖 headless 的系统语言。
await main.evalJS(`localStorage.setItem('gotty.lang', 'zh')`)
await main.evalJS(
    `localStorage.setItem('gotty.sessions', JSON.stringify([{id:${JSON.stringify(sid)},command:'sh',args:[],createdAt:Date.now(),lastSeen:Date.now()}]))`,
)
await main.send('Page.reload', { ignoreCache: true })
await thenable(() => main.evalJS(`!!document.querySelector('.tab')`), 'session tab')

// ── S0 延迟徽标可点击 → 弹窗 ──
const badge = await thenable(() => main.evalJS(`(() => {
  const b = document.querySelector('.net-status')
  if (!b) return null
  return { tag: b.tagName, text: b.innerText.trim(), title: b.title, cls: b.className }
})()`), 'latency badge')
if (badge.tag !== 'BUTTON') fail(`latency badge must be a button, got ${badge.tag}`)
if (!/^\d+ms$/.test(badge.text)) fail(`latency badge text = ${JSON.stringify(badge.text)}, want "<n>ms"`)
if (!badge.title) fail('latency badge needs a title')
if (!/net-(good|fair|bad)/.test(badge.cls)) fail(`latency badge needs a quality class: ${badge.cls}`)
await main.evalJS(`document.querySelector('.net-status').click()`)
await thenable(() => main.evalJS(`!!document.querySelector('.net-dialog')`), 'network dialog')
const title = await main.evalJS(`document.querySelector('.net-title')?.innerText.trim() || ''`)
if (!title.includes('网络信息') && !title.includes('Network')) fail(`bad title: ${title}`)
console.log(`PASS S0 badge "${badge.text}" opens "${title}"`)

// ── S1 六项指标齐全 ──
const items = await main.evalJS(`(() => [...document.querySelectorAll('.net-item')].map(it => ({
  label: it.querySelector('dt')?.innerText.trim() || '',
  value: it.querySelector('dd')?.innerText.trim() || '',
})))()`)
const want = ['延迟', '抖动', '上行速度', '下行速度', '上行流量', '下行流量']
if (items.length !== want.length) fail(`net items = ${items.length}, want ${want.length}: ${JSON.stringify(items)}`)
for (const label of want) {
    if (!items.some((it) => it.label === label)) fail(`missing item "${label}": ${JSON.stringify(items)}`)
}
if (items.some((it) => !it.value)) fail(`empty value in ${JSON.stringify(items)}`)
console.log(`PASS S1 six metrics: ${items.map((it) => `${it.label}=${it.value}`).join(', ')}`)

// ── S2 抖动积累(弹窗打开后 RTT 采样加快到 1s) ──
const jitter = await thenable(async () => {
    const v = await main.evalJS(`(() => {
      const it = [...document.querySelectorAll('.net-item')].find(x => x.querySelector('dt')?.innerText.trim() === '抖动')
      return it?.querySelector('dd')?.innerText.trim() || ''
    })()`)
    return v && v !== '—' ? v : ''
}, 'jitter sample', 60)
if (!/^\d+ ms$/.test(jitter)) fail(`jitter = ${JSON.stringify(jitter)}, want "<n> ms"`)
console.log(`PASS S2 jitter populated: ${jitter}`)

// ── S3 单位格式与关闭 ──
const values = await main.evalJS(`(() => [...document.querySelectorAll('.net-item dd')].map(d => d.innerText.trim()))()`)
const bytesRe = /^\d+(\.\d)? (B|KB|MB|GB)$/
const speedRe = /^(\d+(\.\d)? (B|KB|MB|GB)\/s|—)$/
const [latency, jitterValue, upSpeed, downSpeed, upTraffic, downTraffic] = values
if (!/^\d+ ms$/.test(latency)) fail(`latency value = ${JSON.stringify(latency)}`)
if (!/^\d+ ms$/.test(jitterValue)) fail(`jitter value = ${JSON.stringify(jitterValue)}`)
if (!speedRe.test(upSpeed) || !speedRe.test(downSpeed)) fail(`bad speed: ${upSpeed} / ${downSpeed}`)
if (!bytesRe.test(upTraffic) || !bytesRe.test(downTraffic)) fail(`bad traffic: ${upTraffic} / ${downTraffic}`)

await main.evalJS(`document.querySelector('.net-close').click()`)
await thenable(async () => !(await main.evalJS(`!!document.querySelector('.net-dialog')`)), 'dialog closed')
console.log(`PASS S3 formats ok (latency=${latency}, jitter=${jitterValue}, up=${upSpeed}, down=${downSpeed}, traffic=${upTraffic}/${downTraffic}); dialog closes`)

await fetch(`${APP}api/sessions/${sid}`, { method: 'DELETE' })
console.log('PASS: network info e2e')
process.exit(0)
