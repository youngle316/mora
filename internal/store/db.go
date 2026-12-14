package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Page represents a journal day or regular wiki page in Mora.
type Page struct {
	ID         string
	Title      string
	IsJournal  bool
	JournalDay string
	IsFavorite bool
	LastViewed int64
	CreatedAt  int64
	UpdatedAt  int64
}

// Store wraps the local pure-Go SQLite database.
type Store struct {
	db             *sql.DB
	path           string
	hlc            *HLCClock
	suppressOutbox bool
}

// DefaultDBPath returns the default mora.db path and creates the parent directory if needed.
func DefaultDBPath() (string, error) {
	dir, err := DefaultDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "mora.db"), nil
}

// Open opens (or creates) the SQLite database at path, configures WAL + FKs, and runs migrations.
func Open(path string) (*Store, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, fmt.Errorf("create db parent dir: %w", err)
		}
	}

	db, err := sql.Open(sqliteDriverName, path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// SQLite handles concurrent writers best with a single connection pool writer.
	db.SetMaxOpenConns(1)

	pragmas := []string{
		`PRAGMA journal_mode = WAL;`,
		`PRAGMA foreign_keys = ON;`,
		`PRAGMA busy_timeout = 5000;`,
		`PRAGMA synchronous = NORMAL;`,
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("exec %q: %w", p, err)
		}
	}

	s := &Store{db: db, path: path}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the underlying SQLite connection.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// Path returns the filesystem path of the database.
func (s *Store) Path() string { return s.path }

const schemaSQL = `
CREATE TABLE IF NOT EXISTS pages (
  id          TEXT PRIMARY KEY,
  title       TEXT NOT NULL UNIQUE,
  is_journal  INTEGER NOT NULL DEFAULT 0,
  journal_day TEXT,
  is_favorite INTEGER NOT NULL DEFAULT 0,
  last_viewed INTEGER NOT NULL DEFAULT 0,
  created_at  INTEGER NOT NULL,
  updated_at  INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS blocks (
  id          TEXT PRIMARY KEY,
  page_id     TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
  parent_id   TEXT REFERENCES blocks(id) ON DELETE CASCADE,
  sort_key    TEXT NOT NULL,
  content     TEXT NOT NULL DEFAULT '',
  collapsed   INTEGER NOT NULL DEFAULT 0,
  task_status TEXT,
  task_prio   INTEGER,
  task_due    TEXT,
  created_at  INTEGER NOT NULL,
  updated_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_blocks_tree ON blocks(page_id, parent_id, sort_key);
CREATE INDEX IF NOT EXISTS idx_blocks_tasks ON blocks(task_status, task_due, task_prio)
  WHERE task_status IS NOT NULL;

CREATE TABLE IF NOT EXISTS page_attributes (
  id          TEXT PRIMARY KEY,
  page_id     TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
  attr_key    TEXT NOT NULL,
  attr_type   TEXT NOT NULL DEFAULT 'text',
  attr_value  TEXT NOT NULL DEFAULT '',
  sort_order  INTEGER NOT NULL DEFAULT 0,
  updated_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_attr_key_usage ON page_attributes(attr_key);

CREATE TABLE IF NOT EXISTS links (
  id              TEXT PRIMARY KEY,
  source_page_id  TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
  source_block_id TEXT REFERENCES blocks(id) ON DELETE CASCADE,
  via_attribute   TEXT,
  target_page_id  TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
  created_at      INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_links_target ON links(target_page_id, source_page_id);

CREATE VIRTUAL TABLE IF NOT EXISTS blocks_fts USING fts5(
  block_id UNINDEXED,
  page_id UNINDEXED,
  content,
  tokenize = 'trigram'
);

CREATE TABLE IF NOT EXISTS app_prefs (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS url_meta (
  url         TEXT PRIMARY KEY,
  title       TEXT NOT NULL DEFAULT '',
  description TEXT NOT NULL DEFAULT '',
  site_name   TEXT NOT NULL DEFAULT '',
  author      TEXT NOT NULL DEFAULT '',
  image_url    TEXT NOT NULL DEFAULT '',
  image_data   BLOB,
  favicon_data BLOB,
  status       TEXT NOT NULL DEFAULT 'ok',
  fetched_at   INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS sync_outbox (
  seq        INTEGER PRIMARY KEY AUTOINCREMENT,
  hlc        TEXT NOT NULL,
  device_id  TEXT NOT NULL,
  table_name TEXT NOT NULL,
  row_id     TEXT NOT NULL,
  op_kind    TEXT NOT NULL,
  base_hlc   TEXT NOT NULL DEFAULT '',
  payload    TEXT NOT NULL,
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS sync_applied_files (
  file_key   TEXT PRIMARY KEY,
  applied_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS sync_page_aliases (
  old_id       TEXT PRIMARY KEY,
  canonical_id TEXT NOT NULL
);
`

