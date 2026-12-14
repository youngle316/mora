package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// OutboxOp represents one queued local mutation waiting to be uploaded to a remote sync store.
type OutboxOp struct {
	Seq       int64
	HLC       string
	DeviceID  string
	Table     string
	RowID     string
	Kind      string // "upsert" | "delete"
	BaseHLC   string
	Payload   map[string]any
	CreatedAt int64
}

// SyncPageRecord is the full sync representation of a row in pages (including tombstones).
type SyncPageRecord struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	IsJournal  bool   `json:"is_journal"`
	JournalDay string `json:"journal_day,omitempty"`
	IsFavorite bool   `json:"is_favorite"`
	CreatedAt  int64  `json:"created_at"`
	UpdatedAt  int64  `json:"updated_at"`
	DeletedAt  int64  `json:"deleted_at,omitempty"`
	SyncHLC    string `json:"sync_hlc"`
}

// SyncBlockRecord is the full sync representation of a row in blocks (including field-level HLCs).
type SyncBlockRecord struct {
	ID           string `json:"id"`
	PageID       string `json:"page_id"`
	ParentID     string `json:"parent_id,omitempty"`
	SortKey      string `json:"sort_key"`
	Content      string `json:"content"`
	Collapsed    bool   `json:"collapsed"`
	CreatedAt    int64  `json:"created_at"`
	UpdatedAt    int64  `json:"updated_at"`
	DeletedAt    int64  `json:"deleted_at,omitempty"`
	ContentHLC   string `json:"content_hlc"`
	PosHLC       string `json:"pos_hlc"`
	CollapsedHLC string `json:"collapsed_hlc"`
	DeletedHLC   string `json:"deleted_hlc,omitempty"`
}

// SyncAttributeRecord is the full sync representation of a row in page_attributes.
type SyncAttributeRecord struct {
	ID        string `json:"id"`
	PageID    string `json:"page_id"`
	Key       string `json:"attr_key"`
	Type      string `json:"attr_type"`
	Value     string `json:"attr_value"`
	SortOrder int    `json:"sort_order"`
	UpdatedAt int64  `json:"updated_at"`
	DeletedAt int64  `json:"deleted_at,omitempty"`
	SyncHLC   string `json:"sync_hlc"`
}

// SyncSnapshot holds all syncable rows in the database for full-state compaction or cold-start sync.
type SyncSnapshot struct {
	Pages      []SyncPageRecord      `json:"pages"`
	Blocks     []SyncBlockRecord     `json:"blocks"`
	Attributes []SyncAttributeRecord `json:"attributes"`
}

// SyncApplyResult summarizes what applying a batch of remote operations changed locally.
type SyncApplyResult struct {
	AppliedOps int
	Conflicts  int
}

// JournalPageID returns the deterministic page ID for a journal day (YYYY-MM-DD).
func JournalPageID(day string) string {
	return "page-journal-" + strings.TrimSpace(day)
}

// DeviceID returns this database's persistent sync device identifier.
func (s *Store) DeviceID() string {
	if s.hlc == nil {
		return ""
	}
	return s.hlc.DeviceID()
}

// NextHLC issues a new local Hybrid Logical Clock timestamp and persists the watermark.
func (s *Store) NextHLC() string {
	if s.hlc == nil {
		return ""
	}
	return s.hlc.Next()
}

// ObserveHLC advances the local HLC clock after seeing a remote timestamp.
func (s *Store) ObserveHLC(remote string) {
	if s.hlc == nil {
		return
	}
	s.hlc.Observe(remote)
}

func (s *Store) initSyncClock() error {
	devID := s.GetPref("sync_device_id", "")
	if devID == "" {
		devID = generateDeviceID()
		if err := s.SetPref("sync_device_id", devID); err != nil {
			return fmt.Errorf("persist sync_device_id: %w", err)
		}
	}
	lastHLC := s.GetPref("sync_last_hlc", "")
	s.hlc = NewHLCClock(devID, lastHLC)
	return nil
}

