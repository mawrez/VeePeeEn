package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// Store persists app data in %APPDATA%\VeePeeEn (os.UserConfigDir()/VeePeeEn elsewhere).
type Store struct {
	Dir string
	mu  sync.Mutex
}

// NewStore creates the app data directory.
func NewStore() (*Store, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		base = os.TempDir()
	}
	dir := filepath.Join(base, "VeePeeEn")
	if err := os.MkdirAll(filepath.Join(dir, "work"), 0o755); err != nil {
		return nil, err
	}
	return &Store{Dir: dir}, nil
}

// Path returns a path inside the store.
func (s *Store) Path(name string) string { return filepath.Join(s.Dir, name) }

// Load reads JSON file into v; returns false if missing/corrupt.
func (s *Store) Load(name string, v any) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := os.ReadFile(s.Path(name))
	if err != nil {
		return false
	}
	return json.Unmarshal(b, v) == nil
}

// Save writes v as JSON atomically.
func (s *Store) Save(name string, v any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	tmp := s.Path(name + ".tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.Path(name))
}
