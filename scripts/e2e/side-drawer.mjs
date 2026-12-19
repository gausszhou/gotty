// GoTTY 浏览器级 e2e —— 端口映射右侧抽屉:宽度/断点/焦点/Esc/遮罩
// 前置:服务 8080(带 --forwards-file 或默认);headless Chrome CDP 9222。
// 运行:node scripts/e2e/side-drawer.mjs
// 脚本先把语言偏好固定成 zh(标题按钮/列名断言依赖中文文案),再刷新。
//
// 断言全部走 DOM / getBoundingClientRect,不做截图目检。

const BASE = 'http://127.0.0.1:8080'
const list = await fetch('http://127.0.0.1:9222/json').then((r) => r.json())
// 优先挑已经在目标地址上的页签;没有就随便拿一个 page 目标,连上后自己导航过去
// (headless Chrome 用 /json/new 新建的页签在后台,首次可能迟迟不提交导航)。
const page = list.find((t) => t.type === 'page' && t.url.startsWith(BASE)) ?? list.find((t) => t.type === 'page')
if (!page) {
    console.error('no page target for ' + BASE)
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
await new Promise((res, rej) => {
    ws.onopen = res
    ws.onerror = rej
})
const send = (method, params = {}) =>
    new Promise((res) => {
        const i = ++seq
        pending.set(i, res)
        ws.send(JSON.stringify({ id: i, method, params }))
    })
const sleep = (ms) => new Promise((r) => setTimeout(r, ms))
const evalJS = async (expression) => {
    const r = await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true })
    if (r.result?.exceptionDetails) {
        throw new Error('eval failed: ' + JSON.stringify(r.result.exceptionDetails).slice(0, 200))
    }
    return r.result?.result?.value
}
const waitFor = async (desc, cond, timeoutMs = 8000) => {
    const end = Date.now() + timeoutMs
    while (Date.now() < end) {
        // 页面可能还在提交导航(执行上下文是旧的/不透明源),此时 eval 会抛异常,
        // 当作"还没准备好"继续等,而不是直接失败。
        try {
            const v = await evalJS(cond)
            if (v) return v
        } catch {
            /* context not ready */
        }
        await sleep(150)
    }
    throw new Error('timeout waiting: ' + desc)
}
const press = async (key) => {
    const base = { key, windowsVirtualKeyCode: key === 'Escape' ? 27 : 9, code: key === 'Escape' ? 'Escape' : 'Tab' }
    await send('Input.dispatchKeyEvent', { type: 'keyDown', ...base })
    await send('Input.dispatchKeyEvent', { type: 'keyUp', ...base })
    await sleep(120)
}
const click = async (x, y) => {
    for (const type of ['mousePressed', 'mouseReleased']) {
        await send('Input.dispatchMouseEvent', { type, x, y, button: 'left', clickCount: 1 })
    }
    await sleep(250)
}
let failed = 0
const check = (ok, msg, detail = '') => {
    console.log(`${ok ? 'PASS' : 'FAIL'}  ${msg}${detail ? ' — ' + detail : ''}`)
    if (!ok) failed++
}

const drawerBox = `(() => {
  const d = document.querySelector('.side-drawer')
  if (!d) return null
  const r = d.getBoundingClientRect()
  return { x: Math.round(r.x), w: Math.round(r.width), h: Math.round(r.height), vw: innerWidth, vh: innerHeight }
})()`
const openDrawer = async () => {
    await evalJS(`document.querySelector('button[title="端口映射"], button[title="Port forwarding"]').click()`)
    await waitFor('drawer open', `!!document.querySelector('.side-drawer')`)
    await sleep(250)
}

// ── 1. 桌面宽屏:560px、贴右、四列、初始焦点、焦点陷阱、Esc 关闭 ──
// 主动导航到被测地址(不依赖外部先开好页签),再等文档加载完
// (CDP 目标可能刚建好、还在提交导航,此时 localStorage 不可用)。
await send('Page.enable')
await send('Page.navigate', { url: BASE })
await sleep(300)
await waitFor('page loaded', `location.href.startsWith('${BASE}') && document.readyState === 'complete'`)
// 固定语言偏好(标题按钮与列名断言依赖中文文案);同样带重试。
await waitFor('pin lang', `(() => { try { localStorage.setItem('gotty.lang', 'zh'); return true } catch { return false } })()`)
await send('Emulation.setDeviceMetricsOverride', { width: 1280, height: 800, deviceScaleFactor: 1, mobile: false })
await send('Page.reload', { ignoreCache: true })
await waitFor('app boot', `!!document.querySelector('.tab-bar')`)
await openDrawer()

