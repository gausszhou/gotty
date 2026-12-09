package forward

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/gausszhou/gotty/internal/utils"
)

// Store persists the mapping list to a JSON file:
//
//	{"forwards":[{"listen_port":2222,"target_port":22}]}
//
// An empty path keeps the list in memory only (Load returns nil and Save is
// a no-op), which makes "try it without writing anything" an explicit mode
// instead of an accident.
type Store struct {
	path string
}

// NewStore returns a store for path (expanded lazily, like TitleStore).
func NewStore(path string) *Store {
	return &Store{path: path}
}

// Path returns the configured file path ("" = memory only).
func (s *Store) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// Load reads and parses the persisted mappings. A missing or empty file
// means "no mappings", not an error; malformed JSON is returned as an error
// because the file is server-written and corruption indicates a real
// problem rather than a transient condition (0009 §3.2).
func (s *Store) Load() ([]Spec, error) {
	if s == nil || s.path == "" {
		return nil, nil
	}
	path := utils.Expand(s.path)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}

	var payload struct {
		Forwards []Spec `json:"forwards"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return payload.Forwards, nil
}

// Save atomically rewrites the file (temp file + rename, 0600) so a crash
// never leaves a half-written config behind. The directory is created on
// demand, mirroring TitleStore.
func (s *Store) Save(specs []Spec) error {
	if s == nil || s.path == "" {
		return nil
	}
	if specs == nil {
		specs = []Spec{}
	}
	data, err := json.MarshalIndent(struct {
		Forwards []Spec `json:"forwards"`
	}{Forwards: specs}, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal forwards: %w", err)
	}

	path := utils.Expand(s.path)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}
