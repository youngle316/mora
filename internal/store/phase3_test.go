package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/yanglele/mora/internal/parser"
)

func TestAttributesViaAttributeBacklinksAndUsage(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "mora.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	// Seeded page-welcome has attribute Related = [[Mora MVP 架构]]
	mvp, err := st.GetOrCreatePageByTitle("Mora MVP 架构", false, "")
	if err != nil {
		t.Fatalf("GetOrCreatePageByTitle: %v", err)
	}
	bls, err := st.ListBacklinks(mvp.ID)
	if err != nil {
		t.Fatalf("ListBacklinks: %v", err)
	}
	foundViaAttr := false
	for _, bl := range bls {
		if bl.ViaAttribute == "Related" && bl.SourceTitle == "Mora 使用指南" {
			foundViaAttr = true
		}
	}
	if !foundViaAttr {
		t.Fatalf("expected via_attribute='Related' backlink from Mora 使用指南, got %+v", bls)
	}

	usage, err := st.AttributeKeyUsage()
	if err != nil {
		t.Fatalf("AttributeKeyUsage: %v", err)
	}
	if usage["Type"] < 2 {
		t.Errorf("Type usage = %d, want >= 2", usage["Type"])
	}

	// Add and delete a custom attribute linking to a new target page
	created, err := st.UpsertPageAttribute(PageAttribute{
		PageID: mvp.ID,
		Key:    "Owner",
		Type:   "page_ref",
		Value:  "YangLeLe",
	})
	if err != nil {
		t.Fatalf("UpsertPageAttribute: %v", err)
	}
	ownerPage, err := st.GetOrCreatePageByTitle("YangLeLe", false, "")
	if err != nil {
		t.Fatalf("GetOrCreatePageByTitle owner: %v", err)
	}
	ownerBls, err := st.ListBacklinks(ownerPage.ID)
	if err != nil || len(ownerBls) != 1 || ownerBls[0].ViaAttribute != "Owner" {
		t.Fatalf("expected 1 via_attribute=Owner backlink, got %+v (err=%v)", ownerBls, err)
	}

	if err := st.DeletePageAttribute(created.ID); err != nil {
		t.Fatalf("DeletePageAttribute: %v", err)
	}
	ownerBlsAfter, _ := st.ListBacklinks(ownerPage.ID)
	if len(ownerBlsAfter) != 0 {
		t.Errorf("expected 0 backlinks after deleting attribute, got %d", len(ownerBlsAfter))
	}
}

func TestTasksParsingListAndToggle(t *testing.T) {
	ref := time.Date(2026, 12, 13, 10, 0, 0, 0, time.Local) // Sunday
	q := parser.ParseQuickTask("Send invoice next Fri p1", ref)
	if !q.IsTask || q.Priority != 1 || q.Due != "2026-12-18" || q.Title != "Send invoice" {
		t.Fatalf("ParseQuickTask = %+v", q)
	}

	st, err := Open(filepath.Join(t.TempDir(), "mora.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	openTasks, err := st.ListTasks("todo")
	if err != nil {
		t.Fatalf("ListTasks todo: %v", err)
	}
	if len(openTasks) < 2 {
		t.Fatalf("expected >= 2 seeded open tasks, got %d", len(openTasks))
	}

	// Toggle first task -> DONE
	firstID := openTasks[0].BlockID
	nextContent, err := st.ToggleTask(firstID)
	if err != nil {
		t.Fatalf("ToggleTask: %v", err)
	}
	if !parser.ParseBlockTask(nextContent, ref).IsTask || parser.ParseBlockTask(nextContent, ref).Status != "done" {
		t.Fatalf("after ToggleTask, content = %q, want done", nextContent)
	}

	doneTasks, err := st.ListTasks("done")
	if err != nil {
		t.Fatalf("ListTasks done: %v", err)
	}
	if len(doneTasks) != 1 || doneTasks[0].BlockID != firstID {
		t.Fatalf("doneTasks = %+v, want [%s]", doneTasks, firstID)
	}
}
