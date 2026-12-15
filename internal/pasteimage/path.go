package pasteimage

import (
	"bytes"
	"runtime"
	"strings"
)

// Sniff recognizes the image formats opencode can attach and returns the
// extension used for the temp file. The bytes themselves are stored verbatim
// and are never decoded here.
func Sniff(data []byte) (ext string, ok bool) {
	switch {
	case bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}):
		return ".png", true
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return ".jpg", true
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return ".gif", true
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return ".webp", true
	case len(data) >= 12 && string(data[4:8]) == "ftyp" &&
		(string(data[8:12]) == "avif" || string(data[8:12]) == "avis"):
		return ".avif", true
	default:
		return "", false
	}
}

// PathsText formats paths as one pasted text block. Paths are always quoted
// because the temp directory can contain spaces; opencode strips the quotes
// and, on Unix, honors backslash escapes inside them. On Windows paths keep
// their backslashes (opencode does not unescape there) and cannot contain a
// double quote.
func PathsText(paths []string) string {
	quoted := make([]string, len(paths))
	for i, path := range paths {
		quoted[i] = quotePath(path)
	}
	return strings.Join(quoted, " ")
}

func quotePath(path string) string {
	if runtime.GOOS == "windows" {
		return `"` + path + `"`
	}
	var b strings.Builder
	b.Grow(len(path) + 2)
	b.WriteByte('"')
	for i := 0; i < len(path); i++ {
		if path[i] == '\\' || path[i] == '"' {
			b.WriteByte('\\')
		}
		b.WriteByte(path[i])
	}
	b.WriteByte('"')
	return b.String()
}
