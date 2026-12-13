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
