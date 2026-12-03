// Package browser implements the gotty capture browser engine: it boots
// an ephemeral in-process gotty server (see NewEmbeddedServer) and drives
// the real web terminal in a headless Chrome for pixel-perfect
// screenshots of terminal output.
//
// It lives in its own package (not in capture) so the capture package
// stays a pure VT-emulation/render library without the chromedp
// dependency — the browser engine is an orchestration concern, not part
// of the emulator.
package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/gausszhou/gotty/internal/capture"
	"github.com/gausszhou/gotty/internal/utils"
)

// logf is the browser engine's diagnostic logger (mirrors the server log).
func logf(format string, args ...interface{}) { log.Printf(format, args...) }

// BrowserOptions parameterizes a browser-engine capture.
type BrowserOptions struct {
	// Command/Args run in a new session (Shell syntax via `sh -c "..."`).
	Command string
	Args    []string

	// SessionID attaches the existing session instead of creating one.
	SessionID string

	// Cols/Rows fix the terminal and PTY size (defaults 120x30).
	Cols int
	Rows int

	// WaitMs captures when page output has been silent for that long.
	WaitMs int

	// Timeout bounds the whole run; on expiry the current screen is
	// returned with TimedOut set (0 = 30s default).
	Timeout time.Duration

	// Marker captures when this string appears in the rendered text tail.
	Marker string

	// BrowserPath reuses an existing Chrome/Chromium binary; empty looks
	// it up in PATH (google-chrome, chromium, …).
	BrowserPath string

	// CreateToken is the token NewEmbeddedServer requires on
	// POST /api/sessions. Empty leaves the endpoint ungated (a plain server).
	CreateToken string

	// GIF enables animated recording: frames are screenshots taken at
	// ~FPS during the run and returned in Frames for the caller to encode
	// (nil = single screenshot, the --format png behavior).
	GIF *capture.GifOptions
}

// BrowserResult is the pixel-perfect rendering result from the real page.
type BrowserResult struct {
	PNG []byte
	// Frames/GIFEnd are set in GIF mode: the recorded (quantized) frames and
	// the stop-condition instant used as the last frame's delay anchor.
	Frames     []capture.GifFrame
	GIFEnd     time.Time
	SessionID  string
	StopReason capture.StopReason
	TimedOut   bool
	Duration   time.Duration
}