func (s *Store) persistHLCWatermarkTx(tx *sql.Tx, hlc string) {
	if hlc == "" {
		return
	}
	_, _ = tx.Exec(
		`INSERT INTO app_prefs (key, value) VALUES ('sync_last_hlc', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		hlc,
	)
}

func (s *Store) enqueueOutboxTx(tx *sql.Tx, hlc, tableName, rowID, kind, baseHLC string, fields map[string]any, now int64) error {
	if s.suppressOutbox {
		return nil
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return fmt.Errorf("marshal outbox payload: %w", err)
	}
	_, err = tx.Exec(`
		INSERT INTO sync_outbox (hlc, device_id, table_name, row_id, op_kind, base_hlc, payload, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, hlc, s.DeviceID(), tableName, rowID, kind, baseHLC, string(raw), now)
	if err != nil {
		return fmt.Errorf("enqueue outbox %s/%s: %w", tableName, rowID, err)
	}
	s.persistHLCWatermarkTx(tx, hlc)
	return nil
}

// ListOutboxOps returns up to limit queued local mutations ordered by seq ascending.
func (s *Store) ListOutboxOps(limit int) ([]OutboxOp, error) {
	if limit <= 0 {
		limit = 500
	}
	rows, err := s.db.Query(`
		SELECT seq, hlc, device_id, table_name, row_id, op_kind, COALESCE(base_hlc, ''), payload, created_at
		FROM sync_outbox
		ORDER BY seq ASC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []OutboxOp
	for rows.Next() {
		var op OutboxOp
		var payloadStr string
		if err := rows.Scan(&op.Seq, &op.HLC, &op.DeviceID, &op.Table, &op.RowID, &op.Kind, &op.BaseHLC, &payloadStr, &op.CreatedAt); err != nil {
			return nil, err
		}
		if payloadStr != "" {
			var fields map[string]any
			if err := json.Unmarshal([]byte(payloadStr), &fields); err == nil {
				op.Payload = fields
			}
		}
		out = append(out, op)
	}
	return out, rows.Err()
}

// DeleteOutboxUpTo removes all queued outbox rows with seq <= maxSeq after a successful upload.
func (s *Store) DeleteOutboxUpTo(maxSeq int64) error {
	_, err := s.db.Exec(`DELETE FROM sync_outbox WHERE seq <= ?`, maxSeq)
	return err
}

// CountOutboxOps returns the number of local mutations waiting to be synced.
func (s *Store) CountOutboxOps() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM sync_outbox`).Scan(&n)
	return n, err
}

// IsSyncFileApplied reports whether fileKey has already been processed by this database.
func (s *Store) IsSyncFileApplied(fileKey string) (bool, error) {
	var dummy int
	err := s.db.QueryRow(`SELECT 1 FROM sync_applied_files WHERE file_key = ?`, fileKey).Scan(&dummy)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// MarkSyncFileApplied records fileKey as applied.
func (s *Store) MarkSyncFileApplied(fileKey string) error {
	_, err := s.db.Exec(
		`INSERT OR IGNORE INTO sync_applied_files (file_key, applied_at) VALUES (?, ?)`,
		fileKey, time.Now().UnixMilli(),
	)
	return err
}

// ListAppliedSyncFiles returns all file keys recorded in sync_applied_files.
func (s *Store) ListAppliedSyncFiles() ([]string, error) {
	rows, err := s.db.Query(`SELECT file_key FROM sync_applied_files ORDER BY file_key ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// SameHLCDevice reports whether two HLC timestamps originated from the same device ID.
func SameHLCDevice(a, b string) bool {
	_, _, devA, okA := ParseHLC(a)
	_, _, devB, okB := ParseHLC(b)
	return okA && okB && devA == devB
}

// CoalesceOutboxOps folds rapid back-to-back content-only block updates from the same device
// into a single op preserving the earliest BaseHLC and final content/HLC.
func CoalesceOutboxOps(ops []OutboxOp) []OutboxOp {
	if len(ops) <= 1 {
		return ops
	}
	isContentOnlyBlockUpsert := func(op OutboxOp) bool {
		if op.Table != "blocks" || op.Kind != "upsert" || op.RowID == "" {
			return false
		}
		if !hasField(op.Payload, "content") {
			return false
		}
		if hasField(op.Payload, "parent_id") || hasField(op.Payload, "sort_key") ||
			hasField(op.Payload, "collapsed") || hasField(op.Payload, "deleted_at") {
			return false
		}
		return true
	}

	out := make([]OutboxOp, 0, len(ops))
	lastIdx := map[string]int{} // deviceID + "\x00" + rowID -> index in out
	for _, op := range ops {
		key := op.DeviceID + "\x00" + op.RowID
		if isContentOnlyBlockUpsert(op) {
			if idx, ok := lastIdx[key]; ok {
				prev := out[idx]
				if prev.Table == "blocks" && prev.Kind == "upsert" && hasField(prev.Payload, "content") {
					mergedPayload := make(map[string]any, len(prev.Payload)+2)
					for k, v := range prev.Payload {
						mergedPayload[k] = v
					}
					mergedPayload["content"] = op.Payload["content"]
					if ua, ok := op.Payload["updated_at"]; ok {
						mergedPayload["updated_at"] = ua
					}
					if pid, ok := op.Payload["page_id"]; ok && !hasField(mergedPayload, "page_id") {
						mergedPayload["page_id"] = pid
					}
					prev.Payload = mergedPayload
					if CompareHLC(op.HLC, prev.HLC) > 0 {
						prev.HLC = op.HLC
					}
					if op.Seq > prev.Seq {
						prev.Seq = op.Seq
					}
					if op.CreatedAt > prev.CreatedAt {
						prev.CreatedAt = op.CreatedAt
					}
					out[idx] = prev
					continue
				}
			}
		}
		out = append(out, op)
		if op.Table == "blocks" && op.RowID != "" {
			if op.Kind == "upsert" && hasField(op.Payload, "content") {
				lastIdx[key] = len(out) - 1
			} else {
				delete(lastIdx, key)
			}
		}
	}
	return out
}

// ExportSyncSnapshot exports all pages, blocks, and attributes (including tombstones) for full snapshot sync.
func (s *Store) ExportSyncSnapshot() (SyncSnapshot, error) {
	var snap SyncSnapshot

	// 1. Pages
	pRows, err := s.db.Query(`
		SELECT id, title, is_journal, COALESCE(journal_day, ''), is_favorite,
		       created_at, updated_at, deleted_at, COALESCE(sync_hlc, '')
		FROM pages
		ORDER BY created_at ASC, id ASC
	`)
	if err != nil {
		return snap, err
	}
	for pRows.Next() {
		var r SyncPageRecord
		var isJ, isFav int
		if err := pRows.Scan(&r.ID, &r.Title, &isJ, &r.JournalDay, &isFav, &r.CreatedAt, &r.UpdatedAt, &r.DeletedAt, &r.SyncHLC); err != nil {
			pRows.Close()
			return snap, err
		}
		r.IsJournal = isJ != 0
		r.IsFavorite = isFav != 0
		if r.SyncHLC == "" {
			r.SyncHLC = formatHLC(r.UpdatedAt, 0, s.DeviceID())
		}
		snap.Pages = append(snap.Pages, r)
	}
	pRows.Close()
	if err := pRows.Err(); err != nil {
		return snap, err
	}

	// 2. Blocks (ordered so parents appear before children where possible via recursive CTE + orphan fallback)
	bRows, err := s.db.Query(`
		SELECT id, page_id, COALESCE(parent_id, ''), sort_key, content, collapsed,
		       created_at, updated_at, deleted_at,
		       COALESCE(content_hlc, ''), COALESCE(pos_hlc, ''), COALESCE(collapsed_hlc, ''), COALESCE(deleted_hlc, '')
		FROM blocks
		ORDER BY created_at ASC, id ASC
	`)
	if err != nil {
		return snap, err
	}
	for bRows.Next() {
		var r SyncBlockRecord
		var col int
		if err := bRows.Scan(
			&r.ID, &r.PageID, &r.ParentID, &r.SortKey, &r.Content, &col,
			&r.CreatedAt, &r.UpdatedAt, &r.DeletedAt,
			&r.ContentHLC, &r.PosHLC, &r.CollapsedHLC, &r.DeletedHLC,
		); err != nil {
			bRows.Close()
			return snap, err
		}
		r.Collapsed = col != 0
		fallbackHLC := formatHLC(r.UpdatedAt, 0, s.DeviceID())
		if r.ContentHLC == "" {
			r.ContentHLC = fallbackHLC
		}
		if r.PosHLC == "" {
			r.PosHLC = fallbackHLC
		}
		if r.CollapsedHLC == "" {
			r.CollapsedHLC = fallbackHLC
		}
		snap.Blocks = append(snap.Blocks, r)
	}
	bRows.Close()
	if err := bRows.Err(); err != nil {
		return snap, err
	}

	// 3. Page attributes
	aRows, err := s.db.Query(`
		SELECT id, page_id, attr_key, attr_type, attr_value, sort_order, updated_at, deleted_at, COALESCE(sync_hlc, '')
		FROM page_attributes
		ORDER BY page_id ASC, sort_order ASC, id ASC
	`)
	if err != nil {
		return snap, err
	}
	for aRows.Next() {
		var r SyncAttributeRecord
		if err := aRows.Scan(&r.ID, &r.PageID, &r.Key, &r.Type, &r.Value, &r.SortOrder, &r.UpdatedAt, &r.DeletedAt, &r.SyncHLC); err != nil {
			aRows.Close()
			return snap, err
		}
		if r.SyncHLC == "" {
			r.SyncHLC = formatHLC(r.UpdatedAt, 0, s.DeviceID())
		}
		snap.Attributes = append(snap.Attributes, r)
	}
	aRows.Close()
	if err := aRows.Err(); err != nil {
		return snap, err
	}

	return snap, nil
}

// ApplySyncSnapshot merges a full remote snapshot into the local database inside a single transaction,
// respecting field-level HLC ordering and rebuilding derived FTS5 and links indexes.
func (s *Store) ApplySyncSnapshot(snap SyncSnapshot) (SyncApplyResult, error) {
	var res SyncApplyResult
	prevSuppress := s.suppressOutbox
	s.suppressOutbox = true
	defer func() { s.suppressOutbox = prevSuppress }()

	tx, err := s.db.Begin()
	if err != nil {
		return res, err
	}
	defer tx.Rollback()

	nowTime := time.Now()
	now := nowTime.UnixMilli()

	// Disable FK checks during topological snapshot merge, then re-verify at commit.
	if _, err := tx.Exec(`PRAGMA defer_foreign_keys = ON;`); err != nil {
		return res, err
	}

	pageRemap := map[string]string{}
	for _, p := range snap.Pages {
		s.ObserveHLC(p.SyncHLC)
		changed, err := s.mergePageTx(tx, p, now, pageRemap)
		if err != nil {
			return res, err
		}
		if changed {
			res.AppliedOps++
		}
	}

	orderedBlocks := topoSortSyncBlocks(snap.Blocks)
	touchedBlocks := map[string]bool{}
	for _, b := range orderedBlocks {
		if b.PageID != "" {
			mapped := resolvePageAliasTx(tx, b.PageID, pageRemap)
			if mapped != b.PageID {
				// Skip redundant empty placeholder blocks when folding merged duplicate pages.
				if strings.TrimSpace(b.Content) == "" && b.ParentID == "" && pageHasActiveBlocksTx(tx, mapped) {
					continue
				}
				b.PageID = mapped
			}
		}
		s.ObserveHLC(b.ContentHLC)
		s.ObserveHLC(b.PosHLC)
		s.ObserveHLC(b.CollapsedHLC)
		s.ObserveHLC(b.DeletedHLC)
		changed, conflict, err := s.mergeBlockRecordTx(tx, b, "", nowTime)
		if err != nil {
			return res, err
		}
		if changed {
			res.AppliedOps++
			touchedBlocks[b.ID] = true
		}
		if conflict {
			res.Conflicts++
		}
	}

	touchedAttrPages := map[string]bool{}
	for _, a := range snap.Attributes {
		if a.PageID != "" {
			a.PageID = resolvePageAliasTx(tx, a.PageID, pageRemap)
		}
		s.ObserveHLC(a.SyncHLC)
		changed, err := s.mergeAttributeTx(tx, a, now)
		if err != nil {
			return res, err
		}
		if changed {
			res.AppliedOps++
			touchedAttrPages[a.PageID] = true
		}
	}

	if err := s.rebuildDerivedForSyncTx(tx, touchedBlocks, touchedAttrPages, now); err != nil {
		return res, err
	}

	s.persistHLCWatermarkTx(tx, s.hlc.Last())
	if err := tx.Commit(); err != nil {
		return res, err
	}
	return res, nil
}

// ApplyRemoteOps merges a batch of remote OutboxOps into local SQLite inside one transaction.
func (s *Store) ApplyRemoteOps(ops []OutboxOp, fileKey string) (SyncApplyResult, error) {
	var res SyncApplyResult
	prevSuppress := s.suppressOutbox
	s.suppressOutbox = true
	defer func() { s.suppressOutbox = prevSuppress }()

	tx, err := s.db.Begin()
	if err != nil {
		return res, err
	}
	defer tx.Rollback()

	nowTime := time.Now()
	now := nowTime.UnixMilli()

	if _, err := tx.Exec(`PRAGMA defer_foreign_keys = ON;`); err != nil {
		return res, err
	}

	// Process pages first, then blocks, then attributes so foreign keys always resolve cleanly.
	var pageOps, blockOps, attrOps []OutboxOp
	for _, op := range CoalesceOutboxOps(ops) {
		s.ObserveHLC(op.HLC)
		switch op.Table {
		case "pages":
			pageOps = append(pageOps, op)
		case "blocks":
			blockOps = append(blockOps, op)
		case "page_attributes":
			attrOps = append(attrOps, op)
		}
	}

	pageRemap := map[string]string{}
	for _, op := range pageOps {
		p := pageRecordFromOp(op)
		changed, err := s.mergePageTx(tx, p, now, pageRemap)
		if err != nil {
			return res, err
		}
		if changed {
			res.AppliedOps++
		}
	}

	touchedBlocks := map[string]bool{}
	for _, op := range blockOps {
		if origPID := strField(op.Payload, "page_id"); origPID != "" {
			mapped := resolvePageAliasTx(tx, origPID, pageRemap)
			if mapped != origPID {
				if op.Kind == "upsert" && strings.TrimSpace(strField(op.Payload, "content")) == "" &&
					strField(op.Payload, "parent_id") == "" && pageHasActiveBlocksTx(tx, mapped) {
					continue
				}
				cloned := make(map[string]any, len(op.Payload))
				for k, v := range op.Payload {
					cloned[k] = v
				}
				cloned["page_id"] = mapped
				op.Payload = cloned
			}
		}
		changed, conflict, err := s.mergeBlockOpTx(tx, op, nowTime)
		if err != nil {
			return res, err
		}
		if changed {
			res.AppliedOps++
			touchedBlocks[op.RowID] = true
		}
		if conflict {
			res.Conflicts++
		}
	}

	touchedAttrPages := map[string]bool{}
	for _, op := range attrOps {
		a := attrRecordFromOp(op)
		if a.PageID != "" {
			a.PageID = resolvePageAliasTx(tx, a.PageID, pageRemap)
		}
		changed, err := s.mergeAttributeTx(tx, a, now)
		if err != nil {
			return res, err
		}
		if changed {
			res.AppliedOps++
			if a.PageID != "" {
				touchedAttrPages[a.PageID] = true
			}
		}
	}

	if err := s.rebuildDerivedForSyncTx(tx, touchedBlocks, touchedAttrPages, now); err != nil {
		return res, err
	}

	if fileKey != "" {
		if _, err := tx.Exec(
			`INSERT OR IGNORE INTO sync_applied_files (file_key, applied_at) VALUES (?, ?)`,
			fileKey, now,
		); err != nil {
			return res, err
		}
	}

	s.persistHLCWatermarkTx(tx, s.hlc.Last())
	if err := tx.Commit(); err != nil {
		return res, err
	}
	return res, nil
}

// normalizeJournalPages upgrades legacy pre-sync UUID journal pages into deterministic
// "page-journal-YYYY-MM-DD" IDs and cleanly folds any duplicate "(conflict)" journal pages
// so every device converges on the same journal page IDs without data loss.
func (s *Store) normalizeJournalPages() error {
	rows, err := s.db.Query(`
		SELECT id, title, COALESCE(journal_day, ''), is_favorite, created_at, updated_at, deleted_at, COALESCE(sync_hlc, '')
		FROM pages
		WHERE is_journal = 1
	`)
	if err != nil {
		return err
	}
	type jRow struct {
		id, title, day, hlc       string
		isFav                     int
		createdAt, updatedAt, del int64
	}
	var all []jRow
	for rows.Next() {
		var r jRow
		if err := rows.Scan(&r.id, &r.title, &r.day, &r.isFav, &r.createdAt, &r.updatedAt, &r.del, &r.hlc); err != nil {
			rows.Close()
			return err
		}
		all = append(all, r)
	}
	rows.Close()
	if len(all) == 0 {
		return nil
	}

	needsWork := false
	for _, r := range all {
		day := strings.TrimSpace(r.day)
		if day == "" {
			day = stripConflictSuffix(r.title)
		}
		if day == "" {
			continue
		}
		canon := JournalPageID(day)
		if r.id != canon || r.title != day {
			needsWork = true
			break
		}
	}
	if !needsWork {
		return nil
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`PRAGMA defer_foreign_keys = ON;`); err != nil {
		return err
	}

	// Group journal rows by day.
	byDay := map[string][]jRow{}
	for _, r := range all {
		day := strings.TrimSpace(r.day)
		if day == "" {
			day = stripConflictSuffix(r.title)
		}
		if day == "" {
			continue
		}
		byDay[day] = append(byDay[day], r)
	}

	for day, group := range byDay {
		canonID := JournalPageID(day)
		hasCanon := false
		for _, r := range group {
			if r.id == canonID {
				hasCanon = true
				break
			}
		}

		// If canonical row doesn't exist yet, promote the first row's ID directly to canonID.
		if !hasCanon {
			src := group[0]
			if err := renamePageIDTx(tx, src.id, canonID, day); err != nil {
				return err
			}
			_, _ = tx.Exec(`INSERT OR REPLACE INTO sync_page_aliases (old_id, canonical_id) VALUES (?, ?)`, src.id, canonID)
			group = group[1:]
		} else {
			// Ensure canonical row has clean title (free of any "(conflict)" suffix).
			// Temporarily clear any other row holding `day` title first.
			for _, r := range group {
				if r.id != canonID && r.title == day {
					_, _ = tx.Exec(`UPDATE pages SET title = ? WHERE id = ?`, day+"-legacy-"+r.id, r.id)
				}
			}
			_, _ = tx.Exec(`UPDATE pages SET title = ?, journal_day = ?, deleted_at = 0 WHERE id = ?`, day, day, canonID)
		}

		// Fold every remaining duplicate row for this day into canonID.
		for _, dup := range group {
			if dup.id == canonID {
				continue
			}
			if err := mergeDuplicatePageIntoCanonicalTx(tx, dup.id, canonID); err != nil {
				return err
			}
			_, _ = tx.Exec(`INSERT OR REPLACE INTO sync_page_aliases (old_id, canonical_id) VALUES (?, ?)`, dup.id, canonID)
		}

		// If canonID has at least one non-empty block, prune redundant empty root placeholder blocks.
		var nonEmpty int
		_ = tx.QueryRow(`SELECT COUNT(*) FROM blocks WHERE page_id = ? AND deleted_at = 0 AND TRIM(content) != ''`, canonID).Scan(&nonEmpty)
		if nonEmpty > 0 {
			_, _ = tx.Exec(`
				DELETE FROM blocks_fts WHERE block_id IN (
					SELECT id FROM blocks b
					WHERE b.page_id = ? AND b.deleted_at = 0 AND b.parent_id IS NULL AND TRIM(b.content) = ''
					  AND NOT EXISTS (SELECT 1 FROM blocks c WHERE c.parent_id = b.id AND c.deleted_at = 0)
				)
			`, canonID)
			_, _ = tx.Exec(`
				DELETE FROM blocks
				WHERE page_id = ? AND deleted_at = 0 AND parent_id IS NULL AND TRIM(content) = ''
				  AND NOT EXISTS (SELECT 1 FROM blocks c WHERE c.parent_id = blocks.id AND c.deleted_at = 0)
			`, canonID)
		}
	}

	return tx.Commit()
}

func stripConflictSuffix(title string) string {
	t := strings.TrimSpace(title)
	if idx := strings.Index(t, " (conflict"); idx > 0 {
		return strings.TrimSpace(t[:idx])
	}
	return t
}

func renamePageIDTx(tx *sql.Tx, oldID, newID, cleanTitle string) error {
	if oldID == newID {
		return nil
	}
	// Copy row under newID, re-point children, delete oldID.
	if _, err := tx.Exec(`
		INSERT INTO pages (id, title, is_journal, journal_day, is_favorite, last_viewed, created_at, updated_at, deleted_at, sync_hlc)
		SELECT ?, ?, is_journal, ?, is_favorite, last_viewed, created_at, updated_at, deleted_at, sync_hlc
		FROM pages WHERE id = ?
	`, newID, cleanTitle+"-tmp-"+newID, cleanTitle, oldID); err != nil {
		return fmt.Errorf("clone page %s -> %s: %w", oldID, newID, err)
	}
	for _, q := range []string{
		`UPDATE blocks SET page_id = ? WHERE page_id = ?`,
		`UPDATE page_attributes SET page_id = ? WHERE page_id = ?`,
		`UPDATE links SET source_page_id = ? WHERE source_page_id = ?`,
		`UPDATE links SET target_page_id = ? WHERE target_page_id = ?`,
		`UPDATE blocks_fts SET page_id = ? WHERE page_id = ?`,
	} {
		if _, err := tx.Exec(q, newID, oldID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM pages WHERE id = ?`, oldID); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE pages SET title = ? WHERE id = ?`, cleanTitle, newID)
	return err
}

func mergeDuplicatePageIntoCanonicalTx(tx *sql.Tx, dupID, canonID string) error {
	if dupID == canonID {
		return nil
	}
	// Preserve favorite flag if either copy was favorited.
	_, _ = tx.Exec(`
		UPDATE pages
		SET is_favorite = MAX(is_favorite, COALESCE((SELECT is_favorite FROM pages WHERE id = ?), 0))
		WHERE id = ?
	`, dupID, canonID)

	// Re-point all blocks, attributes, and links to canonID.
	for _, q := range []string{
		`UPDATE blocks SET page_id = ? WHERE page_id = ?`,
		`UPDATE page_attributes SET page_id = ? WHERE page_id = ?`,
		`UPDATE links SET source_page_id = ? WHERE source_page_id = ?`,
		`UPDATE links SET target_page_id = ? WHERE target_page_id = ?`,
		`UPDATE blocks_fts SET page_id = ? WHERE page_id = ?`,
	} {
		if _, err := tx.Exec(q, canonID, dupID); err != nil {
			return err
		}
	}
	_, err := tx.Exec(`DELETE FROM pages WHERE id = ?`, dupID)
	return err
}

func resolvePageAliasTx(tx *sql.Tx, pageID string, pageRemap map[string]string) string {
	cur := pageID
	for depth := 0; depth < 6; depth++ {
		if next, ok := pageRemap[cur]; ok && next != cur {
			cur = next
			continue
		}
		var dbNext string
		if err := tx.QueryRow(`SELECT canonical_id FROM sync_page_aliases WHERE old_id = ?`, cur).Scan(&dbNext); err == nil && dbNext != "" && dbNext != cur {
			pageRemap[cur] = dbNext
			cur = dbNext
			continue
		}
		break
	}
	return cur
}

func pageHasActiveBlocksTx(tx *sql.Tx, pageID string) bool {
	var n int
	_ = tx.QueryRow(`SELECT COUNT(*) FROM blocks WHERE page_id = ? AND deleted_at = 0`, pageID).Scan(&n)
	return n > 0
}

func (s *Store) mergePageTx(tx *sql.Tx, r SyncPageRecord, now int64, pageRemap map[string]string) (bool, error) {
	if r.ID == "" {
		return false, nil
	}
	// Canonicalize incoming legacy journal pages into their deterministic ID.
	if r.IsJournal {
		day := strings.TrimSpace(r.JournalDay)
		if day == "" {
			day = stripConflictSuffix(r.Title)
		}
		if day != "" {
			r.JournalDay = day
			r.Title = day
			canonID := JournalPageID(day)
			if r.ID != canonID {
				pageRemap[r.ID] = canonID
				_, _ = tx.Exec(`INSERT OR REPLACE INTO sync_page_aliases (old_id, canonical_id) VALUES (?, ?)`, r.ID, canonID)
				r.ID = canonID
			}
		}
	}
	if mapped := resolvePageAliasTx(tx, r.ID, pageRemap); mapped != r.ID {
		r.ID = mapped
	}

	var existingHLC string
	var existingTitle string
	err := tx.QueryRow(`SELECT title, COALESCE(sync_hlc, '') FROM pages WHERE id = ?`, r.ID).Scan(&existingTitle, &existingHLC)
	if err == nil {
		if CompareHLC(r.SyncHLC, existingHLC) <= 0 {
			return false, nil
		}
		title := r.Title
		if title == "" {
			title = existingTitle
		}
		title, err = resolvePageTitleCollisionTx(tx, r.ID, title)
		if err != nil {
			return false, err
		}
		isJ := boolToInt(r.IsJournal)
		isFav := boolToInt(r.IsFavorite)
		var jDay any
		if r.JournalDay != "" {
			jDay = r.JournalDay
		}
		updatedAt := r.UpdatedAt
		if updatedAt == 0 {
			updatedAt = now
		}
		_, err = tx.Exec(`
			UPDATE pages
			SET title = ?, is_journal = ?, journal_day = ?, is_favorite = ?,
			    updated_at = ?, deleted_at = ?, sync_hlc = ?
			WHERE id = ?
		`, title, isJ, jDay, isFav, updatedAt, r.DeletedAt, r.SyncHLC, r.ID)
		return err == nil, err
	}
	if err != sql.ErrNoRows {
		return false, err
	}

	title := strings.TrimSpace(r.Title)
	if title == "" {
		title = r.ID
	}

	// If another active page already exists locally with the exact same title,
	// merge into that page via alias instead of creating a duplicate "(conflict)" page.
	var sameTitleID, sameTitleHLC string
	if err := tx.QueryRow(`SELECT id, COALESCE(sync_hlc, '') FROM pages WHERE title = ? AND id != ?`, title, r.ID).
		Scan(&sameTitleID, &sameTitleHLC); err == nil && sameTitleID != "" {
		pageRemap[r.ID] = sameTitleID
		_, _ = tx.Exec(`INSERT OR REPLACE INTO sync_page_aliases (old_id, canonical_id) VALUES (?, ?)`, r.ID, sameTitleID)
		if r.IsFavorite {
			_, _ = tx.Exec(`UPDATE pages SET is_favorite = 1 WHERE id = ?`, sameTitleID)
		}
		if CompareHLC(r.SyncHLC, sameTitleHLC) > 0 && r.DeletedAt == 0 {
			_, _ = tx.Exec(`UPDATE pages SET updated_at = MAX(updated_at, ?), deleted_at = 0, sync_hlc = ? WHERE id = ?`,
				maxInt64(r.UpdatedAt, now), r.SyncHLC, sameTitleID)
		}
		return true, nil
	}

	title, err = resolvePageTitleCollisionTx(tx, r.ID, title)
	if err != nil {
		return false, err
	}
	createdAt := r.CreatedAt
	if createdAt == 0 {
		createdAt = now
	}
	updatedAt := r.UpdatedAt
	if updatedAt == 0 {
		updatedAt = createdAt
	}
	var jDay any
	if r.JournalDay != "" {
		jDay = r.JournalDay
	}
	_, err = tx.Exec(`
		INSERT INTO pages (id, title, is_journal, journal_day, is_favorite, last_viewed, created_at, updated_at, deleted_at, sync_hlc)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, r.ID, title, boolToInt(r.IsJournal), jDay, boolToInt(r.IsFavorite), updatedAt, createdAt, updatedAt, r.DeletedAt, r.SyncHLC)
	return err == nil, err
}

func resolvePageTitleCollisionTx(tx *sql.Tx, pageID, desiredTitle string) (string, error) {
	candidate := desiredTitle
	for i := 0; i < 20; i++ {
		var otherID string
		err := tx.QueryRow(`SELECT id FROM pages WHERE title = ? AND id != ?`, candidate, pageID).Scan(&otherID)
		if err == sql.ErrNoRows {
			return candidate, nil
		}
		if err != nil {
			return "", err
		}
		if i == 0 {
			candidate = desiredTitle + " (conflict)"
		} else {
			candidate = fmt.Sprintf("%s (conflict %d)", desiredTitle, i+1)
		}
	}
	return desiredTitle + "-" + pageID, nil
}

func (s *Store) mergeBlockOpTx(tx *sql.Tx, op OutboxOp, nowTime time.Time) (changed bool, conflict bool, err error) {
	if op.RowID == "" {
		return false, false, nil
	}
	now := nowTime.UnixMilli()

	// Load existing block row if present.
	var cur SyncBlockRecord
	var col int
	err = tx.QueryRow(`
		SELECT id, page_id, COALESCE(parent_id, ''), sort_key, content, collapsed,
		       created_at, updated_at, deleted_at,
		       COALESCE(content_hlc, ''), COALESCE(pos_hlc, ''), COALESCE(collapsed_hlc, ''), COALESCE(deleted_hlc, '')
		FROM blocks WHERE id = ?
	`, op.RowID).Scan(
		&cur.ID, &cur.PageID, &cur.ParentID, &cur.SortKey, &cur.Content, &col,
		&cur.CreatedAt, &cur.UpdatedAt, &cur.DeletedAt,
		&cur.ContentHLC, &cur.PosHLC, &cur.CollapsedHLC, &cur.DeletedHLC,
	)
	exists := err == nil
	if err != nil && err != sql.ErrNoRows {
		return false, false, err
	}
	cur.Collapsed = col != 0

	if op.Kind == "delete" {
		if !exists {
			// Insert a tombstone row if page_id is known so later older upserts won't resurrect it.
			pageID := strField(op.Payload, "page_id")
			if pageID == "" {
				return false, false, nil
			}
			delAt := int64Field(op.Payload, "deleted_at")
			if delAt == 0 {
				delAt = now
			}
			_, err = tx.Exec(`
				INSERT INTO blocks (id, page_id, parent_id, sort_key, content, collapsed, created_at, updated_at, deleted_at, content_hlc, pos_hlc, collapsed_hlc, deleted_hlc)
				VALUES (?, ?, NULL, 'V', '', 0, ?, ?, ?, '', '', '', ?)
			`, op.RowID, pageID, now, now, delAt, op.HLC)
			return err == nil, false, err
		}
		if CompareHLC(op.HLC, cur.DeletedHLC) <= 0 {
			return false, false, nil
		}
		delAt := int64Field(op.Payload, "deleted_at")
		if delAt == 0 {
			delAt = now
		}
		_, err = tx.Exec(`
			UPDATE blocks SET deleted_at = ?, deleted_hlc = ?, updated_at = ? WHERE id = ?
		`, delAt, op.HLC, maxInt64(cur.UpdatedAt, now), op.RowID)
		return err == nil, false, err
	}

	// Upsert operation: merge field-by-field based on which fields are present in op.Payload.
	if !exists {
		rec := SyncBlockRecord{
			ID:           op.RowID,
			PageID:       strField(op.Payload, "page_id"),
			ParentID:     strField(op.Payload, "parent_id"),
			SortKey:      strField(op.Payload, "sort_key"),
			Content:      strField(op.Payload, "content"),
			Collapsed:    boolField(op.Payload, "collapsed"),
			CreatedAt:    int64Field(op.Payload, "created_at"),
			UpdatedAt:    int64Field(op.Payload, "updated_at"),
			DeletedAt:    int64Field(op.Payload, "deleted_at"),
			ContentHLC:   op.HLC,
			PosHLC:       op.HLC,
			CollapsedHLC: op.HLC,
			DeletedHLC:   op.HLC,
		}
		if rec.PageID == "" {
			return false, false, nil
		}
		if rec.SortKey == "" {
			rec.SortKey = KeyBetween("", "")
		}
		return s.mergeBlockRecordTx(tx, rec, op.BaseHLC, nowTime)
	}

	next := cur
	anyChange := false

	// Content field merge + true offline concurrent edit detection.
	if hasField(op.Payload, "content") {
		remoteContent := strField(op.Payload, "content")
		if remoteContent != cur.Content {
			// Detect true concurrent edit across different devices: both sides modified content from
			// different lineages (remote's BaseHLC does not match local's current ContentHLC).
			// Edits from the same device are strictly sequential and never a concurrent conflict.
			isConcurrent := cur.ContentHLC != "" && op.BaseHLC != "" &&
				op.BaseHLC != cur.ContentHLC &&
				!SameHLCDevice(op.HLC, cur.ContentHLC) &&
				cur.DeletedAt == 0
			if CompareHLC(op.HLC, cur.ContentHLC) > 0 {
				if isConcurrent {
					if err := s.insertConflictChildTx(tx, cur, cur.Content, cur.ContentHLC, nowTime); err != nil {
						return false, false, err
					}
					conflict = true
				}
				next.Content = remoteContent
				next.ContentHLC = op.HLC
				anyChange = true
			} else if isConcurrent && CompareHLC(op.HLC, cur.ContentHLC) < 0 {
				// Local wins, preserve losing remote content as a deterministic conflict child block.
				if err := s.insertConflictChildTx(tx, cur, remoteContent, op.HLC, nowTime); err != nil {
					return false, false, err
				}
				conflict = true
				anyChange = true
			}
		} else if CompareHLC(op.HLC, cur.ContentHLC) > 0 {
			next.ContentHLC = op.HLC
		}
	}

	// Position fields (parent_id + sort_key) merge independently from content!
	if hasField(op.Payload, "parent_id") || hasField(op.Payload, "sort_key") {
		if CompareHLC(op.HLC, cur.PosHLC) > 0 {
			if hasField(op.Payload, "parent_id") {
				next.ParentID = strField(op.Payload, "parent_id")
			}
			if hasField(op.Payload, "sort_key") {
				if sk := strField(op.Payload, "sort_key"); sk != "" {
					next.SortKey = sk
				}
			}
			next.PosHLC = op.HLC
			anyChange = true
		}
	}

	// Collapsed field merges independently.
	if hasField(op.Payload, "collapsed") {
		if CompareHLC(op.HLC, cur.CollapsedHLC) > 0 {
			next.Collapsed = boolField(op.Payload, "collapsed")
			next.CollapsedHLC = op.HLC
			anyChange = true
		}
	}

	// Resurrection / deletion status merges via DeletedHLC.
	if hasField(op.Payload, "deleted_at") {
		if CompareHLC(op.HLC, cur.DeletedHLC) > 0 {
			next.DeletedAt = int64Field(op.Payload, "deleted_at")
			next.DeletedHLC = op.HLC
			anyChange = true
		}
	}

	if !anyChange {
		return false, conflict, nil
	}

	taskStatus, taskPrio, taskDue := taskColumnValues(next.Content, nowTime)
	var parentVal any
	if next.ParentID != "" {
		parentVal = next.ParentID
	}
	_, err = tx.Exec(`
		UPDATE blocks
		SET parent_id = ?, sort_key = ?, content = ?, collapsed = ?,
		    task_status = ?, task_prio = ?, task_due = ?,
		    updated_at = ?, deleted_at = ?,
		    content_hlc = ?, pos_hlc = ?, collapsed_hlc = ?, deleted_hlc = ?
		WHERE id = ?
	`, parentVal, next.SortKey, next.Content, boolToInt(next.Collapsed),
		taskStatus, taskPrio, taskDue,
		maxInt64(cur.UpdatedAt, now), next.DeletedAt,
		next.ContentHLC, next.PosHLC, next.CollapsedHLC, next.DeletedHLC,
		next.ID)
	return err == nil, conflict, err
}

func (s *Store) mergeBlockRecordTx(tx *sql.Tx, r SyncBlockRecord, baseHLC string, nowTime time.Time) (changed bool, conflict bool, err error) {
	now := nowTime.UnixMilli()
	var cur SyncBlockRecord
	var col int
	err = tx.QueryRow(`
		SELECT id, page_id, COALESCE(parent_id, ''), sort_key, content, collapsed,
		       created_at, updated_at, deleted_at,
		       COALESCE(content_hlc, ''), COALESCE(pos_hlc, ''), COALESCE(collapsed_hlc, ''), COALESCE(deleted_hlc, '')
		FROM blocks WHERE id = ?
	`, r.ID).Scan(
		&cur.ID, &cur.PageID, &cur.ParentID, &cur.SortKey, &cur.Content, &col,
		&cur.CreatedAt, &cur.UpdatedAt, &cur.DeletedAt,
		&cur.ContentHLC, &cur.PosHLC, &cur.CollapsedHLC, &cur.DeletedHLC,
	)
	if err == sql.ErrNoRows {
		createdAt := r.CreatedAt
		if createdAt == 0 {
			createdAt = now
		}
		updatedAt := r.UpdatedAt
		if updatedAt == 0 {
			updatedAt = createdAt
		}
		taskStatus, taskPrio, taskDue := taskColumnValues(r.Content, nowTime)
		var parentVal any
		if r.ParentID != "" {
			parentVal = r.ParentID
		}
		_, err = tx.Exec(`
			INSERT INTO blocks (id, page_id, parent_id, sort_key, content, collapsed, task_status, task_prio, task_due,
			                    created_at, updated_at, deleted_at, content_hlc, pos_hlc, collapsed_hlc, deleted_hlc)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, r.ID, r.PageID, parentVal, r.SortKey, r.Content, boolToInt(r.Collapsed), taskStatus, taskPrio, taskDue,
			createdAt, updatedAt, r.DeletedAt, r.ContentHLC, r.PosHLC, r.CollapsedHLC, r.DeletedHLC)
		return err == nil, false, err
	}
	if err != nil {
		return false, false, err
	}
	cur.Collapsed = col != 0

	next := cur
	anyChange := false

	if CompareHLC(r.ContentHLC, cur.ContentHLC) > 0 {
		if cur.Content != r.Content && baseHLC != "" && baseHLC != cur.ContentHLC &&
			!SameHLCDevice(r.ContentHLC, cur.ContentHLC) && cur.DeletedAt == 0 {
			if err := s.insertConflictChildTx(tx, cur, cur.Content, cur.ContentHLC, nowTime); err != nil {
				return false, false, err
			}
			conflict = true
		}
		next.Content = r.Content
		next.ContentHLC = r.ContentHLC
		anyChange = true
	}
	if CompareHLC(r.PosHLC, cur.PosHLC) > 0 {
		next.ParentID = r.ParentID
		if r.SortKey != "" {
			next.SortKey = r.SortKey
		}
		next.PosHLC = r.PosHLC
		anyChange = true
	}
	if CompareHLC(r.CollapsedHLC, cur.CollapsedHLC) > 0 {
		next.Collapsed = r.Collapsed
		next.CollapsedHLC = r.CollapsedHLC
		anyChange = true
	}
	if CompareHLC(r.DeletedHLC, cur.DeletedHLC) > 0 {
		next.DeletedAt = r.DeletedAt
		next.DeletedHLC = r.DeletedHLC
		anyChange = true
	}

	if !anyChange {
		return false, conflict, nil
	}

	taskStatus, taskPrio, taskDue := taskColumnValues(next.Content, nowTime)
	var parentVal any
	if next.ParentID != "" {
		parentVal = next.ParentID
	}
	_, err = tx.Exec(`
		UPDATE blocks
		SET parent_id = ?, sort_key = ?, content = ?, collapsed = ?,
		    task_status = ?, task_prio = ?, task_due = ?,
		    updated_at = ?, deleted_at = ?,
		    content_hlc = ?, pos_hlc = ?, collapsed_hlc = ?, deleted_hlc = ?
		WHERE id = ?
	`, parentVal, next.SortKey, next.Content, boolToInt(next.Collapsed),
		taskStatus, taskPrio, taskDue,
		maxInt64(cur.UpdatedAt, r.UpdatedAt), next.DeletedAt,
		next.ContentHLC, next.PosHLC, next.CollapsedHLC, next.DeletedHLC,
		next.ID)
	return err == nil, conflict, err
}

// insertConflictChildTx creates (or updates) a deterministic child block preserving the losing
// version of a concurrent offline edit so user text is never silently dropped or spammed per keystroke.
func (s *Store) insertConflictChildTx(tx *sql.Tx, parent SyncBlockRecord, losingContent, losingHLC string, nowTime time.Time) error {
	if strings.TrimSpace(losingContent) == "" {
		return nil
	}
	suffix := losingHLC
	if _, _, dev, ok := ParseHLC(losingHLC); ok && dev != "" {
		suffix = dev
	}
	conflictID := "blk-conflict-" + parent.ID + "-" + suffix
	now := nowTime.UnixMilli()
	content := "[Sync Conflict] " + losingContent
	taskStatus, taskPrio, taskDue := taskColumnValues(content, nowTime)

	var existingHLC string
	var existingDeleted int64
	err := tx.QueryRow(`SELECT COALESCE(content_hlc, ''), deleted_at FROM blocks WHERE id = ?`, conflictID).
		Scan(&existingHLC, &existingDeleted)
	if err == nil {
		// Already have a conflict child for this (parent, device); update only if this losing version is newer.
		if existingDeleted > 0 || CompareHLC(losingHLC, existingHLC) <= 0 {
			return nil
		}
		if _, err := tx.Exec(`
			UPDATE blocks
			SET content = ?, task_status = ?, task_prio = ?, task_due = ?, updated_at = ?, content_hlc = ?
			WHERE id = ?
		`, content, taskStatus, taskPrio, taskDue, now, losingHLC, conflictID); err != nil {
			return fmt.Errorf("update conflict child block: %w", err)
		}
		if _, err := tx.Exec(`DELETE FROM blocks_fts WHERE block_id = ?`, conflictID); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO blocks_fts (block_id, page_id, content) VALUES (?, ?, ?)`, conflictID, parent.PageID, content); err != nil {
			return err
		}
		return s.syncBlockLinksTx(tx, conflictID, parent.PageID, content, now)
	}
	if err != sql.ErrNoRows {
		return err
	}

	sortKey := KeyBetween("", "")
	_, err = tx.Exec(`
		INSERT INTO blocks (id, page_id, parent_id, sort_key, content, collapsed, task_status, task_prio, task_due,
		                    created_at, updated_at, deleted_at, content_hlc, pos_hlc, collapsed_hlc, deleted_hlc)
		VALUES (?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, 0, ?, ?, ?, '')
	`, conflictID, parent.PageID, parent.ID, sortKey, content, taskStatus, taskPrio, taskDue,
		now, now, losingHLC, losingHLC, losingHLC)
	if err != nil {
		return fmt.Errorf("insert conflict child block: %w", err)
	}
	if _, err := tx.Exec(`INSERT INTO blocks_fts (block_id, page_id, content) VALUES (?, ?, ?)`, conflictID, parent.PageID, content); err != nil {
		return err
	}
	if err := s.syncBlockLinksTx(tx, conflictID, parent.PageID, content, now); err != nil {
		return err
	}
	return nil
}

func (s *Store) mergeAttributeTx(tx *sql.Tx, r SyncAttributeRecord, now int64) (bool, error) {
	if r.ID == "" {
		return false, nil
	}
	var existingHLC string
	err := tx.QueryRow(`SELECT COALESCE(sync_hlc, '') FROM page_attributes WHERE id = ?`, r.ID).Scan(&existingHLC)
	if err == nil {
		if CompareHLC(r.SyncHLC, existingHLC) <= 0 {
			return false, nil
		}
		if r.DeletedAt > 0 {
			_, err = tx.Exec(`
				UPDATE page_attributes SET deleted_at = ?, updated_at = ?, sync_hlc = ? WHERE id = ?
			`, r.DeletedAt, maxInt64(r.UpdatedAt, now), r.SyncHLC, r.ID)
			return err == nil, err
		}
		_, err = tx.Exec(`
			UPDATE page_attributes
			SET attr_key = ?, attr_type = ?, attr_value = ?, sort_order = ?, updated_at = ?, deleted_at = 0, sync_hlc = ?
			WHERE id = ?
		`, r.Key, r.Type, r.Value, r.SortOrder, maxInt64(r.UpdatedAt, now), r.SyncHLC, r.ID)
		return err == nil, err
	}
	if err != sql.ErrNoRows {
		return false, err
	}
	if r.PageID == "" {
		return false, nil
	}
	attrType := r.Type
	if attrType == "" {
		attrType = "text"
	}
	updatedAt := r.UpdatedAt
	if updatedAt == 0 {
		updatedAt = now
	}
	_, err = tx.Exec(`
		INSERT INTO page_attributes (id, page_id, attr_key, attr_type, attr_value, sort_order, updated_at, deleted_at, sync_hlc)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, r.ID, r.PageID, r.Key, attrType, r.Value, r.SortOrder, updatedAt, r.DeletedAt, r.SyncHLC)
	return err == nil, err
}

func (s *Store) rebuildDerivedForSyncTx(tx *sql.Tx, touchedBlocks map[string]bool, touchedAttrPages map[string]bool, now int64) error {
	for blockID := range touchedBlocks {
		if _, err := tx.Exec(`DELETE FROM blocks_fts WHERE block_id = ?`, blockID); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM links WHERE source_block_id = ?`, blockID); err != nil {
			return err
		}
		var pageID, content string
		var deletedAt int64
		err := tx.QueryRow(`SELECT page_id, content, deleted_at FROM blocks WHERE id = ?`, blockID).Scan(&pageID, &content, &deletedAt)
		if err != nil {
			if err == sql.ErrNoRows {
				continue
			}
			return err
		}
		if deletedAt != 0 {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO blocks_fts (block_id, page_id, content) VALUES (?, ?, ?)`, blockID, pageID, content); err != nil {
			return err
		}
		if err := s.syncBlockLinksTx(tx, blockID, pageID, content, now); err != nil {
			return err
		}
	}

	for pageID := range touchedAttrPages {
		if _, err := tx.Exec(`DELETE FROM links WHERE source_page_id = ? AND source_block_id IS NULL`, pageID); err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT attr_key, attr_type, attr_value FROM page_attributes WHERE page_id = ? AND deleted_at = 0`, pageID)
		if err != nil {
			return err
		}
		type attrItem struct{ key, typ, val string }
		var items []attrItem
		for rows.Next() {
			var it attrItem
			if err := rows.Scan(&it.key, &it.typ, &it.val); err != nil {
				rows.Close()
				return err
			}
			items = append(items, it)
		}
		rows.Close()
		for _, it := range items {
			if err := s.syncAttributeLinksTx(tx, pageID, it.key, it.typ, it.val, now); err != nil {
				return err
			}
		}
	}
	return nil
}

