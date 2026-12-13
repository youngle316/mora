package store

import (
	"path/filepath"
	"testing"

	"github.com/yanglele/mora/internal/parser"
)

func TestLinksSyncAndBacklinkQueries(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "mora.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	// Seeded journals + Related attribute already link to [[Mora MVP 架构]]
	mvpPage, err := st.GetOrCreatePageByTitle("Mora MVP 架构", false, "")
	if err != nil {
		t.Fatalf("GetOrCreatePageByTitle: %v", err)
	}
	bls, err := st.ListBacklinks(mvpPage.ID)
	if err != nil {
		t.Fatalf("ListBacklinks: %v", err)
	}
	baseCount := len(bls)
	if baseCount < 2 {
		t.Fatalf("initial backlinks to Mora MVP 架构 = %d, want >= 2", baseCount)
	}

	// Add a new page linking to [[Mora MVP 架构]] and a brand-new auto-created [[SQLite 存储设计]]
	src, err := st.CreatePage("开发日志")
	if err != nil {
		t.Fatalf("CreatePage: %v", err)
	}
	blk, err := st.InsertBlock(Block{
		PageID:  src.ID,
		SortKey: KeyBetween("", ""),
		Content: "参考 [[Mora MVP 架构]] 和 [[SQLite 存储设计]]",
	})
	if err != nil {
		t.Fatalf("InsertBlock: %v", err)
	}

	counts, err := st.CountBacklinksByPage()
	if err != nil {
		t.Fatalf("CountBacklinksByPage: %v", err)
	}
	if counts[mvpPage.ID] != baseCount+1 {
		t.Errorf("backlink count for Mora MVP 架构 = %d, want %d", counts[mvpPage.ID], baseCount+1)
	}

	// Updating block to remove [[Mora MVP 架构]] drops the link immediately.
	if err := st.UpdateBlockContent(blk.ID, "只保留 [[SQLite 存储设计]]"); err != nil {
		t.Fatalf("UpdateBlockContent: %v", err)
	}
	blsAfter, err := st.ListBacklinks(mvpPage.ID)
	if err != nil {
		t.Fatalf("ListBacklinks after update: %v", err)
	}
	if len(blsAfter) != baseCount {
		t.Errorf("backlinks after edit = %d, want %d", len(blsAfter), baseCount)
	}

	// Favorite toggle
	if err := st.SetPageFavorite(src.ID, true); err != nil {
		t.Fatalf("SetPageFavorite: %v", err)
	}
	pages, err := st.ListPages()
	if err != nil {
		t.Fatalf("ListPages: %v", err)
	}
	foundFav := false
	for _, p := range pages {
		if p.ID == src.ID && p.IsFavorite {
			foundFav = true
		}
	}
	if !foundFav {
		t.Errorf("expected %q to be marked favorite", src.Title)
	}
}

func TestActiveWikiQuery(t *testing.T) {
	q, open, ok := parser.ActiveWikiQuery("看看 [[SQLi", 9)
	if !ok || q != "SQLi" || open != 3 {
		t.Fatalf("ActiveWikiQuery = (%q, %d, %v), want (SQLi, 3, true)", q, open, ok)
	}
	if _, _, ok := parser.ActiveWikiQuery("看看 [[SQLite]] 后", 15); ok {
		t.Errorf("closed link should not trigger autocomplete")
	}
}
