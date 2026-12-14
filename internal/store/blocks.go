package store

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Block is a single outliner bullet persisted in SQLite.
type Block struct {
	ID         string
	PageID     string
	ParentID   string // empty means root block under the page
	SortKey    string
	Content    string
	Collapsed  bool
	TaskStatus string
	TaskPrio   int
	TaskDue    string
	CreatedAt  int64
	UpdatedAt  int64
}

func newID(prefix string) string {
	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
	}
	return prefix + "-" + id.String()
}

// GetOrCreatePageByTitle returns an existing page or creates one if missing.
// Journal pages use deterministic IDs ("page-journal-YYYY-MM-DD") so offline devices
// opening the same day converge without colliding on pages.title UNIQUE.
func (s *Store) GetOrCreatePageByTitle(title string, isJournal bool, journalDay string) (Page, error) {
	var p Page
	var isJ, isFav int
	var deletedAt int64
	err := s.db.QueryRow(`
		SELECT id, title, is_journal, COALESCE(journal_day, ''), is_favorite, last_viewed, created_at, updated_at, deleted_at
		FROM pages WHERE title = ?
	`, title).Scan(&p.ID, &p.Title, &isJ, &p.JournalDay, &isFav, &p.LastViewed, &p.CreatedAt, &p.UpdatedAt, &deletedAt)
	if err == nil {
		p.IsJournal = isJ != 0
		p.IsFavorite = isFav != 0
		if deletedAt == 0 {
			return p, nil
		}
		// Resurrect soft-deleted page cleanly.
		now := time.Now().UnixMilli()
		hlc := s.NextHLC()
		tx, txErr := s.db.Begin()
		if txErr != nil {
			return Page{}, txErr
		}
		defer tx.Rollback()
		if _, txErr = tx.Exec(`UPDATE pages SET deleted_at = 0, updated_at = ?, sync_hlc = ? WHERE id = ?`, now, hlc, p.ID); txErr != nil {
			return Page{}, txErr
		}
		if txErr = s.enqueueOutboxTx(tx, hlc, "pages", p.ID, "upsert", "", map[string]any{
			"title":       p.Title,
			"is_journal":  p.IsJournal,
			"journal_day": p.JournalDay,
			"is_favorite": p.IsFavorite,
			"created_at":  p.CreatedAt,
			"updated_at":  now,
			"deleted_at":  int64(0),
		}, now); txErr != nil {
			return Page{}, txErr
		}
		if txErr = tx.Commit(); txErr != nil {
			return Page{}, txErr
		}
		p.UpdatedAt = now
		return p, nil
	}
	if err != sql.ErrNoRows {
		return Page{}, err
	}

	now := time.Now().UnixMilli()
	hlc := s.NextHLC()
	jInt := 0
	var jDay any
	id := newID("page")
	if isJournal {
		jInt = 1
		if journalDay == "" {
			journalDay = title
		}
		jDay = journalDay
		id = JournalPageID(journalDay)
	}

	tx, err := s.db.Begin()
	if err != nil {
		return Page{}, err
	}
	defer tx.Rollback()

	_, err = tx.Exec(`
		INSERT INTO pages (id, title, is_journal, journal_day, is_favorite, last_viewed, created_at, updated_at, deleted_at, sync_hlc)
		VALUES (?, ?, ?, ?, 0, ?, ?, ?, 0, ?)
	`, id, title, jInt, jDay, now, now, now, hlc)
	if err != nil {
		return Page{}, err
	}
	if err := s.enqueueOutboxTx(tx, hlc, "pages", id, "upsert", "", map[string]any{
		"title":       title,
		"is_journal":  isJournal,
		"journal_day": journalDay,
		"is_favorite": false,
		"created_at":  now,
		"updated_at":  now,
		"deleted_at":  int64(0),
	}, now); err != nil {
		return Page{}, err
	}
	if err := tx.Commit(); err != nil {
		return Page{}, err
	}
	return Page{
		ID:         id,
		Title:      title,
		IsJournal:  isJournal,
		JournalDay: journalDay,
		LastViewed: now,
		CreatedAt:  now,
		UpdatedAt:  now,
	}, nil
}

