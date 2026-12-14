package syncengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yanglele/mora/internal/store"
)

const (
	defaultCompactThreshold = 60
	defaultPushBatchLimit   = 500
)

// Options tunes SyncEngine compaction and batching behavior.
type Options struct {
	CompactThreshold int // compact ops into a fresh snapshot when remote ops >= threshold (default 60)
	PushBatchLimit   int // max outbox ops per uploaded batch file (default 500)
}

// SyncReport summarizes one SyncOnce cycle.
type SyncReport struct {
	PulledSnapshot bool
	PulledOpFiles  int
	AppliedOps     int
	Conflicts      int
	PushedOps      int
	PushedSnapshot bool
	Compacted      bool
	SyncedAt       time.Time
}

// Engine coordinates bidirectional offline-first synchronization between a local Mora SQLite Store
// and any pluggable RemoteStore using immutable per-device OpLog batches and periodic snapshots.
type Engine struct {
	store  *store.Store
	remote RemoteStore
	opts   Options
	mu     sync.Mutex
}

// New creates a SyncEngine bound to st and remote.
func New(st *store.Store, remote RemoteStore, opts Options) *Engine {
	if opts.CompactThreshold <= 0 {
		opts.CompactThreshold = defaultCompactThreshold
	}
	if opts.PushBatchLimit <= 0 {
		opts.PushBatchLimit = defaultPushBatchLimit
	}
	return &Engine{
		store:  st,
		remote: remote,
		opts:   opts,
	}
}

// SyncOnce executes a full pull -> merge -> push -> optional compaction cycle.
// It is safe to call concurrently (calls are serialized via mutex).
func (e *Engine) SyncOnce(ctx context.Context) (SyncReport, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	var report SyncReport
	if e.store == nil || e.remote == nil {
		return report, errors.New("sync engine requires both store and remote")
	}

	// 1. Read remote manifest (if present).
	manifest, hasManifest, err := e.loadManifest(ctx)
	if err != nil {
		return report, err
	}

	// 2. Apply latest remote snapshot if this device hasn't applied it yet.
	if hasManifest && manifest.LatestSnapshotKey != "" {
		applied, err := e.store.IsSyncFileApplied(manifest.LatestSnapshotKey)
		if err != nil {
			return report, err
		}
		if !applied {
			raw, err := e.remote.Get(ctx, manifest.LatestSnapshotKey)
			if err != nil && !errors.Is(err, ErrNotFound) {
				return report, fmt.Errorf("download snapshot %q: %w", manifest.LatestSnapshotKey, err)
			}
			if err == nil {
				env, err := decodeSnapshot(raw)
				if err != nil {
					return report, err
				}
				res, err := e.store.ApplySyncSnapshot(env.Snapshot)
				if err != nil {
					return report, fmt.Errorf("apply snapshot %q: %w", manifest.LatestSnapshotKey, err)
				}
				if err := e.store.MarkSyncFileApplied(manifest.LatestSnapshotKey); err != nil {
					return report, err
				}
				for _, covered := range env.CoveredOpKeys {
					if covered != "" {
						_ = e.store.MarkSyncFileApplied(covered)
					}
				}
				report.PulledSnapshot = true
				report.AppliedOps += res.AppliedOps
				report.Conflicts += res.Conflicts
			}
		}
	}

	// 3. List and pull all unapplied remote op batches ordered chronologically by HLC.
	opObjs, err := e.remote.List(ctx, opsPrefix)
	if err != nil {
		return report, fmt.Errorf("list remote ops: %w", err)
	}
	sort.Slice(opObjs, func(i, j int) bool {
		hi := extractOpFileHLC(opObjs[i].Key)
		hj := extractOpFileHLC(opObjs[j].Key)
		if hi != hj {
			return store.CompareHLC(hi, hj) < 0
		}
		return opObjs[i].Key < opObjs[j].Key
	})

	for _, obj := range opObjs {
		if !strings.HasSuffix(obj.Key, ".jsonl.gz") {
			continue
		}
		applied, err := e.store.IsSyncFileApplied(obj.Key)
		if err != nil {
			return report, err
		}
		if applied {
			continue
		}
		// Skip stale op batches from the snapshot author that were already captured in LatestSnapshotHLC.
		if hasManifest && manifest.LatestSnapshotHLC != "" {
			fileHLC := extractOpFileHLC(obj.Key)
			if fileHLC != "" && store.SameHLCDevice(fileHLC, manifest.LatestSnapshotHLC) &&
				store.CompareHLC(fileHLC, manifest.LatestSnapshotHLC) <= 0 {
				_ = e.store.MarkSyncFileApplied(obj.Key)
				continue
			}
		}
		raw, err := e.remote.Get(ctx, obj.Key)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				continue // pruned concurrently by compaction
			}
			return report, fmt.Errorf("download op batch %q: %w", obj.Key, err)
		}
		ops, err := decodeOpsBatch(raw)
		if err != nil {
			return report, fmt.Errorf("decode op batch %q: %w", obj.Key, err)
		}
		res, err := e.store.ApplyRemoteOps(ops, obj.Key)
		if err != nil {
			return report, fmt.Errorf("apply op batch %q: %w", obj.Key, err)
		}
		report.PulledOpFiles++
		report.AppliedOps += res.AppliedOps
		report.Conflicts += res.Conflicts
	}

	// 4. First-time bootstrap: if the remote is completely empty (no manifest and no op files),
	// upload a full snapshot of the local database so pre-existing notes are immediately shared.
	if !hasManifest && len(opObjs) == 0 {
		snapKey, snapHLC, err := e.uploadSnapshot(ctx)
		if err != nil {
			return report, err
		}
		manifest = Manifest{
			Version:           protocolVersion,
			LatestSnapshotKey: snapKey,
			LatestSnapshotHLC: snapHLC,
			UpdatedAt:         time.Now().UnixMilli(),
		}
		if err := e.saveManifest(ctx, manifest); err != nil {
			return report, err
		}
		hasManifest = true
		report.PushedSnapshot = true

		// Clear outbox ops that are already captured in the bootstrap snapshot.
		if pending, err := e.store.ListOutboxOps(10000); err == nil && len(pending) > 0 {
			maxSeq := pending[len(pending)-1].Seq
			_ = e.store.DeleteOutboxUpTo(maxSeq)
			report.PushedOps += len(pending)
		}
	}

	// 5. Push queued local mutations in batches to this device's own immutable namespace.
	pushedFiles := 0
	for {
		ops, err := e.store.ListOutboxOps(e.opts.PushBatchLimit)
		if err != nil {
			return report, fmt.Errorf("list outbox: %w", err)
		}
		if len(ops) == 0 {
			break
		}
		maxSeq := ops[len(ops)-1].Seq
		batch := store.CoalesceOutboxOps(ops)
		payload, err := encodeOpsBatch(batch)
		if err != nil {
			return report, err
		}
		lastOp := batch[len(batch)-1]
		key := fmt.Sprintf("%s%s/%s-%06d.jsonl.gz", opsPrefix, e.store.DeviceID(), lastOp.HLC, maxSeq)
		if err := e.remote.Put(ctx, key, payload); err != nil {
			return report, fmt.Errorf("upload op batch %q: %w", key, err)
		}
		if err := e.store.MarkSyncFileApplied(key); err != nil {
			return report, err
		}
		if err := e.store.DeleteOutboxUpTo(maxSeq); err != nil {
			return report, err
		}
		report.PushedOps += len(batch)
		pushedFiles++
		if len(ops) < e.opts.PushBatchLimit {
			break
		}
	}

	// 6. Periodic compaction: once remote ops accumulate beyond threshold, write a fresh snapshot
	// and prune older op batches so new devices can cold-start quickly.
	if len(opObjs)+pushedFiles >= e.opts.CompactThreshold {
		if err := e.compact(ctx, manifest); err != nil {
			return report, err
		}
		report.Compacted = true
	}

	report.SyncedAt = time.Now()
	return report, nil
}