func (s *Store) migrate() error {
	if _, err := s.db.Exec(schemaSQL); err != nil {
		return fmt.Errorf("migrate schema: %w", err)
	}
	// Idempotent column migrations for existing databases.
	alterStmts := []string{
		`ALTER TABLE url_meta ADD COLUMN favicon_data BLOB`,
		`ALTER TABLE pages ADD COLUMN deleted_at INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE pages ADD COLUMN sync_hlc TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE blocks ADD COLUMN deleted_at INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE blocks ADD COLUMN content_hlc TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE blocks ADD COLUMN pos_hlc TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE blocks ADD COLUMN collapsed_hlc TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE blocks ADD COLUMN deleted_hlc TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE page_attributes ADD COLUMN deleted_at INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE page_attributes ADD COLUMN sync_hlc TEXT NOT NULL DEFAULT ''`,
	}
	for _, stmt := range alterStmts {
		if _, err := s.db.Exec(stmt); err != nil {
			if !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
				return fmt.Errorf("migrate %q: %w", stmt, err)
			}
		}
	}
	if err := s.initSyncClock(); err != nil {
		return err
	}
	if err := s.normalizeJournalPages(); err != nil {
		return err
	}
	if err := s.ensureInitialPages(); err != nil {
		return err
	}
	return s.backfillLinksIfEmpty()
}

