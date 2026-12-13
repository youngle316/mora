package app

import (
	"path/filepath"
	"testing"

	"github.com/yanglele/mora/internal/parser"
	"github.com/yanglele/mora/internal/store"
)

func TestOutlinerSplitIndentOutdentMergePersist(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "mora.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	p, err := st.CreatePage("Phase 1 Outliner")
	if err != nil {
		t.Fatalf("CreatePage: %v", err)
	}

	doc, err := LoadOutline(st, p.ID)
	if err != nil {
		t.Fatalf("LoadOutline: %v", err)
	}
	if len(doc.Roots) != 1 {
		t.Fatalf("initial roots = %d, want 1 empty block", len(doc.Roots))
	}
	rootID := doc.Roots[0].ID

	// Split "HelloWorld" at rune 5 -> "Hello" + "World"
	b2ID, caret, err := doc.SplitBlock(rootID, "HelloWorld", 5)
	if err != nil {
		t.Fatalf("SplitBlock: %v", err)
	}
	if caret != 0 || doc.ByID[rootID].Content != "Hello" || doc.ByID[b2ID].Content != "World" {
		t.Fatalf("unexpected split state: b1=%q b2=%q caret=%d", doc.ByID[rootID].Content, doc.ByID[b2ID].Content, caret)
	}

	// Indent b2 under rootID (Tab)
	if !doc.IndentBlock(b2ID, "World") {
		t.Fatalf("IndentBlock failed")
	}
	if doc.ByID[b2ID].ParentID != rootID || len(doc.ByID[rootID].Children) != 1 {
		t.Fatalf("expected b2 to be child of rootID")
	}

	// Collapse rootID -> only 1 visible row
	if err := doc.ToggleCollapse(rootID); err != nil {
		t.Fatalf("ToggleCollapse: %v", err)
	}
	if rows := doc.VisibleRows(); len(rows) != 1 {
		t.Fatalf("collapsed visible rows = %d, want 1", len(rows))
	}
	if err := doc.ToggleCollapse(rootID); err != nil {
		t.Fatalf("ToggleCollapse expand: %v", err)
	}

	// Outdent b2 (Shift+Tab)
	if !doc.OutdentBlock(b2ID, "World") {
		t.Fatalf("OutdentBlock failed")
	}
	if doc.ByID[b2ID].ParentID != "" || len(doc.Roots) != 2 {
		t.Fatalf("expected b2 back at root level")
	}

	// Reload from SQLite and verify durability
	reloaded, err := LoadOutline(st, p.ID)
	if err != nil {
		t.Fatalf("reload LoadOutline: %v", err)
	}
	if len(reloaded.Roots) != 2 || reloaded.Roots[0].Content != "Hello" || reloaded.Roots[1].Content != "World" {
		t.Fatalf("reloaded roots mismatch: %+v", reloaded.Roots)
	}

	// Backspace at start of b2 merges back into b1 ("HelloWorld", caret=5)
	focusID, joinCaret, ok := reloaded.BackspaceAtStart(b2ID, "World")
	if !ok || focusID != rootID || joinCaret != 5 || reloaded.ByID[rootID].Content != "HelloWorld" {
		t.Fatalf("BackspaceAtStart: ok=%v focus=%q caret=%d content=%q", ok, focusID, joinCaret, reloaded.ByID[rootID].Content)
	}
}

func TestParseInlineTokens(t *testing.T) {
	tokens := parser.ParseInline("查看 [[Mora MVP 架构]] 与 `SQLite` ==重点== #mvp")
	var kinds []parser.TokenKind
	for _, tk := range tokens {
		kinds = append(kinds, tk.Kind)
	}
	want := []parser.TokenKind{
		parser.TokenText,
		parser.TokenPageLink,
		parser.TokenText,
		parser.TokenCode,
		parser.TokenText,
		parser.TokenHighlight,
		parser.TokenText,
		parser.TokenTag,
	}
	if len(kinds) != len(want) {
		t.Fatalf("tokens = %+v, want %d tokens", tokens, len(want))
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Errorf("token[%d] kind = %v, want %v (%+v)", i, kinds[i], want[i], tokens[i])
		}
	}
}