func topoSortSyncBlocks(blocks []SyncBlockRecord) []SyncBlockRecord {
	byID := make(map[string]SyncBlockRecord, len(blocks))
	for _, b := range blocks {
		byID[b.ID] = b
	}
	visited := make(map[string]bool, len(blocks))
	out := make([]SyncBlockRecord, 0, len(blocks))
	var visit func(b SyncBlockRecord)
	visit = func(b SyncBlockRecord) {
		if visited[b.ID] {
			return
		}
		visited[b.ID] = true
		if b.ParentID != "" {
			if p, ok := byID[b.ParentID]; ok {
				visit(p)
			}
		}
		out = append(out, b)
	}
	for _, b := range blocks {
		visit(b)
	}
	return out
}

func pageRecordFromOp(op OutboxOp) SyncPageRecord {
	r := SyncPageRecord{
		ID:         op.RowID,
		Title:      strField(op.Payload, "title"),
		IsJournal:  boolField(op.Payload, "is_journal"),
		JournalDay: strField(op.Payload, "journal_day"),
		IsFavorite: boolField(op.Payload, "is_favorite"),
		CreatedAt:  int64Field(op.Payload, "created_at"),
		UpdatedAt:  int64Field(op.Payload, "updated_at"),
		DeletedAt:  int64Field(op.Payload, "deleted_at"),
		SyncHLC:    op.HLC,
	}
	if op.Kind == "delete" && r.DeletedAt == 0 {
		r.DeletedAt = op.CreatedAt
	}
	return r
}

func attrRecordFromOp(op OutboxOp) SyncAttributeRecord {
	r := SyncAttributeRecord{
		ID:        op.RowID,
		PageID:    strField(op.Payload, "page_id"),
		Key:       strField(op.Payload, "attr_key"),
		Type:      strField(op.Payload, "attr_type"),
		Value:     strField(op.Payload, "attr_value"),
		SortOrder: int(int64Field(op.Payload, "sort_order")),
		UpdatedAt: int64Field(op.Payload, "updated_at"),
		DeletedAt: int64Field(op.Payload, "deleted_at"),
		SyncHLC:   op.HLC,
	}
	if op.Kind == "delete" && r.DeletedAt == 0 {
		r.DeletedAt = op.CreatedAt
	}
	return r
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func hasField(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	_, ok := m[key]
	return ok
}

func strField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func boolField(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	v, ok := m[key]
	if !ok || v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case int:
		return x != 0
	case int64:
		return x != 0
	}
	return false
}

func int64Field(m map[string]any, key string) int64 {
	if m == nil {
		return 0
	}
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	case json.Number:
		n, _ := x.Int64()
		return n
	}
	return 0
}
