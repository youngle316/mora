package moraui

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/yanglele/mora/internal/app"
	"github.com/yanglele/mora/internal/store"
	"github.com/yanglele/mora/locales"
)

const mobileBgColor = "light-dark(#f8f8f8, #000000)"

// MobileShell manages Mora's native phone interface: 4 bottom system tabs
// (Journals, Pages, Tasks, Settings) plus pushed detail and search screens.
type MobileShell struct {
	state *app.State
	tabs  *mygo.Tabs

	journalsWin *mygo.Window
	pagesWin    *mygo.Window
	tasksWin    *mygo.Window
	settingsWin *mygo.Window

	mu       sync.Mutex
	pushed   []*mygo.Window
	pagesQ   string // inline filter inside Pages tab
	updating bool
}

// MountMobile builds and displays Mora's native 4-tab iOS interface and hooks
// State navigation/refresh callbacks so links, tasks, and search push natively.
func MountMobile(state *app.State) (*MobileShell, error) {
	ms := &MobileShell{state: state}
	ms.syncNativeTheme()

	m := locales.In(state.Language)

	ms.journalsWin = mygo.NewWindow(mygo.WindowOptions{
		Title:           m.NavJournals(),
		Hidden:          true,
		BackgroundColor: mobileBgColor,
		Content:         ui.View(func(c *ui.Context) { MobileJournalsView(c, state) }),
	})
	ms.pagesWin = mygo.NewWindow(mygo.WindowOptions{
		Title:           m.NavPages(),
		Hidden:          true,
		BackgroundColor: mobileBgColor,
		Content:         ui.View(func(c *ui.Context) { MobilePagesView(c, state, &ms.pagesQ) }),
	})
	ms.tasksWin = mygo.NewWindow(mygo.WindowOptions{
		Title:           m.NavTasks(),
		Hidden:          true,
		BackgroundColor: mobileBgColor,
		Content:         ui.View(func(c *ui.Context) { MobileTasksView(c, state) }),
	})
	ms.settingsWin = mygo.NewWindow(mygo.WindowOptions{
		Title:           m.NavSettings(),
		Hidden:          true,
		BackgroundColor: mobileBgColor,
		Content:         ui.View(func(c *ui.Context) { MobileSettingsView(c, state) }),
	})

	tabs, err := mygo.NewTabs(
		mygo.TabItem{Title: m.NavJournals(), Symbol: "calendar", Window: ms.journalsWin},
		mygo.TabItem{Title: m.NavPages(), Symbol: "doc.text", Window: ms.pagesWin},
		mygo.TabItem{Title: m.NavTasks(), Symbol: "checklist", Window: ms.tasksWin},
		mygo.TabItem{Title: m.NavSettings(), Symbol: "gearshape", Window: ms.settingsWin},
	)
	if err != nil {
		return nil, err
	}
	ms.tabs = tabs

	ms.installTabBarItems()
	ms.SyncBadges()

	tabs.OnSelect(func(_ int) {
		mygo.Haptics.Selection()
		ms.RefreshAll()
	})

	state.OnOpenPage = func(title string) {
		ms.PushPage(title)
	}
	state.OnStateChanged = func() {
		ms.syncNativeTheme()
		ms.SyncBadges()
		ms.RefreshAll()
	}
	state.OnLocaleChange = func(tag string) {
		mygo.App.SetLocale(tag)
		ms.UpdateLocaleTitles()
		ms.RefreshAll()
	}

	return ms, nil
}

func (ms *MobileShell) activeTabWindow() *mygo.Window {
	if ms.tabs == nil {
		return ms.journalsWin
	}
	switch ms.tabs.Selected() {
	case 0:
		return ms.journalsWin
	case 1:
		return ms.pagesWin
	case 2:
		return ms.tasksWin
	case 3:
		return ms.settingsWin
	default:
		return ms.journalsWin
	}
}

