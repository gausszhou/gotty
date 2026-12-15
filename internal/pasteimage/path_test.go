package pasteimage

import "testing"

func TestSniff(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		ext  string
		ok   bool
	}{
		{name: "png", data: []byte("\x89PNG\r\n\x1a\n" + "fake-png-body"), ext: ".png", ok: true},
		{name: "jpeg", data: []byte{0xff, 0xd8, 0xff, 0x00}, ext: ".jpg", ok: true},
		{name: "gif", data: []byte("GIF89a...."), ext: ".gif", ok: true},
		{name: "webp", data: []byte("RIFF\x00\x00\x00\x00WEBP"), ext: ".webp", ok: true},
		{name: "avif", data: []byte("\x00\x00\x00\x1cftypavif"), ext: ".avif", ok: true},
		{name: "text", data: []byte("hello"), ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ext, ok := Sniff(tc.data)
			if ext != tc.ext || ok != tc.ok {
				t.Fatalf("Sniff = (%q, %v), want (%q, %v)", ext, ok, tc.ext, tc.ok)
			}
		})
	}
}

func TestPathsTextQuotesEveryPath(t *testing.T) {
	got := PathsText([]string{"/tmp/a b.png", "/tmp/c.png"})
	want := `"/tmp/a b.png" "/tmp/c.png"`
	if got != want {
		t.Fatalf("PathsText = %q, want %q", got, want)
	}
}
