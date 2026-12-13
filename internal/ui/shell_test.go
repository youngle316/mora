package moraui

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yanglele/mora/internal/app"
	"github.com/yanglele/mora/internal/store"
)

func newTestShell(t *testing.T) (*app.State, *ui.Tester) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "mora.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	s := app.New(st)
	tt := ui.NewTester(func(c *ui.Context) { Root(c, s) }, 1280, 800)
	return s, tt
}

func settle(tt *ui.Tester) {
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
}

func TestShellRendersJournalsAndNavigates(t *testing.T) {
	s, tt := newTestShell(t)
	s.SetLanguage("en")
	settle(tt)
	if !tt.HasText("Journals") || !tt.HasText("Today's Tasks") {
		t.Fatalf("initial English view texts %q, want Journals and Today's Tasks", tt.Texts())
	}

	// Switch to Simplified Chinese live
	s.SetLanguage("zh-Hans")
	settle(tt)
	if !tt.HasText("日记") || !tt.HasText("今日任务") {
		t.Fatalf("Chinese view texts %q, want 日记 and 今日任务", tt.Texts())
	}

	s.Navigate(app.Route{Kind: app.RouteTasks})
	settle(tt)
	if !tt.HasText("今天 ·") {
		t.Errorf("tasks view texts %q, want 今天 task group", tt.Texts())
	}

	s.Back()
	settle(tt)
	if s.Current().Kind != app.RouteJournals {
		t.Errorf("after Back(), route = %v, want Journals", s.Current().Kind)
	}
}

func TestShellOpensCmdKModal(t *testing.T) {
	s, tt := newTestShell(t)
	s.CmdKOpen = true
	settle(tt)
	if !tt.HasText("Mora 使用指南") {
		t.Errorf("CmdK modal texts %q, want seeded page Mora 使用指南", tt.Texts())
	}
}

func TestOutlinerKeyboardSplitAndIndent(t *testing.T) {
	s, tt := newTestShell(t)
	today := s.TodayJournalTitle()
	doc := s.OutlineForPage(today, true)
	initialCount := len(doc.ByID)
	if initialCount < 4 {
		t.Fatalf("expected seeded journal blocks, got %d", initialCount)
	}

	// Focus last root block, type text, press Enter -> creates a new block
	last := doc.Roots[len(doc.Roots)-1]
	doc.RequestFocus(last.ID, -1)
	settle(tt)

	tt.Type("新笔记")
	tt.Key(0, ui.KeyEnter)
	settle(tt)

	if len(doc.ByID) != initialCount+1 {
		t.Fatalf("block count after Enter = %d, want %d", len(doc.ByID), initialCount+1)
	}
	if doc.FocusedID == last.ID || doc.FocusedID == "" {
		t.Fatalf("expected focus to move to newly created block, focused=%q", doc.FocusedID)
	}

	// Tab indents the new block under last
	newID := doc.FocusedID
	tt.Key(0, ui.KeyTab)
	settle(tt)
	if doc.ByID[newID].ParentID != last.ID {
		t.Fatalf("after Tab, parentID = %q, want %q", doc.ByID[newID].ParentID, last.ID)
	}
}

func TestPageDetailShowsLinkedReferencesAndFilter(t *testing.T) {
	s, tt := newTestShell(t)
	s.SetLanguage("en")
	s.OpenPage("Mora MVP 架构")
	settle(tt)

	if !tt.HasText("4 Linked References") || !tt.HasText("via attribute · Related") {
		t.Fatalf("page backlinks texts %q, want 4 Linked References and via attribute · Related", tt.Texts())
	}
	if !tt.HasText("Architecture") || !tt.HasText("Used 2×") {
		t.Errorf("page attributes texts %q, want Architecture and Used 2×", tt.Texts())
	}

	// Filter to match only yesterday's journal block containing "SQLite"
	s.BacklinkQuery = "SQLite"
	settle(tt)
	if !tt.HasText("1 / 4 Linked References") {
		t.Errorf("filtered backlinks texts %q, want 1 / 4 Linked References", tt.Texts())
	}
}

