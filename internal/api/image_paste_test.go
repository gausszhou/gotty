package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// imgPasteDo posts a paste-image request. images are raw base64 payloads, so
// the invalid-base64 / too-many cases can bypass the PNG fixture.
func imgPasteDo(t *testing.T, ts *httptest.Server, id string, images []string) (int, []byte) {
	t.Helper()
	payload := make([]map[string]string, len(images))
	for i, data := range images {
		payload[i] = map[string]string{"data": data}
	}
	body, err := json.Marshal(map[string]interface{}{"images": payload})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/sessions/"+id+"/paste-image", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, raw
}

func imgPasteSession(t *testing.T, ts *httptest.Server, shell string, width, height int) string {
	t.Helper()
	var created struct {
		ID string `json:"id"`
	}
	status := pstPasteDoJSON(t, http.MethodPost, ts.URL+"/api/sessions", map[string]interface{}{
		"command": "sh",
		"args":    []string{"-c", shell},
		"width":   width,
		"height":  height,
	}, &created)
	if status != http.StatusCreated || created.ID == "" {
		t.Fatalf("create session: status=%d id=%q", status, created.ID)
	}
	id := created.ID
	t.Cleanup(func() {
		req, err := http.NewRequest(http.MethodDelete, ts.URL+"/api/sessions/"+id, nil)
		if err != nil {
			return
		}
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	})
	return id
}

func imgPayload(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

var imgPNG = []byte("\x89PNG\r\n\x1a\n" + "fake-png-body")

func TestPasteImageInjectsPathIntoPty(t *testing.T) {
	ts, _ := newAgentTestServer(t, true, true)
	// Wide session so the pasted path is not wrapped across screen lines.
	id := imgPasteSession(t, ts, "cat", 200, 10)

	status, raw := imgPasteDo(t, ts, id, []string{imgPayload(imgPNG)})
	if status != http.StatusOK {
		t.Fatalf("paste-image: status %d body %s", status, raw)
	}
	var out pasteImagesResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Paths) != 1 {
		t.Fatalf("paths = %v, want 1", out.Paths)
	}
	path := out.Paths[0]
	if !filepath.IsAbs(path) {
		t.Fatalf("path %q is not absolute", path)
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, imgPNG) {
		t.Fatalf("stored image: data=%q err=%v", data, err)
	}
	if out.Written != len(pastedImageText(out.Paths)) {
		t.Fatalf("written = %d, want %d (no bracketed paste for cat)", out.Written, len(pastedImageText(out.Paths)))
	}
	if out.Bracketed {
		t.Fatal("cat never enabled mode 2004; bracketed must be false")
	}

	// cat echoes the path only after the PTY actually received it.
	var waited struct {
		Matched bool `json:"matched"`
	}
	status = pstPasteDoJSON(t, http.MethodPost, ts.URL+"/api/sessions/"+id+"/wait", map[string]interface{}{
		"regex":      regexp.QuoteMeta(path),
		"timeout_ms": 3000,
	}, &waited)
	if status != http.StatusOK || !waited.Matched {
		t.Fatalf("path never reached the PTY: status=%d matched=%v", status, waited.Matched)
	}
}

func TestPasteImageMultipleImagesArePastedTogether(t *testing.T) {
	ts, _ := newAgentTestServer(t, true, true)
	id := imgPasteSession(t, ts, "cat", 300, 10)
	first := []byte("\x89PNG\r\n\x1a\n" + "first")
	second := []byte("\xff\xd8\xff" + "jpeg")

	status, raw := imgPasteDo(t, ts, id, []string{imgPayload(first), imgPayload(second)})
	if status != http.StatusOK {
		t.Fatalf("paste-image: status %d body %s", status, raw)
	}
	var out pasteImagesResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Paths) != 2 {
		t.Fatalf("paths = %v, want 2", out.Paths)
	}
	if !strings.HasSuffix(out.Paths[0], ".png") || !strings.HasSuffix(out.Paths[1], ".jpg") {
		t.Fatalf("extensions = %q, %q; want .png, .jpg", out.Paths[0], out.Paths[1])
	}
	if out.Written != len(pastedImageText(out.Paths)) {
		t.Fatalf("written = %d, want one paste of both paths", out.Written)
	}
	for i, want := range [][]byte{first, second} {
		got, err := os.ReadFile(out.Paths[i])
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("stored image %d: data=%q err=%v", i, got, err)
		}
	}
}

