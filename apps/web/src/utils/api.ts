// 与 GoTTY REST API 通信的薄封装。
// 会话列表由客户端 localStorage 清单(utils/manifest.ts)驱动,
// 服务端只提供:创建(幂等/复活)、详情、状态批量查询、销毁。
import { logger } from './logger'

export interface SessionInfo {
    id: string;
    state: string; // idle | running | destroyed
    command: string;
    args: string[];
    pid: number;
    exited: boolean;
    title?: string; // 显示名(可空;页签标题由程序 OSC 0/2 自动命名)
    locked?: boolean; // 已锁定:豁免服务端空闲淘汰(docs/feat/0016)
    created_at: string;
}

// Port forwarding (docs/feat/0009): deployment-level TCP mappings edited
// from the settings dialog. Listen/target hosts are fixed server-side; the
// UI only edits the two ports per row.
export interface ForwardSpec {
    // 规则名称只是表格里的标签,不参与路由:改名不会重绑监听。
    name?: string;
    listen_port: number;
    target_port: number;
}

export interface ForwardStatus extends ForwardSpec {
    active: boolean;
    error?: string;
    connections: number;
}

// ForwardTestResult 是 POST /api/forwards/test 的回答:服务端去 dial 该
// 映射的目标端口。ok=false 是正常结果(目标服务没起来),不是请求失败。
export interface ForwardTestResult {
    ok: boolean;
    listen_port: number;
    target?: string;
    latency_ms: number;
    error?: string;
}

export interface ForwardsInfo {
    listen_address: string;
    target_address: string;
    forwards: ForwardStatus[];
}

export class APIError extends Error {
    status: number;

    constructor(status: number, message: string) {
        super(message);
        this.status = status;
    }
}

// REST 请求默认超时:弱网下请求可能一直占着连接、页面停在 loading/connecting,
// 必须给一个上界。图片粘贴等大请求在调用点显式覆盖(见 pasteImages)。
const DEFAULT_FETCH_TIMEOUT_MS = 10_000
const DELETE_TIMEOUT_MS = 8_000
const PAGE_TITLE_TIMEOUT_MS = 5_000
// 图片上传体积可达 20MB,给足 2 分钟,不能套用 10s 的短超时。
const PASTE_IMAGES_TIMEOUT_MS = 120_000

export interface FetchJSONOptions {
    // 覆盖默认超时;0 表示禁用超时(仅用于明确不设短超时的请求)。
    timeoutMs?: number;
    // 调用方自己的取消信号(例如 status 轮询的 8s AbortController)。
    signal?: AbortSignal;
}

export async function fetchJSON<T>(
    url: string,
    init?: RequestInit,
    options?: FetchJSONOptions,
): Promise<T> {
    const method = init?.method || 'GET';
    logger.debug('api', '%s %s', method, url);

    const timeoutMs = options?.timeoutMs ?? DEFAULT_FETCH_TIMEOUT_MS;
    const externalSignal = options?.signal ?? init?.signal ?? undefined;
    const controller = new AbortController();
    let timedOut = false;
    let timer: ReturnType<typeof setTimeout> | null = null;
    const onExternalAbort = () => controller.abort();
    if (externalSignal) {
        if (externalSignal.aborted) controller.abort();
        else externalSignal.addEventListener('abort', onExternalAbort, { once: true });
    }
    if (timeoutMs > 0) {
        timer = setTimeout(() => {
            timedOut = true;
            controller.abort();
        }, timeoutMs);
    }

    try {
        const res = await fetch(url, { ...init, signal: controller.signal });
        if (!res.ok) {
            // 优先透出服务端 JSON 错误体,如 {"error":"no command given"}
            let message = `request to ${url} failed with status ${res.status}`;
            try {
                const body = await res.json();
                if (body && typeof body.error === 'string') {
                    message = body.error;
                }
            } catch (bodyErr) {
                // 读取错误体时被超时/取消打断:不能误判成服务端明确响应
                if (timedOut || controller.signal.aborted) throw bodyErr;
                // 非 JSON 错误体,用默认消息
            }
            logger.warn('api', '%s %s -> %d: %s', method, url, res.status, message);
            throw new APIError(res.status, message);
        }
        return (await res.json()) as T;
    } catch (err) {
        if (err instanceof APIError) throw err;
        if (timedOut) {
            // 超时必须保持为普通 Error(不是 APIError):probeSession/rebuildSession
            // 靠"是否 APIError"区分服务端明确拒绝与网络没问到,超时属于后者。
            const timeoutErr = new Error(`request to ${url} timed out after ${timeoutMs}ms`);
            timeoutErr.name = 'TimeoutError';
            logger.warn('api', '%s %s timed out after %dms', method, url, timeoutMs);
            throw timeoutErr;
        }
        throw err;
    } finally {
        if (timer) clearTimeout(timer);
        externalSignal?.removeEventListener('abort', onExternalAbort);
    }
}

export interface CreateSessionOptions {
    // id 为客户端生成的会话 id(16 位 base36):已存活 → 幂等返回现有会话;
    // 服务端有记录 → 复活(记录命令重建,run_count+1);无 id → 服务端生成。
    id?: string;
    // inheritCwdFrom 指定源会话 id 时,新会话启动在其当前工作目录。
    inheritCwdFrom?: string;
}

// createSession 新建会话;command 为空时服务端回退到默认命令($SHELL)。
export async function createSession(
    command = '',
    args: string[] = [],
    options: CreateSessionOptions = {},
): Promise<SessionInfo> {
    const body: Record<string, unknown> = { command, args };
    if (options.id) body.id = options.id;
    if (options.inheritCwdFrom) body.inherit_cwd_from = options.inheritCwdFrom;
    return fetchJSON<SessionInfo>('/api/sessions', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
    });
}