// RunBrowser renders the command through the real gotty web terminal in a
// headless Chrome and screenshots the terminal element: pixel-perfect text
// (real fonts, CJK, emoji) and graphics-protocol images, at the cost of a
// Chromium dependency and seconds of runtime.
//
// base is the URL of a running gotty server (127.0.0.1), typically an
// ephemeral one booted by the caller — cmd/capture.go or the e2e tests —
// via api.NewEmbeddedServer; capture itself must not import api/session
// (the session layer's screen mirror depends on capture, and a
// capture → api/session edge would create an import cycle).
func RunBrowser(base string, opts BrowserOptions) (*BrowserResult, error) {
	cols, rows := opts.Cols, opts.Rows
	if cols <= 0 {
		cols = 120
	}
	if rows <= 0 {
		rows = 30
	}
	if opts.WaitMs < 0 {
		opts.WaitMs = 0
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 30 * time.Second
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// 1) 创建(或复用)会话
	sid := opts.SessionID
	if sid == "" {
		sid = utils.RandomString(16)
		if err := createRemoteSession(ctx, base, opts.CreateToken, sid, opts.Command, opts.Args, cols, rows); err != nil {
			return nil, err
		}
	}
	defer func() {
		_ = deleteRemoteSession(context.Background(), base, sid)
	}()

	// 3) headless Chrome 打开渲染页
	allocOpts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", true),
		chromedp.Flag("hide-scrollbars", true),
		chromedp.NoFirstRun,
		chromedp.NoDefaultBrowserCheck,
	)
	if opts.BrowserPath != "" {
		allocOpts = append(allocOpts, chromedp.ExecPath(opts.BrowserPath))
	}
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(ctx, allocOpts...)
	defer cancelAlloc()
	pageCtx, cancelPage := chromedp.NewContext(allocCtx)
	defer cancelPage()

	start := time.Now()
	captureURL := fmt.Sprintf("%s/#/capture/%s?cols=%d&rows=%d", base, sid, cols, rows)
	logf("browser: navigate %s", captureURL)
	if err := chromedp.Run(pageCtx, chromedp.Navigate(captureURL)); err != nil {
		return nil, fmt.Errorf("navigate: %w", err)
	}
	logf("browser: navigated, waiting for render-ready")

	// 4) 等待"渲染就绪"(页面收到握手标记);失败信号直接报错
	if err := waitFor(pageCtx, opts.Timeout, func(ctx context.Context) (bool, error) {
		var ready bool
		if err := chromedp.Run(ctx, chromedp.Evaluate(`window.__gottyCaptureReady === true`, &ready)); err != nil {
			return false, err
		}
		if ready {
			return true, nil
		}
		var errMsg string
		if err := chromedp.Run(ctx, chromedp.Evaluate(`window.__gottyCaptureError || ''`, &errMsg)); err != nil {
			return false, err
		}
		if errMsg != "" {
			return false, fmt.Errorf("capture page: %s", errMsg)
		}
		return false, nil
	}); err != nil {
		return nil, err
	}
	time.Sleep(50 * time.Millisecond) // 让首帧渲染完成
	logf("browser: render ready, waiting for stop condition")

	// 视口对齐终端尺寸(capture 页无 UI 杂项;compositor 截图不受
	// preserveDrawingBuffer 限制;元素级 Screenshot 在 headless 下不稳,
	// 故用视口定尺寸 + 全页截图)。GIF 模式每帧都要截图,先设一次。
	if err := chromedp.Run(pageCtx, chromedp.EmulateViewport(int64(cols*9), int64(rows*18))); err != nil {
		return nil, fmt.Errorf("emulate viewport: %w", err)
	}

	// 5) 渲染稳定判定:退出(REST)/marker 与静默(页面状态);
	//    GIF 模式在未触发停止条件时按帧率追加截图帧。
	result := &BrowserResult{SessionID: sid}
	var sampler *capture.GifSampler
	if opts.GIF != nil {
		sampler = capture.NewGifSampler(*opts.GIF, start)
	}

	// takeShot 截一帧整页图(单帧 10s 超时,避免卡死判定循环)。
	takeShot := func() ([]byte, error) {
		var shot []byte
		shotCtx, shotCancel := context.WithTimeout(pageCtx, 10*time.Second)
		defer shotCancel()
		err := chromedp.Run(shotCtx, chromedp.CaptureScreenshot(&shot))
		return shot, err
	}
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	timeoutTimer := time.NewTimer(opts.Timeout)
	defer timeoutTimer.Stop()
loop:
	for {
		select {
		case <-timeoutTimer.C:
			result.TimedOut = true
			result.StopReason = capture.StopTimeout
			break loop
		case <-poll.C:
			var activity int64
			var tail string
			if err := chromedp.Run(pageCtx,
				chromedp.Evaluate(`window.__gottyLastActivity || 0`, &activity),
				chromedp.Evaluate(`window.__gottyTextTail || ''`, &tail),
			); err != nil {
				return nil, err
			}
			// marker 先于退出判定:捕获对象是屏幕内容——即便进程在页面
			// 附着前就已退出,重放出来的输出同样包含 marker。慢速 Chrome
			// 冷启动下命令常在附着前结束,先查退出会让 marker 场景错误
			// 返回 exit(CI 上 TestBrowserEngineMarker 的确定性失败)。
			if opts.Marker != "" && strings.Contains(tail, opts.Marker) {
				result.StopReason = capture.StopMarker
				break loop
			}
			exited, err := sessionExited(ctx, base, sid)
			if err != nil {
				return nil, err
			}
			if exited {
				result.StopReason = capture.StopExit
				break loop
			}
			if opts.WaitMs > 0 && activity > 0 &&
				time.Since(time.UnixMilli(activity)) >= time.Duration(opts.WaitMs)*time.Millisecond {
				result.StopReason = capture.StopQuiet
				break loop
			}
			// 停止条件未触发:GIF 模式按帧率采样(截图 ~100-300ms/张,
			// 实际帧率低于 --gif-fps 时自然降速)。
			if sampler != nil {
				sampler.TrySample(time.Now(), func() image.Image {
					shot, err := takeShot()
					if err != nil {
						logf("browser: gif frame screenshot: %v", err)
						return nil
					}
					img, err := png.Decode(bytes.NewReader(shot))
					if err != nil {
						logf("browser: gif frame decode: %v", err)
						return nil
					}
					return img
				})
			}
		}
	}

	// 6) 停止条件满足后,给图形协议图片的异步渲染留出时间(进程可能刚退出)
	time.Sleep(400 * time.Millisecond)

	if sampler != nil {
		// 6b) GIF:补一帧收尾(覆盖停止时刻),编码交给调用方。
		stopAt := time.Now()
		shot, err := takeShot()
		if err != nil {
			return nil, fmt.Errorf("final screenshot: %w", err)
		}
		img, err := png.Decode(bytes.NewReader(shot))
		if err != nil {
			return nil, fmt.Errorf("final screenshot decode: %w", err)
		}
		sampler.Force(stopAt, img)
		logf("browser: stop=%s, gif frames=%d", result.StopReason, sampler.Count())
		result.Frames, result.GIFEnd = sampler.Snapshot()
		result.Duration = time.Since(start)
		return result, nil
	}

	// 6b) PNG:停止后截一帧整页图
	logf("browser: stop=%s, taking screenshot", result.StopReason)
	shot, err := takeShot()
	if err != nil {
		return nil, fmt.Errorf("screenshot: %w", err)
	}
	logf("browser: screenshot %d bytes", len(shot))
	result.PNG = shot
	result.Duration = time.Since(start)
	return result, nil
}

// waitFor polls cond until it returns true, the deadline passes, or an error.
func waitFor(ctx context.Context, timeout time.Duration, cond func(context.Context) (bool, error)) error {
	deadline := time.Now().Add(timeout)
	for {
		ok, err := cond(ctx)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("capture page did not become ready within %s", timeout)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func createRemoteSession(ctx context.Context, base, token, sid, command string, args []string, cols, rows int) error {
	body, _ := json.Marshal(map[string]any{
		"id": sid, "command": command, "args": args,
		"width": cols, "height": rows,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/sessions", bytes.NewReader(body))
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("X-Gotty-Create-Token", token)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("create session: %s", strings.TrimSpace(string(b)))
	}
	return nil
}

func sessionExited(ctx context.Context, base, sid string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/sessions/"+sid, nil)
	if err != nil {
		return false, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return true, nil // 会话没了(被销毁/清理)
	}
	var info struct {
		Exited bool `json:"exited"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return false, err
	}
	return info.Exited, nil
}

func deleteRemoteSession(ctx context.Context, base, sid string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, base+"/api/sessions/"+sid, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}
