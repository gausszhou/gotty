package capture

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"strings"

	"github.com/mattn/go-sixel"
	_ "golang.org/x/image/webp" // 让 image.Decode 支持 WebP
)

// ImageProtocol identifies the graphics protocol a captured image came from.
type ImageProtocol string

const (
	// ProtoKitty marks images transmitted via the kitty graphics protocol.
	ProtoKitty ImageProtocol = "kitty"
	// ProtoSixel marks sixel-decoded images.
	ProtoSixel ImageProtocol = "sixel"
	// ProtoITerm2 marks iTerm2 inline images (OSC 1337).
	ProtoITerm2 ImageProtocol = "iterm2"

	// kittyPlaceholder is the kitty graphics unicode placeholder cell.
	kittyPlaceholder = rune(0x10EEEE)
)

// Bounds on the inline-graphics pipeline. A session's output stream is
// attacker-controlled (any client that can create a session runs its own
// command; --permit-write defaults to true), so every step that allocates from
// that stream needs a ceiling: the chunk reassembly buffer, the zlib expansion,
// one decoded image, and the per-session retention list that every screen read
// re-serialises.
const (
	// maxKittyPendingBytes caps the cross-chunk kitty reassembly. gfxBufLimit
	// bounds a single ESC-framed sequence; a chunked transmission is many
	// sequences, and an attacker can simply never send the terminating m=0.
	maxKittyPendingBytes = gfxBufLimit
	// maxInflatedBytes caps one zlib expansion (deflate reaches ~1000:1).
	maxInflatedBytes = 32 << 20
	// maxImagePixels caps one decoded image. 16M pixels ≈ 64 MB RGBA and still
	// covers 4K (8.3M) and a 5K screenshot (14.7M).
	maxImagePixels = 16 << 20
	// maxImageAssetBytes caps one retained data URI (base64 of the original
	// transfer), which GET /screen?format=json serialises in full.
	maxImageAssetBytes = 8 << 20
	// maxRetainedImages / maxRetainedImageBytes cap e.images: decoded pixels
	// plus data URI are kept for the session's life and re-serialised (json) or
	// re-rasterised (png) on every read, so the oldest entries are evicted.
	maxRetainedImages      = 32
	maxRetainedImageBytes  = 32 << 20
	maxRetainedImagePixels = 16 << 20
)

// ImageAsset is one image extracted from the output stream: decoded pixels
// plus its placement on the screen grid.
type ImageAsset struct {
	Protocol ImageProtocol
	Row      int // placement origin (grid cell)
	Col      int
	CellCols int // occupied columns (grid cells)
	CellRows int // occupied rows (grid cells)
	Width    int // source/display pixel width
	Height   int // source/display pixel height
	MIME     string
	DataURI  string

	img image.Image // decoded pixels, used by the PNG renderer
}

// kittyPending accumulates one kitty transmission across chunks (m=1…0).
// Only the first chunk carries the full parameter set.
type kittyPending struct {
	keys map[string]string
	data []byte
}

// ---------------------------------------------------------------------------
// emulator-side extraction: the writer feeds raw bytes to both the VT state
// machine and these protocol recognizers.

// handleAPC processes a complete APC payload (ESC _ … ESC \) — the kitty
// graphics protocol transport.
func (e *Emulator) handleAPC(payload []byte) {
	if len(payload) == 0 || payload[0] != 'G' {
		return // non-graphics APC: ignore
	}
	body := payload[1:]
	head, data, _ := strings.Cut(string(body), ";")
	keys := parseKittyKeys(head)

	switch keys["a"] {
	case "q", "r", "D", "c", "f": // query/respond/delete/combine/frame: ignore
		return
	case "p": // display previously transmitted image by id: not supported yet
		return
	}

	if keys["m"] == "1" {
		// 分片续传:首块参数被记住,数据累积,直到 m=0 才渲染。
		if len(e.kittyPending.data)+len(data) > maxKittyPendingBytes {
			// 超预算就丢整条传输:m=0 由发送方决定,不设上限等于把堆交给它。
			e.kittyPending = kittyPending{}
			return
		}
		if len(e.kittyPending.data) == 0 && e.kittyPending.keys == nil {
			e.kittyPending.keys = keys
		}
		e.kittyPending.data = append(e.kittyPending.data, data...)
		return
	}

	// 单块传输,或分片的最后一块(m=0)
	if len(e.kittyPending.data) > 0 {
		e.kittyPending.data = append(e.kittyPending.data, data...)
		firstKeys := e.kittyPending.keys // 参数以首块为准
		dataBytes := e.kittyPending.data
		e.kittyPending = kittyPending{}
		e.finishKitty(firstKeys, dataBytes)
		return
	}
	e.finishKitty(keys, []byte(data))
	e.kittyPending = kittyPending{}
}

