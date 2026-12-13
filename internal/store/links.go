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

func syncBlockLinksTx(tx *sql.Tx, blockID, sourcePageID, content string, now int64) error {
	if _, err := tx.Exec(`DELETE FROM links WHERE source_block_id = ?`, blockID); err != nil {
		return fmt.Errorf("clear block links: %w", err)
	}
	targets := parser.ExtractPageLinks(content)
	for _, title := range targets {
		targetID, err := ensurePageTx(tx, title, now)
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

func ensurePageTx(tx *sql.Tx, title string, now int64) (string, error) {
	var id string
	err := tx.QueryRow(`SELECT id FROM pages WHERE title = ?`, title).Scan(&id)
	if err == nil {
		return id, nil
	}
	if err != sql.ErrNoRows {
		return "", fmt.Errorf("lookup target page %q: %w", title, err)
	}
	id = newID("page")
	if _, err := tx.Exec(`
		INSERT INTO pages (id, title, is_journal, is_favorite, last_viewed, created_at, updated_at)
		VALUES (?, ?, 0, 0, ?, ?, ?)
	`, id, title, now, now, now); err != nil {
		return "", fmt.Errorf("create linked page %q: %w", title, err)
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

// SetPageFavorite updates the favorite flag for pageID.
func (s *Store) SetPageFavorite(pageID string, favorite bool) error {
	v := 0
	if favorite {
		v = 1
	}
	_, err := s.db.Exec(`UPDATE pages SET is_favorite = ?, updated_at = ? WHERE id = ?`, v, time.Now().UnixMilli(), pageID)
	return err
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

	rows, err := s.db.Query(`SELECT id, page_id, content FROM blocks`)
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

	now := time.Now().UnixMilli()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, it := range items {
		if err := syncBlockLinksTx(tx, it.id, it.pageID, it.content, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}