func (ms *MobileShell) installTabBarItems() {
	m := locales.In(ms.state.Language)
	mygo.SetBarItems(ms.journalsWin,
		mygo.BarItem{
			Title:  m.MobileSearchTitle(),
			Symbol: "magnifyingglass",
			OnClick: func() {
				ms.PushSearch(ms.journalsWin)
			},
		},
		mygo.BarItem{
			Title:  m.Today(),
			Symbol: "calendar.circle",
			OnClick: func() {
				mygo.Haptics.Selection()
				ms.journalsWin.Update(func() {
					ms.state.ResetJournalsToToday()
				})
			},
		},
	)
	mygo.SetBarItems(ms.pagesWin,
		mygo.BarItem{
			Title:  m.AllPagesNewPage(),
			Symbol: "plus",
			OnClick: func() {
				ms.pagesWin.Update(func() {
					ms.state.NewPageTitle = ""
					ms.state.NewPageOpen = true
				})
			},
		},
		mygo.BarItem{
			Title:  m.MobileSearchTitle(),
			Symbol: "magnifyingglass",
			OnClick: func() {
				ms.PushSearch(ms.pagesWin)
			},
		},
	)
	mygo.SetBarItems(ms.tasksWin,
		mygo.BarItem{
			Title:  m.MobileSearchTitle(),
			Symbol: "magnifyingglass",
			OnClick: func() {
				ms.PushSearch(ms.tasksWin)
			},
		},
	)
}

// UpdateLocaleTitles updates bottom tab labels and navigation bar buttons after a language switch.
func (ms *MobileShell) UpdateLocaleTitles() {
	if ms.tabs == nil {
		return
	}
	m := locales.In(ms.state.Language)
	ms.tabs.SetTitle(0, m.NavJournals())
	ms.tabs.SetTitle(1, m.NavPages())
	ms.tabs.SetTitle(2, m.NavTasks())
	ms.tabs.SetTitle(3, m.NavSettings())
	ms.installTabBarItems()
}

// SyncBadges updates the Tasks tab badge to reflect overdue + due-today open tasks.
func (ms *MobileShell) SyncBadges() {
	if ms.tabs == nil || ms.state == nil {
		return
	}
	badge := ""
	if ms.state.TodayTaskBadge > 0 {
		badge = strconv.Itoa(ms.state.TodayTaskBadge)
	}
	ms.tabs.SetBadge(2, badge)
}

