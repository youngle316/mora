package store

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/yanglele/mora/internal/parser"
)

// Backlink represents one incoming reference to a target page, either from a block's
// [[Page]] syntax or from a structured page attribute (ViaAttribute != "").
type Backlink struct {
	LinkID       string
	SourcePageID string
	SourceTitle  string
	IsJournal    bool
	BlockID      string
	BlockContent string
	ViaAttribute string
	UpdatedAt    int64
}

func (s *Store) syncBlockLinksTx(tx *sql.Tx, blockID, sourcePageID, content string, now int64) error {
	if _, err := tx.Exec(`DELETE FROM links WHERE source_block_id = ?`, blockID); err != nil {
		return fmt.Errorf("clear block links: %w", err)
	}
	targets := parser.ExtractPageLinks(content)
	for _, title := range targets {
		targetID, err := s.ensurePageTx(tx, title, now)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`
			INSERT INTO links (id, source_page_id, source_block_id, via_attribute, target_page_id, created_at)
			VALUES (?, ?, ?, NULL, ?, ?)
		`, newID("lnk"), sourcePageID, blockID, targetID, now); err != nil {
			return fmt.Errorf("insert link to %q: %w", title, err)
		}
	}
	return nil
}

func (s *Store) ensurePageTx(tx *sql.Tx, title string, now int64) (string, error) {
	var id string
	var deletedAt int64
	err := tx.QueryRow(`SELECT id, deleted_at FROM pages WHERE title = ?`, title).Scan(&id, &deletedAt)
	if err == nil {
		if deletedAt != 0 {
			hlc := s.NextHLC()
			_, _ = tx.Exec(`UPDATE pages SET deleted_at = 0, updated_at = ?, sync_hlc = ? WHERE id = ?`, now, hlc, id)
		}
		return id, nil
	}
	if err != sql.ErrNoRows {
		return "", fmt.Errorf("lookup target page %q: %w", title, err)
	}
	id = newID("page")
	hlc := s.NextHLC()
	if _, err := tx.Exec(`
		INSERT INTO pages (id, title, is_journal, is_favorite, last_viewed, created_at, updated_at, deleted_at, sync_hlc)
		VALUES (?, ?, 0, 0, ?, ?, ?, 0, ?)
	`, id, title, now, now, now, hlc); err != nil {
		return "", fmt.Errorf("create linked page %q: %w", title, err)
	}
	if err := s.enqueueOutboxTx(tx, hlc, "pages", id, "upsert", "", map[string]any{
		"title":       title,
		"is_journal":  false,
		"is_favorite": false,
		"created_at":  now,
		"updated_at":  now,
		"deleted_at":  int64(0),
	}, now); err != nil {
		return "", err
	}
	return id, nil
}

// ListBacklinks returns all linked references pointing to targetPageID.
func (s *Store) ListBacklinks(targetPageID string) ([]Backlink, error) {
	rows, err := s.db.Query(`
		SELECT l.id,
		       l.source_page_id,
		       sp.title,
		       sp.is_journal,
		       COALESCE(l.source_block_id, ''),
		       COALESCE(b.content, ''),
		       COALESCE(l.via_attribute, ''),
		       COALESCE(b.updated_at, sp.updated_at)
		FROM links l
		JOIN pages sp ON sp.id = l.source_page_id
		LEFT JOIN blocks b ON b.id = l.source_block_id
		WHERE l.target_page_id = ?
		  AND l.source_page_id != ?
		  AND sp.deleted_at = 0
		  AND (b.id IS NULL OR b.deleted_at = 0)
		ORDER BY sp.is_journal DESC, sp.journal_day DESC, COALESCE(b.updated_at, sp.updated_at) DESC
	`, targetPageID, targetPageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Backlink
	for rows.Next() {
		var bl Backlink
		var isJ int
		if err := rows.Scan(
			&bl.LinkID, &bl.SourcePageID, &bl.SourceTitle, &isJ,
			&bl.BlockID, &bl.BlockContent, &bl.ViaAttribute, &bl.UpdatedAt,
		); err != nil {
			return nil, err
		}
		bl.IsJournal = isJ != 0
		out = append(out, bl)
	}
	return out, rows.Err()
}

// CountBacklinksByPage returns target_page_id -> count of incoming links from other pages.
func (s *Store) CountBacklinksByPage() (map[string]int, error) {
	rows, err := s.db.Query(`
		SELECT target_page_id, COUNT(*)
		FROM links
		WHERE source_page_id != target_page_id
		GROUP BY target_page_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	counts := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		counts[id] = n
	}
	return counts, rows.Err()
}

// SetPageFavorite updates the favorite flag for pageID and enqueues a sync op.
func (s *Store) SetPageFavorite(pageID string, favorite bool) error {
	now := time.Now().UnixMilli()
	hlc := s.NextHLC()
	v := 0
	if favorite {
		v = 1
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var title, jDay string
	var isJ int
	var createdAt int64
	if err := tx.QueryRow(`SELECT title, is_journal, COALESCE(journal_day, ''), created_at FROM pages WHERE id = ?`, pageID).
		Scan(&title, &isJ, &jDay, &createdAt); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE pages SET is_favorite = ?, updated_at = ?, sync_hlc = ? WHERE id = ?`, v, now, hlc, pageID); err != nil {
		return err
	}
	if err := s.enqueueOutboxTx(tx, hlc, "pages", pageID, "upsert", "", map[string]any{
		"title":       title,
		"is_journal":  isJ != 0,
		"journal_day": jDay,
		"is_favorite": favorite,
		"created_at":  createdAt,
		"updated_at":  now,
		"deleted_at":  int64(0),
	}, now); err != nil {
		return err
	}
	return tx.Commit()
}

// TouchPageViewed records the latest view timestamp for RECENT ordering.
func (s *Store) TouchPageViewed(pageID string) error {
	_, err := s.db.Exec(`UPDATE pages SET last_viewed = ? WHERE id = ?`, time.Now().UnixMilli(), pageID)
	return err
}

// backfillLinksIfEmpty indexes [[Page]] links for any existing blocks when upgrading
// from a pre-Phase-2 database that has blocks but no links rows yet.
func (s *Store) backfillLinksIfEmpty() error {
	var linkCount, blockCount int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM links`).Scan(&linkCount); err != nil {
		return err
	}
	if linkCount > 0 {
		return nil
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM blocks`).Scan(&blockCount); err != nil {
		return err
	}
	if blockCount == 0 {
		return nil
	}

	rows, err := s.db.Query(`SELECT id, page_id, content FROM blocks WHERE deleted_at = 0`)
	if err != nil {
		return err
	}
	type item struct{ id, pageID, content string }
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.pageID, &it.content); err != nil {
			rows.Close()
			return err
		}
		items = append(items, it)
	}
	rows.Close()

	prevSuppress := s.suppressOutbox
	s.suppressOutbox = true
	defer func() { s.suppressOutbox = prevSuppress }()

	now := time.Now().UnixMilli()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, it := range items {
		if err := s.syncBlockLinksTx(tx, it.id, it.pageID, it.content, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}
