package syncengine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ErrNotFound is returned by RemoteStore.Get when the requested key does not exist.
var ErrNotFound = errors.New("sync remote: object not found")

// RemoteObject describes a single object stored in a RemoteStore.
type RemoteObject struct {
	Key          string
	Size         int64
	LastModified time.Time
}

// RemoteStore is the minimal transport abstraction shared by S3/R2, WebDAV,
// local sync folders, and in-memory test backends.
type RemoteStore interface {
	List(ctx context.Context, prefix string) ([]RemoteObject, error)
	Get(ctx context.Context, key string) ([]byte, error)
	Put(ctx context.Context, key string, data []byte) error
	Delete(ctx context.Context, key string) error
}

// MemoryRemote is a thread-safe in-memory RemoteStore implementation for tests.
type MemoryRemote struct {
	mu      sync.RWMutex
	objects map[string]memObj
}

type memObj struct {
	data    []byte
	modTime time.Time
}

// NewMemoryRemote creates an empty in-memory RemoteStore.
func NewMemoryRemote() *MemoryRemote {
	return &MemoryRemote{objects: map[string]memObj{}}
}

func (m *MemoryRemote) List(_ context.Context, prefix string) ([]RemoteObject, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var out []RemoteObject
	for k, v := range m.objects {
		if strings.HasPrefix(k, prefix) {
			out = append(out, RemoteObject{
				Key:          k,
				Size:         int64(len(v.data)),
				LastModified: v.modTime,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (m *MemoryRemote) Get(_ context.Context, key string) ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	obj, ok := m.objects[key]
	if !ok {
		return nil, ErrNotFound
	}
	cp := make([]byte, len(obj.data))
	copy(cp, obj.data)
	return cp, nil
}

func (m *MemoryRemote) Put(_ context.Context, key string, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	cp := make([]byte, len(data))
	copy(cp, data)
	m.objects[key] = memObj{data: cp, modTime: time.Now()}
	return nil
}

func (m *MemoryRemote) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.objects, key)
	return nil
}

// LocalDirRemote stores sync files atomically inside a local filesystem directory
// (e.g. a local test folder or an iCloud Drive / Syncthing folder).
type LocalDirRemote struct {
	Root string
}

// NewLocalDirRemote creates a LocalDirRemote rooted at dir.
func NewLocalDirRemote(dir string) *LocalDirRemote {
	return &LocalDirRemote{Root: filepath.Clean(dir)}
}

func (l *LocalDirRemote) fullPath(key string) (string, error) {
	clean := filepath.Clean("/" + strings.TrimPrefix(key, "/"))
	rel := strings.TrimPrefix(clean, "/")
	if rel == "" || rel == "." {
		return "", fmt.Errorf("invalid remote key %q", key)
	}
	return filepath.Join(l.Root, filepath.FromSlash(rel)), nil
}

func (l *LocalDirRemote) List(_ context.Context, prefix string) ([]RemoteObject, error) {
	if _, err := os.Stat(l.Root); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var out []RemoteObject
	err := filepath.WalkDir(l.Root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		// Ignore temporary atomic-write staging files.
		if strings.HasSuffix(d.Name(), ".tmp") {
			return nil
		}
		rel, err := filepath.Rel(l.Root, path)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		if !strings.HasPrefix(key, prefix) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		out = append(out, RemoteObject{
			Key:          key,
			Size:         info.Size(),
			LastModified: info.ModTime(),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (l *LocalDirRemote) Get(_ context.Context, key string) ([]byte, error) {
	p, err := l.fullPath(key)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return data, nil
}

func (l *LocalDirRemote) Put(_ context.Context, key string, data []byte) error {
	p, err := l.fullPath(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", p, time.Now().UnixNano())
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (l *LocalDirRemote) Delete(_ context.Context, key string) error {
	p, err := l.fullPath(key)
	if err != nil {
		return err
	}
	err = os.Remove(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
