package api

// Options configures the HTTP/WebSocket server.
type Options struct {
	Address     string `json:"address" flagName:"address" flagSName:"a" flagDescribe:"IP address to listen (or keyword: localhost / lan / all)" default:"127.0.0.1"`
	Port        string `json:"port" flagName:"port" flagSName:"p" flagDescribe:"Port number to listen" default:"9049"`
	PermitWrite bool   `json:"permit_write" flagName:"permit-write" flagSName:"w" flagDescribe:"Permit clients to write to the TTY (BE CAREFUL)" default:"true"`

	// SessionCreateToken, when non-empty, makes POST /api/sessions require the
	// X-Gotty-Create-Token header. It exists for in-process helpers that boot the
	// full unauthenticated API on loopback (the browser capture engine): the
	// helper creates sessions itself, while another local principal that finds
	// the ephemeral port cannot. No CLI flag — it is set programmatically, so an
	// operator cannot accidentally publish it.
	SessionCreateToken string `json:"-"`

	TitleFormat     string `json:"title_format" flagName:"title-format" flagDescribe:"Title format of browser window" default:"GoTTY - {{ .command }}@{{ .hostname }}"`
	EnableReconnect bool   `json:"enable_reconnect" flagName:"reconnect" flagDescribe:"Enable reconnection" default:"false"`
	ReconnectTime   int    `json:"reconnect_time" flagName:"reconnect-time" flagDescribe:"Time to reconnect" default:"10"`

	MaxSession int `json:"max_session" flagName:"max-session" flagDescribe:"Maximum number of concurrent sessions (0 to disable)" default:"0"`

	// Mirror keeps a per-session VT-emulated screen grid (tee of the PTY
	// output) that powers the agent-driving API: GET /api/sessions/{id}/screen
	// and POST /api/sessions/{id}/wait. Disabling it drops the mirror memory
	// cost and makes those endpoints return 503.
	Mirror bool `json:"mirror" flagName:"mirror" flagDescribe:"Keep a screen mirror per session for the agent API (GET /screen, POST /wait)" default:"true"`

	// AnswerQueries answers terminal queries (DA/DSR/DECRQM/OSC colors)
	// from the screen mirror when no browser client is attached — the
	// browser's own xterm answers them otherwise. Full-screen programs
	// (vim, htop, mc) block on these queries at startup, so leaving this
	// on is what lets the agent-driving API work without a client.
	AnswerQueries bool `json:"answer_queries" flagName:"answer-queries" flagDescribe:"Answer terminal queries when no browser client is attached" default:"true"`

	// Scrollback is how many history lines each session mirror keeps.
	// x/vt defaults to 10000 lines (≈130MB per 120-column session), so the
	// default is lowered; 0 disables history entirely and makes the
	// `part=scrollback` read answer 503. A session-level `scrollback`
	// creation parameter overrides it.
	Scrollback int `json:"scrollback" flagName:"scrollback" flagDescribe:"Scrollback lines kept per session mirror (0 disables history)" default:"1000"`

	// Font/FontSize drive native PNG rasterization (GET /screen?format=png).
	// Font empty uses the embedded Go Mono (Latin only); a path to a
	// CJK-capable TTF/OTF renders CJK instead of tofu boxes. Only single-font
	// SFNT files are supported — font collections (.ttc/.otc, e.g. the
	// fonts-noto-cjk package) are rejected with an explicit parse error, not
	// silently ignored. An unreadable font is an error, never a silent
	// fallback.
	Font     string `json:"font" flagName:"font" flagDescribe:"TTF/OTF font file for native PNG rasterization (single font; .ttc collections unsupported; empty = embedded Go Mono)" default:""`
	FontSize int    `json:"font_size" flagName:"font-size" flagDescribe:"Font size in points for native PNG rasterization (0 = derive from cell height)" default:"0"`

	// Timeout 是会话淘汰策略:超过该秒数没有任何客户端附着(浏览器全关/
	// 断连)即销毁 PTY 进程;会话记录保留,可凭 id 重新运行。默认 900s。
	Timeout int `json:"timeout" flagName:"timeout" flagDescribe:"Idle timeout seconds for destroying unattached sessions (0 to disable)" default:"900"`

	// SessionFile persists the session history (restart-safe). Empty disables it.
	SessionFile string `json:"session_file" flagName:"session-file" flagDescribe:"File path to persist session history (empty disables, default: ~/.gotty/sessions.json)" default:"~/.gotty/sessions.json"`

	// ForwardsFile persists the port-forwarding list edited from the settings
	// dialog (docs/feat/0009). Empty keeps the list in memory only.
	ForwardsFile string `json:"forwards_file" flagName:"forwards-file" flagDescribe:"File path to persist port forwards (empty = memory only, default: ~/.gotty/forwards.json)" default:"~/.gotty/forwards.json"`

	// EnableForwards turns the port-forwarding subsystem on. It is set
	// programmatically by `gotty serve` only: embedded servers (the capture
	// browser engine) must never read the operator's file or open listeners.
	EnableForwards bool `json:"-"`

	// TitleFile persists the deployment-wide page title (browser tab title,
	// set from the settings dialog). Empty disables persistence (memory only).
	TitleFile string `json:"title_file" flagName:"title-file" flagDescribe:"File path to persist the page title (empty disables, default: ~/.gotty/title.json)" default:"~/.gotty/title.json"`

	// LogFile writes the server log to a file (in addition to the console).
	// Empty means console only.
	LogFile string `json:"log_file" flagName:"log-file" flagDescribe:"Server log file path (empty = console only, default: ~/.gotty/logs/gotty.log)" default:"~/.gotty/logs/gotty.log"`

	// LogMaxSizeMiB is the size cap of a single log file in MiB: reaching it
	// rotates the file (gotty.log → gotty.log.1 → …). 0 disables rotation,
	// which means the log grows without bound.
	LogMaxSizeMiB int `json:"log_max_size_mib" flagName:"log-max-size" flagDescribe:"Rotate the server log after this many MiB (0 disables rotation)" default:"10"`
	// LogMaxBackups is how many rotated files to keep (gotty.log.1 …
	// gotty.log.N); the oldest one is dropped on each rotation.
	LogMaxBackups int `json:"log_max_backups" flagName:"log-max-backups" flagDescribe:"Number of rotated log files to keep (oldest is dropped, 0 disables rotation)" default:"3"`

	Width    int    `json:"width" flagName:"width" flagDescribe:"Static width of the screen, 0(default) means dynamically resize" default:"0"`
	Height   int    `json:"height" flagName:"height" flagDescribe:"Static height of the screen, 0(default) means dynamically resize" default:"0"`
	WSOrigin string `json:"ws_origin" flagName:"ws-origin" flagDescribe:"A regular expression that matches origin URLs to be accepted by WebSocket" default:""`
	// WSCompress enables RFC 7692 permessage-deflate on browser WebSockets
	// (multiplexer + viewer + monitor). Terminal output is ANSI text and
	// compresses well on slow links; context takeover fits repeated TUI
	// redraws. Browsers that do not offer the extension (Safari) simply stay
	// uncompressed; disable with --ws-compress=false to save server CPU.
	WSCompress bool   `json:"ws_compress" flagName:"ws-compress" flagDescribe:"Enable WebSocket permessage-deflate compression for terminal traffic" default:"true"`
	Term       string `json:"term" flagName:"term" flagDescribe:"Terminal name to use on the browser (xterm)" default:"xterm-256color"`

	EnableTLS  bool   `json:"enable_tls" flagName:"tls" flagSName:"t" flagDescribe:"Enable TLS/SSL" default:"false"`
	TLSCrtFile string `json:"tls_crt_file" flagName:"tls-crt" flagDescribe:"TLS/SSL certificate file path" default:"~/.gotty.crt"`
	TLSKeyFile string `json:"tls_key_file" flagName:"tls-key" flagDescribe:"TLS/SSL key file path" default:"~/.gotty.key"`

	// TitleVariables fills out the window title template (set by main).
	TitleVariables map[string]interface{} `json:"-"`
	// Preferences is sent to the client as a SetPreferences frame.
	Preferences map[string]interface{} `json:"preferences"`
	// DefaultCommand is used when a session is created without an explicit command.
	DefaultCommand string   `json:"-"`
	DefaultArgs    []string `json:"-"`
}