// finishKitty decodes a complete kitty transmission and places it at the
// current cursor position. The accumulated payload is base64; f=24/32 raw
// pixel modes additionally honor the s/v dimensions from the control keys.
func (e *Emulator) finishKitty(keys map[string]string, payload []byte) {
	if len(payload) == 0 {
		return
	}
	raw, err := base64.StdEncoding.DecodeString(string(payload))
	if err != nil {
		return
	}
	if keys["o"] == "z" {
		zr, zerr := zlib.NewReader(bytes.NewReader(raw))
		if zerr != nil {
			return
		}
		defer zr.Close()
		// Bound the expansion: the compressed transfer is capped, the ratio is
		// not, so an unlisted io.ReadAll would allocate whatever the stream
		// claims.
		raw, err = io.ReadAll(io.LimitReader(zr, maxInflatedBytes+1))
		if err != nil || len(raw) > maxInflatedBytes {
			return
		}
	}

	var img image.Image
	var mime string
	switch keys["f"] {
	case "24", "32":
		w := atoi(keys["s"])
		h := atoi(keys["v"])
		if w <= 0 || h <= 0 {
			return
		}
		img, mime = rawToImage(raw, w, h, keys["f"] == "32")
	default: // 100 (PNG), 101 (JPEG), 102 (WebP), anything image.Decode knows
		decoded, derr := decodeImage(raw)
		if derr != nil {
			return
		}
		img, mime = decoded, mimeDetect(raw)
	}
	if img == nil {
		return
	}
	e.addImage(ProtoKitty, img, mime, raw, keys)
}

// handleOSC processes a complete OSC payload (… BEL or … ESC \), as framed
// by the emulator's byte scanner. OSC 10/11/12 color queries are answered
// by the underlying x/vt emulator itself; here only the iTerm2 inline-image
// form (OSC 1337;File=…;inline=1:<base64>) is extracted; other OSC payloads
// (titles, clipboard) are ignored.
func (e *Emulator) handleOSC(osc []byte) {
	const prefix = "1337;File="
	if !bytes.HasPrefix(osc, []byte(prefix)) {
		return
	}
	rest := osc[len(prefix):]
	head, b64, ok := bytes.Cut(rest, []byte(":"))
	if !ok || !bytes.Contains(head, []byte("inline=1")) {
		return // only inline=1 images render on-screen
	}
	data, err := base64.StdEncoding.DecodeString(string(b64))
	if err != nil || len(data) > maxImageAssetBytes {
		return
	}
	img, err := decodeImage(data)
	if err != nil {
		return
	}
	// iTerm2: image height = one cell row, width keeps the pixel aspect.
	mime := mimeDetect(data)
	cellCols := 1
	if img.Bounds().Dy() > 0 {
		cellCols = max(1, int(float64(img.Bounds().Dx())*float64(e.cellH)/
			float64(img.Bounds().Dy())/float64(e.cellW)+0.5))
	}
	x, y := e.cursorXY()
	a := ImageAsset{
		Protocol: ProtoITerm2,
		Row:      y,
		Col:      x,
		CellCols: cellCols,
		CellRows: 1,
		Width:    img.Bounds().Dx(),
		Height:   img.Bounds().Dy(),
		MIME:     mime,
		DataURI:  dataURI(mime, data),
		img:      img,
	}
	e.retainImage(a)
}

// handleDCS inspects a completed DCS payload (ESC P … ESC \). Sixel data
// starts with 'q'; everything else is ignored.
func (e *Emulator) handleDCS(dcs []byte) {
	// sixel introducer 'q' 前可以有参数(如 ESC P 0;0;8 q …),数据在 q 之后
	qi := bytes.IndexByte(dcs, 'q')
	if qi < 0 {
		return
	}
	// go-sixel 的 Decoder 需要完整 DCS 序列(ESC P … q … ST);emulator 收集
	// 的内容不含定界的 ESC \,这里重建为 ESC P q + 数据 + ST。
	feed := make([]byte, 0, len(dcs)-qi+5)
	feed = append(feed, 0x1b, 'P', 'q')
	feed = append(feed, dcs[qi+1:]...)
	feed = append(feed, 0x1b, '\\')
	// go-sixel 直接从光栅属性("Pan;Pad;Ph;Pv)里的尺寸分配 image.NRGBA,
	// 越界尺寸会让它 panic 或申请巨量内存;先按同一组参数拒绝超预算的尺寸。
	if w, h, ok := sixelRasterSize(dcs[qi+1:]); ok {
		if err := checkImagePixels(w, h); err != nil {
			return
		}
	}
	img, err := sixelDecode(feed)
	if err != nil || img == nil {
		return
	}
	b, err := encodePNG(img)
	if err != nil {
		return
	}
	if len(b) > maxImageAssetBytes {
		return // one asset over the retention budget: drop it, not the list
	}
	x, y := e.cursorXY()
	a := ImageAsset{
		Protocol: ProtoSixel,
		Row:      y,
		Col:      x,
		CellCols: min(e.Cols()-x, max(1, intDivCeil(img.Bounds().Dx(), e.cellW))),
		CellRows: min(e.Rows()-y, max(1, intDivCeil(img.Bounds().Dy(), e.cellH))),
		Width:    img.Bounds().Dx(),
		Height:   img.Bounds().Dy(),
		MIME:     "image/png",
		DataURI:  dataURI("image/png", b),
		img:      img,
	}
	e.retainImage(a)
}