func (e *Engine) loadManifest(ctx context.Context) (Manifest, bool, error) {
	raw, err := e.remote.Get(ctx, manifestKey)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Manifest{}, false, nil
		}
		return Manifest{}, false, fmt.Errorf("get manifest: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, false, fmt.Errorf("unmarshal manifest: %w", err)
	}
	return m, true, nil
}

func (e *Engine) saveManifest(ctx context.Context, m Manifest) error {
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return e.remote.Put(ctx, manifestKey, raw)
}

func (e *Engine) uploadSnapshot(ctx context.Context) (string, string, error) {
	snap, err := e.store.ExportSyncSnapshot()
	if err != nil {
		return "", "", fmt.Errorf("export snapshot: %w", err)
	}
	var coveredOps []string
	if appliedFiles, err := e.store.ListAppliedSyncFiles(); err == nil {
		for _, k := range appliedFiles {
			if strings.HasPrefix(k, opsPrefix) {
				coveredOps = append(coveredOps, k)
			}
		}
	}
	hlc := e.store.NextHLC()
	env := SnapshotEnvelope{
		Version:       protocolVersion,
		HLC:           hlc,
		DeviceID:      e.store.DeviceID(),
		CreatedAt:     time.Now().UnixMilli(),
		CoveredOpKeys: coveredOps,
		Snapshot:      snap,
	}
	raw, err := encodeSnapshot(env)
	if err != nil {
		return "", "", err
	}
	key := fmt.Sprintf("%ssnap-%s.json.gz", snapshotsPrefix, hlc)
	if err := e.remote.Put(ctx, key, raw); err != nil {
		return "", "", fmt.Errorf("upload snapshot %q: %w", key, err)
	}
	if err := e.store.MarkSyncFileApplied(key); err != nil {
		return "", "", err
	}
	return key, hlc, nil
}

func (e *Engine) compact(ctx context.Context, prevManifest Manifest) error {
	snapKey, snapHLC, err := e.uploadSnapshot(ctx)
	if err != nil {
		return err
	}
	nextManifest := Manifest{
		Version:           protocolVersion,
		LatestSnapshotKey: snapKey,
		LatestSnapshotHLC: snapHLC,
		UpdatedAt:         time.Now().UnixMilli(),
	}
	if err := e.saveManifest(ctx, nextManifest); err != nil {
		return err
	}

	// Prune op batches strictly older than snapHLC.
	if ops, err := e.remote.List(ctx, opsPrefix); err == nil {
		for _, obj := range ops {
			fileHLC := extractOpFileHLC(obj.Key)
			if fileHLC != "" && store.CompareHLC(fileHLC, snapHLC) < 0 {
				_ = e.remote.Delete(ctx, obj.Key)
			}
		}
	}

	// Prune superseded previous snapshot.
	if prevManifest.LatestSnapshotKey != "" && prevManifest.LatestSnapshotKey != snapKey {
		_ = e.remote.Delete(ctx, prevManifest.LatestSnapshotKey)
	}
	return nil
}

// extractOpFileHLC extracts the "<13-digit>-<4-hex>-<dev>" HLC prefix from
// "ops/<device>/<hlc>-<seq>.jsonl.gz".
func extractOpFileHLC(key string) string {
	base := path.Base(key)
	base = strings.TrimSuffix(base, ".jsonl.gz")
	// Format: <ms>-<ctr>-<dev>-<seq>
	idx := strings.LastIndex(base, "-")
	if idx <= 0 {
		return base
	}
	return base[:idx]
}