func (ms *MobileShell) syncNativeTheme() {
	if ms.state == nil {
		return
	}
	switch ms.state.Appearance {
	case app.AppearanceLight:
		mygo.Theme.SetSource(mygo.ThemeLight)
	case app.AppearanceDark:
		mygo.Theme.SetSource(mygo.ThemeDark)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}

// RefreshAll triggers a lightweight redraw on all root tab windows and any active pushed windows.
func (ms *MobileShell) RefreshAll() {
	ms.mu.Lock()
	if ms.updating {
		ms.mu.Unlock()
		return
	}
	ms.updating = true
	wins := []*mygo.Window{ms.journalsWin, ms.pagesWin, ms.tasksWin, ms.settingsWin}
	wins = append(wins, ms.pushed...)
	ms.mu.Unlock()

	defer func() {
		ms.mu.Lock()
		ms.updating = false
		ms.mu.Unlock()
	}()

	for _, w := range wins {
		if w != nil {
			w.Update(func() {})
		}
	}
}

// UpdateAll runs fn on the UI thread and refreshes every active mobile window.
func (ms *MobileShell) UpdateAll(fn func()) {
	anchor := ms.activeTabWindow()
	if anchor == nil {
		return
	}
	anchor.Update(func() {
		if fn != nil {
			fn()
		}
	})
	ms.RefreshAll()
}

func (ms *MobileShell) trackPushed(w *mygo.Window) {
	ms.mu.Lock()
	ms.pushed = append(ms.pushed, w)
	ms.mu.Unlock()

	w.OnClosed(func() {
		ms.mu.Lock()
		for i, cur := range ms.pushed {
			if cur == w {
				ms.pushed = append(ms.pushed[:i], ms.pushed[i+1:]...)
				break
			}
		}
		ms.mu.Unlock()
		ms.RefreshAll()
	})
}

// PushPage pushes a native iOS detail screen for title onto the active tab's navigation stack.
func (ms *MobileShell) PushPage(title string) {
	title = strings.TrimSpace(title)
	if title == "" {
		return
	}
	parent := ms.activeTabWindow()
	if parent == nil {
		return
	}

	var detail *mygo.Window
	var setDetailBar func()
	setDetailBar = func() {
		if detail == nil {
			return
		}
		m := locales.In(ms.state.Language)
		favSymbol := "star"
		favTitle := m.PageFavorite()
		var pageID string
		if p, ok := ms.state.PageByTitle(title); ok {
			pageID = p.ID
			if p.IsFavorite {
				favSymbol = "star.fill"
				favTitle = m.PageFavorited()
			}
		}
		items := []mygo.BarItem{
			{
				Title:  m.MobileSearchTitle(),
				Symbol: "magnifyingglass",
				OnClick: func() {
					ms.PushSearch(parent)
				},
			},
		}
		if pageID != "" {
			items = append([]mygo.BarItem{{
				Title:  favTitle,
				Symbol: favSymbol,
				OnClick: func() {
					mygo.Haptics.Selection()
					detail.Update(func() {
						ms.state.ToggleFavorite(pageID)
					})
					setDetailBar()
				},
			}}, items...)
		}
		mygo.SetBarItems(detail, items...)
	}

	detail = mygo.NewWindow(mygo.WindowOptions{
		Title:           title,
		Hidden:          true,
		BackgroundColor: mobileBgColor,
		Content:         ui.View(func(c *ui.Context) { MobilePageDetailView(c, ms.state, title) }),
	})
	ms.trackPushed(detail)
	setDetailBar()
	parent.Push(detail)
}

// PushSearch pushes a native full-screen FTS5 search screen over host.
func (ms *MobileShell) PushSearch(host *mygo.Window) {
	if host == nil {
		host = ms.activeTabWindow()
	}
	if host == nil {
		return
	}
	m := locales.In(ms.state.Language)
	var searchWin *mygo.Window
	searchWin = mygo.NewWindow(mygo.WindowOptions{
		Title:           m.MobileSearchTitle(),
		Hidden:          true,
		BackgroundColor: mobileBgColor,
		Content: ui.View(func(c *ui.Context) {
			MobileSearchView(c, ms.state, func(pageTitle, focusBlockID string, isJournal bool) {
				if searchWin != nil {
					searchWin.Pop()
				}
				ms.PushPage(pageTitle)
				if focusBlockID != "" {
					doc := ms.state.OutlineForPage(pageTitle, isJournal)
					doc.RequestFocus(focusBlockID, -1)
				}
			})
		}),
	})
	ms.trackPushed(searchWin)
	host.Push(searchWin)
}

// applyMobileTheme applies Mora's LobeHub light/dark theme tokens to a mobile view context.
func applyMobileTheme(c *ui.Context, s *app.State) *theme.Tokens {
	switch s.Appearance {
	case app.AppearanceLight:
		c.SetTheme(theme.Default().Theme(false))
	case app.AppearanceDark:
		c.SetTheme(theme.Default().Theme(true))
	default:
		theme.Apply(c)
	}
	return theme.TokensOf(c)
}

type mobileToolbarHold struct {
	doc  *app.OutlineDoc
	node *app.BlockNode
}

func mobileScreen(c *ui.Context, s *app.State, scrollKey string, showOutlineBar bool, body func(tk *theme.Tokens)) {
	tk := applyMobileTheme(c, s)
	root := ui.Column(c).Fill().Background(tk.BgContainer)
	hold := ui.Local(root, "mhold-"+scrollKey, func() mobileToolbarHold { return mobileToolbarHold{} })
	// Capture the editing block before body renders so PointerDown on the toolbar
	// does not dismiss the toolbar before PointerUp delivers Clicked().
	prevDoc, prevNode := s.ActiveEditingDoc()
	if prevDoc == nil || prevNode == nil {
		prevDoc, prevNode = hold.doc, hold.node
	}
	root.Children(func() {
		ui.Scroll(c.Key("mscroll-"+scrollKey)).Grow(1).Basis(0).MinHeight(0).Children(func() {
			col := ui.Column(c).Padding(12, 16, 36, 16).Gap(16).AlignItems(ui.Stretch)
			applyBodyFont(col, s)
			col.Children(func() {
				body(tk)
			})
		})
		if showOutlineBar {
			doc, node := s.ActiveEditingDoc()
			if doc == nil || node == nil {
				doc, node = prevDoc, prevNode
			}
			pressed := renderMobileOutlineToolbar(c, s, doc, node, tk)
			if pressed && doc != nil && node != nil {
				hold.doc, hold.node = doc, node
			} else {
				hold.doc, hold.node = nil, nil
			}
		}
		feedback.ToastHost(c, feedback.ToastHostProps{})
	})
}

// MobileJournalsView renders the Journals tab for phones.
func MobileJournalsView(c *ui.Context, s *app.State) {
	mobileScreen(c, s, "journals", true, func(tk *theme.Tokens) {
		journalsView(c, s, tk)
	})
}

// MobilePageDetailView renders a pushed page detail screen for phones.
func MobilePageDetailView(c *ui.Context, s *app.State, title string) {
	mobileScreen(c, s, "page-"+title, true, func(tk *theme.Tokens) {
		pageDetailView(c, s, tk, title)
	})
}

// MobileTasksView renders the Tasks tab for phones.
func MobileTasksView(c *ui.Context, s *app.State) {
	mobileScreen(c, s, "tasks", false, func(tk *theme.Tokens) {
		tasksView(c, s, tk)
	})
}

// MobilePagesView renders the Pages tab (Favorites + All Pages + inline filter) for phones.
func MobilePagesView(c *ui.Context, s *app.State, query *string) {
	mobileScreen(c, s, "pages", false, func(tk *theme.Tokens) {
		m := tr(c, s)
		if query != nil {
			field.SearchBar(c.Key("mpages-filter"), query, field.SearchBarProps{
				Placeholder: m.CmdkPlaceholder(),
				Size:        theme.Middle,
			})
		}

		q := ""
		if query != nil {
			q = strings.TrimSpace(*query)
		}
		pages := s.FilterPages(q)

		// Favorites section when not actively filtering
		if q == "" {
			var favs []store.Page
			for _, p := range s.Pages {
				if p.IsFavorite {
					favs = append(favs, p)
				}
			}
			if len(favs) > 0 {
				ui.Column(c.Key("mpages-favs")).Gap(8).AlignItems(ui.Stretch).Children(func() {
					ui.Row(c).Label(m.NavFavorites()).Gap(6).AlignItems(ui.Center).Padding(0, 4).Children(func() {
						ui.Icon(c, starFilledSVG).FontSize(13).TextColor(tk.Warning)
					})
					for _, p := range favs {
						renderMobilePageRow(c, s, m, tk, "mfav-"+p.ID, p)
					}
				})
			}
		}

		ui.Column(c.Key("mpages-all")).Gap(8).AlignItems(ui.Stretch).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Padding(0, 4).Children(func() {
				ui.Text(c, m.NavAllPages()).FontSize(11).FontWeight(600).TextColor(tk.TextDescription)
				ui.Text(c, m.AllPagesTotal(len(pages))).FontSize(12).TextColor(tk.TextDescription)
			})
			for _, p := range pages {
				renderMobilePageRow(c, s, m, tk, "mall-"+p.ID, p)
			}
		})

		mobileNewPageModal(c, s, tk)
	})
}

