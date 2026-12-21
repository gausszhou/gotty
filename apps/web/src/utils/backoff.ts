// 弱网重试共用的指数退避工具(前端 App 轮询 / TerminalPane 附着重试 /
// SessionChannel 断线重连)。
//
// attempt 从 1 开始:第 1 次失败后 baseMs,之后翻倍,上限 maxMs。
// 抖动采用 ±jitterRatio 的乘性偏移:多个通道/多个页签不会在同一毫秒一起醒来,
// 避免服务端刚恢复时被一轮重连请求同时打满;范围仍围绕标称值,日志里的
// 延迟与设计文档保持可对照。
export function backoffDelay(
    attempt: number,
    baseMs: number,
    maxMs: number,
    jitterRatio = 0.2,
): number {
    const exp = Math.min(Math.max(0, attempt - 1), 20)
    const raw = Math.min(baseMs * 2 ** exp, maxMs)
    return jitterDelay(raw, jitterRatio)
}

// jitterDelay 给一段给定的标称延迟加 ±jitterRatio 抖动(用于固定档位序列,
// 例如 status 轮询的 2s/4s/8s/15s/30s)。
export function jitterDelay(ms: number, jitterRatio = 0.2): number {
    const spread = ms * jitterRatio
    return Math.round(ms - spread + Math.random() * spread * 2)
}
