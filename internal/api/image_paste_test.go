package api

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gausszhou/gotty/internal/pasteimage"
)

// imgPasteBody builds the request body for a paste-image call. images are
// already-encoded base64 payloads so tests can pass invalid data directly.
func imgPasteBody(images ...string) map[string]interface{} {
	payload := make([]map[string]string, len(images))
	for i, data := range images {
		payload[i] = map[string]string{"data": data}
	}
	return map[string]interface{}{"images": payload}
}

func imgPayload(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

var imgPNG = []byte("\x89PNG\r\n\x1a\n" + "fake-png-body")

func TestPasteImageInjectsPathIntoPty(t *testing.T) {
	ts, _ := newAgentTestServer(t, true, true)
	// Wide session so the pasted path is not wrapped across screen lines.
	id := pstPasteSessionSized(t, ts, "cat", 200, 10)

	var out pasteImagesResponse
	status := pstPasteDoJSON(t, http.MethodPost, ts.URL+"/api/sessions/"+id+"/paste-image",
		imgPasteBody(imgPayload(imgPNG)), &out)
	if status != http.StatusOK {
		t.Fatalf("paste-image: status %d", status)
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
	if out.Written != len(pasteimage.PathsText(out.Paths)) {
		t.Fatalf("written = %d, want %d (no bracketed paste for cat)", out.Written, len(pasteimage.PathsText(out.Paths)))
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
	id := pstPasteSessionSized(t, ts, "cat", 300, 10)
	first := []byte("\x89PNG\r\n\x1a\n" + "first")
	second := []byte("\xff\xd8\xff" + "jpeg")

	var out pasteImagesResponse
	status := pstPasteDoJSON(t, http.MethodPost, ts.URL+"/api/sessions/"+id+"/paste-image",
		imgPasteBody(imgPayload(first), imgPayload(second)), &out)
	if status != http.StatusOK {
		t.Fatalf("paste-image: status %d", status)
	}
	if len(out.Paths) != 2 {
		t.Fatalf("paths = %v, want 2", out.Paths)
	}
	if !strings.HasSuffix(out.Paths[0], ".png") || !strings.HasSuffix(out.Paths[1], ".jpg") {
		t.Fatalf("extensions = %q, %q; want .png, .jpg", out.Paths[0], out.Paths[1])
	}
	if out.Written != len(pasteimage.PathsText(out.Paths)) {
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

	var out pasteImagesResponse
	status := pstPasteDoJSON(t, http.MethodPost, ts.URL+"/api/sessions/"+id+"/paste-image",
		imgPasteBody(imgPayload(imgPNG)), &out)
	if status != http.StatusOK {
		t.Fatalf("paste-image: status %d", status)
	}
	if !out.Bracketed {
		t.Fatal("bracketed = false, want true when the app enabled mode 2004")
	}
	want := len(pasteimage.PathsText(out.Paths)) + len("\x1b[200~") + len("\x1b[201~")
	if out.Written != want {
		t.Fatalf("written = %d, want %d (wrapped one paste)", out.Written, want)
	}
}

func TestPasteImageRejectsInvalidRequests(t *testing.T) {
	ts, _ := newAgentTestServer(t, true, true)
	id := pstPasteSessionSized(t, ts, "sleep 30", 80, 10)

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
			status := pstPasteDoJSON(t, http.MethodPost, ts.URL+"/api/sessions/"+id+"/paste-image",
				imgPasteBody(tc.images...), nil)
			if status != tc.want {
				t.Fatalf("status = %d, want %d", status, tc.want)
			}
		})
	}
}

func TestPasteImageHonorsPermitWrite(t *testing.T) {
	ts, _ := newAgentTestServer(t, true, false)
	id := pstPasteSessionSized(t, ts, "sleep 30", 80, 10)
	status := pstPasteDoJSON(t, http.MethodPost, ts.URL+"/api/sessions/"+id+"/paste-image",
		imgPasteBody(imgPayload(imgPNG)), nil)
	if status != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", status)
	}
}

func TestPasteImageUnknownSession(t *testing.T) {
	ts, _ := newAgentTestServer(t, true, true)
	status := pstPasteDoJSON(t, http.MethodPost, ts.URL+"/api/sessions/nosuchsessionsxx/paste-image",
		imgPasteBody(imgPayload(imgPNG)), nil)
	if status != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", status)
	}
}
