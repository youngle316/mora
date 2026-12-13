package store

import (
	"path/filepath"
	"testing"
)

func TestSwitchDataDirMigratesAndPreservesExisting(t *testing.T) {
	dirA := filepath.Join(t.TempDir(), "vaultA")
	dirB := filepath.Join(t.TempDir(), "vaultB")

	stA, err := Open(filepath.Join(dirA, "mora.db"))
	if err != nil {
		t.Fatalf("Open A: %v", err)
	}
	if _, err := stA.CreatePage("仅在 A 的页面"); err != nil {
		t.Fatalf("CreatePage: %v", err)
	}

	// Switching to an empty folder B migrates A's data via VACUUM INTO.
	stB, existed, err := SwitchDataDir(stA, dirB)
	if err != nil {
		t.Fatalf("SwitchDataDir A->B: %v", err)
	}
	defer stB.Close()
	if existed {
		t.Errorf("expected existed=false for fresh folder B")
	}
	if filepath.Dir(stB.Path()) != dirB {
		t.Errorf("new path = %q, want dir %q", stB.Path(), dirB)
	}

	pages, err := stB.ListPages()
	if err != nil {
		t.Fatalf("ListPages B: %v", err)
	}
	found := false
	for _, p := range pages {
		if p.Title == "仅在 A 的页面" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("migrated page not found in folder B")
	}

	// Switching to a folder that already has mora.db opens it without overwriting.
	if _, err := stB.CreatePage("只在 B 新增的页面"); err != nil {
		t.Fatalf("CreatePage B: %v", err)
	}
	stBack, existedBack, err := SwitchDataDir(stB, dirA)
	if err != nil {
		t.Fatalf("SwitchDataDir B->A: %v", err)
	}
	defer stBack.Close()
	if !existedBack {
		t.Errorf("expected existed=true when reopening folder A")
	}
	pagesA, _ := stBack.ListPages()
	for _, p := range pagesA {
		if p.Title == "只在 B 新增的页面" {
			t.Errorf("folder A should not have been overwritten by folder B")
		}
	}
}
