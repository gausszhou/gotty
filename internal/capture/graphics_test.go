package capture

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/mattn/go-sixel"
)

// testPNGBytes builds a PNG of the given size and color.
func testPNGBytes(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func kittyAPC(params, data string) string {
	return "\x1b_G" + params + ";" + data + "\x1b\\"
}

func TestKittySingleFrame(t *testing.T) {
	e := NewEmulator(20, 10)
	raw := testPNGBytes(t, 2, 2, color.RGBA{R: 255, A: 255})
	write(t, e, kittyAPC("a=T,f=100,m=0", base64.StdEncoding.EncodeToString(raw)))

	images := e.Images()
	if len(images) != 1 {
		t.Fatalf("images = %d, want 1", len(images))
	}
	a := images[0]
	if a.Protocol != ProtoKitty {
		t.Errorf("protocol = %s, want kitty", a.Protocol)
	}
	if a.Row != 0 || a.Col != 0 {
		t.Errorf("placement = (%d,%d), want (0,0)", a.Row, a.Col)
	}
	if a.Width != 2 || a.Height != 2 {
		t.Errorf("size = %dx%d, want 2x2", a.Width, a.Height)
	}
	if a.CellCols != 1 || a.CellRows != 1 { // 2px / 9px cell → 1 cell
		t.Errorf("cells = %dx%d, want 1x1", a.CellCols, a.CellRows)
	}
	if !strings.HasPrefix(a.DataURI, "data:image/png;base64,") {
		t.Errorf("data URI = %q", a.DataURI)
	}
	if a.img == nil {
		t.Error("decoded image missing")
	}
}

func TestKittyChunked(t *testing.T) {
	e := NewEmulator(20, 10)
	raw := testPNGBytes(t, 2, 2, color.RGBA{B: 255, A: 255})
	b64 := base64.StdEncoding.EncodeToString(raw)
	// 第一块:完整参数 + m=1;后续块:仅 m=0
	split := len(b64) / 2
	write(t, e, kittyAPC("a=T,f=100,m=1", b64[:split]))
	write(t, e, kittyAPC("m=0", b64[split:]))

	if len(e.Images()) != 1 {
		t.Fatalf("chunked kitty images = %d, want 1", len(e.Images()))
	}
	if e.Images()[0].Row != 0 || e.Images()[0].Col != 0 {
		t.Errorf("placement = (%d,%d), want (0,0)", e.Images()[0].Row, e.Images()[0].Col)
	}
}

func TestKittyQueryActionsIgnored(t *testing.T) {
	e := NewEmulator(20, 10)
	write(t, e, kittyAPC("a=q,i=0", ""))
	write(t, e, kittyAPC("a=r,i=0", ""))
	write(t, e, kittyAPC("a=D,i=0", ""))
	if len(e.Images()) != 0 {
		t.Errorf("query/delete actions must not create images: %d", len(e.Images()))
	}
}

func TestKittyRawRGB(t *testing.T) {
	e := NewEmulator(20, 10)
	// f=24: 2x1 像素 RGB:红 + 绿
	data := []byte{255, 0, 0, 0, 255, 0}
	write(t, e, kittyAPC("a=T,f=24,s=2,v=1,m=0", base64.StdEncoding.EncodeToString(data)))
	if len(e.Images()) != 1 {
		t.Fatalf("raw kitty images = %d, want 1", len(e.Images()))
	}
	a := e.Images()[0]
	if a.Width != 2 || a.Height != 1 {
		t.Errorf("raw size = %dx%d, want 2x1", a.Width, a.Height)
	}
	c := a.img.At(0, 0)
	r, g, _, _ := c.RGBA()
	if r>>8 != 255 || g>>8 != 0 {
		t.Errorf("pixel0 = (%d,%d), want red", r>>8, g>>8)
	}
}

func TestKittyPlacementAfterText(t *testing.T) {
	e := NewEmulator(20, 10)
	write(t, e, "ab")                                          // 光标到 (0,2)
	raw := testPNGBytes(t, 18, 18, color.RGBA{R: 255, A: 255}) // 1x1 cell (9x18 out)
	write(t, e, kittyAPC("a=T,f=100,m=0", base64.StdEncoding.EncodeToString(raw)))
	a := e.Images()[0]
	if a.Row != 0 || a.Col != 2 {
		t.Errorf("placement = (%d,%d), want (0,2)", a.Row, a.Col)
	}
	// 协议规定放置后光标右移图片宽度、必要时下行
	if r, c := e.Cursor(); r != 0 || c != 4 {
		t.Errorf("cursor after placement = (%d,%d), want (0,4)", r, c)
	}
}

func TestITerm2Inline(t *testing.T) {
	e := NewEmulator(20, 10)
	raw := testPNGBytes(t, 18, 18, color.RGBA{R: 255, G: 255, A: 255})
	b64 := base64.StdEncoding.EncodeToString(raw)
	osc := "\x1b]1337;File=name=px.png;inline=1;size=18:" + b64 + "\x07"
	write(t, e, osc)

	if len(e.Images()) != 1 {
		t.Fatalf("iterm2 images = %d, want 1", len(e.Images()))
	}
	a := e.Images()[0]
	if a.Protocol != ProtoITerm2 {
		t.Errorf("protocol = %s, want iterm2", a.Protocol)
	}
	if a.CellRows != 1 {
		t.Errorf("cell_rows = %d, want 1 (one line tall)", a.CellRows)
	}
}

func TestOSC1337NonImageIgnored(t *testing.T) {
	e := NewEmulator(20, 10)
	write(t, e, "\x1b]1337;File=name=x.txt;size=4;inline=0:"+base64.StdEncoding.EncodeToString([]byte("nope"))+"\x07")
	write(t, e, "\x1b]0;window title\x07")
	if len(e.Images()) != 0 {
		t.Errorf("non-inline OSC must not create images: %d", len(e.Images()))
	}
}

func TestSixel(t *testing.T) {
	e := NewEmulator(20, 10)

	// 用 go-sixel 的编码器生成一个 4x4 红色 sixel 数据,再喂回仿真器
	src := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			src.Set(x, y, color.RGBA{R: 255, A: 255})
		}
	}
	var enc bytes.Buffer
	if err := sixel.NewEncoder(&enc).Encode(src); err != nil {
		t.Fatal(err)
	}
	out := enc.Bytes()
	t.Logf("sixel bytes: %d", len(out))

	// encoder 输出自带 ESC P<params>q 头;仿真器收到的完整 DCS 内容是
	// 「params q data」,提取 q 之后的数据(含 q)重新构造 DCS。
	qi := bytes.IndexByte(out, 'q')
	if qi < 0 {
		t.Fatalf("encoder output missing 'q': %q", out)
	}
	write(t, e, "\x1bP"+string(out[qi:]))
	if len(e.Images()) != 1 {
		t.Fatalf("sixel images = %d, want 1", len(e.Images()))
	}
	a := e.Images()[0]
	if a.Protocol != ProtoSixel {
		t.Errorf("protocol = %s, want sixel", a.Protocol)
	}
	if a.Width != 4 || a.Height != 4 {
		t.Errorf("size = %dx%d, want 4x4", a.Width, a.Height)
	}
}

