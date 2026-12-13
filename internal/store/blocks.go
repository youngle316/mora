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
func (s *Store) GetOrCreatePageByTitle(title string, isJournal bool, journalDay string) (Page, error) {
	var p Page
	var isJ, isFav int
	err := s.db.QueryRow(`
		SELECT id, title, is_journal, COALESCE(journal_day, ''), is_favorite, last_viewed, created_at, updated_at
		FROM pages WHERE title = ?
	`, title).Scan(&p.ID, &p.Title, &isJ, &p.JournalDay, &isFav, &p.LastViewed, &p.CreatedAt, &p.UpdatedAt)
	if err == nil {
		p.IsJournal = isJ != 0
		p.IsFavorite = isFav != 0
		return p, nil
	}
	if err != sql.ErrNoRows {
		return Page{}, err
	}

	now := time.Now().UnixMilli()
	id := newID("page")
	jInt := 0
	var jDay any
	if isJournal {
		jInt = 1
		if journalDay == "" {
			journalDay = title
		}
		jDay = journalDay
	}
	_, err = s.db.Exec(`
		INSERT INTO pages (id, title, is_journal, journal_day, is_favorite, last_viewed, created_at, updated_at)
		VALUES (?, ?, ?, ?, 0, ?, ?, ?)
	`, id, title, jInt, jDay, now, now, now)
	if err != nil {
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

// ListBlocksByPage returns all blocks belonging to pageID sorted by sort_key ascending.
func (s *Store) ListBlocksByPage(pageID string) ([]Block, error) {
	rows, err := s.db.Query(`
		SELECT id, page_id, COALESCE(parent_id, ''), sort_key, content, collapsed,
		       COALESCE(task_status, ''), COALESCE(task_prio, 0), COALESCE(task_due, ''),
		       created_at, updated_at
		FROM blocks
		WHERE page_id = ?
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

	if _, err := tx.Exec(`
		INSERT INTO blocks (id, page_id, parent_id, sort_key, content, collapsed, task_status, task_prio, task_due, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, b.ID, b.PageID, parentVal, b.SortKey, b.Content, collapsedInt, taskStatus, taskPrio, taskDue, b.CreatedAt, b.UpdatedAt); err != nil {
		return Block{}, fmt.Errorf("insert block: %w", err)
	}

	if _, err := tx.Exec(`
		INSERT INTO blocks_fts (block_id, page_id, content) VALUES (?, ?, ?)
	`, b.ID, b.PageID, b.Content); err != nil {
		return Block{}, fmt.Errorf("insert blocks_fts: %w", err)
	}

	if err := syncBlockLinksTx(tx, b.ID, b.PageID, b.Content, now); err != nil {
		return Block{}, err
	}

	if _, err := tx.Exec(`UPDATE pages SET updated_at = ? WHERE id = ?`, now, b.PageID); err != nil {
		return Block{}, fmt.Errorf("touch page: %w", err)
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
	taskStatus, taskPrio, taskDue := taskColumnValues(content, nowTime)

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var pageID string
	if err := tx.QueryRow(`SELECT page_id FROM blocks WHERE id = ?`, blockID).Scan(&pageID); err != nil {
		return fmt.Errorf("find block %q: %w", blockID, err)
	}
	if _, err := tx.Exec(
		`UPDATE blocks SET content = ?, task_status = ?, task_prio = ?, task_due = ?, updated_at = ? WHERE id = ?`,
		content, taskStatus, taskPrio, taskDue, now, blockID,
	); err != nil {
		return fmt.Errorf("update block content: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM blocks_fts WHERE block_id = ?`, blockID); err != nil {
		return fmt.Errorf("delete old fts: %w", err)
	}
	if _, err := tx.Exec(`INSERT INTO blocks_fts (block_id, page_id, content) VALUES (?, ?, ?)`, blockID, pageID, content); err != nil {
		return fmt.Errorf("insert new fts: %w", err)
	}
	if err := syncBlockLinksTx(tx, blockID, pageID, content, now); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE pages SET updated_at = ? WHERE id = ?`, now, pageID); err != nil {
		return fmt.Errorf("touch page: %w", err)
	}
	return tx.Commit()
}

// UpdateBlockCollapsed persists the collapsed toggle of a block.
func (s *Store) UpdateBlockCollapsed(blockID string, collapsed bool) error {
	v := 0
	if collapsed {
		v = 1
	}
	_, err := s.db.Exec(`UPDATE blocks SET collapsed = ?, updated_at = ? WHERE id = ?`, v, time.Now().UnixMilli(), blockID)
	return err
}

// MoveBlock changes a block's parent and fractional sort key in one statement.
func (s *Store) MoveBlock(blockID, newParentID, newSortKey string) error {
	var parentVal any
	if newParentID != "" {
		parentVal = newParentID
	}
	_, err := s.db.Exec(
		`UPDATE blocks SET parent_id = ?, sort_key = ?, updated_at = ? WHERE id = ?`,
		parentVal, newSortKey, time.Now().UnixMilli(), blockID,
	)
	return err
}

// DeleteBlock removes a block (cascading to its subtree) and cleans up FTS5 entries.
func (s *Store) DeleteBlock(blockID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Collect blockID and all descendants so FTS5 stays consistent.
	rows, err := tx.Query(`
		WITH RECURSIVE sub(id) AS (
			SELECT id FROM blocks WHERE id = ?
			UNION ALL
			SELECT b.id FROM blocks b JOIN sub s ON b.parent_id = s.id
		)
		SELECT id FROM sub
	`, blockID)
	if err != nil {
		return fmt.Errorf("collect subtree: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()

	for _, id := range ids {
		if _, err := tx.Exec(`DELETE FROM blocks_fts WHERE block_id = ?`, id); err != nil {
			return fmt.Errorf("delete fts %q: %w", id, err)
		}
	}
	if _, err := tx.Exec(`DELETE FROM blocks WHERE id = ?`, blockID); err != nil {
		return fmt.Errorf("delete block %q: %w", blockID, err)
	}
	return tx.Commit()
}

// ReplacePageBlocks atomically replaces all blocks of pageID with the provided snapshot
// (ordered parents before children), syncing blocks_fts and outgoing block links.
// Used by outline Undo/Redo so deleted blocks, subtrees, and IDs are restored intact.
func (s *Store) ReplacePageBlocks(pageID string, blocks []Block) error {
	nowTime := time.Now()
	now := nowTime.UnixMilli()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM blocks_fts WHERE page_id = ?`, pageID); err != nil {
		return fmt.Errorf("clear blocks_fts: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM links WHERE source_page_id = ? AND source_block_id IS NOT NULL`, pageID); err != nil {
		return fmt.Errorf("clear block links: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM blocks WHERE page_id = ?`, pageID); err != nil {
		return fmt.Errorf("clear page blocks: %w", err)
	}

	for _, b := range blocks {
		if b.ID == "" {
			b.ID = newID("blk")
		}
		if b.PageID == "" {
			b.PageID = pageID
		}
		if b.CreatedAt == 0 {
			b.CreatedAt = now
		}
		b.UpdatedAt = now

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
			INSERT INTO blocks (id, page_id, parent_id, sort_key, content, collapsed, task_status, task_prio, task_due, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, b.ID, b.PageID, parentVal, b.SortKey, b.Content, collapsedInt, taskStatus, taskPrio, taskDue, b.CreatedAt, b.UpdatedAt); err != nil {
			return fmt.Errorf("restore block %q: %w", b.ID, err)
		}
		if _, err := tx.Exec(`
			INSERT INTO blocks_fts (block_id, page_id, content) VALUES (?, ?, ?)
		`, b.ID, b.PageID, b.Content); err != nil {
			return fmt.Errorf("restore blocks_fts %q: %w", b.ID, err)
		}
		if err := syncBlockLinksTx(tx, b.ID, b.PageID, b.Content, now); err != nil {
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
			WHERE blocks_fts MATCH ?
			ORDER BY b.updated_at DESC
			LIMIT ?
		`, `"`+query+`"`, limit)
	} else {
		rows, err = s.db.Query(`
			SELECT id, page_id, COALESCE(parent_id, ''), sort_key, content, collapsed,
			       COALESCE(task_status, ''), COALESCE(task_prio, 0), COALESCE(task_due, ''),
			       created_at, updated_at
			FROM blocks
			WHERE content LIKE ?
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