const box = await evalJS(drawerBox)
check(box && box.w === 560, '抽屉宽 560px', JSON.stringify(box))
check(box && box.x === 1280 - 560, '抽屉贴右侧', `x=${box?.x}`)
check(box && box.h === 800, '抽屉占满视口高度', `h=${box?.h}`)

const cols = await evalJS(`[...document.querySelectorAll('.forwards-table thead th')].map(e => e.textContent.trim())`)
check(cols.length === 4, '表格 4 列', JSON.stringify(cols))
check(cols[2] === '外部入口 → 内网端口', '端口列已合并', cols[2])

check(await evalJS(`document.activeElement?.hasAttribute('data-autofocus')`), '初始焦点在搜索框')

const footer = await evalJS(`(() => {
  const f = document.querySelector('.forwards-footer')
  const msg = f.querySelector('.footer-msg')
  const btns = [...f.querySelectorAll('button')].map((b) => b.textContent.trim())
  const cancel = f.querySelector('.secondary-btn')?.getBoundingClientRect()
  const save = f.querySelector('.primary-btn')?.getBoundingClientRect()
  return {
    hint: (msg?.textContent ?? '').trim(),
    buttons: btns,
    cancelLeft: cancel && save ? cancel.right <= save.left : false,
    alignCy: cancel && save ? Math.abs(cancel.top + cancel.height / 2 - (save.top + save.height / 2)) : 99,
  }
})()`)
check(footer.hint === '', '底部不再有常驻提示文字', JSON.stringify(footer.hint))
check(JSON.stringify(footer.buttons) === JSON.stringify(['取消', '保存']), '底部按钮为 取消 + 保存', JSON.stringify(footer.buttons))

// 抽屉头部规范:只有标题 + 关闭;监听地址/复制在工具栏第二行
const hdr = await evalJS(`(() => {
  const h = document.querySelector('.forwards-header')
  const meta = document.querySelector('.toolbar .list-meta')
  return {
    btns: [...h.querySelectorAll('button')].map((b) => b.textContent.trim()),
    hasAddr: /\d+\.\d+\.\d+\.\d+/.test(h.innerText),
    metaText: meta ? meta.innerText.replace(/\s+/g, ' ').trim() : '',
  }
})()`)
check(!hdr.hasAddr && hdr.btns.length === 1, '抽屉头部只有标题 + 关闭', JSON.stringify(hdr))
check(hdr.metaText.includes('监听地址') && hdr.metaText.includes('复制'), '监听地址/复制在工具栏第二行', JSON.stringify(hdr.metaText))
check(footer.cancelLeft, '取消在保存左侧')
check(footer.alignCy <= 1, '取消/保存垂直居中对齐', `偏差 ${footer.alignCy}px`)

let escaped = 0
for (let i = 0; i < 40; i++) {
    await press('Tab')
    if (!(await evalJS(`!!document.querySelector('.side-drawer')?.contains(document.activeElement)`))) escaped++
}
check(escaped === 0, '40 次 Tab 焦点不逃逸', `逃逸 ${escaped} 次`)

await press('Escape')
check(!(await evalJS(`!!document.querySelector('.side-drawer')`)), '空闲态 Esc 关闭抽屉')

// ── 2. 编辑态 Esc:先取消编辑,抽屉保留 ──
// 用"新建映射规则"进入编辑态,不依赖服务端已有规则,也不会写任何数据。
await openDrawer()
await evalJS(`[...document.querySelectorAll('button')].find(b => b.textContent.includes('新建映射规则')).click()`)
await waitFor('edit row', `!!document.querySelector('.edit-row')`)
await waitFor('focus name input', `document.activeElement?.classList.contains('field-name')`, 3000)
check(await evalJS(`document.activeElement?.classList.contains('field-name')`), '进入编辑态自动聚焦名称输入框')
await press('Escape')
check(await evalJS(`!!document.querySelector('.side-drawer')`), '编辑态 Esc 不关闭抽屉')
check(!(await evalJS(`!!document.querySelector('.edit-row')`)), '编辑态 Esc 取消编辑')

// 关闭(通过遮罩点击)
await click(120, 400)
check(!(await evalJS(`!!document.querySelector('.side-drawer')`)), '点击遮罩关闭抽屉')

// ── 3. 900px 断点 ──
await send('Emulation.setDeviceMetricsOverride', { width: 900, height: 800, deviceScaleFactor: 1, mobile: false })
await openDrawer()
check((await evalJS(drawerBox))?.w === 900, '900px 视口下抽屉满宽')
await press('Escape')
await send('Emulation.setDeviceMetricsOverride', { width: 1280, height: 800, deviceScaleFactor: 1, mobile: false })
await sleep(200)

