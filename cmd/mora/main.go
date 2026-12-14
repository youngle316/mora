package main

import (
	"context"
	"log"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/yanglele/mora/internal/app"
	"github.com/yanglele/mora/internal/clipper"
	"github.com/yanglele/mora/internal/netmeta"
	"github.com/yanglele/mora/internal/store"
	syncengine "github.com/yanglele/mora/internal/sync"
	moraui "github.com/yanglele/mora/internal/ui"
	"github.com/yanglele/mora/internal/updater"
	"github.com/yanglele/mora/locales"
	"github.com/yanglele/mora/resources"
)

type mygoSecretStore struct{}

func (mygoSecretStore) Get(key string) ([]byte, error)   { return mygo.Secrets.Get(key) }
func (mygoSecretStore) Set(key string, val []byte) error { return mygo.Secrets.Set(key, val) }
func (mygoSecretStore) Delete(key string) error          { return mygo.Secrets.Delete(key) }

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
	var clipSrv *clipper.Server
	defer func() {
		if clipSrv != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = clipSrv.Close(ctx)
			cancel()
		}
		storeMu.RLock()
		cur := st
		storeMu.RUnlock()
		if cur != nil {
			_ = cur.Close()
		}
	}()

	isIOS := runtime.GOOS == "ios"

	fetcher := netmeta.New()
	state := app.New(st)
	state.DefaultDataDir = defDir
	if isIOS {
		state.SidebarOpen = false
	}
	appVer := mygo.App.Version()
	if appVer == "" {
		appVer = "0.2.3"
	}
	state.AppVersion = appVer
	updSvc := updater.New(appVer)
	var (
		updMu      sync.Mutex
		pendingUpd *mygo.Update
	)
	state.OnOpenURL = func(rawURL string) {
		if rawURL != "" {
			_ = mygo.Shell.OpenExternal(rawURL)
		}
	}
	if !isIOS {
		state.OnRevealDataDir = func(path string) {
			if path != "" && path != ":memory:" {
				mygo.Shell.ShowItemInFolder(path)
			}
		}
		state.OnRestartApp = func() {
			mygo.App.Relaunch()
		}
	}

	installMenu := func(win *mygo.Window) {
		m := locales.In(state.Language)
		mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
			{
				Label: mygo.App.Name(),
				Submenu: []*mygo.MenuItem{
					{Role: mygo.RoleAbout},
					{
						ID:    "app-check-updates",
						Label: m.MenuCheckUpdates(),
						Click: func(_ *mygo.MenuItem, w *mygo.Window) {
							target := w
							if target == nil {
								target = win
							}
							if target != nil {
								target.Update(func() {
									state.Navigate(app.Route{Kind: app.RouteSettings})
									state.CheckForUpdates(false)
								})
							}
						},
					},
					mygo.Separator(),
					{Role: mygo.RoleServices},
					mygo.Separator(),
					{Role: mygo.RoleHide},
					{Role: mygo.RoleHideOthers},
					{Role: mygo.RoleUnhide},
					mygo.Separator(),
					{Role: mygo.RoleQuit},
				},
			},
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

		// Initialize cloud sync manager (loads non-sensitive config from SQLite + secrets from OS Keychain).
		syncMgr := syncengine.NewManager(st, mygoSecretStore{})
		state.LoadSyncConfig(syncMgr.Config())
		state.ApplySyncStatus(syncMgr.Status())

		wireSync := func(runOnUI func(func())) {
			syncMgr.OnStatus = func(snap syncengine.StatusSnapshot) {
				runOnUI(func() {
					state.ApplySyncStatus(snap)
				})
			}
			syncMgr.OnRemoteApplied = func(_ syncengine.SyncReport) {
				runOnUI(func() {
					state.ReloadAfterSync()
				})
			}
			state.OnLocalWrite = func() {
				syncMgr.NotifyLocalWrite()
			}
			state.OnSyncSave = func(cfg syncengine.Config) {
				go func() {
					err := syncMgr.SaveAndConfigure(cfg)
					runOnUI(func() {
						m := locales.In(state.Language)
						if err != nil {
							state.SyncNotice = err.Error()
							state.SyncNoticeIsError = true
							return
						}
						state.LoadSyncConfig(syncMgr.Config())
						state.SyncNotice = m.SyncSaved()
						state.SyncNoticeIsError = false
					})
				}()
			}
			state.OnSyncTest = func(cfg syncengine.Config) {
				state.SyncTesting = true
				state.SyncNotice = ""
				state.SyncNoticeIsError = false
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
					defer cancel()
					err := syncengine.TestConnection(ctx, cfg)
					runOnUI(func() {
						m := locales.In(state.Language)
						state.SyncTesting = false
						if err != nil {
							state.SyncNotice = err.Error()
							state.SyncNoticeIsError = true
						} else {
							state.SyncNotice = m.SyncTestOK()
							state.SyncNoticeIsError = false
						}
					})
				}()
			}
			state.OnSyncNow = func() {
				state.SyncNotice = ""
				state.SyncNoticeIsError = false
				go func() {
					_, _ = syncMgr.SyncNow(context.Background())
				}()
			}
			state.OnSyncCopyPairing = func(cfg syncengine.Config) {
				uri, err := syncengine.EncodePairingURI(cfg)
				m := locales.In(state.Language)
				if err != nil {
					state.SyncNotice = err.Error()
					state.SyncNoticeIsError = true
					return
				}
				if err := mygo.Clipboard.Write(transfer.TextData(uri)); err != nil {
					state.SyncNotice = err.Error()
					state.SyncNoticeIsError = true
					return
				}
				state.SyncNotice = m.SyncPairingCopied()
				state.SyncNoticeIsError = false
			}
			state.OnSyncImportPairing = func(uri string) {
				cfg, err := syncengine.DecodePairingURI(uri)
				if err != nil {
					state.SyncNotice = err.Error()
					state.SyncNoticeIsError = true
					return
				}
				go func() {
					saveErr := syncMgr.SaveAndConfigure(cfg)
					runOnUI(func() {
						m := locales.In(state.Language)
						if saveErr != nil {
							state.SyncNotice = saveErr.Error()
							state.SyncNoticeIsError = true
							return
						}
						state.LoadSyncConfig(syncMgr.Config())
						state.SyncPairInput = ""
						state.SyncNotice = m.SyncPairingImported()
						state.SyncNoticeIsError = false
					})
				}()
			}
			mygo.App.OnActivate(func(_ bool) {
				syncMgr.TriggerSoon()
			})
			syncMgr.Start()
		}

		if isIOS {
			ms, err := moraui.MountMobile(state)
			if err != nil {
				log.Fatalf("mount mobile tabs: %v", err)
			}
			wireSync(ms.UpdateAll)
			state.OnFetchURLMeta = func(rawURL string) {
				fetcher.FetchAsync(rawURL, func(meta store.URLMeta) {
					storeMu.RLock()
					cur := st
					storeMu.RUnlock()
					if cur != nil {
						_ = cur.UpsertURLMeta(meta)
					}
					ms.UpdateAll(func() {
						state.SetURLMeta(meta)
					})
				})
			}
			return
		}

		_ = mygo.App.Dock.SetIcon(resources.IconPNG)
		win := mygo.NewWindow(moraui.WindowOptions(state))
		installMenu(win)
		wireSync(win.Update)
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

		clipSrv = clipper.New(clipper.Options{
			AppVersion: appVer,
			GetStore: func() *store.Store {
				storeMu.RLock()
				defer storeMu.RUnlock()
				return st
			},
			OnClipped: func(res clipper.ClipResult, openInMora bool) {
				win.Update(func() {
					if res.URLMeta != nil {
						state.SetURLMeta(*res.URLMeta)
					}
					state.ReloadAfterSync()
					if openInMora {
						state.OpenPage(res.Title)
						win.Show()
					} else {
						state.PendingToastTitle = "Clipped to Mora"
						if state.Language == "zh-Hans" {
							state.PendingToastTitle = "已剪藏到 Mora"
						}
						state.PendingToast = res.Title
						state.PendingToastErr = false
					}
				})
			},
			OnOpenPage: func(title string) {
				win.Update(func() {
					state.OpenPage(title)
					win.Show()
				})
			},
			OnFetchURLMeta: func(rawURL string) {
				fetcher.FetchAsync(rawURL, func(meta store.URLMeta) {
					if meta.Status != "ok" {
						return
					}
					storeMu.RLock()
					cur := st
					storeMu.RUnlock()
					if cur != nil {
						if prev, ok, _ := cur.GetURLMeta(rawURL); ok && prev.Status == "ok" {
							if meta.Title == "" {
								meta.Title = prev.Title
							}
							if meta.Description == "" {
								meta.Description = prev.Description
							}
							if meta.SiteName == "" {
								meta.SiteName = prev.SiteName
							}
							if meta.Author == "" {
								meta.Author = prev.Author
							}
							if meta.ImageURL == "" {
								meta.ImageURL = prev.ImageURL
							}
						}
						_ = cur.UpsertURLMeta(meta)
					}
					win.Update(func() {
						state.SetURLMeta(meta)
					})
				})
			},
		})
		if err := clipSrv.Start(); err != nil {
			log.Printf("clipper server listen failed: %v", err)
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
			syncMgr.SetStore(nextStore)
			win.Update(func() {
				state.SwitchStore(nextStore)
				state.LoadSyncConfig(syncMgr.Config())
				state.ApplySyncStatus(syncMgr.Status())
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

		state.OnCheckUpdates = func(silent bool) {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				res, err := updSvc.Check(ctx)
				if err != nil {
					if silent {
						return
					}
					win.Update(func() {
						state.UpdateStatus = app.UpdateError
						state.UpdateErrorMsg = err.Error()
					})
					return
				}
				if !res.Available {
					if silent {
						return
					}
					win.Update(func() {
						state.UpdateStatus = app.UpdateUpToDate
						state.UpdateVersion = ""
						state.UpdateNotes = ""
						state.UpdateErrorMsg = ""
					})
					return
				}
				updMu.Lock()
				pendingUpd = res.Native
				updMu.Unlock()
				win.Update(func() {
					state.UpdateStatus = app.UpdateAvailable
					state.UpdateVersion = res.Version
					state.UpdateNotes = res.Notes
					state.UpdateDownloadURL = res.DownloadURL
					state.UpdateReleaseURL = res.ReleaseURL
					state.UpdateCanAutoInstall = res.CanAutoInstall
					state.UpdateErrorMsg = ""
				})
			}()
		}

		state.OnInstallUpdate = func() {
			updMu.Lock()
			up := pendingUpd
			updMu.Unlock()
			if up == nil {
				return
			}
			go func() {
				var lastTick time.Time
				err := up.Install(context.Background(), func(downloaded, total int64) {
					now := time.Now()
					if now.Sub(lastTick) < 100*time.Millisecond && downloaded < total {
						return
					}
					lastTick = now
					win.Update(func() {
						state.UpdateDownloaded = downloaded
						state.UpdateTotal = total
					})
				})
				if err != nil {
					win.Update(func() {
						state.UpdateStatus = app.UpdateError
						state.UpdateErrorMsg = err.Error()
					})
					return
				}
				win.Update(func() {
					state.UpdateStatus = app.UpdateReady
					state.UpdateErrorMsg = ""
				})
			}()
		}

		// Silent one-shot background update check shortly after startup.
		go func() {
			time.Sleep(3 * time.Second)
			win.Update(func() {
				state.CheckForUpdates(true)
			})
		}()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
