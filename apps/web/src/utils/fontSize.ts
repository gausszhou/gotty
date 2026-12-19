// 终端字号偏好:12 / 14 / 16px,默认 14,持久化在 localStorage("gotty.fontSize"),
// 通过 CSS 变量 --term-font-size 驱动 Terminal.vue(attach 与观看页的起始字号)。
// 与 theme.ts / i18n.ts 同一套形状(apply → 写 DOM/存储 → notify → 订阅)。
import { logger } from './logger'

export type FontSize = 12 | 14 | 16

export const FONT_SIZES: readonly FontSize[] = [12, 14, 16]
export const DEFAULT_FONT_SIZE: FontSize = 14

const FONT_SIZE_KEY = 'gotty.fontSize'
const FONT_SIZE_EVENT = 'gotty:font-size'
const CSS_VAR = '--term-font-size'

function isFontSize(n: number): n is FontSize {
    return n === 12 || n === 14 || n === 16
}

// currentFontSizePref 读取持久化偏好;缺失/非法值回退默认 14px。
export function currentFontSizePref(): FontSize {
    try {
        const raw = localStorage.getItem(FONT_SIZE_KEY)
        if (raw !== null) {
            const n = Number(raw)
            if (isFontSize(n)) return n
        }
    } catch {
        // localStorage 不可用时静默降级
    }
    return DEFAULT_FONT_SIZE
}

// applyFontSizePref 应用并持久化字号偏好;返回实际生效的值。
export function applyFontSizePref(size: FontSize = currentFontSizePref()): FontSize {
    const next = isFontSize(size) ? size : DEFAULT_FONT_SIZE
    document.documentElement.style.setProperty(CSS_VAR, `${next}px`)
    try {
        localStorage.setItem(FONT_SIZE_KEY, String(next))
    } catch {
        // localStorage 不可用时静默降级
    }
    logger.info('font', 'applied terminal font size=%dpx', next)
    return next
}

// notifyFontSizeChange 广播字号变化,各终端据此更新 xterm 字号并重新 fit。
export function notifyFontSizeChange(size: FontSize) {
    window.dispatchEvent(new CustomEvent<FontSize>(FONT_SIZE_EVENT, { detail: size }))
}

// onFontSizeChange 订阅字号变化,返回退订函数。
export function onFontSizeChange(cb: (size: FontSize) => void): () => void {
    const handler = (e: Event) => cb((e as CustomEvent<FontSize>).detail)
    window.addEventListener(FONT_SIZE_EVENT, handler)
    return () => window.removeEventListener(FONT_SIZE_EVENT, handler)
}

// watchFontSizeStorage 监听其它标签页写入的字号偏好:localStorage 的
// storage 事件只在"其它文档"触发,当前页仍走 applyFontSizePref 的广播。
// 这样主页面改字号后,另一标签页里开着的观看页也会立即重算 fit。
export function watchFontSizeStorage(): void {
    window.addEventListener('storage', (e) => {
        if (e.key !== FONT_SIZE_KEY) return
        const size = Number(e.newValue)
        if (!isFontSize(size)) return
        document.documentElement.style.setProperty(CSS_VAR, `${size}px`)
        logger.info('font', 'synced terminal font size=%dpx from another tab', size)
        notifyFontSizeChange(size)
    })
}