// ── 4. 设置抽屉:同一壳层、440px、三段设置、Esc 关闭 ──
await click(120, 400) // 确保没有残留遮罩
await evalJS(`document.querySelector('button[title="打开设置"]').click()`)
await waitFor('settings drawer', `!!document.querySelector('.side-drawer')`)
await sleep(250)
const settingsBox = await evalJS(drawerBox)
check(settingsBox?.w === 440, '设置抽屉宽 440px', JSON.stringify(settingsBox))
check(await evalJS(`document.activeElement?.hasAttribute('data-autofocus')`), '设置抽屉初始焦点在主题选项')
const sections = await evalJS(`[...document.querySelectorAll('.settings-section .settings-label')].map(e => e.textContent.trim())`)
check(
    JSON.stringify(sections) === JSON.stringify(['主题', '语言', '终端字号', '页面标题']),
    '设置抽屉包含主题/语言/终端字号/页面标题四段',
    JSON.stringify(sections),
)

// 底部动作条:取消 + 确定,贴右下;没有单独的"保存"按钮
const sFooter = await evalJS(`(() => {
  const f = document.querySelector('.side-drawer .drawer-footer')
  const btns = [...f.querySelectorAll('button')].map((b) => b.textContent.trim())
  const c = f.querySelector('.secondary-btn').getBoundingClientRect()
  const o = f.querySelector('.primary-btn').getBoundingClientRect()
  const d = document.querySelector('.side-drawer').getBoundingClientRect()
  return {
    btns,
    saveGone: !document.querySelector('.option-btn-save'),
    cancelLeft: c.right <= o.left,
    sameCy: Math.abs(c.top + c.height / 2 - (o.top + o.height / 2)) <= 1,
    rightAligned: d.right - o.right <= 20,
    belowBody: o.top >= document.querySelector('.settings-body').getBoundingClientRect().bottom,
  }
})()`)
check(JSON.stringify(sFooter.btns) === JSON.stringify(['取消', '确定']), '设置抽屉底部为 取消 + 确定', JSON.stringify(sFooter.btns))
check(sFooter.saveGone, '标题行的"保存"按钮已移除')
check(sFooter.cancelLeft && sFooter.sameCy, '设置抽屉 取消/确定 同高、取消在左')
check(sFooter.rightAligned && sFooter.belowBody, '设置抽屉动作条贴在正文下方、按钮贴右')

// 草稿语义:选中不立即生效,取消丢弃
const themeBefore = await evalJS(`document.documentElement.dataset.theme`)
await evalJS(`document.querySelectorAll('.settings-section')[0].querySelectorAll('.option-btn')[2].click()`)
await sleep(150)
check((await evalJS(`document.documentElement.dataset.theme`)) === themeBefore, '选中主题不立即生效(等确定)')
await evalJS(`document.querySelector('.drawer-footer .secondary-btn').click()`)
await sleep(250)
check(!(await evalJS(`!!document.querySelector('.side-drawer')`)), '设置抽屉 取消 关闭')
check((await evalJS(`document.documentElement.dataset.theme`)) === themeBefore, '取消后主题保持原样')

// 确定才提交
await evalJS(`document.querySelector('button[title="打开设置"]').click()`)
await waitFor('settings reopen', `!!document.querySelector('.side-drawer')`)
await sleep(200)
await evalJS(`document.querySelectorAll('.settings-section')[0].querySelectorAll('.option-btn')[2].click()`)
await evalJS(`document.querySelector('.drawer-footer .primary-btn').click()`)
await sleep(350)
check(!(await evalJS(`!!document.querySelector('.side-drawer')`)), '设置抽屉 确定 关闭')
check((await evalJS(`document.documentElement.dataset.theme`)) === 'light', '确定后主题生效(light)')
// 恢复跟随系统,避免影响后续断言
await evalJS(`document.querySelector('button[title="打开设置"]').click()`)
await waitFor('settings reopen2', `!!document.querySelector('.side-drawer')`)
await sleep(200)
await evalJS(`document.querySelectorAll('.settings-section')[0].querySelectorAll('.option-btn')[0].click()`)
await evalJS(`document.querySelector('.drawer-footer .primary-btn').click()`)
await sleep(350)

// Esc 关闭(恢复"跟随系统"后重新打开再按)
await evalJS(`document.querySelector('button[title="打开设置"]').click()`)
await waitFor('settings reopen3', `!!document.querySelector('.side-drawer')`)
await sleep(200)
await press('Escape')
check(!(await evalJS(`!!document.querySelector('.side-drawer')`)), '设置抽屉 Esc 关闭')

// ── 5. 现有选择器契约未被破坏 ──
check(await evalJS(`!!document.querySelector('.tab-bar')`), '既有 e2e 选择器仍在(.tab-bar)')

console.log(failed === 0 ? 'ALL PASS' : `${failed} FAILED`)
process.exit(failed === 0 ? 0 : 1)
