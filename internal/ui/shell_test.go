package moraui

import (
	"bytes"
	"image"
	"image/color"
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
	s.OpenSettingsTab(app.SettingsTabTypography)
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

func makeSyntheticThumbPNG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r := uint8(24 + (x*40)/max(w, 1))
			g := uint8(34 + (y*60)/max(h, 1))
			b := uint8(74 + ((x+y)*90)/max(w+h, 1))
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	// Draw a centered soft red play badge
	cx, cy := w/2, h/2
	for y := cy - 18; y <= cy+18; y++ {
		for x := cx - 26; x <= cx+26; x++ {
			if x >= 0 && x < w && y >= 0 && y < h {
				img.SetRGBA(x, y, color.RGBA{R: 229, G: 57, B: 53, A: 255})
			}
		}
	}
	// White play triangle inside badge
	for dy := -9; dy <= 9; dy++ {
		absDy := dy
		if absDy < 0 {
			absDy = -absDy
		}
		maxDx := 10 - absDy
		for dx := -5; dx <= maxDx; dx++ {
			x, y := cx+dx, cy+dy
			if x >= 0 && x < w && y >= 0 && y < h {
				img.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
			}
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func TestExternalLinkPillsAndBookmarkCard(t *testing.T) {
	s, tt := newTestShell(t)
	s.SetLanguage("zh-Hans")

	today := s.TodayJournalTitle()
	page, err := s.Store.GetOrCreatePageByTitle(today, true, today)
	if err != nil {
		t.Fatalf("GetOrCreatePageByTitle: %v", err)
	}

	xURL := "https://x.com/jiayuan_jy/status/2132016967615967610"
	ytURL := "https://www.youtube.com/watch?v=4QO1Io4IrOE"

	// 1) Inline URL mixed with Chinese prose (before metadata arrives -> smart fallback label)
	_, err = s.Store.InsertBlock(store.Block{
		PageID:  page.ID,
		SortKey: "z1",
		Content: "看到一条分享 " + xURL + "，对比 [[Mora MVP 架构]]",
	})
	if err != nil {
		t.Fatalf("InsertBlock inline: %v", err)
	}
	// 2) Standalone YouTube URL -> renders as Bookmark Card
	ytBlk, err := s.Store.InsertBlock(store.Block{
		PageID:  page.ID,
		SortKey: "z2",
		Content: ytURL,
	})
	if err != nil {
		t.Fatalf("InsertBlock yt: %v", err)
	}
	delete(s.Outlines, page.ID)
	settle(tt)

	if !tt.HasText("jiayuan_jy") {
		t.Fatalf("expected offline smart pill label jiayuan_jy, texts=%q", tt.Texts())
	}
	if !tt.HasText("YouTube · 4QO1Io4IrOE") {
		t.Fatalf("expected offline smart card label YouTube · 4QO1Io4IrOE, texts=%q", tt.Texts())
	}

	// 2b) Multi-line block (Shift+Enter): prose on line 1 + standalone URL on line 2 -> renders Bookmark Card
	_, err = s.Store.InsertBlock(store.Block{
		PageID:  page.ID,
		SortKey: "z3",
		Content: "今天看到一篇帖子\n" + xURL,
	})
	if err != nil {
		t.Fatalf("InsertBlock multiline: %v", err)
	}
	delete(s.Outlines, page.ID)
	settle(tt)

	// 3) Simulate background metadata arriving for both URLs
	s.SetURLMeta(store.URLMeta{
		URL:         xURL,
		Title:       "Jiayuan: 构建原生本地优先笔记软件的几个关键取舍",
		Description: "从 SQLite WAL、FTS5 到双链大纲的渲染与交互细节复盘。",
		SiteName:    "X",
		Author:      "@jiayuan_jy",
		Status:      "ok",
	})
	s.SetURLMeta(store.URLMeta{
		URL:         ytURL,
		Title:       "Building Native Desktop Apps in Pure Go with MyGo",
		Description: "A deep dive into GPU-accelerated layouts, SQLite FTS5 search, and clean macOS typography.",
		SiteName:    "YouTube",
		Author:      "Mora Lab",
		ImageData:   makeSyntheticThumbPNG(248, 140),
		Status:      "ok",
	})
	settle(tt)

	if !tt.HasText("Building Native Desktop Apps in Pure Go with MyGo") {
		t.Fatalf("expected bookmark card title after metadata update, texts=%q", tt.Texts())
	}
	if !tt.HasText("YouTube · Mora Lab") {
		t.Fatalf("expected bookmark card footer YouTube · Mora Lab, texts=%q", tt.Texts())
	}
	if !tt.HasText("Jiayuan: 构建原生本地优先笔记软件的几个关键取舍") {
		t.Fatalf("expected inline pill upgraded title, texts=%q", tt.Texts())
	}
	if !tt.HasText("X · @jiayuan_jy") {
		t.Fatalf("expected multi-line standalone URL to render as Bookmark Card with footer X · @jiayuan_jy, texts=%q", tt.Texts())
	}

	// 4) Toggle standalone card -> compact pill mode
	s.URLCardAsPill[ytBlk.ID] = true
	settle(tt)
	if tt.HasText("YouTube · Mora Lab") {
		t.Errorf("expected card footer hidden after collapsing standalone URL to pill")
	}
}

func TestOutlinerUndoRedoDeleteAndEdit(t *testing.T) {
	s, tt := newTestShell(t)
	today := s.TodayJournalTitle()
	doc := s.OutlineForPage(today, true)
	initialCount := len(doc.ByID)

	// 1) Create a new block with text, then select-all & delete its text, then press Backspace to delete the block itself
	last := doc.Roots[len(doc.Roots)-1]
	doc.RequestFocus(last.ID, -1)
	settle(tt)

	tt.Key(0, ui.KeyEnter)
	settle(tt)
	newID := doc.FocusedID
	if len(doc.ByID) != initialCount+1 {
		t.Fatalf("after Enter, count = %d, want %d", len(doc.ByID), initialCount+1)
	}

	tt.Type("这是一条待撤销的笔记")
	settle(tt)
	if got := doc.ByID[newID].Content; got != "这是一条待撤销的笔记" {
		t.Fatalf("typed content = %q", got)
	}

	// Select all and delete text inside the block
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	settle(tt)
	if got := doc.ByID[newID].Content; got != "" {
		t.Fatalf("after Cmd+A Backspace, content = %q, want empty", got)
	}

	// Press Backspace again on the empty block -> deletes the block and moves focus to previous block
	tt.Key(0, ui.KeyBackspace)
	settle(tt)
	if len(doc.ByID) != initialCount {
		t.Fatalf("after deleting empty block, count = %d, want %d", len(doc.ByID), initialCount)
	}

	// 2) Press Cmd+Z -> restores the deleted block!
	tt.Key(ui.Cmd, ui.KeyZ)
	settle(tt)
	if len(doc.ByID) != initialCount+1 {
		t.Fatalf("after 1st Cmd+Z, count = %d, want %d", len(doc.ByID), initialCount+1)
	}
	if _, exists := doc.ByID[newID]; !exists {
		t.Fatalf("after 1st Cmd+Z, deleted block %q was not restored", newID)
	}

	// 3) Press Cmd+Z a second time -> restores the deleted text inside that block!
	tt.Key(ui.Cmd, ui.KeyZ)
	settle(tt)
	if got := doc.ByID[newID].Content; got != "这是一条待撤销的笔记" {
		t.Fatalf("after 2nd Cmd+Z, content = %q, want %q", got, "这是一条待撤销的笔记")
	}

	// Verify SQLite persistence after Undo
	dbBlocks, err := s.Store.ListBlocksByPage(doc.PageID)
	if err != nil {
		t.Fatalf("ListBlocksByPage: %v", err)
	}
	foundInDB := false
	for _, b := range dbBlocks {
		if b.ID == newID && b.Content == "这是一条待撤销的笔记" {
			foundInDB = true
			break
		}
	}
	if !foundInDB {
		t.Fatalf("restored block %q not persisted in SQLite after Undo", newID)
	}

	// 4) Press Cmd+Shift+Z (Redo) -> re-clears text, then re-deletes block
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	settle(tt)
	if got := doc.ByID[newID].Content; got != "" {
		t.Fatalf("after 1st Redo, content = %q, want empty", got)
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	settle(tt)
	if len(doc.ByID) != initialCount {
		t.Fatalf("after 2nd Redo, count = %d, want %d", len(doc.ByID), initialCount)
	}

	// 5) Exit edit mode (Escape) and undo from display mode via global Cmd+Z
	tt.Key(0, ui.KeyEscape)
	settle(tt)
	tt.Key(ui.Cmd, ui.KeyZ)
	settle(tt)
	if len(doc.ByID) != initialCount+1 {
		t.Fatalf("after display-mode Cmd+Z, count = %d, want %d", len(doc.ByID), initialCount+1)
	}
}

func TestSettingsUpdatesLifecycle(t *testing.T) {
	s, tt := newTestShell(t)
	s.SetLanguage("zh-Hans")
	s.AppVersion = "0.1.1"
	s.OpenSettingsTab(app.SettingsTabUpdates)
	settle(tt)

	if !tt.HasText("软件更新") || !tt.HasText("v0.1.1") || !tt.HasText("检查更新") {
		t.Fatalf("settings updates initial texts %q, want 软件更新 / v0.1.1 / 检查更新", tt.Texts())
	}

	// Simulate an update being found with Markdown release notes
	s.UpdateStatus = app.UpdateAvailable
	s.UpdateVersion = "0.1.2"
	s.UpdateNotes = "### 更新内容\n\n- 内置 **签名自动更新** 与进度条\n- 支持 `GitHub Release` 自动检测"
	s.UpdateCanAutoInstall = true
	settle(tt)
	if !tt.HasText("发现新版本 v0.1.2") || !tt.HasText("下载并安装") {
		t.Fatalf("update available texts %q", tt.Texts())
	}
	if !tt.HasText("签名自动更新") || tt.HasText("**签名自动更新**") {
		t.Fatalf("expected release notes rendered as Markdown without raw markers, texts=%q", tt.Texts())
	}

	// Simulate downloading progress
	s.UpdateStatus = app.UpdateDownloading
	s.UpdateDownloaded = 4 * 1024 * 1024
	s.UpdateTotal = 8 * 1024 * 1024
	settle(tt)
	if !tt.HasText("50%") {
		t.Fatalf("downloading texts %q, want 50%% progress", tt.Texts())
	}

	// Simulate ready to restart
	s.UpdateStatus = app.UpdateReady
	settle(tt)
	if !tt.HasText("重启以完成更新") {
		t.Fatalf("ready texts %q, want 重启以完成更新", tt.Texts())
	}
}

func TestRichTextFormattingAndShortcuts(t *testing.T) {
	s, tt := newTestShell(t)
	today := s.TodayJournalTitle()
	doc := s.OutlineForPage(today, true)

	last := doc.Roots[len(doc.Roots)-1]
	doc.RequestFocus(last.ID, -1)
	settle(tt)

	tt.Key(0, ui.KeyEnter)
	settle(tt)
	newID := doc.FocusedID
	tt.Type("重点内容")
	settle(tt)

	// Select all and press Cmd+B -> wraps in **重点内容**
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(ui.Cmd, ui.KeyB)
	settle(tt)
	if got := doc.ByID[newID].Content; got != "**重点内容**" {
		t.Fatalf("after Cmd+B, content = %q, want **重点内容**", got)
	}

	// Press Cmd+B again -> toggles bold OFF back to 重点内容
	tt.Key(ui.Cmd, ui.KeyB)
	settle(tt)
	if got := doc.ByID[newID].Content; got != "重点内容" {
		t.Fatalf("after 2nd Cmd+B, content = %q, want 重点内容", got)
	}

	// Press Cmd+Shift+H -> wraps in ==重点内容==
	tt.Key(ui.Cmd|ui.Shift, ui.KeyH)
	settle(tt)
	if got := doc.ByID[newID].Content; got != "==重点内容==" {
		t.Fatalf("after Cmd+Shift+H, content = %q, want ==重点内容==", got)
	}
}

func TestWindowOptionsPersistsStateKey(t *testing.T) {
	opts := WindowOptions(app.New(nil))
	if opts.StateKey != "main" {
		t.Fatalf("WindowOptions.StateKey = %q, want %q", opts.StateKey, "main")
	}
}

func TestSidebarFooterSyncIndicator(t *testing.T) {
	s, tt := newTestShell(t)
	s.SetLanguage("zh-Hans")
	settle(tt)

	// Footer should no longer display "SQLite WAL" text.
	if tt.HasText("SQLite WAL") {
		t.Fatalf("expected SQLite WAL text removed from footer, texts=%q", tt.Texts())
	}

	// Disabled state -> clicking icon navigates to Settings -> Cloud Sync tab.
	if err := tt.Click("多端云同步 · 未启用"); err != nil {
		t.Fatalf("click disabled sync icon: %v", err)
	}
	settle(tt)
	if s.Current().Kind != app.RouteSettings || s.SettingsTab != app.SettingsTabSync {
		t.Fatalf("after clicking disabled sync icon, route=%v tab=%q, want settings/sync", s.Current().Kind, s.SettingsTab)
	}

	// Enabled + synced state -> clicking icon invokes OnSyncNow.
	s.Navigate(app.Route{Kind: app.RouteJournals})
	syncNowCalled := false
	s.OnSyncNow = func() { syncNowCalled = true }
	s.SyncEnabled = true
	s.SyncPendingOps = 0
	s.SyncLastSyncedAt = time.Date(2026, 12, 14, 16, 10, 5, 0, time.Local)
	settle(tt)
	if err := tt.Click("已同步 · 上次同步 16:10:05"); err != nil {
		t.Fatalf("click synced icon: %v", err)
	}
	settle(tt)
	if !syncNowCalled {
		t.Fatalf("expected clicking synced icon to trigger OnSyncNow")
	}

	// Pending state -> shows numeric count badge only and triggers sync on click.
	s.SyncPendingOps = 4
	settle(tt)
	if !tt.HasText("4") {
		t.Fatalf("expected pending numeric badge 4, texts=%q", tt.Texts())
	}

	// Error state -> clicking opens Settings -> Cloud Sync tab.
	s.SyncPendingOps = 0
	s.SyncLastError = "connection refused"
	settle(tt)
	if err := tt.Click("同步失败 · connection refused"); err != nil {
		t.Fatalf("click error sync icon: %v", err)
	}
	settle(tt)
	if s.Current().Kind != app.RouteSettings || s.SettingsTab != app.SettingsTabSync {
		t.Fatalf("after clicking error sync icon, route=%v tab=%q, want settings/sync", s.Current().Kind, s.SettingsTab)
	}
}

func TestSettingsLeftTabsNavigation(t *testing.T) {
	s, tt := newTestShell(t)
	s.SetLanguage("zh-Hans")
	s.Navigate(app.Route{Kind: app.RouteSettings})
	settle(tt)

	// Default tab is General: shows language/appearance, hides Typography/Sync/Updates details.
	if !tt.HasText("界面语言") || !tt.HasText("外观模式") {
		t.Fatalf("expected General settings on default tab, texts=%q", tt.Texts())
	}
	if tt.HasText("正文字体") || tt.HasText("同步方式") || tt.HasText("检查更新") {
		t.Fatalf("expected other settings categories hidden on General tab, texts=%q", tt.Texts())
	}

	// Switch to Typography via left tab button.
	if err := tt.Click("排版"); err != nil {
		t.Fatalf("click Typography tab: %v", err)
	}
	settle(tt)
	if s.SettingsTab != app.SettingsTabTypography || !tt.HasText("正文字体") || tt.HasText("界面语言") {
		t.Fatalf("after clicking Typography tab, tab=%q texts=%q", s.SettingsTab, tt.Texts())
	}

	// Switch to Cloud Sync via left tab button.
	if err := tt.Click("多端云同步"); err != nil {
		t.Fatalf("click Cloud Sync tab: %v", err)
	}
	settle(tt)
	if s.SettingsTab != app.SettingsTabSync || !tt.HasText("同步方式") || tt.HasText("正文字体") {
		t.Fatalf("after clicking Cloud Sync tab, tab=%q texts=%q", s.SettingsTab, tt.Texts())
	}

	// Switch to Updates via left tab button.
	if err := tt.Click("软件更新"); err != nil {
		t.Fatalf("click Updates tab: %v", err)
	}
	settle(tt)
	if s.SettingsTab != app.SettingsTabUpdates || !tt.HasText("检查更新") || tt.HasText("同步方式") {
		t.Fatalf("after clicking Updates tab, tab=%q texts=%q", s.SettingsTab, tt.Texts())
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
	s.SetLanguage("zh-Hans")

	// Seed Today's journal with realistic Scheme 2 external link blocks (inline pill + standalone bookmark cards)
	today := s.TodayJournalTitle()
	page, err := s.Store.GetOrCreatePageByTitle(today, true, today)
	if err != nil {
		t.Fatalf("GetOrCreatePageByTitle: %v", err)
	}
	// Replace today's default blocks so the link examples sit cleanly near the top of the viewport
	if existing, err := s.Store.ListBlocksByPage(page.ID); err == nil {
		for _, b := range existing {
			_ = s.Store.DeleteBlock(b.ID)
		}
	}
	xURL := "https://x.com/jiayuan_jy/status/2132016967615967610"
	ytURL := "https://www.youtube.com/watch?v=4QO1Io4IrOE"
	ghURL := "https://github.com/lobehub/lobe-mygo"
	blogURL := "https://sspai.com/post/99887"

	_, _ = s.Store.InsertBlock(store.Block{PageID: page.ID, SortKey: "a0", Content: "## 今日想法与笔记"})
	_, _ = s.Store.InsertBlock(store.Block{PageID: page.ID, SortKey: "a1", Content: "出租车司机说北大出来开出租车的是 ==“垃圾”==。在北京开出租的人形形色色的人都见过吧，怎么会说出这样的话呢，有一点 **特定台词** 和 *剪辑节奏* 的问题，~~其实没必要~~ 较真，用 `RichText` 顺流折行很自然。"})
	_, _ = s.Store.InsertBlock(store.Block{PageID: page.ID, SortKey: "a2", Content: "> 好的大纲工具应该做到：输入时用纯文本，浏览时自动呈现排版、双链和外链预览。"})
	_, _ = s.Store.InsertBlock(store.Block{PageID: page.ID, SortKey: "a3", Content: "早上刷到这篇讨论 " + xURL + "，顺手记到 [[Mora MVP 架构]] 里，也参考了 " + ghURL + " 和 " + blogURL + " 的设计。"})
	_, _ = s.Store.InsertBlock(store.Block{PageID: page.ID, SortKey: "a4", Content: ytURL})

	s.SetURLMeta(store.URLMeta{
		URL:         xURL,
		Title:       "@jiayuan_jy · 本地优先双链大纲工具的交互取舍",
		Description: "把行内链接做成紧凑胶囊、把独占一行的链接渲染成书签卡片，既保留正文节奏又能直观预览内容。",
		SiteName:    "X",
		Author:      "@jiayuan_jy",
		Status:      "ok",
	})
	s.SetURLMeta(store.URLMeta{
		URL:         ytURL,
		Title:       "Building Native macOS Notes Apps in Pure Go with MyGo",
		Description: "GPU-rendered outliner, SQLite WAL + FTS5 instant search, and clean macOS typography without Electron.",
		SiteName:    "YouTube",
		Author:      "Mora Lab",
		ImageData:   makeSyntheticThumbPNG(248, 140),
		Status:      "ok",
	})
	s.SetURLMeta(store.URLMeta{
		URL:      ghURL,
		Title:    "lobehub/lobe-mygo: Native UI components for MyGo",
		SiteName: "GitHub",
		Status:   "ok",
	})
	s.SetURLMeta(store.URLMeta{
		URL:         blogURL,
		Title:       "少数派：高效笔记流指南",
		SiteName:    "少数派",
		FaviconData: makeSyntheticThumbPNG(32, 32),
		Status:      "ok",
	})
	delete(s.Outlines, page.ID)

	s.Appearance = app.AppearanceDark
	s.Navigate(app.Route{Kind: app.RouteJournals})
	settle(tt)
	save("mora-links-dark-zh.png", tt)

	s.Appearance = app.AppearanceLight
	settle(tt)
	save("mora-links-light-zh.png", tt)

	s.SyncEnabled = true
	s.SyncLastSyncedAt = time.Date(2026, 12, 14, 16, 10, 5, 0, time.Local)

	s.OpenSettingsTab(app.SettingsTabGeneral)
	s.AppVersion = "0.2.4"
	s.UpdateStatus = app.UpdateAvailable
	s.UpdateVersion = "0.2.5"
	s.UpdateNotes = "### 更新内容\n\n- **窗口状态记忆**：重新打开窗口时自动恢复上次的尺寸与位置（`StateKey`）\n- **同步状态图标**：左下角以图标展示同步状态与待上传数量\n- **设置分类导航**：设置页拆分左侧分类 Tab，更新日志支持 Markdown 渲染"
	s.UpdateCanAutoInstall = true
	settle(tt)
	save("mora-settings-general-light.png", tt)

	s.OpenSettingsTab(app.SettingsTabSync)
	settle(tt)
	save("mora-settings-sync-light.png", tt)

	s.OpenSettingsTab(app.SettingsTabUpdates)
	settle(tt)
	save("mora-settings-updates-light.png", tt)

	s.Appearance = app.AppearanceDark
	settle(tt)
	save("mora-settings-updates-dark.png", tt)
}
