package store

import (
	"path/filepath"
	"testing"
)

func TestOpenMigratesAndEnablesWAL(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "mora.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open(%q): %v", dbPath, err)
	}
	defer st.Close()

	mode, err := st.JournalMode()
	if err != nil {
		t.Fatalf("JournalMode: %v", err)
	}
	if mode != "wal" {
		t.Errorf("journal_mode = %q, want wal", mode)
	}

	pages, err := st.ListPages()
	if err != nil {
		t.Fatalf("ListPages: %v", err)
	}
	if len(pages) < 3 {
		t.Fatalf("seeded pages = %d, want at least 3", len(pages))
	}
}

func TestCreatePageAndList(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "mora.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	p, err := st.CreatePage("SQLite 存储设计")
	if err != nil {
		t.Fatalf("CreatePage: %v", err)
	}
	if p.Title != "SQLite 存储设计" {
		t.Errorf("title = %q, want SQLite 存储设计", p.Title)
	}

	pages, err := st.ListPages()
	if err != nil {
		t.Fatalf("ListPages: %v", err)
	}
	found := false
	for _, item := range pages {
		if item.Title == "SQLite 存储设计" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("created page not found in ListPages")
	}
}

func TestDeletePageSoftDeletesAndAllowsRecreation(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "mora.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	p, err := st.CreatePage("Temp Article")
	if err != nil {
		t.Fatalf("CreatePage: %v", err)
	}
	if _, err := st.InsertBlock(Block{PageID: p.ID, Content: "Searchable unique keyword xyzzy"}); err != nil {
		t.Fatalf("InsertBlock: %v", err)
	}
	if _, err := st.UpsertPageAttribute(PageAttribute{PageID: p.ID, Key: "URL", Type: "url", Value: "https://example.com/temp"}); err != nil {
		t.Fatalf("UpsertPageAttribute: %v", err)
	}

	if err := st.DeletePage(p.ID); err != nil {
		t.Fatalf("DeletePage: %v", err)
	}

	pages, _ := st.ListPages()
	for _, item := range pages {
		if item.ID == p.ID {
			t.Fatalf("deleted page still returned by ListPages")
		}
	}
	if blocks, _ := st.ListBlocksByPage(p.ID); len(blocks) != 0 {
		t.Fatalf("expected 0 active blocks after DeletePage, got %d", len(blocks))
	}
	if attrs, _ := st.ListPageAttributes(p.ID); len(attrs) != 0 {
		t.Fatalf("expected 0 active attrs after DeletePage, got %d", len(attrs))
	}
	if hits, _ := st.SearchBlocks("xyzzy", 10); len(hits) != 0 {
		t.Fatalf("expected FTS5 search to return 0 hits after DeletePage, got %d", len(hits))
	}
	if _, found, _ := st.FindPageByAttributeURL("https://example.com/temp"); found {
		t.Fatalf("expected deleted page URL not to match FindPageByAttributeURL")
	}

	// Recreating a page with the same title must succeed cleanly without UNIQUE constraint error.
	recreated, err := st.CreatePage("Temp Article")
	if err != nil {
		t.Fatalf("re-CreatePage after DeletePage: %v", err)
	}
	if recreated.Title != "Temp Article" {
		t.Fatalf("unexpected recreated title: %q", recreated.Title)
	}
}
