package main

import (
	"log"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/yanglele/mora/internal/app"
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
	defer func() {
		if st != nil {
			_ = st.Close()
		}
	}()

	state := app.New(st)
	state.DefaultDataDir = defDir
	state.OnLocaleChange = func(tag string) {
		mygo.App.SetLocale(tag)
	}
	state.OnRevealDataDir = func(path string) {
		if path != "" && path != ":memory:" {
			mygo.Shell.ShowItemInFolder(path)
		}
	}

	mygo.App.WhenReady(func() {
		if state.Language != "" {
			mygo.App.SetLocale(state.Language)
		}
		_ = mygo.App.Dock.SetIcon(resources.IconPNG)
		win := mygo.NewWindow(moraui.WindowOptions(state))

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
			st = nextStore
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