func TestPasteImageWrapsWhenMode2004IsOn(t *testing.T) {
	ts, _ := newAgentTestServer(t, true, true)
	id := pstPasteSession(t, ts, `printf '\033[?2004h'; sleep 30`)
	pstPasteWaitMouse(t, ts, id, "bracketed paste on", func(st pstMouseBody) bool {
		return st.BracketedPaste
	})

	status, raw := imgPasteDo(t, ts, id, []string{imgPayload(imgPNG)})
	if status != http.StatusOK {
		t.Fatalf("paste-image: status %d body %s", status, raw)
	}
	var out pasteImagesResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if !out.Bracketed {
		t.Fatal("bracketed = false, want true when the app enabled mode 2004")
	}
	want := len(pastedImageText(out.Paths)) + len("\x1b[200~") + len("\x1b[201~")
	if out.Written != want {
		t.Fatalf("written = %d, want %d (wrapped one paste)", out.Written, want)
	}
}

func TestPasteImageRejectsInvalidRequests(t *testing.T) {
	ts, _ := newAgentTestServer(t, true, true)
	id := imgPasteSession(t, ts, "sleep 30", 80, 10)

	tooMany := make([]string, maxPasteImageCount+1)
	for i := range tooMany {
		tooMany[i] = imgPayload(imgPNG)
	}
	oversized := make([]byte, maxPasteImageBytes+1)
	copy(oversized, imgPNG)
	cases := []struct {
		name   string
		images []string
		want   int
	}{
		{name: "empty images", images: nil, want: http.StatusBadRequest},
		{name: "invalid base64", images: []string{"not-base64!"}, want: http.StatusBadRequest},
		{name: "empty image", images: []string{""}, want: http.StatusBadRequest},
		{name: "unsupported format", images: []string{imgPayload([]byte("plain text"))}, want: http.StatusBadRequest},
		{name: "too many images", images: tooMany, want: http.StatusBadRequest},
		{name: "over the byte budget", images: []string{imgPayload(oversized)}, want: http.StatusRequestEntityTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, raw := imgPasteDo(t, ts, id, tc.images)
			if status != tc.want {
				t.Fatalf("status = %d, want %d (body %s)", status, tc.want, raw)
			}
		})
	}
}

func TestPasteImageHonorsPermitWrite(t *testing.T) {
	ts, _ := newAgentTestServer(t, true, false)
	id := imgPasteSession(t, ts, "sleep 30", 80, 10)
	status, raw := imgPasteDo(t, ts, id, []string{imgPayload(imgPNG)})
	if status != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", status, raw)
	}
}

func TestPasteImageUnknownSession(t *testing.T) {
	ts, _ := newAgentTestServer(t, true, true)
	status, raw := imgPasteDo(t, ts, "nosuchsessionsxx", []string{imgPayload(imgPNG)})
	if status != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", status, raw)
	}
}

func TestSniffPastedImage(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		ext  string
		ok   bool
	}{
		{name: "png", data: imgPNG, ext: ".png", ok: true},
		{name: "jpeg", data: []byte{0xff, 0xd8, 0xff, 0x00}, ext: ".jpg", ok: true},
		{name: "gif", data: []byte("GIF89a...."), ext: ".gif", ok: true},
		{name: "webp", data: []byte("RIFF\x00\x00\x00\x00WEBP"), ext: ".webp", ok: true},
		{name: "avif", data: []byte("\x00\x00\x00\x1cftypavif"), ext: ".avif", ok: true},
		{name: "text", data: []byte("hello"), ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ext, ok := sniffPastedImage(tc.data)
			if ext != tc.ext || ok != tc.ok {
				t.Fatalf("sniff = (%q, %v), want (%q, %v)", ext, ok, tc.ext, tc.ok)
			}
		})
	}
}

func TestPastedImageTextQuotesEveryPath(t *testing.T) {
	got := pastedImageText([]string{"/tmp/a b.png", "/tmp/c.png"})
	want := `"/tmp/a b.png" "/tmp/c.png"`
	if got != want {
		t.Fatalf("pastedImageText = %q, want %q", got, want)
	}
}
