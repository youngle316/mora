package syncengine

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yanglele/mora/internal/store"
)

func openTestDevice(t *testing.T, name string) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), name+".db"))
	if err != nil {
		t.Fatalf("open %s: %v", name, err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestHLCOrderingAndObserve(t *testing.T) {
	c1 := store.NewHLCClock("mac001", "")
	c2 := store.NewHLCClock("ios002", "")

	a := c1.Next()
	b := c1.Next()
	if store.CompareHLC(a, b) >= 0 {
		t.Fatalf("expected strictly monotonic HLC: %q >= %q", a, b)
	}

	// Simulate a future clock from another device; Observe must advance local clock ahead of it.
	future := "9999999999999-0005-remote"
	c2.Observe(future)
	after := c2.Next()
	if store.CompareHLC(after, future) <= 0 {
		t.Fatalf("after Observe(%q), Next() = %q should sort strictly after remote", future, after)
	}
}

func TestBidirectionalSyncFullData(t *testing.T) {
	ctx := context.Background()
	remote := NewMemoryRemote()

	mac := openTestDevice(t, "mac")
	iphone := openTestDevice(t, "iphone")
	macSync := New(mac, remote, Options{})
	iosSync := New(iphone, remote, Options{})

	// Mac creates a wiki page, attribute, outline block with [[link]] and TODO task, and favorites it.
	page, err := mac.CreatePage("Sync Architecture")
	if err != nil {
		t.Fatalf("CreatePage: %v", err)
	}
	if err := mac.SetPageFavorite(page.ID, true); err != nil {
		t.Fatalf("SetPageFavorite: %v", err)
	}
	if _, err := mac.UpsertPageAttribute(store.PageAttribute{
		PageID: page.ID,
		Key:    "Status",
		Type:   "select",
		Value:  "Active",
	}); err != nil {
		t.Fatalf("UpsertPageAttribute: %v", err)
	}
	blk, err := mac.InsertBlock(store.Block{
		PageID:  page.ID,
		SortKey: store.KeyBetween("", ""),
		Content: "TODO Ship [[Cloud Sync]] protocol p1 2026-12-20",
	})
	if err != nil {
		t.Fatalf("InsertBlock: %v", err)
	}

	// Mac pushes -> iPhone pulls.
	r1, err := macSync.SyncOnce(ctx)
	if err != nil {
		t.Fatalf("mac SyncOnce: %v", err)
	}
	if !r1.PushedSnapshot {
		t.Fatalf("expected initial bootstrap snapshot push, got %+v", r1)
	}

	r2, err := iosSync.SyncOnce(ctx)
	if err != nil {
		t.Fatalf("iphone SyncOnce: %v", err)
	}
	if !r2.PulledSnapshot || r2.AppliedOps == 0 {
		t.Fatalf("expected iphone to pull bootstrap snapshot, got %+v", r2)
	}

	// Verify iPhone has page, favorite flag, attributes, blocks, FTS5 search, backlinks, and tasks.
	pages, err := iphone.ListPages()
	if err != nil {
		t.Fatalf("iphone ListPages: %v", err)
	}
	var syncedPage *store.Page
	var cloudPage *store.Page
	for i := range pages {
		if pages[i].ID == page.ID {
			syncedPage = &pages[i]
		}
		if pages[i].Title == "Cloud Sync" {
			cloudPage = &pages[i]
		}
	}
	if syncedPage == nil || !syncedPage.IsFavorite {
		t.Fatalf("iphone missing synced favorite page: %+v", syncedPage)
	}
	if cloudPage == nil {
		t.Fatalf("iphone missing linked target page [[Cloud Sync]]")
	}

	attrs, err := iphone.ListPageAttributes(page.ID)
	if err != nil || len(attrs) != 1 || attrs[0].Value != "Active" {
		t.Fatalf("iphone attributes = %+v, err=%v", attrs, err)
	}

	blocks, err := iphone.ListBlocksByPage(page.ID)
	if err != nil || len(blocks) != 1 || blocks[0].ID != blk.ID {
		t.Fatalf("iphone blocks = %+v, err=%v", blocks, err)
	}

	// Derived indexes (FTS5, backlinks, tasks) must be automatically rebuilt on iPhone.
	hits, err := iphone.SearchBlocks("protocol", 10)
	if err != nil || len(hits) == 0 || hits[0].ID != blk.ID {
		t.Fatalf("iphone FTS5 SearchBlocks('protocol') = %+v, err=%v", hits, err)
	}
	backlinks, err := iphone.ListBacklinks(cloudPage.ID)
	if err != nil || len(backlinks) != 1 || backlinks[0].BlockID != blk.ID {
		t.Fatalf("iphone backlinks for Cloud Sync = %+v, err=%v", backlinks, err)
	}
	tasks, err := iphone.ListTasks("todo")
	if err != nil {
		t.Fatalf("iphone ListTasks: %v", err)
	}
	foundTask := false
	for _, tk := range tasks {
		if tk.BlockID == blk.ID && tk.Priority == 1 && tk.Due == "2026-12-20" {
			foundTask = true
		}
	}
	if !foundTask {
		t.Fatalf("iphone missing synced task for block %s in %+v", blk.ID, tasks)
	}

	// iPhone toggles the task done -> syncs back to Mac.
	if _, err := iphone.ToggleTask(blk.ID); err != nil {
		t.Fatalf("iphone ToggleTask: %v", err)
	}
	if _, err := iosSync.SyncOnce(ctx); err != nil {
		t.Fatalf("iphone push: %v", err)
	}
	if _, err := macSync.SyncOnce(ctx); err != nil {
		t.Fatalf("mac pull: %v", err)
	}
	macBlocks, err := mac.ListBlocksByPage(page.ID)
	if err != nil || len(macBlocks) != 1 || !strings.HasPrefix(macBlocks[0].Content, "DONE ") {
		t.Fatalf("mac did not receive DONE toggle: %+v, err=%v", macBlocks, err)
	}
}

func TestFieldLevelConcurrentMerge(t *testing.T) {
	ctx := context.Background()
	remote := NewMemoryRemote()

	mac := openTestDevice(t, "mac")
	iphone := openTestDevice(t, "iphone")
	macSync := New(mac, remote, Options{})
	iosSync := New(iphone, remote, Options{})

	page, _ := mac.CreatePage("Field Merge")
	k1 := store.KeyBetween("", "")
	k2 := store.KeyBetween(k1, "")
	b1, _ := mac.InsertBlock(store.Block{PageID: page.ID, SortKey: k1, Content: "Parent block"})
	b2, _ := mac.InsertBlock(store.Block{PageID: page.ID, SortKey: k2, Content: "Original text"})

	// Initial sync so both devices start from identical state.
	if _, err := macSync.SyncOnce(ctx); err != nil {
		t.Fatalf("mac init sync: %v", err)
	}
	if _, err := iosSync.SyncOnce(ctx); err != nil {
		t.Fatalf("ios init sync: %v", err)
	}

	// Offline concurrent edits to different fields of the same block b2:
	// - Mac edits b2's text content
	// - iPhone indents b2 under b1 (changes parent_id + sort_key)
	if err := mac.UpdateBlockContent(b2.ID, "Edited content from Mac"); err != nil {
		t.Fatalf("mac UpdateBlockContent: %v", err)
	}
	if err := iphone.MoveBlock(b2.ID, b1.ID, store.KeyBetween("", "")); err != nil {
		t.Fatalf("iphone MoveBlock: %v", err)
	}

	// Sync both ways (Mac push, iPhone pull+push, Mac pull).
	if _, err := macSync.SyncOnce(ctx); err != nil {
		t.Fatalf("mac push: %v", err)
	}
	rIOS, err := iosSync.SyncOnce(ctx)
	if err != nil {
		t.Fatalf("ios sync: %v", err)
	}
	rMac, err := macSync.SyncOnce(ctx)
	if err != nil {
		t.Fatalf("mac pull: %v", err)
	}
	if rIOS.Conflicts != 0 || rMac.Conflicts != 0 {
		t.Fatalf("expected 0 conflicts for disjoint field edits, got ios=%d mac=%d", rIOS.Conflicts, rMac.Conflicts)
	}

	// Both devices must preserve BOTH Mac's edited content AND iPhone's indentation under b1!
	for name, st := range map[string]*store.Store{"mac": mac, "iphone": iphone} {
		blks, err := st.ListBlocksByPage(page.ID)
		if err != nil {
			t.Fatalf("%s ListBlocksByPage: %v", name, err)
		}
		var got *store.Block
		for i := range blks {
			if blks[i].ID == b2.ID {
				got = &blks[i]
			}
		}
		if got == nil {
			t.Fatalf("%s missing block %s", name, b2.ID)
		}
		if got.Content != "Edited content from Mac" {
			t.Fatalf("%s content = %q, want Mac edit preserved", name, got.Content)
		}
		if got.ParentID != b1.ID {
			t.Fatalf("%s parent_id = %q, want %q (iPhone indent preserved)", name, got.ParentID, b1.ID)
		}
	}
}

func TestOfflineConcurrentContentConflictPreservesBothVersions(t *testing.T) {
	ctx := context.Background()
	remote := NewMemoryRemote()

	mac := openTestDevice(t, "mac")
	iphone := openTestDevice(t, "iphone")
	macSync := New(mac, remote, Options{})
	iosSync := New(iphone, remote, Options{})

	page, _ := mac.CreatePage("Conflict Page")
	blk, _ := mac.InsertBlock(store.Block{PageID: page.ID, SortKey: store.KeyBetween("", ""), Content: "Shared baseline"})

	// Converge initial baseline.
	_, _ = macSync.SyncOnce(ctx)
	_, _ = iosSync.SyncOnce(ctx)

	// Both devices go offline and edit the SAME block's content simultaneously.
	if err := mac.UpdateBlockContent(blk.ID, "Version written on Mac"); err != nil {
		t.Fatalf("mac edit: %v", err)
	}
	if err := iphone.UpdateBlockContent(blk.ID, "Version written on iPhone"); err != nil {
		t.Fatalf("iphone edit: %v", err)
	}

	// Bidirectional sync.
	_, err := macSync.SyncOnce(ctx)
	if err != nil {
		t.Fatalf("mac push: %v", err)
	}
	rIOS, err := iosSync.SyncOnce(ctx)
	if err != nil {
		t.Fatalf("ios sync: %v", err)
	}
	rMac, err := macSync.SyncOnce(ctx)
	if err != nil {
		t.Fatalf("mac pull: %v", err)
	}
	if rIOS.Conflicts == 0 || rMac.Conflicts == 0 {
		t.Fatalf("expected conflict detection on both sides, got ios=%d mac=%d", rIOS.Conflicts, rMac.Conflicts)
	}

	// Both devices must converge to identical winning content AND preserve the losing text in a child conflict block.
	macBlocks, _ := mac.ListBlocksByPage(page.ID)
	iosBlocks, _ := iphone.ListBlocksByPage(page.ID)
	if len(macBlocks) != 2 || len(iosBlocks) != 2 {
		t.Fatalf("expected 2 blocks (winner + conflict child), got mac=%d ios=%d", len(macBlocks), len(iosBlocks))
	}

	checkTexts := func(name string, blks []store.Block) (winner string, conflictChild string) {
		for _, b := range blks {
			if b.ID == blk.ID {
				winner = b.Content
			} else if b.ParentID == blk.ID && strings.HasPrefix(b.Content, "[Sync Conflict] ") {
				conflictChild = b.Content
			}
		}
		if winner == "" || conflictChild == "" {
			t.Fatalf("%s missing winner or conflict child in %+v", name, blks)
		}
		combined := winner + " | " + conflictChild
		if !strings.Contains(combined, "Version written on Mac") || !strings.Contains(combined, "Version written on iPhone") {
			t.Fatalf("%s lost one of the concurrent edits: %q", name, combined)
		}
		return winner, conflictChild
	}

	wMac, cMac := checkTexts("mac", macBlocks)
	wIOS, cIOS := checkTexts("iphone", iosBlocks)
	if wMac != wIOS || cMac != cIOS {
		t.Fatalf("devices did not converge identically: mac=(%q, %q) vs ios=(%q, %q)", wMac, cMac, wIOS, cIOS)
	}
}

func TestSoftDeleteAndUndoResurrectionSync(t *testing.T) {
	ctx := context.Background()
	remote := NewMemoryRemote()

	mac := openTestDevice(t, "mac")
	iphone := openTestDevice(t, "iphone")
	macSync := New(mac, remote, Options{})
	iosSync := New(iphone, remote, Options{})

	page, _ := mac.CreatePage("Undo Sync")
	b1, _ := mac.InsertBlock(store.Block{PageID: page.ID, SortKey: store.KeyBetween("", ""), Content: "Keep me"})
	b2, _ := mac.InsertBlock(store.Block{PageID: page.ID, SortKey: store.KeyBetween(b1.SortKey, ""), Content: "Ephemeral block zzz"})

	_, _ = macSync.SyncOnce(ctx)
	_, _ = iosSync.SyncOnce(ctx)

	// Mac deletes b2 -> syncs tombstone to iPhone.
	if err := mac.DeleteBlock(b2.ID); err != nil {
		t.Fatalf("DeleteBlock: %v", err)
	}
	_, _ = macSync.SyncOnce(ctx)
	_, _ = iosSync.SyncOnce(ctx)

	iosBlocks, _ := iphone.ListBlocksByPage(page.ID)
	if len(iosBlocks) != 1 || iosBlocks[0].ID != b1.ID {
		t.Fatalf("expected b2 deleted on iPhone, got %+v", iosBlocks)
	}
	if hits, _ := iphone.SearchBlocks("Ephemeral", 10); len(hits) != 0 {
		t.Fatalf("expected deleted block removed from iPhone FTS5, got %+v", hits)
	}

	// Mac hits Undo (ReplacePageBlocks restores b2 with its original ID) -> syncs resurrection to iPhone.
	if err := mac.ReplacePageBlocks(page.ID, []store.Block{b1, b2}); err != nil {
		t.Fatalf("ReplacePageBlocks undo: %v", err)
	}
	_, _ = macSync.SyncOnce(ctx)
	_, _ = iosSync.SyncOnce(ctx)

	iosBlocks, _ = iphone.ListBlocksByPage(page.ID)
	if len(iosBlocks) != 2 {
		t.Fatalf("expected b2 resurrected on iPhone after undo sync, got %+v", iosBlocks)
	}
	if hits, _ := iphone.SearchBlocks("Ephemeral", 10); len(hits) != 1 {
		t.Fatalf("expected resurrected block back in iPhone FTS5, got %+v", hits)
	}
}

func TestOfflineSameDayJournalConvergence(t *testing.T) {
	ctx := context.Background()
	remote := NewMemoryRemote()

	mac := openTestDevice(t, "mac")
	iphone := openTestDevice(t, "iphone")
	macSync := New(mac, remote, Options{})
	iosSync := New(iphone, remote, Options{})

	day := "2026-12-31"
	pMac, err := mac.GetOrCreatePageByTitle(day, true, day)
	if err != nil {
		t.Fatalf("mac journal: %v", err)
	}
	pIOS, err := iphone.GetOrCreatePageByTitle(day, true, day)
	if err != nil {
		t.Fatalf("iphone journal: %v", err)
	}
	if pMac.ID != store.JournalPageID(day) || pMac.ID != pIOS.ID {
		t.Fatalf("journal page IDs should be deterministic: mac=%q ios=%q", pMac.ID, pIOS.ID)
	}

	_, _ = mac.InsertBlock(store.Block{PageID: pMac.ID, SortKey: store.KeyBetween("", ""), Content: "Morning note from Mac"})
	_, _ = iphone.InsertBlock(store.Block{PageID: pIOS.ID, SortKey: store.KeyBetween("", ""), Content: "Afternoon note from iPhone"})

	if _, err := macSync.SyncOnce(ctx); err != nil {
		t.Fatalf("mac sync: %v", err)
	}
	if _, err := iosSync.SyncOnce(ctx); err != nil {
		t.Fatalf("ios sync: %v", err)
	}
	if _, err := macSync.SyncOnce(ctx); err != nil {
		t.Fatalf("mac pull: %v", err)
	}

	for name, st := range map[string]*store.Store{"mac": mac, "iphone": iphone} {
		blks, err := st.ListBlocksByPage(pMac.ID)
		if err != nil {
			t.Fatalf("%s ListBlocksByPage: %v", name, err)
		}
		if len(blks) != 2 {
			t.Fatalf("%s expected 2 merged journal blocks, got %d: %+v", name, len(blks), blks)
		}
	}
}

func TestSnapshotCompactionAndThirdDeviceColdStart(t *testing.T) {
	ctx := context.Background()
	remote := NewMemoryRemote()

	mac := openTestDevice(t, "mac")
	// Set a small compaction threshold so 3 sync batches trigger compaction.
	macSync := New(mac, remote, Options{CompactThreshold: 3})

	page, _ := mac.CreatePage("Compaction Test")
	_, _ = macSync.SyncOnce(ctx) // bootstrap snapshot

	var compacted bool
	for i := 0; i < 4; i++ {
		_, err := mac.InsertBlock(store.Block{
			PageID:  page.ID,
			SortKey: store.KeyBetween("", ""),
			Content: "Entry #" + string(rune('A'+i)),
		})
		if err != nil {
			t.Fatalf("InsertBlock %d: %v", i, err)
		}
		rep, err := macSync.SyncOnce(ctx)
		if err != nil {
			t.Fatalf("SyncOnce %d: %v", i, err)
		}
		if rep.Compacted {
			compacted = true
		}
	}
	if !compacted {
		t.Fatalf("expected SyncOnce to compact remote op batches into a fresh snapshot")
	}

	// Cold-start a brand-new 3rd device (iPad) from compacted snapshot + any trailing ops.
	ipad := openTestDevice(t, "ipad")
	ipadSync := New(ipad, remote, Options{CompactThreshold: 3})
	rep, err := ipadSync.SyncOnce(ctx)
	if err != nil {
		t.Fatalf("ipad SyncOnce: %v", err)
	}
	if !rep.PulledSnapshot {
		t.Fatalf("expected ipad cold start to pull compacted snapshot, got %+v", rep)
	}
	blks, err := ipad.ListBlocksByPage(page.ID)
	if err != nil || len(blks) != 4 {
		t.Fatalf("ipad expected 4 blocks after cold start, got %d (err=%v)", len(blks), err)
	}
}

func TestLocalDirRemoteEndToEnd(t *testing.T) {
	ctx := context.Background()
	syncDir := filepath.Join(t.TempDir(), "mora-sync")
	remoteMac := NewLocalDirRemote(syncDir)
	remoteIOS := NewLocalDirRemote(syncDir)

	mac := openTestDevice(t, "mac-dir")
	iphone := openTestDevice(t, "ios-dir")
	macSync := New(mac, remoteMac, Options{})
	iosSync := New(iphone, remoteIOS, Options{})

	page, _ := mac.CreatePage("Local Folder Sync")
	_, _ = mac.InsertBlock(store.Block{PageID: page.ID, SortKey: "V", Content: "Synced via atomic local files"})

	if _, err := macSync.SyncOnce(ctx); err != nil {
		t.Fatalf("mac local dir sync: %v", err)
	}
	if _, err := iosSync.SyncOnce(ctx); err != nil {
		t.Fatalf("ios local dir sync: %v", err)
	}
	blks, err := iphone.ListBlocksByPage(page.ID)
	if err != nil || len(blks) != 1 || blks[0].Content != "Synced via atomic local files" {
		t.Fatalf("iphone blocks via LocalDirRemote = %+v, err=%v", blks, err)
	}
}

func TestLegacyUUIDJournalAndSameTitleMergeNoConflictPage(t *testing.T) {
	ctx := context.Background()
	remote := NewMemoryRemote()

	// 1. Simulate an existing Mac DB with a legacy UUID journal page ("2026-12-12")
	//    and an empty duplicate "2026-12-12 (conflict)" page created before this fix.
	macPath := filepath.Join(t.TempDir(), "legacy-mac.db")
	mac1, err := store.Open(macPath)
	if err != nil {
		t.Fatalf("open mac1: %v", err)
	}
	// Inject legacy UUID journal + conflict duplicate directly via raw snapshot apply / SQL.
	legacyID := "page-01a27012-legacy-uuid"
	_, err = mac1.ApplySyncSnapshot(store.SyncSnapshot{
		Pages: []store.SyncPageRecord{
			{ID: "page-journal-2026-12-12", Title: "2026-12-12 (conflict)", IsJournal: true, JournalDay: "2026-12-12", SyncHLC: "1797220126525-0000-ios"},
		},
	})
	if err != nil {
		t.Fatalf("seed conflict journal: %v", err)
	}
	// Add real user note on canonical page and verify reopening normalizes title cleanly.
	_, err = mac1.InsertBlock(store.Block{PageID: "page-journal-2026-12-12", SortKey: "V", Content: "Real note on Dec 12"})
	if err != nil {
		t.Fatalf("insert real note: %v", err)
	}
	_ = mac1.Close()

	// Reopening runs migrate() -> normalizeJournalPages(), clearing any "(conflict)" title.
	mac, err := store.Open(macPath)
	if err != nil {
		t.Fatalf("reopen mac: %v", err)
	}
	defer mac.Close()

	pages, _ := mac.ListPages()
	for _, p := range pages {
		if strings.Contains(p.Title, "(conflict)") {
			t.Fatalf("expected conflict suffix cleaned on reopen, still saw %+v", p)
		}
	}

	// 2. Simulate an incoming remote batch from an older device whose journal still has legacyUUID.
	iphone := openTestDevice(t, "same-title-ios")
	_, err = iphone.ApplyRemoteOps([]store.OutboxOp{
		{
			HLC:    "1797220200000-0001-oldmac",
			Table:  "pages",
			RowID:  legacyID,
			Kind:   "upsert",
			Payload: map[string]any{
				"title":       "2026-12-12",
				"is_journal":  true,
				"journal_day": "2026-12-12",
			},
		},
		{
			HLC:   "1797220200001-0001-oldmac",
			Table: "blocks",
			RowID: "blk-legacy-note-1",
			Kind:  "upsert",
			Payload: map[string]any{
				"page_id":  legacyID,
				"sort_key": "V",
				"content":  "Note from legacy UUID journal",
			},
		},
	}, "ops/oldmac/test.jsonl.gz")
	if err != nil {
		t.Fatalf("ApplyRemoteOps legacy journal: %v", err)
	}
	blks, err := iphone.ListBlocksByPage("page-journal-2026-12-12")
	if err != nil || len(blks) != 1 || blks[0].Content != "Note from legacy UUID journal" {
		t.Fatalf("expected legacy UUID block folded into canonical journal page, got %+v (err=%v)", blks, err)
	}

	// 3. Simulate two devices offline creating the SAME normal page title ("Shared Ideas") independently.
	macPage, err := mac.CreatePage("Shared Ideas")
	if err != nil {
		t.Fatalf("mac CreatePage: %v", err)
	}
	_, _ = mac.InsertBlock(store.Block{PageID: macPage.ID, SortKey: "V", Content: "Idea from Mac"})

	iosPage, err := iphone.CreatePage("Shared Ideas")
	if err != nil {
		t.Fatalf("iphone CreatePage: %v", err)
	}
	_, _ = iphone.InsertBlock(store.Block{PageID: iosPage.ID, SortKey: "V", Content: "Idea from iPhone"})

	macSync := New(mac, remote, Options{})
	iosSync := New(iphone, remote, Options{})
	if _, err := macSync.SyncOnce(ctx); err != nil {
		t.Fatalf("mac sync: %v", err)
	}
	if _, err := iosSync.SyncOnce(ctx); err != nil {
		t.Fatalf("ios sync: %v", err)
	}
	if _, err := macSync.SyncOnce(ctx); err != nil {
		t.Fatalf("mac pull: %v", err)
	}

	// Neither device should have any "(conflict)" page, and both should have both ideas under "Shared Ideas"!
	for name, st := range map[string]*store.Store{"mac": mac, "iphone": iphone} {
		ps, _ := st.ListPages()
		var sharedID string
		for _, p := range ps {
			if strings.Contains(p.Title, "(conflict)") {
				t.Fatalf("%s unexpectedly created conflict page: %+v", name, p)
			}
			if p.Title == "Shared Ideas" {
				sharedID = p.ID
			}
		}
		if sharedID == "" {
			t.Fatalf("%s missing Shared Ideas page", name)
		}
		sBlks, _ := st.ListBlocksByPage(sharedID)
		if len(sBlks) != 2 {
			t.Fatalf("%s expected 2 merged blocks in Shared Ideas, got %d: %+v", name, len(sBlks), sBlks)
		}
	}
}

func TestSameDeviceStaleReplayProducesZeroConflicts(t *testing.T) {
	ctx := context.Background()
	remote := NewMemoryRemote()

	mac := openTestDevice(t, "mac")
	iphone := openTestDevice(t, "iphone")
	macSync := New(mac, remote, Options{CompactThreshold: 100})
	iosSync := New(iphone, remote, Options{CompactThreshold: 100})

	page, _ := mac.CreatePage("No False Conflict")
	blk, _ := mac.InsertBlock(store.Block{PageID: page.ID, SortKey: "V", Content: "Draft text https://bilibili.com/v1"})
	// Bootstrap snapshot + initial push.
	if _, err := macSync.SyncOnce(ctx); err != nil {
		t.Fatalf("mac bootstrap: %v", err)
	}

	// Mac edits the same block twice in separate batches (moving the link from end to start).
	_ = mac.UpdateBlockContent(blk.ID, "Edited text https://bilibili.com/v1")
	if _, err := macSync.SyncOnce(ctx); err != nil {
		t.Fatalf("mac push 1: %v", err)
	}
	_ = mac.UpdateBlockContent(blk.ID, "https://bilibili.com/v1 Edited text")
	if _, err := macSync.SyncOnce(ctx); err != nil {
		t.Fatalf("mac push 2: %v", err)
	}

	// Now suppose a fresh snapshot was exported after push 2 while older ops still exist on remote,
	// or older ops from the same Mac device are replayed out of order on iPhone.
	if err := macSync.compact(ctx, Manifest{}); err != nil {
		t.Fatalf("mac compact: %v", err)
	}

	// Simulate an older same-device op arriving after iPhone already has the latest snapshot.
	rep, err := iosSync.SyncOnce(ctx)
	if err != nil {
		t.Fatalf("ios sync: %v", err)
	}
	if rep.Conflicts != 0 {
		t.Fatalf("expected 0 conflicts on fresh iPhone sync, got %d", rep.Conflicts)
	}
	staleOp := store.OutboxOp{
		HLC:      "0000000000001-0001-" + mac.DeviceID(),
		DeviceID: mac.DeviceID(),
		Table:    "blocks",
		RowID:    blk.ID,
		Kind:     "upsert",
		BaseHLC:  "0000000000000-0001-" + mac.DeviceID(),
		Payload: map[string]any{
			"page_id":    page.ID,
			"content":    "Edited text https://bilibili.com/v1",
			"updated_at": int64(1),
		},
	}
	res, err := iphone.ApplyRemoteOps([]store.OutboxOp{staleOp}, "ops/stale-same-device.jsonl.gz")
	if err != nil {
		t.Fatalf("ApplyRemoteOps stale: %v", err)
	}
	if res.Conflicts != 0 {
		t.Fatalf("expected 0 conflicts when replaying stale op from same device, got %d", res.Conflicts)
	}
	blks, _ := iphone.ListBlocksByPage(page.ID)
	if len(blks) != 1 || blks[0].Content != "https://bilibili.com/v1 Edited text" {
		t.Fatalf("expected single clean block with latest content, got %+v", blks)
	}
}

func TestRapidOfflineEditBurstCoalescesToSingleConflictBlock(t *testing.T) {
	ctx := context.Background()
	remote := NewMemoryRemote()

	mac := openTestDevice(t, "mac")
	iphone := openTestDevice(t, "iphone")
	macSync := New(mac, remote, Options{})
	iosSync := New(iphone, remote, Options{})

	page, _ := mac.CreatePage("Burst Conflict")
	blk, _ := mac.InsertBlock(store.Block{PageID: page.ID, SortKey: "V", Content: "Base"})
	_, _ = macSync.SyncOnce(ctx)
	_, _ = iosSync.SyncOnce(ctx)

	// Mac types 5 rapid keystrokes offline, while iPhone also edits the same block later offline.
	_ = mac.UpdateBlockContent(blk.ID, "Mac 1")
	_ = mac.UpdateBlockContent(blk.ID, "Mac 12")
	_ = mac.UpdateBlockContent(blk.ID, "Mac 123")
	_ = mac.UpdateBlockContent(blk.ID, "Mac 1234")
	_ = mac.UpdateBlockContent(blk.ID, "Mac final")

	time.Sleep(5 * time.Millisecond)
	_ = iphone.UpdateBlockContent(blk.ID, "iPhone final")

	_, _ = macSync.SyncOnce(ctx)
	_, _ = iosSync.SyncOnce(ctx)
	_, _ = macSync.SyncOnce(ctx)

	for name, st := range map[string]*store.Store{"mac": mac, "iphone": iphone} {
		blks, _ := st.ListBlocksByPage(page.ID)
		if len(blks) != 2 {
			t.Fatalf("%s expected exactly 2 blocks (winner + 1 conflict child), got %d: %+v", name, len(blks), blks)
		}
		var conflictText string
		for _, b := range blks {
			if strings.HasPrefix(b.Content, "[Sync Conflict] ") {
				conflictText = b.Content
			}
		}
		if conflictText != "[Sync Conflict] Mac final" {
			t.Fatalf("%s expected single coalesced conflict child '[Sync Conflict] Mac final', got %q", name, conflictText)
		}
	}
}
