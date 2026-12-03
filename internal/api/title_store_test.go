package api

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// 标题文件属于部署者内容:落盘 0600,覆盖旧版本留下的 0644 文件时同样收紧。
func TestTitleStoreFileOwnerOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission bits are not meaningful on Windows")
	}
	path := filepath.Join(t.TempDir(), "title.json")
	if err := os.WriteFile(path, []byte(`{"title":"old"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	store := NewTitleStore(path)
	if err := store.Set("new"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("title file mode = %o, want 600", perm)
	}
}
