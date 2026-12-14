// GoTTY 浏览器级 e2e —— 粘贴图片(docs/feat/0013):剪贴板里的 image/* 被
// 上传到服务端 -> 生成临时文件 -> 绝对路径作为一次 paste 注入当前会话;
// 纯文本粘贴仍走 xterm 原生流程,不被接管。
//
// 前置(与 scripts/e2e/ 其它场景一致):
//   ./build/gotty serve --address 127.0.0.1 --port 8080 --permit-write &
//   google-chrome --headless=new --no-sandbox --disable-dev-shm-usage \
//     --disable-webgl --remote-debugging-port=9222 \
//     --user-data-dir=.tmp/e2e/chrome --window-size=1280,720 about:blank &
// 运行:node scripts/e2e/image-paste.mjs
//
// 场景:
//   S0 合成 image/png 的 paste 事件:被前端捕获(defaultPrevented),服务端
//      临时文件落盘,cat 在终端里回显路径;
//   S1 合成纯文本 paste:不被图片逻辑拦截,仍能进入会话。
import { stat } from 'node:fs/promises'

const APP = process.env.E2E_APP || 'http://127.0.0.1:8080/'
const CDP = process.env.E2E_CDP || 'http://127.0.0.1:9222'
const PNG_B64 = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/p9sAAAAASUVORK5CYII='
const TEXT_MARKER = 'TEXT_PASTE_OK'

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
    return { send, evalJS }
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

// ── 前置:一个会回显输入的会话 + 页面 ──
const created = await fetch(`${APP}api/sessions`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
        command: 'sh',
        args: ['-c', 'cat'],
        width: 200,
        height: 20,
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
await sleep(600)
await main.evalJS(`localStorage.setItem('gotty.lang', 'zh')`)
await main.evalJS(
    `localStorage.setItem('gotty.sessions', JSON.stringify([{id:${JSON.stringify(sid)},command:'sh',args:['-c','cat'],createdAt:Date.now(),lastSeen:Date.now()}]))`,
)
await main.send('Page.reload', { ignoreCache: true })
await thenable(() => main.evalJS(`!!document.querySelector('.tab')`), 'session tab')
await thenable(() => main.evalJS(`!!document.querySelector('.xterm-helper-textarea')`), 'xterm textarea')
// 等 attach + 重放握手完成;路径注入是服务端直接写 PTY,不依赖输入门控。
await sleep(800)

const screenText = async () => {
    const r = await fetch(`${APP}api/sessions/${sid}/screen?format=text`)
    return r.text()
}

// ── S0:图片粘贴被捕获,路径进入会话 ──
const intercepted = await main.evalJS(`(() => {
  const bytes = Uint8Array.from(atob(${JSON.stringify(PNG_B64)}), (c) => c.charCodeAt(0))
  const file = new File([bytes], 'shot.png', { type: 'image/png' })
  const dt = new DataTransfer()
  dt.items.add(file)
  const ev = new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true })
  const target = document.querySelector('.xterm-helper-textarea')
  target.focus()
  target.dispatchEvent(ev)
  return ev.defaultPrevented
})()`)
if (!intercepted) fail('image paste event was not intercepted by the terminal')
console.log('PASS S0 image paste intercepted')

const notice = await thenable(
    () => main.evalJS(`document.querySelector('.image-paste-notice')?.innerText.trim() || ''`),
    'image paste status notice',
    40,
)
if (!/粘贴|paste/i.test(notice)) fail(`unexpected image paste notice: ${JSON.stringify(notice)}`)
console.log(`PASS S0 status notice shown: ${notice}`)

const pasted = await thenable(async () => {
    const text = await screenText()
    const match = text.match(/"([^"\r\n]+\.png)"/)
    return match ? { path: match[1], text } : null
}, 'pasted temp path on screen')
try {
    const info = await stat(pasted.path)
    if (!info.isFile() || info.size === 0) fail(`pasted path is not a file: ${pasted.path}`)
} catch (err) {
    fail(`pasted temp file missing (${pasted.path}): ${err}`)
}
console.log(`PASS S0 temp file created and path injected: ${pasted.path}`)

// ── S1:纯文本粘贴不被图片逻辑接管,仍走 xterm 原生 paste ──
await main.evalJS(`(() => {
  const dt = new DataTransfer()
  dt.setData('text/plain', ${JSON.stringify(TEXT_MARKER)})
  const ev = new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true })
  const target = document.querySelector('.xterm-helper-textarea')
  target.focus()
  target.dispatchEvent(ev)
})()`)
await thenable(async () => (await screenText()).includes(TEXT_MARKER), 'text paste on screen')
console.log('PASS S1 plain text paste still reaches the session')

await fetch(`${APP}api/sessions/${sid}`, { method: 'DELETE' })
console.log('PASS: image paste e2e')
process.exit(0)