// sixelRasterSize extracts the declared pixel size from a sixel payload's
// raster attributes ("Pan;Pad;Ph;Pv), when present. ok is false when the
// payload declares no raster attributes (go-sixel then infers the size from
// the data itself, and the decoder's own bounds apply).
func sixelRasterSize(payload []byte) (w, h int, ok bool) {
	qi := bytes.IndexByte(payload, '"')
	if qi < 0 {
		return 0, 0, false
	}
	fields := bytes.SplitN(payload[qi+1:], []byte(";"), 5)
	if len(fields) < 4 {
		return 0, 0, false
	}
	// Fields are Pan;Pad;Ph;Pv; the last one runs into the first colour
	// introducer ('#') or data, so only its leading digits are the size.
	ph := leadingInt(fields[2])
	pv := leadingInt(fields[3])
	if ph <= 0 || pv <= 0 {
		return 0, 0, false
	}
	return ph, pv, true
}

// leadingInt parses the decimal prefix of b, stopping at the first non-digit.
func leadingInt(b []byte) int {
	n := 0
	for _, c := range b {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
		if n > 1<<30 {
			return 0
		}
	}
	return n
}

// sixelDecode runs go-sixel under a recover: the decoder panics on overflowing
// raster attributes (image.NewNRGBA panics on a negative/overflowing
// rectangle), and this code runs in the session output pump, which has no
// recover of its own - a panic there terminates the process and every session.
func sixelDecode(feed []byte) (img image.Image, err error) {
	defer func() {
		if r := recover(); r != nil {
			img, err = nil, fmt.Errorf("sixel decoder panic: %v", r)
		}
	}()
	dec := sixel.NewDecoder(bytes.NewReader(feed))
	err = dec.Decode(&img)
	return img, err
}

// retainImage appends an asset under the per-session retention budget,
// evicting the oldest entries first. Decoded pixels and the base64 data URI
// stay alive for the session's life and are re-serialised (json) or
// re-rasterised (png) on every screen read, so the list must be bounded in
// count, encoded bytes and pixels; a single asset over budget is dropped
// instead of wiping the list.
func (e *Emulator) retainImage(a ImageAsset) {
	pixels := int64(max(a.Width, 0)) * int64(max(a.Height, 0))
	if len(a.DataURI) > maxImageAssetBytes || pixels > maxImagePixels {
		return
	}
	for len(e.images) > 0 && (len(e.images) >= maxRetainedImages ||
		e.imageBytes+len(a.DataURI) > maxRetainedImageBytes ||
		int64(e.imagePixels)+pixels > maxRetainedImagePixels) {
		e.imageBytes -= len(e.images[0].DataURI)
		e.imagePixels -= e.images[0].Width * e.images[0].Height
		copy(e.images, e.images[1:])
		e.images[len(e.images)-1] = ImageAsset{}
		e.images = e.images[:len(e.images)-1]
	}
	e.images = append(e.images, a)
	e.imageBytes += len(a.DataURI)
	e.imagePixels += a.Width * a.Height
}

