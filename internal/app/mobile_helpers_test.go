package app

import (
	"path/filepath"
	"testing"

	"github.com/yanglele/mora/internal/store"
)

func TestMobileOutlineHelpers(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "mora.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	s := New(st)
	today := s.TodayJournalTitle()
	doc := s.OutlineForPage(today, true)
	node := doc.Roots[0]
	node.Content = "Hello world"
	_ = doc.SaveContent(node.ID, node.Content)
	doc.RequestFocus(node.ID, 5)
	doc.LastSelStart, doc.LastSelEnd = 5, 5

	// ActiveEditingDoc finds the focused block
	gotDoc, gotNode := s.ActiveEditingDoc()
	if gotDoc != doc || gotNode != node {
		t.Fatalf("ActiveEditingDoc = (%v, %v), want (%v, %v)", gotDoc, gotNode, doc, node)
	}

	// InsertAtCaret inserts at caret and records undo
	if !doc.InsertAtCaret(node.ID, " [[") {
		t.Fatalf("InsertAtCaret returned false")
	}
	if node.Content != "Hello [[ world" {
		t.Fatalf("after InsertAtCaret, content = %q, want %q", node.Content, "Hello [[ world")
	}
	if doc.PendingCaret != 8 {
		t.Fatalf("PendingCaret = %d, want 8", doc.PendingCaret)
	}
	if !doc.Undo() || doc.ByID[node.ID].Content != "Hello world" {
		t.Fatalf("Undo after InsertAtCaret failed, content = %q", doc.ByID[node.ID].Content)
	}

	// ToggleBlockTodoPrefix cycles normal -> TODO -> DONE -> normal
	if !doc.ToggleBlockTodoPrefix(node.ID) || doc.ByID[node.ID].Content != "TODO Hello world" {
		t.Fatalf("1st toggle content = %q, want TODO prefix", doc.ByID[node.ID].Content)
	}
	if !doc.ToggleBlockTodoPrefix(node.ID) || doc.ByID[node.ID].Content != "DONE Hello world" {
		t.Fatalf("2nd toggle content = %q, want DONE prefix", doc.ByID[node.ID].Content)
	}
	if !doc.ToggleBlockTodoPrefix(node.ID) || doc.ByID[node.ID].Content != "Hello world" {
		t.Fatalf("3rd toggle content = %q, want plain text", doc.ByID[node.ID].Content)
	}

	// DismissFocus clears active editing focus
	doc.DismissFocus()
	if doc.FocusedID != "" {
		t.Fatalf("after DismissFocus, FocusedID = %q, want empty", doc.FocusedID)
	}
	if d, _ := s.ActiveEditingDoc(); d != nil {
		t.Fatalf("ActiveEditingDoc after DismissFocus = %v, want nil", d)
	}
}

func TestStateMobileHooks(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "mora.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	s := New(st)
	var opened []string
	var changes int
	s.OnOpenPage = func(title string) {
		opened = append(opened, title)
	}
	s.OnStateChanged = func() {
		changes++
	}

	s.OpenPage("Mora 使用指南")
	if len(opened) != 1 || opened[0] != "Mora 使用指南" {
		t.Fatalf("OnOpenPage calls = %v, want [Mora 使用指南]", opened)
	}
	// On mobile, desktop route history should not be mutated when OnOpenPage intercepts navigation
	if s.Current().Kind != RouteJournals {
		t.Fatalf("desktop route changed to %v when OnOpenPage was set", s.Current())
	}

	prevChanges := changes
	s.SetAppearance(AppearanceDark)
	s.SetFontSize(16)
	if changes <= prevChanges {
		t.Fatalf("expected OnStateChanged to fire on appearance/font updates")
	}
}
