package syncengine

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"

	"github.com/yanglele/mora/internal/store"
)

const (
	protocolVersion = 1
	manifestKey     = "manifest.json"
	opsPrefix       = "ops/"
	snapshotsPrefix = "snapshots/"
)

// Manifest is stored at manifest.json in the remote sync namespace.
type Manifest struct {
	Version           int    `json:"version"`
	LatestSnapshotKey string `json:"latest_snapshot_key,omitempty"`
	LatestSnapshotHLC string `json:"latest_snapshot_hlc,omitempty"`
	UpdatedAt         int64  `json:"updated_at"`
}

// OpLine is one JSONL record stored inside an immutable gzipped op batch file.
type OpLine struct {
	HLC       string         `json:"hlc"`
	DeviceID  string         `json:"device_id"`
	Table     string         `json:"table"`
	RowID     string         `json:"id"`
	Kind      string         `json:"op"`
	BaseHLC   string         `json:"base_hlc,omitempty"`
	Fields    map[string]any `json:"fields,omitempty"`
	CreatedAt int64          `json:"created_at"`
}

// SnapshotEnvelope wraps a full database SyncSnapshot with protocol metadata.
type SnapshotEnvelope struct {
	Version       int                `json:"version"`
	HLC           string             `json:"hlc"`
	DeviceID      string             `json:"device_id"`
	CreatedAt     int64              `json:"created_at"`
	CoveredOpKeys []string           `json:"covered_op_keys,omitempty"`
	Snapshot      store.SyncSnapshot `json:"snapshot"`
}

func encodeOpsBatch(ops []store.OutboxOp) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	for _, op := range ops {
		line := OpLine{
			HLC:       op.HLC,
			DeviceID:  op.DeviceID,
			Table:     op.Table,
			RowID:     op.RowID,
			Kind:      op.Kind,
			BaseHLC:   op.BaseHLC,
			Fields:    op.Payload,
			CreatedAt: op.CreatedAt,
		}
		raw, err := json.Marshal(line)
		if err != nil {
			_ = gz.Close()
			return nil, fmt.Errorf("marshal op line: %w", err)
		}
		if _, err := gz.Write(raw); err != nil {
			_ = gz.Close()
			return nil, err
		}
		if _, err := gz.Write([]byte("\n")); err != nil {
			_ = gz.Close()
			return nil, err
		}
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func decodeOpsBatch(data []byte) ([]store.OutboxOp, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("gunzip op batch: %w", err)
	}
	defer gz.Close()

	var out []store.OutboxOp
	scanner := bufio.NewScanner(gz)
	// Support large blocks (up to 4 MiB per JSONL line).
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		raw := bytes.TrimSpace(scanner.Bytes())
		if len(raw) == 0 {
			continue
		}
		var line OpLine
		if err := json.Unmarshal(raw, &line); err != nil {
			return nil, fmt.Errorf("unmarshal op line: %w", err)
		}
		out = append(out, store.OutboxOp{
			HLC:       line.HLC,
			DeviceID:  line.DeviceID,
			Table:     line.Table,
			RowID:     line.RowID,
			Kind:      line.Kind,
			BaseHLC:   line.BaseHLC,
			Payload:   line.Fields,
			CreatedAt: line.CreatedAt,
		})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func encodeSnapshot(env SnapshotEnvelope) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if err := json.NewEncoder(gz).Encode(env); err != nil {
		_ = gz.Close()
		return nil, fmt.Errorf("encode snapshot: %w", err)
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func decodeSnapshot(data []byte) (SnapshotEnvelope, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return SnapshotEnvelope{}, fmt.Errorf("gunzip snapshot: %w", err)
	}
	defer gz.Close()

	raw, err := io.ReadAll(gz)
	if err != nil {
		return SnapshotEnvelope{}, err
	}
	var env SnapshotEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return SnapshotEnvelope{}, fmt.Errorf("unmarshal snapshot: %w", err)
	}
	return env, nil
}
