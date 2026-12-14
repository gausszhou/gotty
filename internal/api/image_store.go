package api

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// The image-paste store is deliberately bounded. The server is
// unauthenticated and a pasted image only has to outlive the moment the
// program reads the path (opencode reads it immediately and turns the bytes
// into a data URL), so keeping every upload forever would just be a
// disk-fill vector.
const (
	defaultPasteImageFiles = 64
	defaultPasteImageBytes = 128 << 20
)

var errPasteImageTooLarge = errors.New("image exceeds paste store capacity")

type storedPasteImage struct {
	path string
	size int64
}

// pasteImageStore is the FIFO temp-file store behind POST
// /api/sessions/{id}/paste-image (docs/feat/0013 §2.3). It is safe for
// concurrent use; the directory is created lazily so deployments that never
// paste an image leave no temp directory behind.
type pasteImageStore struct {
	mu       sync.Mutex
	dir      string
	files    []storedPasteImage
	total    int64
	maxFiles int
	maxBytes int64
}

func newPasteImageStore() *pasteImageStore {
	return &pasteImageStore{
		maxFiles: defaultPasteImageFiles,
		maxBytes: defaultPasteImageBytes,
	}
}

// save writes data into a fresh 0600 file and returns its absolute path. The
// oldest files are evicted first, so a new paste is never refused in favour
// of stale ones.
func (s *pasteImageStore) save(data []byte, ext string) (string, error) {
	if s.maxBytes > 0 && int64(len(data)) > s.maxBytes {
		return "", errPasteImageTooLarge
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.dir == "" {
		dir, err := os.MkdirTemp("", "gotty-paste-")
		if err != nil {
			return "", err
		}
		// The path is pasted for another process; a relative TMPDIR would
		// otherwise resolve against that process's cwd.
		dir, err = filepath.Abs(dir)
		if err != nil {
			_ = os.RemoveAll(dir)
			return "", err
		}
		s.dir = dir
	}

	for len(s.files) > 0 &&
		((s.maxFiles > 0 && len(s.files) >= s.maxFiles) ||
			(s.maxBytes > 0 && s.total+int64(len(data)) > s.maxBytes)) {
		s.removeAtLocked(0)
	}

	f, err := os.CreateTemp(s.dir, "image-*"+ext)
	if err != nil {
		return "", err
	}
	name := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}

	s.files = append(s.files, storedPasteImage{path: name, size: int64(len(data))})
	s.total += int64(len(data))
	return name, nil
}

func (s *pasteImageStore) removeAtLocked(i int) {
	stored := s.files[i]
	s.files = append(s.files[:i], s.files[i+1:]...)
	s.total -= stored.size
	_ = os.Remove(stored.path)
}

// discard removes files from a request whose path paste failed, so a failed
// call does not leave unreferenced files behind.
func (s *pasteImageStore) discard(paths []string) {
	if len(paths) == 0 {
		return
	}
	remove := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		remove[path] = struct{}{}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.files[:0]
	for _, stored := range s.files {
		if _, ok := remove[stored.path]; ok {
			s.total -= stored.size
			_ = os.Remove(stored.path)
			continue
		}
		kept = append(kept, stored)
	}
	s.files = kept
}

// close removes the store directory. It is called when the server exits; the
// next save lazily creates a new directory.
func (s *pasteImageStore) close() error {
	s.mu.Lock()
	dir := s.dir
	s.dir = ""
	s.files = nil
	s.total = 0
	s.mu.Unlock()
	if dir == "" {
		return nil
	}
	return os.RemoveAll(dir)
}