func renderMobilePageRow(c *ui.Context, s *app.State, m locales.Messages, tk *theme.Tokens, key string, p store.Page) {
	row := ui.ButtonBase(c.Key(key)).Label(p.Title).Row().MinHeight(48).Padding(10, 14).
		Gap(10).AlignItems(ui.Center).Justify(ui.SpaceBetween).
		Radius(tk.BorderRadius).Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).
		Cursor(ui.CursorPointer)
	row.Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Grow(1).Basis(0).MinWidth(0).Children(func() {
			icon := lucide.FileText()
			if p.IsJournal {
				icon = lucide.Calendar()
			}
			ui.Icon(c, icon).FontSize(16).TextColor(tk.TextDescription).Shrink(0)
			ui.Text(c, p.Title).FontSize(15).FontWeight(500).TextColor(tk.Text).SingleLine()
		})
		ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
			if p.IsFavorite {
				ui.Icon(c, starFilledSVG).FontSize(13).TextColor(tk.Warning)
			}
			if n := s.BacklinkCounts[p.ID]; n > 0 {
				display.Tag(c, m.RefCountShort(n), display.TagProps{Color: display.TagInfo, Variant: display.TagFilled})
			}
			if p.IsJournal {
				display.Tag(c, m.BadgeJournal(), display.TagProps{Variant: display.TagFilled})
			}
			ui.Icon(c, lucide.ChevronRight()).FontSize(14).TextColor(tk.TextQuaternary)
		})
	})
	if row.Clicked() {
		s.OpenPage(p.Title)
	}
}

