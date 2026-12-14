package api

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPasteImageStoreIsBoundedAndCleansUp(t *testing.T) {
	store := newPasteImageStore()
	store.maxFiles = 2
	store.maxBytes = 1000
	t.Cleanup(func() { _ = store.close() })

	p1, err := store.save([]byte("one"), ".png")
	if err != nil {
		t.Fatalf("save first: %s", err)
	}
	if !filepath.IsAbs(p1) {
		t.Fatalf("path %q must be absolute", p1)
	}
	if data, err := os.ReadFile(p1); err != nil || string(data) != "one" {
		t.Fatalf("first file: data=%q err=%v", data, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(p1)
		if err != nil {
			t.Fatalf("stat first: %s", err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("file mode = %o, want 600", info.Mode().Perm())
		}
	}

	if _, err := store.save([]byte("two"), ".jpg"); err != nil {
		t.Fatalf("save second: %s", err)
	}
	// A third file evicts the oldest, keeping recent pastes readable.
	p3, err := store.save([]byte("three"), ".gif")
	if err != nil {
		t.Fatalf("save third: %s", err)
	}
	if _, err := os.Stat(p1); !os.IsNotExist(err) {
		t.Fatalf("oldest file still present: stat err=%v", err)
	}
	if data, err := os.ReadFile(p3); err != nil || string(data) != "three" {
		t.Fatalf("newest file: data=%q err=%v", data, err)
	}

	dir := store.dir
	if err := store.close(); err != nil {
		t.Fatalf("close: %s", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("store dir %q survived close: err=%v", dir, err)
	}
}

func TestPasteImageStoreEvictsByBytes(t *testing.T) {
	store := newPasteImageStore()
	store.maxFiles = 10
	store.maxBytes = 10
	t.Cleanup(func() { _ = store.close() })

	p1, err := store.save([]byte("123456"), ".png")
	if err != nil {
		t.Fatalf("save first: %s", err)
	}
	p2, err := store.save([]byte("abcdef"), ".png")
	if err != nil {
		t.Fatalf("save second: %s", err)
	}
	if _, err := os.Stat(p1); !os.IsNotExist(err) {
		t.Fatalf("first file should be evicted by the byte budget: err=%v", err)
	}
	if data, err := os.ReadFile(p2); err != nil || string(data) != "abcdef" {
		t.Fatalf("second file: data=%q err=%v", data, err)
	}
	if _, err := store.save(make([]byte, 11), ".png"); err != errPasteImageTooLarge {
		t.Fatalf("oversize save error = %v, want %v", err, errPasteImageTooLarge)
	}
}

func TestPasteImageStoreDiscardRemovesFiles(t *testing.T) {
	store := newPasteImageStore()
	t.Cleanup(func() { _ = store.close() })
	p1, err := store.save([]byte("a"), ".png")
	if err != nil {
		t.Fatalf("save: %s", err)
	}
	p2, err := store.save([]byte("b"), ".png")
	if err != nil {
		t.Fatalf("save: %s", err)
	}
	store.discard([]string{p1})
	if _, err := os.Stat(p1); !os.IsNotExist(err) {
		t.Fatalf("discarded file still exists: err=%v", err)
	}
	if _, err := os.Stat(p2); err != nil {
		t.Fatalf("kept file missing: %s", err)
	}
	_ = store.close()
}
