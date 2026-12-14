package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// LocalConfig is persisted at ~/.mora/config.json to remember which folder holds mora.db.
type LocalConfig struct {
	DataDir string `json:"data_dir,omitempty"`
}

// DefaultDataDir returns the platform default data directory (~/.mora on desktop,
// Library/Application Support/Mora on iOS) and ensures it exists.
func DefaultDataDir() (string, error) {
	dir, err := defaultDataDirPath()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create default data dir: %w", err)
	}
	return dir, nil
}

func configFilePath() (string, error) {
	dir, err := DefaultDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// LoadDataDir returns the configured data directory, falling back to ~/.mora.
func LoadDataDir() (string, error) {
	defDir, err := DefaultDataDir()
	if err != nil {
		return "", err
	}
	cfgPath := filepath.Join(defDir, "config.json")
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return defDir, nil
		}
		return defDir, nil
	}
	var cfg LocalConfig
	if err := json.Unmarshal(raw, &cfg); err != nil || cfg.DataDir == "" {
		return defDir, nil
	}
	return filepath.Clean(cfg.DataDir), nil
}

// SaveDataDir persists dir into ~/.mora/config.json. Passing "" or DefaultDataDir() resets to default.
func SaveDataDir(dir string) error {
	defDir, err := DefaultDataDir()
	if err != nil {
		return err
	}
	clean := ""
	if dir != "" {
		c := filepath.Clean(dir)
		if c != filepath.Clean(defDir) {
			clean = c
		}
	}
	raw, err := json.MarshalIndent(LocalConfig{DataDir: clean}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(defDir, "config.json"), raw, 0o644)
}

// ResolveDBPath returns the active mora.db path based on ~/.mora/config.json.
func ResolveDBPath() (string, error) {
	dir, err := LoadDataDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("ensure data dir %q: %w", dir, err)
	}
	return filepath.Join(dir, "mora.db"), nil
}

// ExportTo atomically writes a compacted snapshot of the database (including WAL) to destDBPath.
func (s *Store) ExportTo(destDBPath string) error {
	if s == nil || s.db == nil {
		return errors.New("store is closed")
	}
	if err := os.MkdirAll(filepath.Dir(destDBPath), 0o755); err != nil {
		return fmt.Errorf("create target dir: %w", err)
	}
	// VACUUM INTO creates a self-contained SQLite file safely even while WAL is active.
	_, err := s.db.Exec(`VACUUM INTO ?`, destDBPath)
	if err != nil {
		return fmt.Errorf("vacuum into %q: %w", destDBPath, err)
	}
	return nil
}

// SwitchDataDir moves or switches storage to newDir.
// If newDir already contains mora.db, that existing database is opened without overwriting it.
// Otherwise, the current database is atomically copied into newDir/mora.db via VACUUM INTO.
// Returns (newStore, openedExisting, err).
func SwitchDataDir(current *Store, newDir string) (*Store, bool, error) {
	newDir = filepath.Clean(newDir)
	if err := os.MkdirAll(newDir, 0o755); err != nil {
		return nil, false, fmt.Errorf("create dir %q: %w", newDir, err)
	}
	targetDB := filepath.Join(newDir, "mora.db")
	if current != nil && filepath.Clean(current.Path()) == targetDB {
		return current, true, nil
	}

	_, statErr := os.Stat(targetDB)
	existed := statErr == nil

	if !existed && current != nil {
		if err := current.ExportTo(targetDB); err != nil {
			return nil, false, err
		}
	}

	nextStore, err := Open(targetDB)
	if err != nil {
		return nil, false, err
	}
	if current != nil {
		_ = current.Close()
	}
	return nextStore, existed, nil
}