func mobileNewPageModal(c *ui.Context, s *app.State, tk *theme.Tokens) {
	m := tr(c, s)
	if feedback.Modal(c, &s.NewPageOpen, feedback.ModalProps{
		Title:      m.NewPageModalTitle(),
		Width:      340,
		OkText:     m.ActionCreate(),
		CancelText: m.ActionCancel(),
	}, func() {
		ui.Column(c).Gap(8).AlignItems(ui.Stretch).Children(func() {
			ui.Text(c, m.NewPageTitleLabel()).FontSize(12).TextColor(tk.TextDescription)
			field.Input(c, &s.NewPageTitle, field.InputProps{Placeholder: m.NewPageTitlePlaceholder()})
		})
	}) {
		if strings.TrimSpace(s.NewPageTitle) != "" {
			if err := s.CreateAndOpenPage(s.NewPageTitle); err != nil {
				feedback.ShowToast(c, feedback.ToastProps{Title: m.NewPageCreateFailed(), Description: err.Error(), Type: feedback.ToastError})
			} else {
				s.NewPageTitle = ""
			}
		}
	}
}

// MobileSearchView renders a full-screen FTS5 search screen for phones.
func MobileSearchView(c *ui.Context, s *app.State, onOpen func(pageTitle, focusBlockID string, isJournal bool)) {
	mobileScreen(c, s, "search", false, func(tk *theme.Tokens) {
		m := tr(c, s)
		field.SearchBar(c.Key("msearch-input"), &s.CmdKQuery, field.SearchBarProps{
			Placeholder: m.CmdkPlaceholder(),
			Size:        theme.Middle,
		})

		searchStart := time.Now()
		matches := s.FilterPages(s.CmdKQuery)
		blockHits := s.SearchBlocks(s.CmdKQuery, 10)
		taskHits := s.SearchTasks(s.CmdKQuery, 10)
		elapsedMs := float64(time.Since(searchStart).Microseconds()) / 1000.0

		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Gap(8).Children(func() {
			action.Segmented(c, &s.CmdKTab, []string{m.CmdkTabAll(), m.CmdkTabPages(), m.CmdkTabBlocks(), m.CmdkTabTasks()}, action.SegmentedProps{Size: theme.Small})
			display.Tag(c, fmt.Sprintf("FTS5 · %.1f ms", elapsedMs), display.TagProps{Color: display.TagSuccess, Variant: display.TagFilled})
		})

		showPages := s.CmdKTab == 0 || s.CmdKTab == 1
		showBlocks := (s.CmdKTab == 0 || s.CmdKTab == 2) && len(blockHits) > 0
		showTasks := (s.CmdKTab == 0 || s.CmdKTab == 3) && len(taskHits) > 0

		openHit := func(title, blockID string, isJournal bool) {
			if onOpen != nil {
				onOpen(title, blockID, isJournal)
				return
			}
			s.OpenPage(title)
			if blockID != "" {
				doc := s.OutlineForPage(title, isJournal)
				doc.RequestFocus(blockID, -1)
			}
		}

		ui.Column(c).Gap(6).AlignItems(ui.Stretch).Children(func() {
			if (!showPages || len(matches) == 0) && !showBlocks && !showTasks {
				ui.Text(c, m.CmdkEmpty()).FontSize(14).TextColor(tk.TextDescription).Padding(12, 4)
				if q := strings.TrimSpace(s.CmdKQuery); q != "" {
					if action.Button(c, m.CmdkCreatePage(q), action.ButtonProps{Variant: action.Primary}).Clicked() {
						if err := s.CreateAndOpenPage(q); err == nil {
							s.CmdKQuery = ""
						}
					}
				}
				return
			}

			if showPages && len(matches) > 0 {
				ui.Text(c, m.CmdkSectionPages()).FontSize(11).FontWeight(600).TextColor(tk.TextDescription).Padding(4, 4, 2, 4)
				for _, p := range matches {
					row := ui.ButtonBase(c.Key("msearch-p-"+p.ID)).Label(p.Title).Row().MinHeight(44).Padding(8, 12).
						AlignItems(ui.Center).Justify(ui.SpaceBetween).Radius(tk.BorderRadius).
						Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary)
					row.Children(func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Basis(0).MinWidth(0).Children(func() {
							ui.Icon(c, lucide.FileText()).FontSize(15).TextColor(tk.TextDescription).Shrink(0)
							ui.Text(c, p.Title).FontSize(14).FontWeight(500).TextColor(tk.Text).SingleLine()
						})
						if n := s.BacklinkCounts[p.ID]; n > 0 {
							ui.Text(c, m.RefCountShort(n)).FontSize(11).TextColor(tk.Link).Shrink(0)
						}
					})
					if row.Clicked() {
						openHit(p.Title, "", p.IsJournal)
					}
				}
			}

			if showBlocks {
				ui.Text(c, m.CmdkSectionBlocks()).FontSize(11).FontWeight(600).TextColor(tk.TextDescription).Padding(8, 4, 2, 4)
				for _, b := range blockHits {
					pageTitle := s.PageTitleByID(b.PageID)
					row := ui.ButtonBase(c.Key("msearch-b-"+b.ID)).Label(b.Content).Column().Padding(10, 12).Gap(4).
						AlignItems(ui.Stretch).Radius(tk.BorderRadius).
						Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary)
					row.Children(func() {
						ui.Text(c, b.Content).FontSize(14).TextColor(tk.Text).SingleLine()
						if pageTitle != "" {
							ui.Text(c, pageTitle).FontSize(11).TextColor(tk.TextDescription).SingleLine()
						}
					})
					if row.Clicked() && pageTitle != "" {
						openHit(pageTitle, b.ID, false)
					}
				}
			}

			if showTasks {
				todayStr := s.TodayJournalTitle()
				ui.Text(c, m.CmdkSectionTasks()).FontSize(11).FontWeight(600).TextColor(tk.TextDescription).Padding(8, 4, 2, 4)
				for _, t := range taskHits {
					row := ui.ButtonBase(c.Key("msearch-t-"+t.BlockID)).Label(t.Title).Row().MinHeight(44).Padding(8, 12).
						AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Radius(tk.BorderRadius).
						Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary)
					row.Children(func() {
						ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
							ui.Text(c, t.Title).FontSize(14).TextColor(tk.Text).SingleLine()
							ui.Text(c, t.PageTitle).FontSize(11).TextColor(tk.TextDescription).SingleLine()
						})
						ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
							if t.Priority > 0 {
								renderPriorityTag(c, t.Priority)
							}
							if t.Due != "" {
								renderDueTag(c, m, t.Due, todayStr, t.Status == "done")
							}
						})
					})
					if row.Clicked() {
						openHit(t.PageTitle, t.BlockID, t.IsJournal)
					}
				}
			}
		})
	})
}

