// 粘贴图片的纯前端工具(docs/feat/0013)。
//
// 浏览器的原生 paste 事件能拿到剪贴板里的图片文件;服务端负责把它们写成
// 临时文件并把路径作为一次 paste 注入 PTY。这里只做采集、预算校验和
// base64 编码,不碰剪贴板 API,也不要求安全上下文 —— 局域网 http 同样可用。

// 与 opencode 的路径粘贴预算保持一致:一次最多 32 个路径、总计 20 MiB。
export const MAX_PASTE_IMAGES = 32
export const MAX_PASTE_IMAGE_BYTES = 20 * 1024 * 1024

export type ImagePasteError = 'too-many' | 'too-large'

// ImagePasteStatus 是从 Terminal 上报给 Pane 的状态;reason 由 Pane 翻译成文案。
export type ImagePasteStatus =
    | { kind: 'uploading' }
    | { kind: 'done' }
    | { kind: 'error'; reason: ImagePasteError | 'forbidden' | 'not-found' | 'failed' }

// clipboardImageFiles 从 DataTransfer 里挑出图片文件。优先按 items 采集
// (macOS 截图剪贴板通常只给出 image/png item),再退回 files;去重防止同一
// 张图因两种视图都被浏览器填充而被上传两次。
export function clipboardImageFiles(clipboard: DataTransfer | null): File[] {
    if (!clipboard) return []
    const files: File[] = []
    const seen = new Set<File>()
    const add = (file: File | null) => {
        if (!file || seen.has(file)) return
        if (!file.type.startsWith('image/')) return
        seen.add(file)
        files.push(file)
    }

    for (const item of Array.from(clipboard.items ?? [])) {
        if (item.kind === 'file') add(item.getAsFile())
    }
    if (files.length === 0) {
        for (const file of Array.from(clipboard.files ?? [])) add(file)
    }
    return files
}

// validatePastedImages 在本地挡住明显超限的请求,避免白传 20 MiB 再被拒。
export function validatePastedImages(files: File[]): ImagePasteError | null {
    if (files.length > MAX_PASTE_IMAGES) return 'too-many'
    const total = files.reduce((sum, file) => sum + file.size, 0)
    if (total > MAX_PASTE_IMAGE_BYTES) return 'too-large'
    return null
}

// fileToBase64 读取图片并只返回 data URL 的 base64 部分;服务端要求标准
// base64,不接受 data: 前缀。
export function fileToBase64(file: File): Promise<string> {
    return new Promise((resolve, reject) => {
        const reader = new FileReader()
        reader.onload = () => {
            const result = typeof reader.result === 'string' ? reader.result : ''
            const comma = result.indexOf(',')
            if (comma < 0) {
                reject(new Error('invalid data URL'))
                return
            }
            resolve(result.slice(comma + 1))
        }
        reader.onerror = () => reject(reader.error ?? new Error('failed to read image'))
        reader.readAsDataURL(file)
    })
}
