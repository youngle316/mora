package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/yanglele/mora/internal/parser"
)

// PageAttribute represents one structured metadata row attached to a page.
type PageAttribute struct {
	ID        string
	PageID    string
	Key       string
	Type      string // text | select | date | url | page_ref
	Value     string
	SortOrder int
	UpdatedAt int64
}

// ListPageAttributes returns all active structured attributes on pageID ordered by sort_order.
func (s *Store) ListPageAttributes(pageID string) ([]PageAttribute, error) {
	rows, err := s.db.Query(`
		SELECT id, page_id, attr_key, attr_type, attr_value, sort_order, updated_at
		FROM page_attributes
		WHERE page_id = ? AND deleted_at = 0
		ORDER BY sort_order ASC, attr_key ASC
	`, pageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []PageAttribute
	for rows.Next() {
		var a PageAttribute
		if err := rows.Scan(&a.ID, &a.PageID, &a.Key, &a.Type, &a.Value, &a.SortOrder, &a.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// UpsertPageAttribute inserts or updates a page attribute and syncs any page links
// into the unified links table with via_attribute = attr.Key.
func (s *Store) UpsertPageAttribute(a PageAttribute) (PageAttribute, error) {
	a.Key = strings.TrimSpace(a.Key)
	a.Value = strings.TrimSpace(a.Value)
	if a.Key == "" {
		return PageAttribute{}, fmt.Errorf("attribute key cannot be empty")
	}
	if a.Type == "" {
		a.Type = "text"
	}
	now := time.Now().UnixMilli()
	hlc := s.NextHLC()
	a.UpdatedAt = now

	tx, err := s.db.Begin()
	if err != nil {
		return PageAttribute{}, err
	}
	defer tx.Rollback()

	if a.ID == "" {
		a.ID = newID("attr")
		var maxOrder int
		_ = tx.QueryRow(`SELECT COALESCE(MAX(sort_order), -1) FROM page_attributes WHERE page_id = ? AND deleted_at = 0`, a.PageID).Scan(&maxOrder)
		a.SortOrder = maxOrder + 1
		if _, err := tx.Exec(`
			INSERT INTO page_attributes (id, page_id, attr_key, attr_type, attr_value, sort_order, updated_at, deleted_at, sync_hlc)
			VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?)
		`, a.ID, a.PageID, a.Key, a.Type, a.Value, a.SortOrder, now, hlc); err != nil {
			return PageAttribute{}, fmt.Errorf("insert attribute: %w", err)
		}
	} else {
		// Read old key so we can clean up stale attribute links if key changed.
		var oldKey string
		_ = tx.QueryRow(`SELECT attr_key FROM page_attributes WHERE id = ?`, a.ID).Scan(&oldKey)
		if oldKey != "" && oldKey != a.Key {
			_, _ = tx.Exec(`DELETE FROM links WHERE source_page_id = ? AND source_block_id IS NULL AND via_attribute = ?`, a.PageID, oldKey)
		}
		if _, err := tx.Exec(`
			UPDATE page_attributes SET attr_key = ?, attr_type = ?, attr_value = ?, updated_at = ?, deleted_at = 0, sync_hlc = ?
			WHERE id = ?
		`, a.Key, a.Type, a.Value, now, hlc, a.ID); err != nil {
			return PageAttribute{}, fmt.Errorf("update attribute: %w", err)
		}
	}

	if err := s.syncAttributeLinksTx(tx, a.PageID, a.Key, a.Type, a.Value, now); err != nil {
		return PageAttribute{}, err
	}
	if _, err := tx.Exec(`UPDATE pages SET updated_at = ? WHERE id = ?`, now, a.PageID); err != nil {
		return PageAttribute{}, err
	}
	if err := s.enqueueOutboxTx(tx, hlc, "page_attributes", a.ID, "upsert", "", map[string]any{
		"page_id":    a.PageID,
		"attr_key":   a.Key,
		"attr_type":  a.Type,
		"attr_value": a.Value,
		"sort_order": a.SortOrder,
		"updated_at": now,
		"deleted_at": int64(0),
	}, now); err != nil {
		return PageAttribute{}, err
	}
	if err := tx.Commit(); err != nil {
		return PageAttribute{}, err
	}
	return a, nil
}

// DeletePageAttribute soft-deletes an attribute row and cleans up any links emitted via that key.
func (s *Store) DeletePageAttribute(attrID string) error {
	now := time.Now().UnixMilli()
	hlc := s.NextHLC()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var pageID, key string
	if err := tx.QueryRow(`SELECT page_id, attr_key FROM page_attributes WHERE id = ? AND deleted_at = 0`, attrID).Scan(&pageID, &key); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return err
	}
	if _, err := tx.Exec(`UPDATE page_attributes SET deleted_at = ?, updated_at = ?, sync_hlc = ? WHERE id = ?`, now, now, hlc, attrID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM links WHERE source_page_id = ? AND source_block_id IS NULL AND via_attribute = ?`, pageID, key); err != nil {
		return err
	}
	if err := s.enqueueOutboxTx(tx, hlc, "page_attributes", attrID, "delete", "", map[string]any{
		"page_id":    pageID,
		"attr_key":   key,
		"deleted_at": now,
	}, now); err != nil {
		return err
	}
	return tx.Commit()
}

// FindPageByAttributeURL finds the most recently updated active page that has a URL attribute
// matching any of the candidate URLs (case-insensitive key "url").
func (s *Store) FindPageByAttributeURL(candidates ...string) (Page, bool, error) {
	seen := map[string]bool{}
	var urls []string
	for _, raw := range candidates {
		u := strings.TrimSpace(raw)
		if u == "" {
			continue
		}
		for _, v := range []string{u, strings.TrimRight(u, "/"), strings.TrimRight(u, "/") + "/"} {
			if v != "" && !seen[v] {
				seen[v] = true
				urls = append(urls, v)
			}
		}
	}
	if len(urls) == 0 {
		return Page{}, false, nil
	}

	placeholders := strings.TrimRight(strings.Repeat("?,", len(urls)), ",")
	args := make([]any, len(urls))
	for i, u := range urls {
		args[i] = u
	}

	var p Page
	var isJ, isFav int
	err := s.db.QueryRow(`
		SELECT p.id, p.title, p.is_journal, COALESCE(p.journal_day, ''), p.is_favorite, p.last_viewed, p.created_at, p.updated_at
		FROM page_attributes a
		JOIN pages p ON p.id = a.page_id
		WHERE a.deleted_at = 0 AND p.deleted_at = 0
		  AND LOWER(a.attr_key) = 'url'
		  AND a.attr_value IN (`+placeholders+`)
		ORDER BY p.updated_at DESC
		LIMIT 1
	`, args...).Scan(&p.ID, &p.Title, &isJ, &p.JournalDay, &isFav, &p.LastViewed, &p.CreatedAt, &p.UpdatedAt)
	if err == sql.ErrNoRows {
		return Page{}, false, nil
	}
	if err != nil {
		return Page{}, false, err
	}
	p.IsJournal = isJ != 0
	p.IsFavorite = isFav != 0
	return p, true, nil
}

// AttributeKeyUsage returns how many times each attribute key is used across active attributes.
func (s *Store) AttributeKeyUsage() (map[string]int, error) {
	rows, err := s.db.Query(`SELECT attr_key, COUNT(*) FROM page_attributes WHERE deleted_at = 0 GROUP BY attr_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	usage := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		usage[k] = n
	}
	return usage, rows.Err()
}

func (s *Store) syncAttributeLinksTx(tx *sql.Tx, pageID, attrKey, attrType, attrValue string, now int64) error {
	if _, err := tx.Exec(`
		DELETE FROM links
		WHERE source_page_id = ? AND source_block_id IS NULL AND via_attribute = ?
	`, pageID, attrKey); err != nil {
		return fmt.Errorf("clear attribute links: %w", err)
	}

	targets := parser.ExtractPageLinks(attrValue)
	// For explicit page_ref attributes, allow plain comma-separated page names too.
	if len(targets) == 0 && attrType == "page_ref" && strings.TrimSpace(attrValue) != "" {
		for _, part := range strings.Split(attrValue, ",") {
			t := strings.TrimSpace(part)
			if t != "" {
				targets = append(targets, t)
			}
		}
	}

	for _, title := range targets {
		targetID, err := s.ensurePageTx(tx, title, now)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`
			INSERT INTO links (id, source_page_id, source_block_id, via_attribute, target_page_id, created_at)
			VALUES (?, ?, NULL, ?, ?, ?)
		`, newID("lnk"), pageID, attrKey, targetID, now); err != nil {
			return fmt.Errorf("insert attribute link to %q: %w", title, err)
		}
	}
	return nil
}