// MobileSettingsView renders the iOS Settings tab without desktop-only folder/updater controls.
func MobileSettingsView(c *ui.Context, s *app.State) {
	mobileScreen(c, s, "settings", false, func(tk *theme.Tokens) {
		m := tr(c, s)

		// Typography card (stacked layout for phone width)
		renderTypographySettingsCard(c, s, tk, true)

		// Cloud Sync card (stacked layout with quick pairing import/export)
		renderSyncSettingsCard(c, s, tk, true)

		// General preferences card
		ui.Column(c.Key("msettings-general")).Gap(10).AlignItems(ui.Stretch).Children(func() {
			ui.Text(c, m.SettingsHeading()).FontSize(16).FontWeight(600).TextColor(tk.Text)
			ui.Column(c).Padding(16).Gap(14).Radius(tk.BorderRadiusLG).
				Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).AlignItems(ui.Stretch).Children(func() {
				// Language
				ui.Column(c).Gap(8).AlignItems(ui.Stretch).Children(func() {
					ui.Text(c, m.SettingsLanguage()).FontSize(14).FontWeight(500).TextColor(tk.Text)
					langIdx := 0
					switch s.Language {
					case "zh-Hans":
						langIdx = 1
					case "en":
						langIdx = 2
					}
					prevIdx := langIdx
					action.Segmented(c, &langIdx, []string{m.SettingsLangSystem(), "简体中文", "English"}, action.SegmentedProps{})
					if langIdx != prevIdx {
						tags := []string{"", "zh-Hans", "en"}
						s.SetLanguage(tags[langIdx])
					}
				})

				ui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)

				// Appearance
				ui.Column(c).Gap(8).AlignItems(ui.Stretch).Children(func() {
					ui.Text(c, m.SettingsAppearance()).FontSize(14).FontWeight(500).TextColor(tk.Text)
					mode := int(s.Appearance)
					action.Segmented(c, &mode, []string{m.SettingsThemeSystem(), m.SettingsThemeLight(), m.SettingsThemeDark()}, action.SegmentedProps{})
					s.SetAppearance(app.Appearance(mode))
				})

				ui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)

				// Show [[ ]] brackets
				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Children(func() {
					ui.Text(c, m.SettingsShowBrackets()).FontSize(14).FontWeight(500).TextColor(tk.Text).Grow(1).Basis(0).MinWidth(0)
					show := s.ShowBrackets
					choice.Switch(c, &show, choice.SwitchProps{}).Label(m.SettingsShowBrackets())
					s.SetShowBrackets(show)
				})
			})
		})

		// Local storage & version info card
		ui.Column(c.Key("msettings-storage")).Gap(10).AlignItems(ui.Stretch).Children(func() {
			ui.Text(c, m.MobileStorageHeading()).FontSize(16).FontWeight(600).TextColor(tk.Text)
			ui.Column(c).Padding(16).Gap(12).Radius(tk.BorderRadiusLG).
				Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).AlignItems(ui.Stretch).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
					ui.Text(c, m.MobileStorageLocal()).FontSize(14).FontWeight(500).TextColor(tk.Text).Grow(1).Basis(0).MinWidth(0)
					display.Tag(c, "WAL + FTS5", display.TagProps{Color: display.TagSuccess, Variant: display.TagFilled})
				})
				ui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Text(c, m.SettingsCurrentVersion()).FontSize(14).FontWeight(500).TextColor(tk.Text)
					ver := s.AppVersion
					if ver == "" {
						ver = "0.2.1"
					}
					ui.Text(c, "v"+ver).FontSize(13).TextColor(tk.TextDescription)
				})
			})
		})
	})
}