func (s *Store) ensureInitialPages() error {
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM pages`).Scan(&count); err != nil {
		return fmt.Errorf("count pages: %w", err)
	}
	if count > 0 {
		return nil
	}

	// Starter seed pages should not pollute sync_outbox on a freshly installed device.
	prevSuppress := s.suppressOutbox
	s.suppressOutbox = true
	defer func() { s.suppressOutbox = prevSuppress }()

	now := time.Now()
	ts := now.UnixMilli()
	today := now.Format("2006-01-02")
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")

	seedPages := []struct {
		id         string
		title      string
		isJournal  int
		journalDay any
		isFav      int
	}{
		{id: "page-journal-" + today, title: today, isJournal: 1, journalDay: today, isFav: 0},
		{id: "page-journal-" + yesterday, title: yesterday, isJournal: 1, journalDay: yesterday, isFav: 0},
		{id: "page-welcome", title: "Mora 使用指南", isJournal: 0, journalDay: nil, isFav: 1},
		{id: "page-mvp", title: "Mora MVP 架构", isJournal: 0, journalDay: nil, isFav: 1},
	}

	for _, p := range seedPages {
		_, err := s.db.Exec(
			`INSERT OR IGNORE INTO pages (id, title, is_journal, journal_day, is_favorite, last_viewed, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			p.id, p.title, p.isJournal, p.journalDay, p.isFav, ts, ts, ts,
		)
		if err != nil {
			return fmt.Errorf("seed page %q: %w", p.title, err)
		}
	}

	// Seed starter outliner blocks for today's journal and welcome guide.
	journalID := "page-journal-" + today
	k1 := KeyBetween("", "")
	k2 := KeyBetween(k1, "")
	k3 := KeyBetween(k2, "")
	b1, err := s.InsertBlock(Block{
		PageID:  journalID,
		SortKey: k1,
		Content: "欢迎来到 Mora —— 点击任意行即可开始编辑大纲，所有改动自动写入本地 SQLite。",
	})
	if err != nil {
		return err
	}
	if _, err := s.InsertBlock(Block{
		PageID:   journalID,
		ParentID: b1.ID,
		SortKey:  KeyBetween("", ""),
		Content:  "试试快捷键：Enter 拆分/新建块、Tab 缩进、Shift+Tab 反缩进、↑/↓ 跨块移动、点击圆点折叠子块。",
	}); err != nil {
		return err
	}
	if _, err := s.InsertBlock(Block{
		PageID:  journalID,
		SortKey: k2,
		Content: "支持 [[Mora MVP 架构]] 等双链胶囊与 #mvp 标签高亮，点击胶囊可直达页面并查看底部反链区。",
	}); err != nil {
		return err
	}
	if _, err := s.InsertBlock(Block{
		PageID:  journalID,
		SortKey: k3,
		Content: "TODO 试用 [[Mora MVP 架构]] 页面属性与 Tasks 任务视图 p1 " + today,
	}); err != nil {
		return err
	}

	yID := "page-journal-" + yesterday
	if _, err := s.InsertBlock(Block{
		PageID:  yID,
		SortKey: KeyBetween("", ""),
		Content: "确定 [[Mora MVP 架构]]：采用纯 Go 原生 GPU UI（MyGo + Lobe MyGo）与无 CGO SQLite。",
	}); err != nil {
		return err
	}
	if _, err := s.InsertBlock(Block{
		PageID:  yID,
		SortKey: KeyBetween(KeyBetween("", ""), ""),
		Content: "查看 [[Mora 使用指南]] 了解快捷键与双链反查用法。#journal",
	}); err != nil {
		return err
	}

	g1, err := s.InsertBlock(Block{
		PageID:  "page-welcome",
		SortKey: KeyBetween("", ""),
		Content: "Mora 是一个基于 MyGo + Lobe MyGo + SQLite 的纯 Go 原生双链大纲笔记软件。",
	})
	if err != nil {
		return err
	}
	if _, err := s.InsertBlock(Block{
		PageID:   "page-welcome",
		ParentID: g1.ID,
		SortKey:  KeyBetween("", ""),
		Content:  "按 ⌘K 可随时呼出全局搜索浮层；点击右上角 + 创建新页面。",
	}); err != nil {
		return err
	}

	if _, err := s.InsertBlock(Block{
		PageID:  "page-mvp",
		SortKey: KeyBetween("", ""),
		Content: "MVP 闭环已就绪：Journals 日记流 + 双链反链 + 结构化属性 + Tasks + ⌘K 搜索。",
	}); err != nil {
		return err
	}
	if _, err := s.InsertBlock(Block{
		PageID:  "page-mvp",
		SortKey: KeyBetween(KeyBetween("", ""), ""),
		Content: "TODO 整理 Phase 4 进阶计划（右侧栏分屏、Hover Preview、同步） p2 " + now.AddDate(0, 0, 3).Format("2006-01-02"),
	}); err != nil {
		return err
	}

	// Seed structured attributes on Mora MVP 架构 & Mora 使用指南 (with via_attribute link!)
	seedAttrs := []PageAttribute{
		{PageID: "page-mvp", Key: "Type", Type: "select", Value: "Architecture"},
		{PageID: "page-mvp", Key: "Status", Type: "select", Value: "Active"},
		{PageID: "page-mvp", Key: "Date", Type: "date", Value: today},
		{PageID: "page-mvp", Key: "URL", Type: "url", Value: "https://github.com/lobehub/lobe-mygo"},
		{PageID: "page-welcome", Key: "Type", Type: "select", Value: "Guide"},
		{PageID: "page-welcome", Key: "Related", Type: "page_ref", Value: "[[Mora MVP 架构]]"},
	}
	for _, a := range seedAttrs {
		if _, err := s.UpsertPageAttribute(a); err != nil {
			return err
		}
	}
	return nil
}