func TestTasksViewQuickCaptureAndGrouping(t *testing.T) {
	s, tt := newTestShell(t)
	s.SetLanguage("en")
	s.Navigate(app.Route{Kind: app.RouteTasks})
	s.TasksTab = 2 // All open
	settle(tt)

	if err := s.AddQuickTask("发布 Mora v0.3 测试版 next Fri p1"); err != nil {
		t.Fatalf("AddQuickTask: %v", err)
	}
	settle(tt)
	if !tt.HasText("发布 Mora v0.3 测试版") {
		t.Errorf("tasks view texts %q, want newly added quick task", tt.Texts())
	}
}

func TestWikiAutocompleteCompletion(t *testing.T) {
	s, tt := newTestShell(t)
	s.SetLanguage("zh-Hans")
	today := s.TodayJournalTitle()
	doc := s.OutlineForPage(today, true)
	last := doc.Roots[len(doc.Roots)-1]
	doc.RequestFocus(last.ID, -1)
	settle(tt)

	tt.Key(0, ui.KeyEnter)
	settle(tt)
	newID := doc.FocusedID
	tt.Type("查看 [[使用")
	settle(tt)

	if !tt.HasText("链接到页面") {
		t.Fatalf("expected autocomplete card for [[使用, texts=%q", tt.Texts())
	}
	tt.Key(0, ui.KeyTab)
	settle(tt)

	if got := doc.ByID[newID].Content; got != "查看 [[Mora 使用指南]]" {
		t.Fatalf("after Tab completion content = %q, want %q", got, "查看 [[Mora 使用指南]]")
	}
}

func TestTypographyShortcutsAndPersistence(t *testing.T) {
	s, tt := newTestShell(t)
	s.SetLanguage("zh-Hans")
	s.Navigate(app.Route{Kind: app.RouteSettings})
	settle(tt)

	if !tt.HasText("排版") || !tt.HasText("文字大小") || !tt.HasText("Mora 会同时排版正文与代码。") {
		t.Fatalf("settings typography texts %q, want 排版 card and live preview", tt.Texts())
	}

	// ⌘+ bumps font size from 14 -> 15
	tt.Key(ui.Cmd, ui.KeyEqual)
	settle(tt)
	if s.FontSize != 15 {
		t.Fatalf("after Cmd+=, FontSize = %d, want 15", s.FontSize)
	}
	// ⌘- decreases back to 14
	tt.Key(ui.Cmd, ui.KeyMinus)
	settle(tt)
	if s.FontSize != 14 {
		t.Fatalf("after Cmd+-, FontSize = %d, want 14", s.FontSize)
	}
	// ⌘0 resets after bumping to 18
	s.SetFontSize(18)
	settle(tt)
	tt.Key(ui.Cmd, ui.Key0)
	settle(tt)
	if s.FontSize != 14 {
		t.Fatalf("after Cmd+0, FontSize = %d, want 14", s.FontSize)
	}

	// Verify persistence in SQLite
	s.SetFontSize(16)
	s.SetBodyFont("PingFang SC")
	s.SetCodeFont("Menlo")
	reloaded := app.New(s.Store)
	if reloaded.FontSize != 16 || reloaded.BodyFont != "PingFang SC" || reloaded.CodeFont != "Menlo" {
		t.Fatalf("reloaded typography = (%d, %q, %q), want (16, PingFang SC, Menlo)", reloaded.FontSize, reloaded.BodyFont, reloaded.CodeFont)
	}
}

func TestShellVisualSnapshots(t *testing.T) {
	outDir := os.Getenv("MORA_SNAPSHOT_DIR")
	if outDir == "" {
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	save := func(name string, tt *ui.Tester) {
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatalf("encode %s: %v", name, err)
		}
	}

	s, tt := newTestShell(t)
	s.Appearance = app.AppearanceDark
	s.SetLanguage("zh-Hans")
	s.Navigate(app.Route{Kind: app.RouteSettings})
	settle(tt)
	save("mora-typography-dark-zh.png", tt)

	s.Appearance = app.AppearanceLight
	s.SetLanguage("en")
	settle(tt)
	save("mora-typography-light-en.png", tt)
}