// ListBlocksByPage returns all active (non-deleted) blocks belonging to pageID sorted by sort_key ascending.
func (s *Store) ListBlocksByPage(pageID string) ([]Block, error) {
	rows, err := s.db.Query(`
		SELECT id, page_id, COALESCE(parent_id, ''), sort_key, content, collapsed,
		       COALESCE(task_status, ''), COALESCE(task_prio, 0), COALESCE(task_due, ''),
		       created_at, updated_at
		FROM blocks
		WHERE page_id = ? AND deleted_at = 0
		ORDER BY sort_key ASC, created_at ASC
	`, pageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Block
	for rows.Next() {
		var b Block
		var collapsed int
		if err := rows.Scan(
			&b.ID, &b.PageID, &b.ParentID, &b.SortKey, &b.Content, &collapsed,
			&b.TaskStatus, &b.TaskPrio, &b.TaskDue, &b.CreatedAt, &b.UpdatedAt,
		); err != nil {
			return nil, err
		}
		b.Collapsed = collapsed != 0
		out = append(out, b)
	}
	return out, rows.Err()
}

// InsertBlock persists a new block and indexes its content in blocks_fts.
func (s *Store) InsertBlock(b Block) (Block, error) {
	nowTime := time.Now()
	now := nowTime.UnixMilli()
	if b.ID == "" {
		b.ID = newID("blk")
	}
	if b.SortKey == "" {
		b.SortKey = KeyBetween("", "")
	}
	if b.CreatedAt == 0 {
		b.CreatedAt = now
	}
	b.UpdatedAt = now

	taskStatus, taskPrio, taskDue := taskColumnValues(b.Content, nowTime)
	if s, ok := taskStatus.(string); ok {
		b.TaskStatus = s
	}
	if p, ok := taskPrio.(int); ok {
		b.TaskPrio = p
	}
	if d, ok := taskDue.(string); ok {
		b.TaskDue = d
	}

	tx, err := s.db.Begin()
	if err != nil {
		return Block{}, err
	}
	defer tx.Rollback()

	var parentVal any
	if b.ParentID != "" {
		parentVal = b.ParentID
	}
	collapsedInt := 0
	if b.Collapsed {
		collapsedInt = 1
	}

	hlc := s.NextHLC()
	if _, err := tx.Exec(`
		INSERT INTO blocks (id, page_id, parent_id, sort_key, content, collapsed, task_status, task_prio, task_due,
		                    created_at, updated_at, deleted_at, content_hlc, pos_hlc, collapsed_hlc, deleted_hlc)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?)
	`, b.ID, b.PageID, parentVal, b.SortKey, b.Content, collapsedInt, taskStatus, taskPrio, taskDue,
		b.CreatedAt, b.UpdatedAt, hlc, hlc, hlc, hlc); err != nil {
		return Block{}, fmt.Errorf("insert block: %w", err)
	}

	if _, err := tx.Exec(`
		INSERT INTO blocks_fts (block_id, page_id, content) VALUES (?, ?, ?)
	`, b.ID, b.PageID, b.Content); err != nil {
		return Block{}, fmt.Errorf("insert blocks_fts: %w", err)
	}

	if err := s.syncBlockLinksTx(tx, b.ID, b.PageID, b.Content, now); err != nil {
		return Block{}, err
	}

	if _, err := tx.Exec(`UPDATE pages SET updated_at = ? WHERE id = ?`, now, b.PageID); err != nil {
		return Block{}, fmt.Errorf("touch page: %w", err)
	}

	if err := s.enqueueOutboxTx(tx, hlc, "blocks", b.ID, "upsert", "", map[string]any{
		"page_id":    b.PageID,
		"parent_id":  b.ParentID,
		"sort_key":   b.SortKey,
		"content":    b.Content,
		"collapsed":  b.Collapsed,
		"created_at": b.CreatedAt,
		"updated_at": b.UpdatedAt,
		"deleted_at": int64(0),
	}, now); err != nil {
		return Block{}, err
	}

	if err := tx.Commit(); err != nil {
		return Block{}, err
	}
	return b, nil
}

// UpdateBlockContent updates a block's text, task columns, links, and FTS5 entry.
func (s *Store) UpdateBlockContent(blockID, content string) error {
	nowTime := time.Now()
	now := nowTime.UnixMilli()
	hlc := s.NextHLC()
	taskStatus, taskPrio, taskDue := taskColumnValues(content, nowTime)

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var pageID, baseHLC string
	if err := tx.QueryRow(`SELECT page_id, COALESCE(content_hlc, '') FROM blocks WHERE id = ?`, blockID).Scan(&pageID, &baseHLC); err != nil {
		return fmt.Errorf("find block %q: %w", blockID, err)
	}
	if _, err := tx.Exec(
		`UPDATE blocks SET content = ?, task_status = ?, task_prio = ?, task_due = ?, updated_at = ?, content_hlc = ? WHERE id = ?`,
		content, taskStatus, taskPrio, taskDue, now, hlc, blockID,
	); err != nil {
		return fmt.Errorf("update block content: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM blocks_fts WHERE block_id = ?`, blockID); err != nil {
		return fmt.Errorf("delete old fts: %w", err)
	}
	if _, err := tx.Exec(`INSERT INTO blocks_fts (block_id, page_id, content) VALUES (?, ?, ?)`, blockID, pageID, content); err != nil {
		return fmt.Errorf("insert new fts: %w", err)
	}
	if err := s.syncBlockLinksTx(tx, blockID, pageID, content, now); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE pages SET updated_at = ? WHERE id = ?`, now, pageID); err != nil {
		return fmt.Errorf("touch page: %w", err)
	}
	if err := s.enqueueOutboxTx(tx, hlc, "blocks", blockID, "upsert", baseHLC, map[string]any{
		"page_id":    pageID,
		"content":    content,
		"updated_at": now,
	}, now); err != nil {
		return err
	}
	return tx.Commit()
}

// UpdateBlockCollapsed persists the collapsed toggle of a block.
func (s *Store) UpdateBlockCollapsed(blockID string, collapsed bool) error {
	now := time.Now().UnixMilli()
	hlc := s.NextHLC()
	v := 0
	if collapsed {
		v = 1
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var pageID string
	_ = tx.QueryRow(`SELECT page_id FROM blocks WHERE id = ?`, blockID).Scan(&pageID)
	if _, err := tx.Exec(`UPDATE blocks SET collapsed = ?, updated_at = ?, collapsed_hlc = ? WHERE id = ?`, v, now, hlc, blockID); err != nil {
		return err
	}
	if pageID != "" {
		if err := s.enqueueOutboxTx(tx, hlc, "blocks", blockID, "upsert", "", map[string]any{
			"page_id":    pageID,
			"collapsed":  collapsed,
			"updated_at": now,
		}, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MoveBlock changes a block's parent and fractional sort key in one statement.
func (s *Store) MoveBlock(blockID, newParentID, newSortKey string) error {
	now := time.Now().UnixMilli()
	hlc := s.NextHLC()
	var parentVal any
	if newParentID != "" {
		parentVal = newParentID
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var pageID string
	_ = tx.QueryRow(`SELECT page_id FROM blocks WHERE id = ?`, blockID).Scan(&pageID)
	if _, err := tx.Exec(
		`UPDATE blocks SET parent_id = ?, sort_key = ?, updated_at = ?, pos_hlc = ? WHERE id = ?`,
		parentVal, newSortKey, now, hlc, blockID,
	); err != nil {
		return err
	}
	if pageID != "" {
		if err := s.enqueueOutboxTx(tx, hlc, "blocks", blockID, "upsert", "", map[string]any{
			"page_id":    pageID,
			"parent_id":  newParentID,
			"sort_key":   newSortKey,
			"updated_at": now,
		}, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteBlock soft-deletes a block (and its subtree), cleans up FTS5 and links, and queues sync tombstones.
func (s *Store) DeleteBlock(blockID string) error {
	now := time.Now().UnixMilli()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Collect blockID and all active descendants so FTS5, links, and tombstones stay consistent.
	rows, err := tx.Query(`
		WITH RECURSIVE sub(id, page_id) AS (
			SELECT id, page_id FROM blocks WHERE id = ? AND deleted_at = 0
			UNION ALL
			SELECT b.id, b.page_id FROM blocks b JOIN sub s ON b.parent_id = s.id WHERE b.deleted_at = 0
		)
		SELECT id, page_id FROM sub
	`, blockID)
	if err != nil {
		return fmt.Errorf("collect subtree: %w", err)
	}
	type deadBlock struct{ id, pageID string }
	var dead []deadBlock
	for rows.Next() {
		var d deadBlock
		if err := rows.Scan(&d.id, &d.pageID); err != nil {
			rows.Close()
			return err
		}
		dead = append(dead, d)
	}
	rows.Close()

	for _, d := range dead {
		hlc := s.NextHLC()
		if _, err := tx.Exec(`DELETE FROM blocks_fts WHERE block_id = ?`, d.id); err != nil {
			return fmt.Errorf("delete fts %q: %w", d.id, err)
		}
		if _, err := tx.Exec(`DELETE FROM links WHERE source_block_id = ?`, d.id); err != nil {
			return fmt.Errorf("delete links %q: %w", d.id, err)
		}
		if _, err := tx.Exec(
			`UPDATE blocks SET deleted_at = ?, deleted_hlc = ?, updated_at = ? WHERE id = ?`,
			now, hlc, now, d.id,
		); err != nil {
			return fmt.Errorf("soft-delete block %q: %w", d.id, err)
		}
		if err := s.enqueueOutboxTx(tx, hlc, "blocks", d.id, "delete", "", map[string]any{
			"page_id":    d.pageID,
			"deleted_at": now,
		}, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ReplacePageBlocks atomically replaces all active blocks of pageID with the provided snapshot
// (ordered parents before children), syncing blocks_fts, outgoing links, and sync_outbox tombstones/upserts.
// Used by outline Undo/Redo so deleted blocks, subtrees, and IDs are restored intact and sync cleanly.
func (s *Store) ReplacePageBlocks(pageID string, blocks []Block) error {
	nowTime := time.Now()
	now := nowTime.UnixMilli()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`PRAGMA defer_foreign_keys = ON;`); err != nil {
		return err
	}

	// Track existing active blocks so any removed by the snapshot become syncable tombstones.
	existingRows, err := tx.Query(`SELECT id FROM blocks WHERE page_id = ? AND deleted_at = 0`, pageID)
	if err != nil {
		return err
	}
	existingIDs := map[string]bool{}
	for existingRows.Next() {
		var id string
		if err := existingRows.Scan(&id); err != nil {
			existingRows.Close()
			return err
		}
		existingIDs[id] = true
	}
	existingRows.Close()

	if _, err := tx.Exec(`DELETE FROM blocks_fts WHERE page_id = ?`, pageID); err != nil {
		return fmt.Errorf("clear blocks_fts: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM links WHERE source_page_id = ? AND source_block_id IS NOT NULL`, pageID); err != nil {
		return fmt.Errorf("clear block links: %w", err)
	}

	keepIDs := make(map[string]bool, len(blocks))
	for _, b := range blocks {
		if b.ID == "" {
			b.ID = newID("blk")
		}
		keepIDs[b.ID] = true
		if b.PageID == "" {
			b.PageID = pageID
		}
		if b.CreatedAt == 0 {
			b.CreatedAt = now
		}
		b.UpdatedAt = now
		hlc := s.NextHLC()

		var baseContentHLC string
		_ = tx.QueryRow(`SELECT COALESCE(content_hlc, '') FROM blocks WHERE id = ?`, b.ID).Scan(&baseContentHLC)

		taskStatus, taskPrio, taskDue := taskColumnValues(b.Content, nowTime)
		var parentVal any
		if b.ParentID != "" {
			parentVal = b.ParentID
		}
		collapsedInt := 0
		if b.Collapsed {
			collapsedInt = 1
		}

		if _, err := tx.Exec(`
			INSERT INTO blocks (id, page_id, parent_id, sort_key, content, collapsed, task_status, task_prio, task_due,
			                    created_at, updated_at, deleted_at, content_hlc, pos_hlc, collapsed_hlc, deleted_hlc)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				page_id = excluded.page_id,
				parent_id = excluded.parent_id,
				sort_key = excluded.sort_key,
				content = excluded.content,
				collapsed = excluded.collapsed,
				task_status = excluded.task_status,
				task_prio = excluded.task_prio,
				task_due = excluded.task_due,
				updated_at = excluded.updated_at,
				deleted_at = 0,
				content_hlc = excluded.content_hlc,
				pos_hlc = excluded.pos_hlc,
				collapsed_hlc = excluded.collapsed_hlc,
				deleted_hlc = excluded.deleted_hlc
		`, b.ID, b.PageID, parentVal, b.SortKey, b.Content, collapsedInt, taskStatus, taskPrio, taskDue,
			b.CreatedAt, b.UpdatedAt, hlc, hlc, hlc, hlc); err != nil {
			return fmt.Errorf("restore block %q: %w", b.ID, err)
		}
		if _, err := tx.Exec(`
			INSERT INTO blocks_fts (block_id, page_id, content) VALUES (?, ?, ?)
		`, b.ID, b.PageID, b.Content); err != nil {
			return fmt.Errorf("restore blocks_fts %q: %w", b.ID, err)
		}
		if err := s.syncBlockLinksTx(tx, b.ID, b.PageID, b.Content, now); err != nil {
			return err
		}
		if err := s.enqueueOutboxTx(tx, hlc, "blocks", b.ID, "upsert", baseContentHLC, map[string]any{
			"page_id":    b.PageID,
			"parent_id":  b.ParentID,
			"sort_key":   b.SortKey,
			"content":    b.Content,
			"collapsed":  b.Collapsed,
			"created_at": b.CreatedAt,
			"updated_at": b.UpdatedAt,
			"deleted_at": int64(0),
		}, now); err != nil {
			return err
		}
	}

	// Soft-delete any previously active blocks not present in the restored snapshot.
	for oldID := range existingIDs {
		if keepIDs[oldID] {
			continue
		}
		hlc := s.NextHLC()
		if _, err := tx.Exec(`UPDATE blocks SET deleted_at = ?, deleted_hlc = ?, updated_at = ? WHERE id = ?`, now, hlc, now, oldID); err != nil {
			return fmt.Errorf("tombstone removed block %q: %w", oldID, err)
		}
		if err := s.enqueueOutboxTx(tx, hlc, "blocks", oldID, "delete", "", map[string]any{
			"page_id":    pageID,
			"deleted_at": now,
		}, now); err != nil {
			return err
		}
	}

	if _, err := tx.Exec(`UPDATE pages SET updated_at = ? WHERE id = ?`, now, pageID); err != nil {
		return fmt.Errorf("touch page: %w", err)
	}
	return tx.Commit()
}

// SearchBlocks queries blocks_fts via trigram match (or LIKE fallback for <3-char queries).
func (s *Store) SearchBlocks(query string, limit int) ([]Block, error) {
	if limit <= 0 {
		limit = 20
	}
	var rows *sql.Rows
	var err error
	if len([]rune(query)) >= 3 {
		rows, err = s.db.Query(`
			SELECT b.id, b.page_id, COALESCE(b.parent_id, ''), b.sort_key, b.content, b.collapsed,
			       COALESCE(b.task_status, ''), COALESCE(b.task_prio, 0), COALESCE(b.task_due, ''),
			       b.created_at, b.updated_at
			FROM blocks_fts f
			JOIN blocks b ON b.id = f.block_id
			WHERE blocks_fts MATCH ? AND b.deleted_at = 0
			ORDER BY b.updated_at DESC
			LIMIT ?
		`, `"`+query+`"`, limit)
	} else {
		rows, err = s.db.Query(`
			SELECT id, page_id, COALESCE(parent_id, ''), sort_key, content, collapsed,
			       COALESCE(task_status, ''), COALESCE(task_prio, 0), COALESCE(task_due, ''),
			       created_at, updated_at
			FROM blocks
			WHERE deleted_at = 0 AND content LIKE ?
			ORDER BY updated_at DESC
			LIMIT ?
		`, "%"+query+"%", limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Block
	for rows.Next() {
		var b Block
		var collapsed int
		if err := rows.Scan(
			&b.ID, &b.PageID, &b.ParentID, &b.SortKey, &b.Content, &collapsed,
			&b.TaskStatus, &b.TaskPrio, &b.TaskDue, &b.CreatedAt, &b.UpdatedAt,
		); err != nil {
			return nil, err
		}
		b.Collapsed = collapsed != 0
		out = append(out, b)
	}
	return out, rows.Err()
}