// ListPages returns all active (non-deleted) pages ordered by updated_at desc.
func (s *Store) ListPages() ([]Page, error) {
	rows, err := s.db.Query(`
		SELECT id, title, is_journal, COALESCE(journal_day, ''), is_favorite, last_viewed, created_at, updated_at
		FROM pages
		WHERE deleted_at = 0
		ORDER BY updated_at DESC, title ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Page
	for rows.Next() {
		var p Page
		var isJ, isFav int
		if err := rows.Scan(&p.ID, &p.Title, &isJ, &p.JournalDay, &isFav, &p.LastViewed, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		p.IsJournal = isJ != 0
		p.IsFavorite = isFav != 0
		out = append(out, p)
	}
	return out, rows.Err()
}

// CreatePage inserts a new non-journal page (or resurrects a soft-deleted page with the same title) and returns it.
func (s *Store) CreatePage(title string) (Page, error) {
	now := time.Now().UnixMilli()
	hlc := s.NextHLC()

	tx, err := s.db.Begin()
	if err != nil {
		return Page{}, err
	}
	defer tx.Rollback()

	var existingID string
	var existingCreated, existingDeleted int64
	err = tx.QueryRow(`SELECT id, created_at, deleted_at FROM pages WHERE title = ?`, title).
		Scan(&existingID, &existingCreated, &existingDeleted)
	if err == nil && existingDeleted > 0 {
		if _, err := tx.Exec(`
			UPDATE pages
			SET is_journal = 0, journal_day = NULL, is_favorite = 0, last_viewed = ?, updated_at = ?, deleted_at = 0, sync_hlc = ?
			WHERE id = ?
		`, now, now, hlc, existingID); err != nil {
			return Page{}, err
		}
		if err := s.enqueueOutboxTx(tx, hlc, "pages", existingID, "upsert", "", map[string]any{
			"title":       title,
			"is_journal":  false,
			"is_favorite": false,
			"created_at":  existingCreated,
			"updated_at":  now,
			"deleted_at":  int64(0),
		}, now); err != nil {
			return Page{}, err
		}
		if err := tx.Commit(); err != nil {
			return Page{}, err
		}
		return Page{
			ID:         existingID,
			Title:      title,
			LastViewed: now,
			CreatedAt:  existingCreated,
			UpdatedAt:  now,
		}, nil
	}
	if err != nil && err != sql.ErrNoRows {
		return Page{}, err
	}

	id := newID("page")
	_, err = tx.Exec(
		`INSERT INTO pages (id, title, is_journal, is_favorite, last_viewed, created_at, updated_at, deleted_at, sync_hlc)
		 VALUES (?, ?, 0, 0, ?, ?, ?, 0, ?)`,
		id, title, now, now, now, hlc,
	)
	if err != nil {
		return Page{}, err
	}
	if err := s.enqueueOutboxTx(tx, hlc, "pages", id, "upsert", "", map[string]any{
		"title":       title,
		"is_journal":  false,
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
		LastViewed: now,
		CreatedAt:  now,
		UpdatedAt:  now,
	}, nil
}

// DeletePage soft-deletes a page along with all of its active blocks and attributes,
// cleans up FTS5 and links entries, and enqueues sync tombstones for multi-device propagation.
func (s *Store) DeletePage(pageID string) error {
	if strings.TrimSpace(pageID) == "" {
		return nil
	}
	now := time.Now().UnixMilli()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var title, journalDay string
	var isJ int
	var createdAt int64
	if err := tx.QueryRow(`
		SELECT title, is_journal, COALESCE(journal_day, ''), created_at
		FROM pages
		WHERE id = ? AND deleted_at = 0
	`, pageID).Scan(&title, &isJ, &journalDay, &createdAt); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return err
	}

	// Collect active block IDs on this page so each receives a sync tombstone.
	blkRows, err := tx.Query(`SELECT id FROM blocks WHERE page_id = ? AND deleted_at = 0`, pageID)
	if err != nil {
		return fmt.Errorf("list page blocks for delete: %w", err)
	}
	var blockIDs []string
	for blkRows.Next() {
		var bid string
		if err := blkRows.Scan(&bid); err != nil {
			blkRows.Close()
			return err
		}
		blockIDs = append(blockIDs, bid)
	}
	blkRows.Close()

	// Collect active attributes on this page so each receives a sync tombstone.
	attrRows, err := tx.Query(`SELECT id, attr_key FROM page_attributes WHERE page_id = ? AND deleted_at = 0`, pageID)
	if err != nil {
		return fmt.Errorf("list page attributes for delete: %w", err)
	}
	type deadAttr struct{ id, key string }
	var attrs []deadAttr
	for attrRows.Next() {
		var a deadAttr
		if err := attrRows.Scan(&a.id, &a.key); err != nil {
			attrRows.Close()
			return err
		}
		attrs = append(attrs, a)
	}
	attrRows.Close()

	if _, err := tx.Exec(`DELETE FROM blocks_fts WHERE page_id = ?`, pageID); err != nil {
		return fmt.Errorf("clear page blocks_fts: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM links WHERE source_page_id = ? OR target_page_id = ?`, pageID, pageID); err != nil {
		return fmt.Errorf("clear page links: %w", err)
	}

	for _, bid := range blockIDs {
		hlc := s.NextHLC()
		if _, err := tx.Exec(`UPDATE blocks SET deleted_at = ?, deleted_hlc = ?, updated_at = ? WHERE id = ?`, now, hlc, now, bid); err != nil {
			return fmt.Errorf("soft-delete block %q: %w", bid, err)
		}
		if err := s.enqueueOutboxTx(tx, hlc, "blocks", bid, "delete", "", map[string]any{
			"page_id":    pageID,
			"deleted_at": now,
		}, now); err != nil {
			return err
		}
	}

	for _, a := range attrs {
		hlc := s.NextHLC()
		if _, err := tx.Exec(`UPDATE page_attributes SET deleted_at = ?, updated_at = ?, sync_hlc = ? WHERE id = ?`, now, now, hlc, a.id); err != nil {
			return fmt.Errorf("soft-delete attribute %q: %w", a.id, err)
		}
		if err := s.enqueueOutboxTx(tx, hlc, "page_attributes", a.id, "delete", "", map[string]any{
			"page_id":    pageID,
			"attr_key":   a.key,
			"deleted_at": now,
		}, now); err != nil {
			return err
		}
	}

	pageHLC := s.NextHLC()
	if _, err := tx.Exec(`
		UPDATE pages SET deleted_at = ?, is_favorite = 0, updated_at = ?, sync_hlc = ? WHERE id = ?
	`, now, now, pageHLC, pageID); err != nil {
		return fmt.Errorf("soft-delete page %q: %w", pageID, err)
	}
	if err := s.enqueueOutboxTx(tx, pageHLC, "pages", pageID, "delete", "", map[string]any{
		"title":       title,
		"is_journal":  isJ != 0,
		"journal_day": journalDay,
		"is_favorite": false,
		"created_at":  createdAt,
		"updated_at":  now,
		"deleted_at":  now,
	}, now); err != nil {
		return err
	}

	return tx.Commit()
}

// JournalMode returns the active SQLite journal_mode (e.g. "wal").
func (s *Store) JournalMode() (string, error) {
	var mode string
	err := s.db.QueryRow(`PRAGMA journal_mode;`).Scan(&mode)
	return mode, err
}