// renderMobileOutlineToolbar renders a keyboard-accessory style outline editing bar
// pinned at the bottom of the screen whenever a block is actively focused.
// It returns true while any toolbar button is actively pressed.
func renderMobileOutlineToolbar(c *ui.Context, s *app.State, doc *app.OutlineDoc, node *app.BlockNode, tk *theme.Tokens) bool {
	if doc == nil || node == nil {
		return false
	}
	m := tr(c, s)
	anyPressed := false

	ui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
	bar := ui.Row(c.Key("mobile-outline-bar")).Height(46).Shrink(0).Padding(0, 10).Gap(6).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Background(tk.BgElevated)
	bar.Children(func() {
		ui.Row(c).Gap(4).AlignItems(ui.Center).Grow(1).Basis(0).MinWidth(0).Children(func() {
			if clicked, pressed := mobileToolIconBtn(c, "mt-outdent", m.MobileOutdent(), lucide.Outdent(), tk); clicked {
				mygo.Haptics.Selection()
				doc.OutdentBlock(node.ID, node.Content)
				doc.RequestFocus(node.ID, doc.LastSelEnd)
			} else if pressed {
				anyPressed = true
			}
			if clicked, pressed := mobileToolIconBtn(c, "mt-indent", m.MobileIndent(), lucide.Indent(), tk); clicked {
				mygo.Haptics.Selection()
				doc.IndentBlock(node.ID, node.Content)
				doc.RequestFocus(node.ID, doc.LastSelEnd)
			} else if pressed {
				anyPressed = true
			}
			if clicked, pressed := mobileToolIconBtn(c, "mt-todo", m.MobileTodo(), lucide.SquareCheck(), tk); clicked {
				mygo.Haptics.Selection()
				doc.ToggleBlockTodoPrefix(node.ID)
			} else if pressed {
				anyPressed = true
			}
			if clicked, pressed := mobileToolTextBtn(c, "mt-link", "[[", m.MobileInsertLink(), tk); clicked {
				mygo.Haptics.Selection()
				doc.InsertAtCaret(node.ID, "[[")
			} else if pressed {
				anyPressed = true
			}
			if clicked, pressed := mobileToolTextBtn(c, "mt-tag", "#", m.MobileInsertTag(), tk); clicked {
				mygo.Haptics.Selection()
				doc.InsertAtCaret(node.ID, "#")
			} else if pressed {
				anyPressed = true
			}
			if clicked, pressed := mobileToolIconBtn(c, "mt-undo", m.MenuUndo(), lucide.Undo2(), tk); clicked {
				mygo.Haptics.Selection()
				if !doc.Undo() {
					doc.RequestFocus(node.ID, doc.LastSelEnd)
				}
			} else if pressed {
				anyPressed = true
			}
			if clicked, pressed := mobileToolIconBtn(c, "mt-redo", m.MenuRedo(), lucide.Redo2(), tk); clicked {
				mygo.Haptics.Selection()
				if !doc.Redo() {
					doc.RequestFocus(node.ID, doc.LastSelEnd)
				}
			} else if pressed {
				anyPressed = true
			}
		})

		doneBtn := action.Button(c.Key("mt-done"), m.MobileDone(), action.ButtonProps{
			Variant: action.Primary,
			Size:    theme.Small,
		})
		if doneBtn.Pressed() {
			anyPressed = true
		}
		if doneBtn.Clicked() {
			mygo.Haptics.Light()
			doc.DismissFocus()
		}
	})
	return anyPressed
}

func mobileToolIconBtn(c *ui.Context, key, label string, icon *ui.SVG, tk *theme.Tokens) (clicked, pressed bool) {
	btn := ui.ButtonBase(c.Key(key)).Label(label).Row().Size(34, 32).Center().
		Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).Cursor(ui.CursorPointer)
	btn.Children(func() {
		ui.Icon(c, icon).FontSize(16).TextColor(tk.Text)
	})
	return btn.Clicked(), btn.Pressed()
}

func mobileToolTextBtn(c *ui.Context, key, text, label string, tk *theme.Tokens) (clicked, pressed bool) {
	btn := ui.ButtonBase(c.Key(key)).Label(label).Row().MinWidth(34).Height(32).Padding(0, 8).Center().
		Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).Cursor(ui.CursorPointer)
	btn.Children(func() {
		ui.Text(c, text).FontSize(13).FontWeight(600).TextColor(tk.Text)
	})
	return btn.Clicked(), btn.Pressed()
}
