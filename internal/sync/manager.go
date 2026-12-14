package syncengine

import (
	"context"
	"sync"
	"time"

	"github.com/yanglele/mora/internal/store"
)

// StatusSnapshot describes the live status of the background sync manager for UI display.
type StatusSnapshot struct {
	Enabled        bool
	Provider       string
	Syncing        bool
	PendingOps     int
	LastSyncedAt   time.Time
	LastError      string
	LastAppliedOps int
	LastConflicts  int
}

// Manager coordinates background polling, debounced local push triggers, manual SyncNow,
// and live configuration updates across desktop and iOS lifecycles.
type Manager struct {
	mu           sync.Mutex
	store        *store.Store
	secrets      SecretStore
	cfg          Config
	engine       *Engine
	status       StatusSnapshot
	pollInterval time.Duration
	debounceDur  time.Duration

	stopCh       chan struct{}
	triggerCh    chan struct{}
	debounceTick *time.Timer
	running      bool

	OnStatus        func(StatusSnapshot)
	OnRemoteApplied func(SyncReport)
}

// NewManager creates a Manager backed by st and secrets, loading any previously saved Config.
func NewManager(st *store.Store, secrets SecretStore) *Manager {
	m := &Manager{
		store:        st,
		secrets:      secrets,
		pollInterval: 30 * time.Second,
		debounceDur:  3 * time.Second,
		triggerCh:    make(chan struct{}, 1),
	}
	cfg := LoadConfig(st, secrets)
	_ = m.applyConfigLocked(cfg)
	return m
}

// Config returns the active sync configuration.
func (m *Manager) Config() Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// Status returns the current sync status snapshot.
func (m *Manager) Status() StatusSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.store != nil {
		if n, err := m.store.CountOutboxOps(); err == nil {
			m.status.PendingOps = n
		}
	}
	return m.status
}

// SetStore swaps the active SQLite Store (e.g. after switching data folder on desktop).
func (m *Manager) SetStore(st *store.Store) {
	m.mu.Lock()
	m.store = st
	cfg := LoadConfig(st, m.secrets)
	_ = m.applyConfigLocked(cfg)
	stSnap := m.status
	cb := m.OnStatus
	m.mu.Unlock()
	if cb != nil {
		cb(stSnap)
	}
}

// SaveAndConfigure persists cfg and immediately switches the live SyncEngine to it.
func (m *Manager) SaveAndConfigure(cfg Config) error {
	cfg = cfg.Normalized()
	if cfg.Enabled() {
		if _, err := BuildRemote(cfg); err != nil {
			return err
		}
	}
	m.mu.Lock()
	if err := SaveConfig(m.store, m.secrets, cfg); err != nil {
		m.mu.Unlock()
		return err
	}
	err := m.applyConfigLocked(cfg)
	stSnap := m.status
	cb := m.OnStatus
	m.mu.Unlock()
	if cb != nil {
		cb(stSnap)
	}
	if err == nil && cfg.Enabled() {
		m.TriggerSoon()
	}
	return err
}

func (m *Manager) applyConfigLocked(cfg Config) error {
	m.cfg = cfg.Normalized()
	m.status.Enabled = m.cfg.Enabled()
	m.status.Provider = m.cfg.Provider
	m.status.LastError = ""
	if m.store != nil {
		if n, err := m.store.CountOutboxOps(); err == nil {
			m.status.PendingOps = n
		}
	}
	if !m.cfg.Enabled() || m.store == nil {
		m.engine = nil
		return nil
	}
	remote, err := BuildRemote(m.cfg)
	if err != nil {
		m.engine = nil
		m.status.LastError = err.Error()
		return err
	}
	m.engine = New(m.store, remote, Options{})
	return nil
}

// Start launches the background polling + debounced push loop. Safe to call once.
func (m *Manager) Start() {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return
	}
	m.running = true
	m.stopCh = make(chan struct{})
	stopCh := m.stopCh
	poll := m.pollInterval
	m.mu.Unlock()

	go func() {
		// Initial startup pull shortly after launch.
		select {
		case <-time.After(1500 * time.Millisecond):
			_, _ = m.SyncNow(context.Background())
		case <-stopCh:
			return
		}

		ticker := time.NewTicker(poll)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				_, _ = m.SyncNow(context.Background())
			case <-m.triggerCh:
				_, _ = m.SyncNow(context.Background())
			}
		}
	}()
}

// Stop halts the background sync loop cleanly.
func (m *Manager) Stop() {
	m.mu.Lock()
	if !m.running {
		m.mu.Unlock()
		return
	}
	m.running = false
	close(m.stopCh)
	if m.debounceTick != nil {
		m.debounceTick.Stop()
		m.debounceTick = nil
	}
	m.mu.Unlock()
}

// NotifyLocalWrite schedules a debounced sync push after local edits settle.
func (m *Manager) NotifyLocalWrite() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.cfg.Enabled() {
		return
	}
	if m.debounceTick != nil {
		m.debounceTick.Stop()
	}
	m.debounceTick = time.AfterFunc(m.debounceDur, func() {
		m.TriggerSoon()
	})
}

// TriggerSoon wakes the background worker immediately to perform a sync cycle.
func (m *Manager) TriggerSoon() {
	select {
	case m.triggerCh <- struct{}{}:
	default:
	}
}

// SyncNow runs one synchronous sync cycle with a 45s timeout and notifies UI listeners.
func (m *Manager) SyncNow(parentCtx context.Context) (SyncReport, error) {
	m.mu.Lock()
	eng := m.engine
	if eng == nil {
		m.mu.Unlock()
		return SyncReport{}, nil
	}
	if m.status.Syncing {
		m.mu.Unlock()
		return SyncReport{}, nil
	}
	m.status.Syncing = true
	m.status.LastError = ""
	statusCB := m.OnStatus
	appliedCB := m.OnRemoteApplied
	snapStart := m.status
	m.mu.Unlock()

	if statusCB != nil {
		statusCB(snapStart)
	}

	ctx, cancel := context.WithTimeout(parentCtx, 45*time.Second)
	defer cancel()
	rep, err := eng.SyncOnce(ctx)

	m.mu.Lock()
	m.status.Syncing = false
	if m.store != nil {
		if n, cErr := m.store.CountOutboxOps(); cErr == nil {
			m.status.PendingOps = n
		}
	}
	if err != nil {
		m.status.LastError = err.Error()
	} else {
		m.status.LastError = ""
		m.status.LastSyncedAt = rep.SyncedAt
		m.status.LastAppliedOps = rep.AppliedOps
		m.status.LastConflicts = rep.Conflicts
	}
	snapEnd := m.status
	m.mu.Unlock()

	if statusCB != nil {
		statusCB(snapEnd)
	}
	if err == nil && rep.AppliedOps > 0 && appliedCB != nil {
		appliedCB(rep)
	}
	return rep, err
}
