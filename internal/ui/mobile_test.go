package moraui

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/yanglele/mora/internal/app"
	"github.com/yanglele/mora/internal/store"
)

func newMobileTestState(t *testing.T) *app.State {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "mora.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s := app.New(st)
	s.AppVersion = "0.1.4"
	s.SetLanguage("zh-Hans")
	return s
}

func TestMobileViewsRenderOnPhoneViewport(t *testing.T) {
	s := newMobileTestState(t)

	// 1. Journals tab (390x844 iPhone viewport)
	jTester := ui.NewTester(func(c *ui.Context) { MobileJournalsView(c, s) }, 390, 844)
	settle(jTester)
	if !jTester.HasText("今日任务") {
		t.Fatalf("MobileJournalsView missing 今日任务, texts=%q", jTester.Texts())
	}

	// 2. Pages tab with inline filter and OnOpenPage hook
	var pushedTitle string
	s.OnOpenPage = func(title string) { pushedTitle = title }
	query := ""
	pTester := ui.NewTester(func(c *ui.Context) { MobilePagesView(c, s, &query) }, 390, 844)
	settle(pTester)
	if !pTester.HasText("Mora 使用指南") {
		t.Fatalf("MobilePagesView missing seeded pages, texts=%q", pTester.Texts())
	}
	if _, ok := pTester.Find("收藏"); !ok {
		t.Fatalf("MobilePagesView missing favorites group icon label, texts=%q", pTester.Texts())
	}
	if err := pTester.Click("Mora 使用指南"); err != nil {
		t.Fatalf("pTester.Click: %v", err)
	}
	settle(pTester)
	if pushedTitle != "Mora 使用指南" {
		t.Fatalf("clicking page row in MobilePagesView pushed %q, want Mora 使用指南", pushedTitle)
	}

	// 3. Tasks tab
	tTester := ui.NewTester(func(c *ui.Context) { MobileTasksView(c, s) }, 390, 844)
	settle(tTester)
	if !tTester.HasText("今天 ·") {
		t.Fatalf("MobileTasksView missing task group, texts=%q", tTester.Texts())
	}

	// 4. Settings tab (should show Cloud Sync + local storage info and hide desktop folder picker)
	sTester := ui.NewTester(func(c *ui.Context) { MobileSettingsView(c, s) }, 390, 844)
	settle(sTester)
	if !sTester.HasText("多端云同步") || !sTester.HasText("存储与关于") || !sTester.HasText("v0.1.4") {
		t.Fatalf("MobileSettingsView missing sync/storage/version card, texts=%q", sTester.Texts())
	}
	if sTester.HasText("更改目录…") || sTester.HasText("检查更新") {
		t.Fatalf("MobileSettingsView should not show desktop-only controls, texts=%q", sTester.Texts())
	}

	// 5. Pushed Page Detail view
	dTester := ui.NewTester(func(c *ui.Context) { MobilePageDetailView(c, s, "Mora MVP 架构") }, 390, 844)
	settle(dTester)
	if !dTester.HasText("Mora MVP 架构") || !dTester.HasText("反向链接") {
		t.Fatalf("MobilePageDetailView missing page title or backlinks, texts=%q", dTester.Texts())
	}

	// 6. Full-screen Mobile Search view
	var searchOpened string
	searchTester := ui.NewTester(func(c *ui.Context) {
		MobileSearchView(c, s, func(pageTitle, _ string, _ bool) {
			searchOpened = pageTitle
		})
	}, 390, 844)
	settle(searchTester)
	if !searchTester.HasText("Mora 使用指南") {
		t.Fatalf("MobileSearchView missing seeded page, texts=%q", searchTester.Texts())
	}
	if err := searchTester.Click("Mora 使用指南"); err != nil {
		t.Fatalf("searchTester.Click: %v", err)
	}
	settle(searchTester)
	if searchOpened != "Mora 使用指南" {
		t.Fatalf("MobileSearchView click opened %q, want Mora 使用指南", searchOpened)
	}
}

func TestMobileOutlineToolbarActions(t *testing.T) {
	s := newMobileTestState(t)
	if err := s.CreateAndOpenPage("MobileToolbarTest"); err != nil {
		t.Fatalf("CreateAndOpenPage: %v", err)
	}
	doc := s.OutlineForPage("MobileToolbarTest", false)
	node := doc.Roots[0]
	node.Content = "随手记"
	_ = doc.SaveContent(node.ID, node.Content)

	tt := ui.NewTester(func(c *ui.Context) { MobilePageDetailView(c, s, "MobileToolbarTest") }, 390, 844)
	settle(tt)
	// Toolbar is hidden when no block is focused
	if _, ok := tt.Find("缩进"); ok {
		t.Fatalf("mobile outline toolbar should be hidden before focusing a block")
	}

	// Focus the first block -> toolbar appears
	doc.RequestFocus(node.ID, len([]rune(node.Content)))
	settle(tt)
	if _, ok := tt.Find("缩进"); !ok {
		t.Fatalf("mobile outline toolbar should appear when editing, texts=%q", tt.Texts())
	}

	// Tap [[ button inserts double brackets at caret
	if err := tt.Click("双链"); err != nil {
		t.Fatalf("tt.Click(双链): %v", err)
	}
	settle(tt)
	if node.Content != "随手记[[" {
		t.Fatalf("after tapping 双链 button, content = %q, want %q", node.Content, "随手记[[")
	}

	// Tap TODO button prepends TODO
	if err := tt.Click("任务"); err != nil {
		t.Fatalf("tt.Click(任务): %v", err)
	}
	settle(tt)
	if node.Content != "TODO 随手记[[" {
		t.Fatalf("after tapping 任务 button, content = %q, want %q", node.Content, "TODO 随手记[[")
	}

	// Tap Done dismisses editing focus and hides toolbar
	if err := tt.Click("完成"); err != nil {
		t.Fatalf("tt.Click(完成): %v", err)
	}
	settle(tt)
	if doc.FocusedID != "" {
		t.Fatalf("expected FocusedID to be empty after tapping 完成, got %q", doc.FocusedID)
	}
	if _, ok := tt.Find("缩进"); ok {
		t.Fatalf("mobile outline toolbar should hide after tapping 完成")
	}
}
