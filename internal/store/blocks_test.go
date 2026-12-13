package store

import (
	"path/filepath"
	"testing"
)

func TestKeyBetweenOrdering(t *testing.T) {
	// Sequential appends
	keys := []string{KeyBetween("", "")}
	for range 200 {
		next := KeyBetween(keys[len(keys)-1], "")
		if next <= keys[len(keys)-1] {
			t.Fatalf("append key %q <= prev %q", next, keys[len(keys)-1])
		}
		keys = append(keys, next)
	}

	// Sequential prepends
	first := keys[0]
	for range 200 {
		prev := KeyBetween("", first)
		if prev >= first {
			t.Fatalf("prepend key %q >= first %q", prev, first)
		}
		first = prev
	}

	// Repeated bisections between two adjacent keys
	lo, hi := "V", "W"
	for range 120 {
		mid := KeyBetween(lo, hi)
		if mid <= lo || mid >= hi {
			t.Fatalf("midpoint %q not strictly between %q and %q", mid, lo, hi)
		}
		// Alternate squeezing from left and right
		if len(mid)%2 == 0 {
			lo = mid
		} else {
			hi = mid
		}
	}
}

func TestBlocksCRUDMoveAndFTS(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "mora.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	p, err := st.CreatePage("Outliner Test")
	if err != nil {
		t.Fatalf("CreatePage: %v", err)
	}

	b1, err := st.InsertBlock(Block{PageID: p.ID, SortKey: KeyBetween("", ""), Content: "第一条大纲块"})
	if err != nil {
		t.Fatalf("InsertBlock b1: %v", err)
	}
	b2, err := st.InsertBlock(Block{PageID: p.ID, SortKey: KeyBetween(b1.SortKey, ""), Content: "第二条：支持 SQLite 全文检索"})
	if err != nil {
		t.Fatalf("InsertBlock b2: %v", err)
	}
	bMid, err := st.InsertBlock(Block{PageID: p.ID, SortKey: KeyBetween(b1.SortKey, b2.SortKey), Content: "插入到中间的块"})
	if err != nil {
		t.Fatalf("InsertBlock bMid: %v", err)
	}

	list, err := st.ListBlocksByPage(p.ID)
	if err != nil {
		t.Fatalf("ListBlocksByPage: %v", err)
	}
	if len(list) != 3 || list[0].ID != b1.ID || list[1].ID != bMid.ID || list[2].ID != b2.ID {
		t.Fatalf("unexpected block order: %+v", list)
	}

	// Indent bMid under b1
	if err := st.MoveBlock(bMid.ID, b1.ID, KeyBetween("", "")); err != nil {
		t.Fatalf("MoveBlock: %v", err)
	}
	if err := st.UpdateBlockContent(b2.ID, "更新后支持中文模糊检索与双链"); err != nil {
		t.Fatalf("UpdateBlockContent: %v", err)
	}
	if err := st.UpdateBlockCollapsed(b1.ID, true); err != nil {
		t.Fatalf("UpdateBlockCollapsed: %v", err)
	}

	hits, err := st.SearchBlocks("模糊检索", 10)
	if err != nil {
		t.Fatalf("SearchBlocks: %v", err)
	}
	if len(hits) != 1 || hits[0].ID != b2.ID {
		t.Fatalf("SearchBlocks hits = %+v, want [%s]", hits, b2.ID)
	}

	// Cascade delete b1 (should also delete child bMid and clean FTS)
	if err := st.DeleteBlock(b1.ID); err != nil {
		t.Fatalf("DeleteBlock: %v", err)
	}
	after, err := st.ListBlocksByPage(p.ID)
	if err != nil {
		t.Fatalf("ListBlocksByPage after delete: %v", err)
	}
	if len(after) != 1 || after[0].ID != b2.ID {
		t.Fatalf("after delete blocks = %+v, want only b2", after)
	}
}
