package main

import (
	"log"
	"path/filepath"
	"sync"

	"github.com/egoist/mygo"
	"github.com/yanglele/mora/internal/app"
	"github.com/yanglele/mora/internal/netmeta"
	"github.com/yanglele/mora/internal/store"
	moraui "github.com/yanglele/mora/internal/ui"
	"github.com/yanglele/mora/locales"
	"github.com/yanglele/mora/resources"
)

func main() {
	defDir, _ := store.DefaultDataDir()
	dbPath, err := store.ResolveDBPath()
	if err != nil {
		log.Fatalf("resolve db path: %v", err)
	}
	st, err := store.Open(dbPath)
	if err != nil {
		log.Fatalf("open sqlite db: %v", err)
	}
	var storeMu sync.RWMutex
	defer func() {
		storeMu.RLock()
		cur := st
		storeMu.RUnlock()
		if cur != nil {
			_ = cur.Close()
		}
	}()

	fetcher := netmeta.New()
	state := app.New(st)
	state.DefaultDataDir = defDir
	state.OnRevealDataDir = func(path string) {
		if path != "" && path != ":memory:" {
			mygo.Shell.ShowItemInFolder(path)
		}
	}
	state.OnOpenURL = func(rawURL string) {
		if rawURL != "" {
			_ = mygo.Shell.OpenExternal(rawURL)
		}
	}

	installMenu := func(win *mygo.Window) {
		m := locales.In(state.Language)
		mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
			{Role: mygo.RoleAppMenu},
			{Role: mygo.RoleFileMenu},
			{
				Label: m.MenuEdit(),
				Submenu: []*mygo.MenuItem{
					{
						ID:          "edit-undo",
						Label:       m.MenuUndo(),
						Accelerator: "CmdOrCtrl+Z",
						Click: func(_ *mygo.MenuItem, w *mygo.Window) {
							target := w
							if target == nil {
								target = win
							}
							if target != nil {
								target.Update(func() {
									if !state.CmdKOpen && !state.NewPageOpen {
										state.Undo()
									}
								})
							}
						},
					},
					{
						ID:          "edit-redo",
						Label:       m.MenuRedo(),
						Accelerator: "Shift+CmdOrCtrl+Z",
						Click: func(_ *mygo.MenuItem, w *mygo.Window) {
							target := w
							if target == nil {
								target = win
							}
							if target != nil {
								target.Update(func() {
									if !state.CmdKOpen && !state.NewPageOpen {
										state.Redo()
									}
								})
							}
						},
					},
					mygo.Separator(),
					{Role: mygo.RoleCut},
					{Role: mygo.RoleCopy},
					{Role: mygo.RolePaste},
					{Role: mygo.RolePasteAndMatchStyle},
					{Role: mygo.RoleDelete},
					{Role: mygo.RoleSelectAll},
				},
			},
			{Role: mygo.RoleViewMenu},
			{Role: mygo.RoleWindowMenu},
		}))
	}

	mygo.App.WhenReady(func() {
		if state.Language != "" {
			mygo.App.SetLocale(state.Language)
		}
		_ = mygo.App.Dock.SetIcon(resources.IconPNG)
		win := mygo.NewWindow(moraui.WindowOptions(state))
		installMenu(win)
		state.OnLocaleChange = func(tag string) {
			mygo.App.SetLocale(tag)
			installMenu(win)
		}

		state.OnFetchURLMeta = func(rawURL string) {
			fetcher.FetchAsync(rawURL, func(meta store.URLMeta) {
				storeMu.RLock()
				cur := st
				storeMu.RUnlock()
				if cur != nil {
					_ = cur.UpsertURLMeta(meta)
				}
				win.Update(func() {
					state.SetURLMeta(meta)
				})
			})
		}

		switchToDir := func(targetDir string) {
			nextStore, _, err := store.SwitchDataDir(state.Store, targetDir)
			if err != nil {
				win.Update(func() {
					state.PendingToast = err.Error()
					state.PendingToastErr = true
				})
				return
			}
			_ = store.SaveDataDir(targetDir)
			storeMu.Lock()
			st = nextStore
			storeMu.Unlock()
			win.Update(func() {
				state.SwitchStore(nextStore)
				state.PendingToast = filepath.Clean(targetDir)
				state.PendingToastErr = false
			})
		}

		state.OnChooseDataDir = func() {
			curDir := state.DataDir()
			m := locales.In(state.Language)
			go func() {
				paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
					Parent:            win,
					Title:             m.DialogChooseDataDir(),
					DefaultPath:       curDir,
					Directory:         true,
					CreateDirectories: true,
				})
				if err != nil || len(paths) == 0 {
					return
				}
				switchToDir(paths[0])
			}()
		}

		state.OnResetDataDir = func() {
			if defDir == "" {
				return
			}
			go switchToDir(defDir)
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