// checkSessions 批量查询清单中 id 的存活状态:
// 返回存活的会话,清单中未返回的 id 即服务端已无存活记录。
// signal 由 App 轮询传入(8s 超时),避免弱网下一次请求挂死整轮状态刷新。
export async function checkSessions(ids: string[], signal?: AbortSignal): Promise<SessionInfo[]> {
    if (ids.length === 0) return [];
    const data = await fetchJSON<{ sessions: Record<string, SessionInfo> }>(
        '/api/sessions/status',
        {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ ids }),
        },
        { signal },
    );
    return data.sessions ? Object.values(data.sessions) : [];
}

// getSession 获取单个会话详情。
export async function getSession(id: string): Promise<SessionInfo | null> {
    try {
        return await fetchJSON<SessionInfo>(`/api/sessions/${id}`);
    } catch {
        return null;
    }
}

// SessionProbe 是三态探测结果 —— 关键在于把"服务端说没有"与"没问到服务端"
// 分开:
//   alive       —— 服务端明确回答会话存在且未销毁
//   gone        —— 服务端明确回答不存在(404),或已销毁/进程已退出
//   unreachable —— 探测本身失败(断网、服务重启中、5xx),会话状态未知
//
// 混用这两种失败会让一次服务重启变成不可恢复的终态:重连时把"问不到"
// 当成"已消失",前端就切到"会话已销毁"弹窗(只剩关闭按钮,没有重连),
// 而那个会话其实还在服务端跑着。
//
// gone 还带 reason,供只需要区分"链接无效"(404)与"已经结束"
// (destroyed / exited)的调用方(观看页)使用。
export type SessionProbe =
    | { kind: 'alive'; session: SessionInfo }
    | { kind: 'gone'; reason: 'not-found' | 'destroyed' | 'exited' }
    | { kind: 'unreachable'; error: unknown };

// probeSession 查询单个会话,保留失败原因而不是像 getSession 那样一律
// 回 null。404 是服务端唯一明确的"该会话不存在";其余错误只能说明这次
// 没问到,不能据此判死。
export async function probeSession(id: string): Promise<SessionProbe> {
    try {
        const session = await fetchJSON<SessionInfo>(`/api/sessions/${id}`);
        if (session.state === 'destroyed') return { kind: 'gone', reason: 'destroyed' };
        if (session.exited) return { kind: 'gone', reason: 'exited' };
        return { kind: 'alive', session };
    } catch (err) {
        if (err instanceof APIError && err.status === 404) return { kind: 'gone', reason: 'not-found' };
        return { kind: 'unreachable', error: err };
    }
}

// setSessionLocked 锁定/解锁会话:锁定后服务端空闲淘汰跳过该会话。
export async function setSessionLocked(id: string, locked: boolean): Promise<boolean> {
    const res = await fetchJSON<{ locked: boolean }>(`/api/sessions/${id}/lock`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ locked }),
    });
    return res.locked;
}

export async function destroySession(id: string): Promise<void> {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), DELETE_TIMEOUT_MS);
    try {
        await fetch(`/api/sessions/${id}`, { method: 'DELETE', signal: controller.signal });
    } catch {
        // 会话可能已经不存在;超时也静默,避免页签销毁按钮一直挂着
    } finally {
        clearTimeout(timer);
    }
}

// PastedImage 是 POST /api/sessions/{id}/paste-image 的一项图片:标准 base64,
// 不带 data: 前缀。服务端按解码后的字节识别格式。
export interface PastedImage {
    data: string
}

export interface PasteImagesResult {
    paths: string[];
    written: number;
    bracketed: boolean;
}

// pasteImages 上传剪贴板图片;服务端把它们写成临时文件,并把绝对路径作为
// 一次 paste 注入 PTY(opencode 等程序会读路径成为附件)。
export async function pasteImages(sessionId: string, images: PastedImage[]): Promise<PasteImagesResult> {
    return fetchJSON<PasteImagesResult>(
        `/api/sessions/${sessionId}/paste-image`,
        {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ images }),
        },
        { timeoutMs: PASTE_IMAGES_TIMEOUT_MS },
    );
}

// getPageTitle 读取部署级页面标题(设置弹窗保存、服务端持久化,
// 展示在浏览器标签页上;空字符串 = 未设置)。
// boot 会 await 它,超时设短一些(5s),避免弱网下拖住首屏恢复。
export async function getPageTitle(): Promise<string> {
    const data = await fetchJSON<{ title: string }>('/api/title', undefined, {
        timeoutMs: PAGE_TITLE_TIMEOUT_MS,
    });
    return data.title || '';
}

// setPageTitle 保存页面标题,返回服务端规范化后的值(trim/截断)。
// 传空字符串清除设置,页面标题回退默认。
export async function setPageTitle(title: string): Promise<string> {
    const data = await fetchJSON<{ title: string }>('/api/title', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ title }),
    });
    return data.title || '';
}

// getForwards 读取端口映射列表与运行状态(设置弹窗打开时拉取一次)。
export async function getForwards(): Promise<ForwardsInfo> {
    return fetchJSON<ForwardsInfo>('/api/forwards');
}

// setForwards 整体替换映射列表:校验错误由服务端 400 拒绝;绑定失败的行
// 仍会保存,响应里 active=false 并带原因。
export async function setForwards(forwards: ForwardSpec[]): Promise<ForwardsInfo> {
    return fetchJSON<ForwardsInfo>('/api/forwards', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ forwards }),
    });
}

// testForward 让服务端探测一条映射的目标端口是否可达。
export async function testForward(listenPort: number): Promise<ForwardTestResult> {
    return fetchJSON<ForwardTestResult>('/api/forwards/test', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ listen_port: listenPort }),
    });
}
