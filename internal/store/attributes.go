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

// ListPageAttributes returns all structured attributes on pageID ordered by sort_order.
func (s *Store) ListPageAttributes(pageID string) ([]PageAttribute, error) {
	rows, err := s.db.Query(`
		SELECT id, page_id, attr_key, attr_type, attr_value, sort_order, updated_at
		FROM page_attributes
		WHERE page_id = ?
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
	a.UpdatedAt = now

	tx, err := s.db.Begin()
	if err != nil {
		return PageAttribute{}, err
	}
	defer tx.Rollback()

	if a.ID == "" {
		a.ID = newID("attr")
		var maxOrder int
		_ = tx.QueryRow(`SELECT COALESCE(MAX(sort_order), -1) FROM page_attributes WHERE page_id = ?`, a.PageID).Scan(&maxOrder)
		a.SortOrder = maxOrder + 1
		if _, err := tx.Exec(`
			INSERT INTO page_attributes (id, page_id, attr_key, attr_type, attr_value, sort_order, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)
		`, a.ID, a.PageID, a.Key, a.Type, a.Value, a.SortOrder, now); err != nil {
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
			UPDATE page_attributes SET attr_key = ?, attr_type = ?, attr_value = ?, updated_at = ?
			WHERE id = ?
		`, a.Key, a.Type, a.Value, now, a.ID); err != nil {
			return PageAttribute{}, fmt.Errorf("update attribute: %w", err)
		}
	}

	if err := syncAttributeLinksTx(tx, a.PageID, a.Key, a.Type, a.Value, now); err != nil {
		return PageAttribute{}, err
	}
	if _, err := tx.Exec(`UPDATE pages SET updated_at = ? WHERE id = ?`, now, a.PageID); err != nil {
		return PageAttribute{}, err
	}
	if err := tx.Commit(); err != nil {
		return PageAttribute{}, err
	}
	return a, nil
}

// DeletePageAttribute removes an attribute row and any links emitted via that attribute key.
func (s *Store) DeletePageAttribute(attrID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var pageID, key string
	if err := tx.QueryRow(`SELECT page_id, attr_key FROM page_attributes WHERE id = ?`, attrID).Scan(&pageID, &key); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return err
	}
	if _, err := tx.Exec(`DELETE FROM page_attributes WHERE id = ?`, attrID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM links WHERE source_page_id = ? AND source_block_id IS NULL AND via_attribute = ?`, pageID, key); err != nil {
		return err
	}
	return tx.Commit()
}

// AttributeKeyUsage returns how many times each attribute key is used across the entire database.
func (s *Store) AttributeKeyUsage() (map[string]int, error) {
	rows, err := s.db.Query(`SELECT attr_key, COUNT(*) FROM page_attributes GROUP BY attr_key`)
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

func syncAttributeLinksTx(tx *sql.Tx, pageID, attrKey, attrType, attrValue string, now int64) error {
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
		targetID, err := ensurePageTx(tx, title, now)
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