// addImage finishes a kitty transmission: placement at the cursor, optional
// c/r cell-rectangle, cursor movement per the protocol spec.
func (e *Emulator) addImage(proto ImageProtocol, img image.Image, mime string, raw []byte, keys map[string]string) {
	if len(raw) > maxImageAssetBytes {
		return // the data URI would dominate the retention budget
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	x, y := e.cursorXY()
	// c/r specify the display rectangle in cells; otherwise scale by pixels.
	cellCols, cellRows := atoi(keys["c"]), atoi(keys["r"])
	if cellCols <= 0 && cellRows <= 0 {
		cellCols = max(1, intDivCeil(w, e.cellW))
		cellRows = max(1, intDivCeil(h, e.cellH))
	} else if cellCols <= 0 {
		cellCols = max(1, intDivCeil(w*cellRows, h))
	} else if cellRows <= 0 {
		cellRows = max(1, intDivCeil(h*cellCols, w))
	}
	cellCols = min(e.Cols()-x, cellCols)
	cellRows = min(e.Rows()-y, cellRows)
	if cellCols <= 0 || cellRows <= 0 {
		return
	}

	a := ImageAsset{
		Protocol: proto,
		Row:      y,
		Col:      x,
		CellCols: cellCols,
		CellRows: cellRows,
		Width:    w,
		Height:   h,
		MIME:     mime,
		DataURI:  dataURI(mime, raw),
		img:      img,
	}
	e.retainImage(a)

	// Per the spec the cursor moves right by the placement width and down by
	// its height (wrapping at the right edge).
	nx, ny := x+cellCols, y
	if nx >= e.Cols() {
		ny = min(e.Rows()-1, y+1)
		nx = 0
	}
	ny = min(e.Rows()-1, ny+max(0, cellRows-1))
	e.moveCursorTo(ny, nx)
}

// ---------------------------------------------------------------------------
// helpers

// parseKittyKeys splits a kitty transmission control header on commas.
func parseKittyKeys(head string) map[string]string {
	keys := make(map[string]string)
	for _, part := range strings.Split(head, ",") {
		k, v, ok := strings.Cut(part, "=")
		if ok {
			keys[k] = v
		}
	}
	return keys
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
		if n > 1<<30 {
			return 0
		}
	}
	return n
}

func intDivCeil(a, b int) int {
	if b <= 0 {
		return 1
	}
	return (a + b - 1) / b
}

// rawToImage builds an image from f=24/f=32 raw pixel data.
func rawToImage(data []byte, w, h int, alpha bool) (image.Image, string) {
	bpp := 3
	if alpha {
		bpp = 4
	}
	if err := checkImagePixels(w, h); err != nil {
		return nil, ""
	}
	need := w * h * bpp // safe: w*h is bounded by maxImagePixels above
	if len(data) < need {
		return nil, ""
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			off := (y*w + x) * bpp
			if alpha {
				img.SetNRGBA(x, y, color.NRGBA{
					R: data[off], G: data[off+1], B: data[off+2], A: data[off+3],
				})
			} else {
				img.SetNRGBA(x, y, color.NRGBA{
					R: data[off], G: data[off+1], B: data[off+2], A: 0xff,
				})
			}
		}
	}
	return img, "image/png"
}

// checkImagePixels rejects a decoded image whose dimensions exceed the budget.
func checkImagePixels(w, h int) error {
	if w <= 0 || h <= 0 {
		return fmt.Errorf("image has non-positive dimensions %dx%d", w, h)
	}
	if int64(w)*int64(h) > maxImagePixels {
		return fmt.Errorf("image %dx%d exceeds the %d pixel budget", w, h, maxImagePixels)
	}
	return nil
}

// decodeImage decodes a bounded image: the config header is checked before the
// pixel buffer is allocated, and the decoder runs under a recover because the
// stdlib image constructors panic on overflowing rectangles (a panic here would
// kill the whole server: the output pump has no recover).
func decodeImage(data []byte) (img image.Image, err error) {
	cfg, _, cerr := image.DecodeConfig(bytes.NewReader(data))
	if cerr != nil {
		return nil, cerr
	}
	if err := checkImagePixels(cfg.Width, cfg.Height); err != nil {
		return nil, err
	}
	defer func() {
		if r := recover(); r != nil {
			img, err = nil, fmt.Errorf("image decoder panic: %v", r)
		}
	}()
	img, _, err = image.Decode(bytes.NewReader(data))
	return img, err
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func dataURI(mime string, data []byte) string {
	if mime == "" {
		mime = "application/octet-stream"
	}
	return fmt.Sprintf("data:%s;base64,%s", mime, base64.StdEncoding.EncodeToString(data))
}

// mimeDetect sniffs PNG/JPEG/GIF/WebP from magic bytes.
func mimeDetect(b []byte) string {
	switch {
	case len(b) >= 8 && bytes.Equal(b[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}):
		return "image/png"
	case len(b) >= 3 && bytes.Equal(b[:3], []byte{0xff, 0xd8, 0xff}):
		return "image/jpeg"
	case len(b) >= 6 && (string(b[:6]) == "GIF87a" || string(b[:6]) == "GIF89a"):
		return "image/gif"
	case len(b) >= 12 && bytes.Equal(b[:4], []byte("RIFF")) && string(b[8:12]) == "WEBP":
		return "image/webp"
	default:
		return ""
	}
}