func TestDCSNonSixelIgnored(t *testing.T) {
	e := NewEmulator(20, 10)
	write(t, e, "\x1bP1;2;3\x1b\\ok")
	if len(e.Images()) != 0 {
		t.Errorf("non-sixel DCS created images: %d", len(e.Images()))
	}
	if Text(e.Screen()) != "ok" {
		t.Errorf("text after DCS = %q", Text(e.Screen()))
	}
}

func TestBrokenBase64Ignored(t *testing.T) {
	e := NewEmulator(20, 10)
	write(t, e, kittyAPC("a=T,f=100,m=0", "!!!not-base64!!!"))
	write(t, e, "\x1b]1337;File=name=x;inline=1:%%%not-base64\x07")
	if len(e.Images()) != 0 {
		t.Errorf("broken payloads must be ignored, got %d images", len(e.Images()))
	}
}

func TestKittyPlaceholderSkipped(t *testing.T) {
	e := NewEmulator(20, 10)
	write(t, e, "a\U0010EEEeb") // kitty unicode placeholder 不渲染进文本
	if Text(e.Screen()) != "ab" {
		t.Errorf("text = %q, want ab", Text(e.Screen()))
	}
}

// ---------------------------------------------------------------------------
// 图形管线预算:每一处分配都必须有上限(输出流由会话创建者控制)

// kitty 分块续传不能无限累积:超预算就丢整条传输,m=0 永远不会来。
func TestKittyChunkAccumulatorBounded(t *testing.T) {
	e := NewEmulator(20, 10)
	e.kittyPending = kittyPending{
		keys: map[string]string{"a": "T", "m": "1"},
		data: make([]byte, maxKittyPendingBytes),
	}
	write(t, e, kittyAPC("a=T,f=100,m=1", "AAAA"))

	if len(e.kittyPending.data) != 0 || e.kittyPending.keys != nil {
		t.Fatalf("pending kept %d bytes after exceeding the budget", len(e.kittyPending.data))
	}
	if n := len(e.Images()); n != 0 {
		t.Fatalf("images = %d, want 0", n)
	}
}

