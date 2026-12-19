// 移动端可见视口高度:把 visualViewport 的高度写进 CSS 变量 --app-h,
// 让 .app 与抽屉在软键盘弹出时收缩到键盘上沿,而不是被键盘盖住。
//
// 为什么不能只用 CSS 的 100dvh:iOS Safari 的软键盘不改变布局视口与 dvh
// (只缩 visualViewport),100dvh 仍是整屏高度,底部内容照样被键盘挡住。
// Android 配合 <meta interactive-widget=resizes-content> 会缩布局视口,
// 此时 --app-h 与 dvh 数值一致,写入它是无害的。
//
// 只在触控设备(粗指针 / 有触点)上接管;桌面浏览器完全交给 CSS,dvh 跟随
// 窗口尺寸。双指缩放页面时 visualViewport.height 也会变,不能把它当键盘
// 高度写进布局 —— 缩放期间(scale != 1)直接跳过。
import { logger } from './logger'

// 键盘打开判定:可见高度比"当前宽度下的基线高度"矮出这个量。
// 不能用 innerHeight 作基准:Android 配合 interactive-widget=resizes-content
// 时布局视口与 visualViewport 同时收缩,两者差值恒为 0。改用同一宽度下
// 见过的最高可见高度作基线 —— 软键盘远高于 150px,工具栏伸缩(<120px)
// 不会误判;横竖屏/宽度明显变化时重设基线。
const KEYBOARD_MIN_DELTA = 150
// 键盘动画期间 visualViewport 会连续触发 resize,防抖后只 re-fit 一次,
// 避免 xterm 反复 resize / 往 PTY 灌 ResizeTerminal。
const DEBOUNCE_MS = 100

let installed = false

export function installViewportHeight(): void {
    if (installed) return
    const vv = window.visualViewport
    if (!vv) return
    let touch = false
    try {
        touch = window.matchMedia('(pointer: coarse)').matches || navigator.maxTouchPoints > 0
    } catch {
        touch = false
    }
    if (!touch) return
    installed = true

    let timer: number | null = null
    let lastHeight = -1
    let lastKb = false
    let baseHeight = -1
    let baseWidth = -1

    const apply = () => {
        // 页面缩放中:保持原高度,别把缩放后的视口当成布局尺寸。
        if (vv.scale && Math.abs(vv.scale - 1) > 0.02) return
        const height = Math.round(vv.height)
        const width = Math.round(window.innerWidth)
        if (height <= 0 || width <= 0) return
        if (baseHeight <= 0 || Math.abs(width - baseWidth) > 40) {
            baseWidth = width
            baseHeight = height
        } else if (height > baseHeight) {
            baseHeight = height
        }
        const kb = height < baseHeight - KEYBOARD_MIN_DELTA
        if (height === lastHeight && kb === lastKb) return
        lastHeight = height
        lastKb = kb
        document.documentElement.style.setProperty('--app-h', `${height}px`)
        if (kb) document.documentElement.dataset.kb = '1'
        else delete document.documentElement.dataset.kb
        logger.info('viewport', 'visible height=%d keyboard=%s', height, kb)
        // visualViewport 的 resize 不会冒泡成 window resize:xterm 的 fit 与
        // 观看页的 scheduleFit 都挂在 window resize 上,这里补一次通知。
        window.dispatchEvent(new Event('resize'))
    }

    const schedule = () => {
        if (timer != null) window.clearTimeout(timer)
        timer = window.setTimeout(() => {
            timer = null
            apply()
        }, DEBOUNCE_MS)
    }

    vv.addEventListener('resize', schedule)
    vv.addEventListener('scroll', schedule)
    // 旋转/窗口尺寸变化也同步一次,避免 --app-h 停在旧值。
    window.addEventListener('resize', schedule)
    apply()
}
