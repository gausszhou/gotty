// 触控按键栏与终端输入共享的命令/按键名,避免联合类型在组件间重复声明。
export type ModifierKey = 'ctrl' | 'alt'

// 终端自带的特殊键(由 Terminal.sendKey 按 DECCKM 状态编码成转义序列)
export type TerminalKey = 'esc' | 'tab' | 'left' | 'up' | 'down' | 'right'

// 按键栏可发出的全部命令(修饰键 + 特殊键 + 剪贴板动作)
export type KeybarCommand = ModifierKey | TerminalKey | 'copy' | 'paste'
