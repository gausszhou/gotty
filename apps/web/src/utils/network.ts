// 网络信息统计:纯函数 + 滑动窗口速率计。
//
// 数据来自 utils/multiplexer.ts 的连接级统计(整个页面只有一条 WebSocket):
//   - 字节数在收发帧时累加,只含应用层帧(路由头 + 载荷),不含 TCP/IP 头;
//   - RTT 来自连接级 Ping/Pong(默认 5s,网络信息弹窗打开时加快到 1s);
//   - 抖动取相邻 RTT 差值的绝对值的平均(弹窗里展示的"抖动")。
//
// 抽成纯函数是为了让口径集中在一个文件里,弹窗组件只负责展示。

export interface NetworkSnapshot {
    /** 底层 WebSocket 当前是否 OPEN */
    connected: boolean
    /** 最近一次 RTT(ms);无采样或未连接时为 null */
    latencyMs: number | null
    /** 抖动(ms):相邻 RTT 差值的绝对值的平均;样本不足 2 个为 null */
    jitterMs: number | null
    /** 自页面打开以来收到的应用层字节数 */
    bytesIn: number
    /** 自页面打开以来发出的应用层字节数 */
    bytesOut: number
    /** 可用 RTT 样本数(用于区分"没连上"与"刚连上还没测够") */
    samples: number
}

// meanAbsDelta 计算相邻采样点差值的绝对值的平均(四舍五入)。
// 少于 2 个样本时返回 null:单个 RTT 没有任何"变化"可谈。
export function meanAbsDelta(samples: number[]): number | null {
    if (samples.length < 2) return null
    let total = 0
    for (let i = 1; i < samples.length; i++) {
        total += Math.abs(samples[i] - samples[i - 1])
    }
    return Math.round(total / (samples.length - 1))
}

// formatMs 把毫秒格式化成「12 ms」;无值显示「—」。
export function formatMs(ms: number | null): string {
    if (ms == null || !Number.isFinite(ms)) return '—'
    return `${Math.round(ms)} ms`
}

const BYTE_UNITS = ['B', 'KB', 'MB', 'GB', 'TB']

// formatBytes 把字节数格式化成「1.2 KB」这类带单位的文本(1024 进位)。
// 小于 10 的数值保留一位小数,更大取整,避免「1023.6 KB」这类噪声。
export function formatBytes(bytes: number): string {
    if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
    let value = bytes
    let unit = 0
    while (value >= 1024 && unit < BYTE_UNITS.length - 1) {
        value /= 1024
        unit++
    }
    const text = unit === 0 || value >= 10 ? String(Math.round(value)) : value.toFixed(1)
    return `${text} ${BYTE_UNITS[unit]}`
}

// formatSpeed 在 formatBytes 基础上加「/s」。
export function formatSpeed(bytesPerSec: number): string {
    if (!Number.isFinite(bytesPerSec) || bytesPerSec < 1) return '0 B/s'
    return `${formatBytes(bytesPerSec)}/s`
}

interface RateSample {
    t: number
    bytesIn: number
    bytesOut: number
}

// RateMeter 把累计字节数换算成最近 windowMs 内的平均速率。
//
// 为什么用滑动窗口而不是「上一拍与这一拍的差」:250ms 的采样间隔下,单个
// 终端的输出是突发的,逐拍相除会让速度在 0 与数十 MB/s 之间跳。取窗口两端
// 的累计值做差,既平滑又不引入额外状态。
export class RateMeter {
    private samples: RateSample[] = []

    constructor(private windowMs = 2000) {}

    push(t: number, bytesIn: number, bytesOut: number): void {
        this.samples.push({ t, bytesIn, bytesOut })
        const cut = t - this.windowMs
        // 至少保留一个样本作为窗口左端点(它可能略早于窗口起点)。
        while (this.samples.length > 1 && this.samples[0].t < cut) {
            this.samples.shift()
        }
    }

    // rates 返回窗口内的平均速率(字节/秒)。样本不足 2 个时返回 null,
    // 让界面区分「刚打开,还没有速率」与「真的 0 B/s」。
    rates(): { inBps: number; outBps: number } | null {
        if (this.samples.length < 2) return null
        const first = this.samples[0]
        const last = this.samples[this.samples.length - 1]
        const seconds = (last.t - first.t) / 1000
        if (seconds <= 0) return null
        return {
            inBps: Math.max(0, (last.bytesIn - first.bytesIn) / seconds),
            outBps: Math.max(0, (last.bytesOut - first.bytesOut) / seconds),
        }
    }
}