// zlib 展开必须有上限:压缩比 ~1000:1,不能按流声明的大小分配。
func TestKittyZlibInflateBounded(t *testing.T) {
	e := NewEmulator(20, 10)
	// 声明 4 字节、实际展开 maxInflatedBytes+1 的 zlib 流。
	payload := testPNGBytes(t, 2, 2, color.RGBA{A: 255})
	_ = payload
	big := bytes.Repeat([]byte{0}, maxInflatedBytes+1)
	var compressed bytes.Buffer
	zw := zlib.NewWriter(&compressed)
	if _, err := zw.Write(big); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	data := base64.StdEncoding.EncodeToString(compressed.Bytes())
	write(t, e, kittyAPC("a=T,f=24,o=z,s=1,v=1,m=0", data))
	if n := len(e.Images()); n != 0 {
		t.Fatalf("images = %d, want 0 (inflated payload must be rejected)", n)
	}
}

// 单张图尺寸超预算时按 DecodeConfig 拒绝,不做像素分配。
func TestDecodeImageRejectsOversized(t *testing.T) {
	huge := pngWithDimensions(t, 60000, 60000)
	if _, err := decodeImage(huge); err == nil {
		t.Fatal("decodeImage accepted a 60000x60000 PNG")
	}
}

// pngWithDimensions returns a PNG whose IHDR claims w×h (CRC fixed up); the
// pixel data is irrelevant because the config check fires first.
func pngWithDimensions(t *testing.T, w, h uint32) []byte {
	t.Helper()
	base := testPNGBytes(t, 1, 1, color.RGBA{A: 255})
	out := append([]byte(nil), base...)
	binary.BigEndian.PutUint32(out[16:], w)
	binary.BigEndian.PutUint32(out[20:], h)
	crc := crc32.ChecksumIEEE(out[12:29]) // "IHDR" + 13 bytes of data
	binary.BigEndian.PutUint32(out[29:], crc)
	return out
}

// sixel 光栅属性在解码前被检查:超预算直接丢弃,且解码 panic(若有)不会
// 穿透到输出泵(仓库里没有 recover,穿透即进程死亡)。
func TestSixelRasterAttributesBounded(t *testing.T) {
	e := NewEmulator(80, 24)
	// 31 字节的 DCS:声明 1.6e9 × 1.6e9,4*1.6e9*1.6e9 已溢出 int。
	write(t, e, "\x1bPq\"1;1;1600000000;1600000000\x1b\\")
	if n := len(e.Images()); n != 0 {
		t.Fatalf("images = %d, want 0", n)
	}

	// 无光栅属性时也必须在 recover 内解码:构造一个畸形的 sixel 载荷。
	write(t, e, "\x1bPq#0;2;0;0;0!!\x1b\\")
	if n := len(e.Images()); n != 0 {
		t.Fatalf("images = %d, want 0 for malformed sixel", n)
	}
}

func TestSixelRasterSize(t *testing.T) {
	cases := []struct {
		payload string
		w, h    int
		ok      bool
	}{
		{`"1;1;800;600#0`, 800, 600, true},
		{`"1;1;0;0#0`, 0, 0, false},
		{`#0`, 0, 0, false},
		{`"1;1;800`, 0, 0, false},
	}
	for _, tc := range cases {
		w, h, ok := sixelRasterSize([]byte(tc.payload))
		if ok != tc.ok || w != tc.w || h != tc.h {
			t.Errorf("sixelRasterSize(%q) = (%d,%d,%v), want (%d,%d,%v)",
				tc.payload, w, h, ok, tc.w, tc.h, tc.ok)
		}
	}
}

// 保留列表按数量/字节/像素预算淘汰最旧条目,单条超预算则丢弃该条。
func TestRetainedImagesBudget(t *testing.T) {
	e := NewEmulator(200, 50)
	for i := 0; i < maxRetainedImages+5; i++ {
		e.retainImage(ImageAsset{Width: 2, Height: 2, DataURI: "data:image/png;base64,AAAA"})
	}
	if n := len(e.Images()); n != maxRetainedImages {
		t.Fatalf("retained = %d, want %d", n, maxRetainedImages)
	}

	// 单条超过 maxImageAssetBytes:不进列表,也不清空已有条目。
	e2 := NewEmulator(200, 50)
	e2.retainImage(ImageAsset{Width: 2, Height: 2, DataURI: strings.Repeat("x", maxImageAssetBytes+1)})
	if n := len(e2.Images()); n != 0 {
		t.Fatalf("oversized asset retained: %d", n)
	}

	// 像素预算:e.images 的总像素不超过上限。
	e3 := NewEmulator(200, 50)
	px := 4096 // 4096 像素/条
	for i := 0; i < 100; i++ {
		e3.retainImage(ImageAsset{Width: 64, Height: 64, DataURI: "d"})
	}
	var total int
	for _, a := range e3.Images() {
		total += a.Width * a.Height
	}
	if total > maxRetainedImagePixels {
		t.Fatalf("retained pixels = %d, want <= %d", total, maxRetainedImagePixels)
	}
	_ = px
}
