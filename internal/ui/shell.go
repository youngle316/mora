package moraui

import (
	"fmt"
	"runtime"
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
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/yanglele/mora/internal/app"
	"github.com/yanglele/mora/internal/store"
	"github.com/yanglele/mora/locales"
	"github.com/yanglele/mora/resources"
)

const (
	titleBarHeight  = 38
	titleBarPadding = 12
	trafficLightEnd = 80
	navGroupMinimum = 116
)

var caretSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="M7 3.5v17a1 1 0 0 0 1.5.86l14-8.5a1 1 0 0 0 0-1.72l-14-8.5A1 1 0 0 0 7 3.5z" fill="currentColor"/></svg>`))

var starFilledSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="M12 2l3.09 6.26L22 9.27l-5 4.87 1.18 6.88L12 17.77l-6.18 3.25L7 14.14 2 9.27l6.91-1.01L12 2z" fill="currentColor"/></svg>`))

var appIconBitmap = sync.OnceValue(func() *ui.Bitmap {
	bm, err := ui.DecodeBitmapScaled(resources.IconPNG, 96)
	if err != nil {
		return nil
	}
	return bm
})

// tr returns the active Messages formatter for the current frame.
func tr(c *ui.Context, s *app.State) locales.Messages {
	if s.Language != "" {
		return locales.In(s.Language)
	}
	return locales.In(c.Locale())
}

// WindowOptions returns Mora's standard platform window options.
func WindowOptions(state *app.State) mygo.WindowOptions {
	if runtime.GOOS == "ios" {
		return mygo.WindowOptions{
			Title:           "Mora",
			BackgroundColor: "light-dark(#f8f8f8, #000000)",
			Content:         ui.View(func(c *ui.Context) { Root(c, state) }),
		}
	}
	return mygo.WindowOptions{
		Title:                "Mora",
		StateKey:             "main",
		Width:                1280,
		Height:               800,
		MinWidth:             960,
		MinHeight:            600,
		TitleBarStyle:        mygo.TitleBarHidden,
		TrafficLightPosition: &mygo.Point{X: 12, Y: 12},
		Vibrancy:             mygo.VibrancySidebar,
		BackgroundColor:      "light-dark(#f8f8f8, #000000)",
		Content:              ui.View(func(c *ui.Context) { Root(c, state) }),
	}
}

// Root renders the complete Mora desktop shell using Lobe MyGo's default light/dark theme.
func Root(c *ui.Context, s *app.State) {
	switch s.Appearance {
	case app.AppearanceLight:
		c.SetTheme(theme.Default().Theme(false))
	case app.AppearanceDark:
		c.SetTheme(theme.Default().Theme(true))
	default:
		theme.Apply(c)
	}

	// Global ⌘K / Ctrl+K shortcut toggles the Command Palette.
	if mods, key, ok := display.HotkeyBinding("mod+k", display.HotkeyAuto); ok && c.Shortcut(mods, key) {
		s.CmdKOpen = !s.CmdKOpen
	}

	// Global outline Undo / Redo (⌘Z / ⇧⌘Z) when focus is outside an active text input or in display mode.
	if !s.CmdKOpen && !s.NewPageOpen {
		if c.Shortcut(ui.Cmd, ui.KeyZ) {
			s.Undo()
		}
		if c.Shortcut(ui.Cmd|ui.Shift, ui.KeyZ) {
			s.Redo()
		}
	}

	// Global font size shortcuts: ⌘+ (⌘=), ⌘-, ⌘0
	if c.Shortcut(ui.Cmd, ui.KeyEqual) || c.Shortcut(ui.Cmd|ui.Shift, ui.KeyEqual) {
		s.BumpFontSize(1)
	}
	if c.Shortcut(ui.Cmd, ui.KeyMinus) {
		s.BumpFontSize(-1)
	}
	if c.Shortcut(ui.Cmd, ui.Key0) {
		s.ResetFontSize()
	}

	tk := theme.TokensOf(c)
	page := ui.Column(c).Fill()
	if !c.Vibrancy() {
		page.Background(tk.BgLayout)
	}
	page.Children(func() {
		titleBar(c, s, tk)
		ui.Row(c).Grow(1).Basis(0).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			sidebar(c, s, tk)
			contentCard(c, s, tk)
		})
		cmdKModal(c, s, tk)
		newPageModal(c, s, tk)
		deletePageModal(c, s, tk)
		if s.PendingToast != "" {
			m := tr(c, s)
			title := s.PendingToastTitle
			tType := feedback.ToastSuccess
			if s.PendingToastErr {
				if title == "" {
					title = m.ToastDataDirFailed()
				}
				tType = feedback.ToastError
			} else if title == "" {
				title = m.ToastDataDirSwitched()
			}
			feedback.ShowToast(c, feedback.ToastProps{Title: title, Description: s.PendingToast, Type: tType})
			s.PendingToastTitle = ""
			s.PendingToast = ""
			s.PendingToastErr = false
		}
		feedback.ToastHost(c, feedback.ToastHostProps{})
	})
}

func smallIcon(title string) action.ActionIconProps {
	return action.ActionIconProps{Size: theme.Small, Title: title}
}

func titleBar(c *ui.Context, s *app.State, tk *theme.Tokens) {
	m := tr(c, s)
	bar := c.TitleBar()
	height := float32(titleBarHeight)
	if bar.Height > 0 {
		height = bar.Height
	}
	inset := float32(0)
	if bar.Left > 0 {
		inset = max(bar.Left+8, trafficLightEnd) - titleBarPadding
	}

	ui.Row(c).Height(height).Shrink(0).AlignItems(ui.Center).Justify(ui.SpaceBetween).
		Padding(0, bar.Right+titleBarPadding, 0, titleBarPadding).DragWindow().Children(func() {
		// Left group: sidebar toggle + back/forward history
		left := ui.Row(c).Shrink(0).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Padding(0, 8, 0, inset)
		if s.SidebarOpen {
			left.Width(max(s.SidebarWidth-titleBarPadding, navGroupMinimum+inset))
		} else {
			left.Width(navGroupMinimum + inset)
		}
		left.Children(func() {
			toggleIcon := lucide.PanelLeftClose()
			if !s.SidebarOpen {
				toggleIcon = lucide.PanelLeftOpen()
			}
			if action.ActionIcon(c, toggleIcon, smallIcon(m.TitleBarToggleSidebar())).Clicked() {
				s.SidebarOpen = !s.SidebarOpen
			}
			ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
				if action.ActionIcon(c, lucide.ArrowLeft(), smallIcon(m.TitleBarBack())).Disabled(!s.CanBack()).Clicked() {
					s.Back()
				}
				if action.ActionIcon(c, lucide.ArrowRight(), smallIcon(m.TitleBarForward())).Disabled(!s.CanForward()).Clicked() {
					s.Forward()
				}
			})
		})

		// Center: Spotlight ⌘K trigger pill
		trigger := ui.ButtonBase(c).Label(m.TitleBarSearchPlaceholder()).Row().Height(26).Width(360).MaxWidthPercent(44).
			Padding(0, 6, 0, 10).AlignItems(ui.Center).Justify(ui.SpaceBetween).
			Radius(tk.BorderRadiusSM).Background(tk.BgContainer).Border(1, tk.BorderSecondary).
			Cursor(ui.CursorPointer)
		if trigger.Hovered() {
			trigger.Border(1, tk.Border)
		}
		trigger.Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).TextColor(tk.TextDescription).Children(func() {
				ui.Icon(c, lucide.Search()).FontSize(13)
				ui.Text(c, m.TitleBarSearchPlaceholder()).FontSize(tk.FontSizeSM).SingleLine()
			})
			display.Hotkey(c, "mod+k", display.HotkeyProps{Size: theme.Small, Compact: true})
		})
		if trigger.Clicked() {
			s.CmdKOpen = true
		}

		// Right group: toggle [[ ]] brackets + quick new page action
		ui.Row(c).Shrink(0).Width(120).Justify(ui.End).Gap(4).AlignItems(ui.Center).Children(func() {
			if action.ActionIcon(c, lucide.Link(), action.ActionIconProps{
				Size:   theme.Small,
				Title:  m.TitleBarToggleBrackets(),
				Active: s.ShowBrackets,
			}).Clicked() {
				s.SetShowBrackets(!s.ShowBrackets)
			}
			if action.ActionIcon(c, lucide.Plus(), smallIcon(m.TitleBarNewPage())).Clicked() {
				s.NewPageTitle = ""
				s.NewPageOpen = true
			}
		})
	})
}

func sidebar(c *ui.Context, s *app.State, tk *theme.Tokens) {
	m := tr(c, s)
	layout.DraggablePanel(c, &s.SidebarWidth, &s.SidebarOpen, layout.DraggablePanelProps{
		Placement: layout.Left,
		MinSize:   220,
		MaxSize:   360,
		NoToggle:  true,
		NoBorder:  true,
	}, func() {
		ui.Column(c).Fill().TextColor(tk.TextSecondary).Children(func() {
			// Workspace header
			ui.Row(c).Shrink(0).Padding(6, 10, 10, 12).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					if bm := appIconBitmap(); bm != nil {
						ui.Image(c, bm).Size(24, 24)
					} else {
						ui.Row(c).Size(22, 22).Center().Radius(6).Background(tk.Primary).TextColor(tk.PrimaryForeground).Children(func() {
							ui.Text(c, "M").FontSize(11).FontWeight(700)
						})
					}
					ui.Text(c, "Mora").FontSize(13).FontWeight(600).TextColor(tk.Text)
				})
			})

			// Navigation groups
			ui.Scroll(c).Grow(1).Basis(0).Children(func() {
				ui.Column(c).PaddingX(6).Gap(12).Children(func() {
					ui.Column(c).Gap(2).Children(func() {
						if navRow(c.Key("nav-journals"), tk, m.NavJournals(), lucide.Calendar(), m.Today(), s.Current().Kind == app.RouteJournals) {
							s.Navigate(app.Route{Kind: app.RouteJournals})
						}
						tasksBadge := ""
						if s.TodayTaskBadge > 0 {
							tasksBadge = fmt.Sprintf("%d", s.TodayTaskBadge)
						}
						if navRow(c.Key("nav-tasks"), tk, m.NavTasks(), lucide.ListTodo(), tasksBadge, s.Current().Kind == app.RouteTasks) {
							s.Navigate(app.Route{Kind: app.RouteTasks})
						}
						if navRow(c.Key("nav-allpages"), tk, m.NavAllPages(), lucide.FileText(), fmt.Sprintf("%d", len(s.Pages)), s.Current().Kind == app.RouteAllPages) {
							s.Navigate(app.Route{Kind: app.RouteAllPages})
						}
					})

					if favs := s.Favorites(); len(favs) > 0 {
						sidebarPageGroup(c.Key("grp-fav"), s, tk, "favorites", m.NavFavorites(), lucide.Star(), favs)
					}
					if recent := s.Recent(); len(recent) > 0 {
						sidebarPageGroup(c.Key("grp-recent"), s, tk, "recent", m.NavRecent(), lucide.Clock(), recent)
					}
				})
			})

			// Footer: Sync status icon + Appearance cycle + Settings
			ui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
			ui.Row(c).Shrink(0).Padding(8, 10).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				sidebarSyncIndicator(c, s, tk)
				ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
					if action.ActionIcon(c, appearanceIcon(s.Appearance), smallIcon(m.TitleBarAppearance())).Clicked() {
						s.SetAppearance((s.Appearance + 1) % 3)
					}
					if action.ActionIcon(c, lucide.Settings(), smallIcon(m.NavSettings())).Clicked() {
						s.Navigate(app.Route{Kind: app.RouteSettings})
					}
					if s.UpdateStatus == app.UpdateAvailable || s.UpdateStatus == app.UpdateReady {
						ui.Box(c.Key("upd-dot")).Size(6, 6).Radius(3).Background(tk.Info).Margin(0, 2, 10, -4)
					}
				})
			})
		})
	})
}

func appearanceIcon(a app.Appearance) *ui.SVG {
	switch a {
	case app.AppearanceLight:
		return lucide.Sun()
	case app.AppearanceDark:
		return lucide.Moon()
	default:
		return lucide.Monitor()
	}
}

func syncStatusVisual(s *app.State, m locales.Messages, tk *theme.Tokens) (icon *ui.SVG, color ui.Color, hasColor bool, tip string) {
	switch {
	case !s.SyncEnabled:
		return lucide.CloudOff(), ui.Color{}, false, m.SyncHeading() + " · " + m.SyncStatusOff()
	case s.SyncInProgress:
		return lucide.CloudSync(), tk.Info, true, m.SyncSyncing()
	case s.SyncLastError != "":
		errMsg := strings.TrimSpace(s.SyncLastError)
		if runes := []rune(errMsg); len(runes) > 64 {
			errMsg = string(runes[:64]) + "…"
		}
		return lucide.CloudAlert(), tk.Error, true, m.SyncStatusError() + " · " + errMsg
	case s.SyncPendingOps > 0:
		return lucide.CloudUpload(), tk.Warning, true, m.SyncStatusPending(s.SyncPendingOps) + " · " + m.SyncNow()
	default:
		detail := m.SyncNeverSynced()
		if !s.SyncLastSyncedAt.IsZero() {
			detail = m.SyncLastSynced(s.SyncLastSyncedAt.Format("15:04:05"))
		}
		return lucide.CloudCheck(), tk.Success, true, m.SyncStatusSynced() + " · " + detail
	}
}

func sidebarSyncIndicator(c *ui.Context, s *app.State, tk *theme.Tokens) {
	m := tr(c, s)
	icon, color, hasColor, tip := syncStatusVisual(s, m, tk)
	ui.Row(c.Key("sidebar-sync")).Gap(4).AlignItems(ui.Center).Children(func() {
		btn := action.ActionIcon(c.Key("sync-status-btn"), icon, action.ActionIconProps{
			Size:   theme.Small,
			Title:  tip,
			Danger: s.SyncEnabled && s.SyncLastError != "",
		})
		if hasColor {
			btn.TextColor(color)
		}
		if btn.Clicked() {
			switch {
			case !s.SyncEnabled || s.SyncLastError != "":
				s.OpenSettingsTab(app.SettingsTabSync)
			case !s.SyncInProgress && s.OnSyncNow != nil:
				s.OnSyncNow()
			default:
				s.OpenSettingsTab(app.SettingsTabSync)
			}
		}
		if s.SyncEnabled && !s.SyncInProgress && s.SyncLastError == "" && s.SyncPendingOps > 0 {
			ui.Row(c.Key("sync-pending-badge")).Padding(1, 5).Radius(99).Background(tk.WarningFillTertiary).Children(func() {
				ui.Text(c, fmt.Sprintf("%d", s.SyncPendingOps)).FontSize(10).FontWeight(600).TextColor(tk.WarningText).SingleLine()
			})
		}
	})
}

func navRow(c *ui.Context, tk *theme.Tokens, label string, icon *ui.SVG, badge string, active bool) bool {
	row := ui.ButtonBase(c).Label(label).Row().Height(32).Padding(0, 8).Gap(8).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Radius(tk.BorderRadius).Cursor(ui.CursorPointer)
	hovered := row.Hovered()
	text, glyph := tk.TextSecondary, tk.TextDescription
	switch {
	case active && hovered:
		row.Background(tk.FillSecondary)
	case active, hovered:
		row.Background(tk.FillTertiary)
	}
	if active {
		text, glyph = tk.Text, tk.Text
	}
	row.Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Icon(c, icon).FontSize(15).TextColor(glyph).Shrink(0)
			ui.Text(c, label).FontSize(13).TextColor(text).SingleLine()
		})
		if badge != "" {
			ui.Row(c).Padding(1, 6).Radius(99).Background(tk.FillTertiary).Shrink(0).Children(func() {
				ui.Text(c, badge).FontSize(11).TextColor(tk.TextDescription)
			})
		}
	})
	return row.Clicked()
}

func sidebarPageGroup(c *ui.Context, s *app.State, tk *theme.Tokens, key, title string, icon *ui.SVG, pages []store.Page) {
	folded := s.Folded[key]
	ui.Column(c).Gap(2).Children(func() {
		head := ui.ButtonBase(c).Label(title).Row().Gap(4).AlignItems(ui.Center).Justify(ui.Start).
			Padding(4, 8).Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer).
			TextColor(tk.TextDescription)
		if head.Hovered() {
			head.Background(tk.FillTertiary)
		}
		head.Children(func() {
			ui.Icon(c, icon).FontSize(13)
			turn := float32(90)
			if folded {
				turn = 0
			}
			ui.Row(c).Size(14, 14).Center().Children(func() {
				ui.Icon(c, caretSVG).FontSize(7).Rotate(turn)
			})
		})
		if head.Clicked() {
			s.Folded[key] = !folded
		}
		if folded {
			return
		}
		cur := s.Current()
		for _, p := range pages {
			active := cur.Kind == app.RoutePage && cur.PageTitle == p.Title
			rowIcon := lucide.FileText()
			if p.IsJournal {
				rowIcon = lucide.Calendar()
			}
			if navRow(c.Key(key+"-"+p.ID), tk, p.Title, rowIcon, "", active) {
				s.OpenPage(p.Title)
			}
		}
	})
}

func contentCard(c *ui.Context, s *app.State, tk *theme.Tokens) {
	inset := float32(0)
	if !s.SidebarOpen {
		inset = 8
	}
	edge := tk.Border
	if tk.Dark {
		edge = tk.BorderSecondary
	}
	cur := s.Current()

	ui.Column(c).Grow(1).Basis(0).MinWidth(0).Margin(0, 8, 8, inset).
		Radius(tk.BorderRadiusLG).Background(tk.BgContainer).Border(1, edge).Clip().
		Children(func() {
			// Card top header (46px)
			ui.Row(c).Height(46).Shrink(0).Padding(0, 16).Gap(8).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				contentHeaderLeft(c, s, cur, tk)
				contentHeaderRight(c, s, cur, tk)
			})
			ui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)

			// Body: Settings uses its own two-pane layout; document views share the centered 760px scroll column.
			if cur.Kind == app.RouteSettings {
				settingsView(c, s, tk)
			} else {
				ui.Scroll(c.Key("scroll-"+string(cur.Kind)+"-"+cur.PageTitle)).Grow(1).Basis(0).Children(func() {
					ui.Column(c).AlignItems(ui.Center).Padding(28, 36, 48, 36).Children(func() {
						docCol := ui.Column(c).Width(760).MaxWidthPercent(100).Gap(16)
						applyBodyFont(docCol, s)
						docCol.Children(func() {
							switch cur.Kind {
							case app.RouteJournals:
								journalsView(c, s, tk)
							case app.RouteTasks:
								tasksView(c, s, tk)
							case app.RouteAllPages:
								allPagesView(c, s, tk)
							case app.RoutePage:
								pageDetailView(c, s, tk, cur.PageTitle)
							}
						})
					})
				})
			}
		})
}

func contentHeaderLeft(c *ui.Context, s *app.State, cur app.Route, tk *theme.Tokens) {
	m := tr(c, s)
	ui.Row(c).Gap(8).AlignItems(ui.Center).TextColor(tk.TextSecondary).Children(func() {
		switch cur.Kind {
		case app.RouteJournals:
			ui.Icon(c, lucide.Calendar()).FontSize(15)
			ui.Text(c, m.NavJournals()).FontSize(13).FontWeight(600).TextColor(tk.Text)
			ui.Text(c, "/").TextColor(tk.TextQuaternary)
			anchor := s.JournalAnchor
			if anchor.IsZero() {
				anchor = time.Now()
			}
			ui.Text(c, m.MonthHeading(anchor)).FontSize(13)
		case app.RouteTasks:
			ui.Icon(c, lucide.ListTodo()).FontSize(15)
			ui.Text(c, m.NavTasks()).FontSize(13).FontWeight(600).TextColor(tk.Text)
		case app.RouteAllPages:
			ui.Icon(c, lucide.FileText()).FontSize(15)
			ui.Text(c, m.NavAllPages()).FontSize(13).FontWeight(600).TextColor(tk.Text)
		case app.RoutePage:
			ui.Icon(c, lucide.FileText()).FontSize(15)
			ui.Text(c, m.NavPages()).FontSize(13)
			ui.Text(c, "/").TextColor(tk.TextQuaternary)
			ui.Text(c, cur.PageTitle).FontSize(13).FontWeight(600).TextColor(tk.Text)
		case app.RouteSettings:
			ui.Icon(c, lucide.Settings()).FontSize(15)
			ui.Text(c, m.NavSettings()).FontSize(13).FontWeight(600).TextColor(tk.Text)
			ui.Text(c, "/").TextColor(tk.TextQuaternary)
			ui.Text(c, settingsTabTitle(activeSettingsTab(s), m)).FontSize(13)
		}
	})
}

func contentHeaderRight(c *ui.Context, s *app.State, cur app.Route, tk *theme.Tokens) {
	m := tr(c, s)
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		switch cur.Kind {
		case app.RouteJournals:
			if action.Button(c, m.Today(), action.ButtonProps{Size: theme.Small}).Clicked() {
				s.ResetJournalsToToday()
			}
			prevJump := s.JumpDate
			ui.Column(c).Width(148).AlignItems(ui.Stretch).Children(func() {
				field.DatePicker(c, &s.JumpDate, field.DatePickerProps{
					Placeholder: m.JournalJumpToDate(),
					Size:        theme.Small,
				})
			})
			if !s.JumpDate.IsZero() && !s.JumpDate.Equal(prevJump) {
				s.JumpToJournalDate(s.JumpDate)
			}
		case app.RoutePage:
			if p, ok := s.PageByTitle(cur.PageTitle); ok {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					label := m.PageFavorite()
					starIcon := lucide.Star()
					if p.IsFavorite {
						label = m.PageFavorited()
						starIcon = starFilledSVG
					}
					favBtn := action.ActionIcon(c.Key("page-fav-"+p.ID), starIcon, action.ActionIconProps{
						Size:   theme.Small,
						Title:  label,
						Active: p.IsFavorite,
					})
					if p.IsFavorite {
						favBtn.TextColor(tk.Warning)
					}
					if favBtn.Clicked() {
						s.ToggleFavorite(p.ID)
					}
					if action.ActionIcon(c.Key("page-del-"+p.ID), lucide.Trash2(), action.ActionIconProps{
						Size:  theme.Small,
						Title: m.PageDelete(),
					}).Clicked() {
						s.RequestDeletePage(p.ID, p.Title)
					}
				})
			}
		case app.RouteAllPages:
			if action.Button(c, m.AllPagesNewPage(), action.ButtonProps{Variant: action.Primary, Size: theme.Small}).Clicked() {
				s.NewPageTitle = ""
				s.NewPageOpen = true
			}
		}
	})
}

func allPagesView(c *ui.Context, s *app.State, tk *theme.Tokens) {
	m := tr(c, s)
	ui.Text(c, m.AllPagesTotal(len(s.Pages))).FontSize(13).TextColor(tk.TextDescription)
	ui.Column(c).Gap(4).Children(func() {
		for _, p := range s.Pages {
			row := ui.ButtonBase(c.Key("all-"+p.ID)).Label(p.Title).Row().Height(40).Padding(0, 12).
				Gap(10).AlignItems(ui.Center).Justify(ui.SpaceBetween).Radius(tk.BorderRadius).
				Border(1, tk.BorderSecondary).Cursor(ui.CursorPointer)
			if row.Hovered() {
				row.Background(tk.FillTertiary)
			}
			deleteClicked := false
			row.Children(func() {
				ui.Row(c).Grow(1).Basis(0).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
					icon := lucide.FileText()
					if p.IsJournal {
						icon = lucide.Calendar()
					}
					ui.Icon(c, icon).FontSize(15).TextColor(tk.TextDescription).Shrink(0)
					ui.Text(c, p.Title).FontSize(14).FontWeight(500).TextColor(tk.Text).SingleLine()
				})
				ui.Row(c).Shrink(0).Gap(6).AlignItems(ui.Center).Children(func() {
					if n := s.BacklinkCounts[p.ID]; n > 0 {
						display.Tag(c, m.RefCountShort(n), display.TagProps{Color: display.TagInfo, Variant: display.TagFilled})
					}
					if p.IsJournal {
						display.Tag(c, m.BadgeJournal(), display.TagProps{Variant: display.TagFilled})
					} else if p.IsFavorite {
						ui.Icon(c, starFilledSVG).FontSize(13).TextColor(tk.Warning)
					}
					if action.ActionIcon(c.Key("all-del-"+p.ID), lucide.Trash2(), action.ActionIconProps{
						Size:  theme.Small,
						Title: m.PageDelete(),
					}).Clicked() {
						deleteClicked = true
					}
				})
			})
			if deleteClicked {
				s.RequestDeletePage(p.ID, p.Title)
			} else if row.Clicked() {
				s.OpenPage(p.Title)
			}
		}
	})
}

func activeSettingsTab(s *app.State) app.SettingsTab {
	switch s.SettingsTab {
	case app.SettingsTabGeneral, app.SettingsTabTypography, app.SettingsTabSync, app.SettingsTabUpdates:
		return s.SettingsTab
	default:
		return app.SettingsTabGeneral
	}
}

func settingsTabTitle(tab app.SettingsTab, m locales.Messages) string {
	switch tab {
	case app.SettingsTabTypography:
		return m.SettingsTypography()
	case app.SettingsTabSync:
		return m.SyncHeading()
	case app.SettingsTabUpdates:
		return m.SettingsUpdatesHeading()
	default:
		return m.SettingsHeading()
	}
}

func settingsView(c *ui.Context, s *app.State, tk *theme.Tokens) {
	m := tr(c, s)
	active := activeSettingsTab(s)

	type tabDef struct {
		id       app.SettingsTab
		label    string
		icon     *ui.SVG
		dot      bool
		dotColor ui.Color
	}

	syncDot := false
	var syncDotColor ui.Color
	if s.SyncEnabled {
		syncDot = true
		switch {
		case s.SyncInProgress:
			syncDotColor = tk.Info
		case s.SyncLastError != "":
			syncDotColor = tk.Error
		case s.SyncPendingOps > 0:
			syncDotColor = tk.Warning
		default:
			syncDotColor = tk.Success
		}
	}

	tabs := []tabDef{
		{id: app.SettingsTabGeneral, label: m.SettingsHeading(), icon: lucide.SlidersHorizontal()},
		{id: app.SettingsTabTypography, label: m.SettingsTypography(), icon: lucide.Type()},
		{id: app.SettingsTabSync, label: m.SyncHeading(), icon: lucide.CloudSync(), dot: syncDot, dotColor: syncDotColor},
		{id: app.SettingsTabUpdates, label: m.SettingsUpdatesHeading(), icon: lucide.ArrowUpCircle(), dot: s.UpdateStatus == app.UpdateAvailable || s.UpdateStatus == app.UpdateReady, dotColor: tk.Info},
	}

	ui.Row(c.Key("settings-layout")).Grow(1).Basis(0).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
		// Left category tab rail
		ui.Column(c.Key("settings-tabs")).Width(184).Shrink(0).Padding(16, 10).Gap(2).Children(func() {
			for _, tab := range tabs {
				isActive := active == tab.id
				row := ui.ButtonBase(c.Key("stab-"+string(tab.id))).Label(tab.label).Row().Height(34).Padding(0, 10).Gap(8).
					AlignItems(ui.Center).Justify(ui.SpaceBetween).Radius(tk.BorderRadius).Cursor(ui.CursorPointer)
				hovered := row.Hovered()
				text, glyph := tk.TextSecondary, tk.TextDescription
				switch {
				case isActive && hovered:
					row.Background(tk.FillSecondary)
				case isActive, hovered:
					row.Background(tk.FillTertiary)
				}
				if isActive {
					text, glyph = tk.Text, tk.Text
				}
				row.Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Basis(0).MinWidth(0).Children(func() {
						ui.Icon(c, tab.icon).FontSize(15).TextColor(glyph).Shrink(0)
						txt := ui.Text(c, tab.label).FontSize(13).TextColor(text).SingleLine()
						if isActive {
							txt.FontWeight(500)
						}
					})
					if tab.dot {
						ui.Box(c).Size(6, 6).Radius(3).Background(tab.dotColor).Shrink(0)
					}
				})
				if row.Clicked() {
					s.SettingsTab = tab.id
				}
			}
		})

		ui.Box(c).Width(1).Shrink(0).Background(tk.BorderSecondary)

		// Right scrollable active settings pane
		ui.Scroll(c.Key("scroll-settings-"+string(active))).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Column(c).AlignItems(ui.Center).Padding(24, 32, 48, 32).Children(func() {
				pane := ui.Column(c).Width(680).MaxWidthPercent(100).Gap(16).AlignItems(ui.Stretch)
				applyBodyFont(pane, s)
				pane.Children(func() {
					switch active {
					case app.SettingsTabTypography:
						renderTypographySettingsCard(c, s, tk, false)
					case app.SettingsTabSync:
						renderSyncSettingsCard(c, s, tk, false)
					case app.SettingsTabUpdates:
						renderUpdatesSettingsCard(c, s, tk)
					default:
						renderGeneralSettingsCard(c, s, tk)
					}
				})
			})
		})
	})
}

func renderGeneralSettingsCard(c *ui.Context, s *app.State, tk *theme.Tokens) {
	m := tr(c, s)
	ui.Column(c.Key("settings-general")).Gap(10).AlignItems(ui.Stretch).Children(func() {
		ui.Text(c, m.SettingsHeading()).FontSize(16).FontWeight(600).TextColor(tk.Text)
		ui.Column(c).Padding(16).Gap(14).Radius(tk.BorderRadiusLG).
			Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).AlignItems(ui.Stretch).Children(func() {
			// Language (System / 简体中文 / English)
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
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

			// Appearance (System / Light / Dark)
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Text(c, m.SettingsAppearance()).FontSize(14).FontWeight(500).TextColor(tk.Text)
				mode := int(s.Appearance)
				action.Segmented(c, &mode, []string{m.SettingsThemeSystem(), m.SettingsThemeLight(), m.SettingsThemeDark()}, action.SegmentedProps{})
				s.SetAppearance(app.Appearance(mode))
			})

			ui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)

			// Show [[ ]] brackets
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Text(c, m.SettingsShowBrackets()).FontSize(14).FontWeight(500).TextColor(tk.Text)
				show := s.ShowBrackets
				choice.Switch(c, &show, choice.SwitchProps{}).Label(m.SettingsShowBrackets())
				s.SetShowBrackets(show)
			})

			dataDir := s.DataDir()
			dbPath := ":memory:"
			if s.Store != nil {
				dbPath = s.Store.Path()
			}
			ui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
			ui.Column(c).Gap(10).AlignItems(ui.Stretch).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Children(func() {
					ui.Text(c, m.SettingsDbPath()).FontSize(14).FontWeight(500).TextColor(tk.Text).Grow(1).Basis(0).MinWidth(0)
					ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
						if s.IsCustomDataDir() {
							if action.Button(c, m.SettingsResetFolder(), action.ButtonProps{}).Clicked() && s.OnResetDataDir != nil {
								s.OnResetDataDir()
							}
						}
						if action.Button(c, m.SettingsRevealFolder(), action.ButtonProps{}).Clicked() && s.OnRevealDataDir != nil {
							s.OnRevealDataDir(dbPath)
						}
						if action.Button(c, m.SettingsChangeFolder(), action.ButtonProps{Variant: action.Primary}).Clicked() && s.OnChooseDataDir != nil {
							s.OnChooseDataDir()
						}
					})
				})
				ui.Row(c).Padding(8, 12).Gap(10).Radius(tk.BorderRadius).
					Background(tk.BgContainer).Border(1, tk.BorderSecondary).
					AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					pathEl := ui.Text(c, dataDir).FontSize(12).TextColor(tk.TextSecondary).SingleLine()
					applyCodeFont(pathEl, s)
					ui.Box(c).Shrink(0).Children(func() {
						display.Tag(c, "WAL + FTS5", display.TagProps{Color: display.TagSuccess, Variant: display.TagFilled})
					})
				})
			})
		})
	})
}

func cmdKModal(c *ui.Context, s *app.State, tk *theme.Tokens) {
	m := tr(c, s)
	feedback.Modal(c, &s.CmdKOpen, feedback.ModalProps{
		Width:    600,
		NoFooter: true,
	}, func() {
		ui.Column(c).Gap(12).Children(func() {
			ui.Column(c).AlignSelf(ui.Stretch).AlignItems(ui.Stretch).Padding(0, 36, 0, 0).Children(func() {
				field.SearchBar(c, &s.CmdKQuery, field.SearchBarProps{
					Placeholder: m.CmdkPlaceholder(),
					Size:        theme.Middle,
				})
			})
			searchStart := time.Now()
			matches := s.FilterPages(s.CmdKQuery)
			blockHits := s.SearchBlocks(s.CmdKQuery, 6)
			taskHits := s.SearchTasks(s.CmdKQuery, 6)
			elapsedMs := float64(time.Since(searchStart).Microseconds()) / 1000.0

			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				action.Segmented(c, &s.CmdKTab, []string{m.CmdkTabAll(), m.CmdkTabPages(), m.CmdkTabBlocks(), m.CmdkTabTasks()}, action.SegmentedProps{Size: theme.Small})
				display.Tag(c, fmt.Sprintf("FTS5 · %.1f ms", elapsedMs), display.TagProps{Color: display.TagSuccess, Variant: display.TagFilled})
			})

			showPages := s.CmdKTab == 0 || s.CmdKTab == 1
			showBlocks := (s.CmdKTab == 0 || s.CmdKTab == 2) && len(blockHits) > 0
			showTasks := (s.CmdKTab == 0 || s.CmdKTab == 3) && len(taskHits) > 0

			ui.Column(c).Gap(4).Children(func() {
				if (!showPages || len(matches) == 0) && !showBlocks && !showTasks {
					ui.Text(c, m.CmdkEmpty()).FontSize(13).TextColor(tk.TextDescription).Padding(8, 4)
					if q := strings.TrimSpace(s.CmdKQuery); q != "" {
						if action.Button(c, m.CmdkCreatePage(q), action.ButtonProps{Variant: action.Primary, Size: theme.Small}).Clicked() {
							if err := s.CreateAndOpenPage(q); err == nil {
								s.CmdKQuery = ""
								s.CmdKOpen = false
							}
						}
					}
					return
				}
				if showPages && len(matches) > 0 {
					ui.Text(c, m.CmdkSectionPages()).FontSize(11).FontWeight(600).TextColor(tk.TextDescription).Padding(4, 10, 2, 10)
					for _, p := range matches {
						row := ui.ButtonBase(c.Key("cmdk-p-"+p.ID)).Label(p.Title).Row().Height(34).Padding(0, 10).
							AlignItems(ui.Center).Justify(ui.SpaceBetween).Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer)
						if row.Hovered() {
							row.Background(tk.FillTertiary)
						}
						row.Children(func() {
							ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
								ui.Icon(c, lucide.FileText()).FontSize(14).TextColor(tk.TextDescription)
								ui.Text(c, p.Title).FontSize(13).TextColor(tk.Text)
							})
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								if n := s.BacklinkCounts[p.ID]; n > 0 {
									ui.Text(c, m.RefCountShort(n)).FontSize(11).TextColor(tk.Link)
								}
								if p.IsJournal {
									ui.Text(c, m.BadgeJournal()).FontSize(11).TextColor(tk.TextDescription)
								} else {
									ui.Text(c, m.BadgePage()).FontSize(11).TextColor(tk.TextDescription)
								}
							})
						})
						if row.Clicked() {
							s.OpenPage(p.Title)
							s.CmdKOpen = false
						}
					}
				}
				if showBlocks {
					ui.Text(c, m.CmdkSectionBlocks()).FontSize(11).FontWeight(600).TextColor(tk.TextDescription).Padding(8, 10, 2, 10)
					for _, b := range blockHits {
						pageTitle := s.PageTitleByID(b.PageID)
						row := ui.ButtonBase(c.Key("cmdk-b-"+b.ID)).Label(b.Content).Row().MinHeight(38).Padding(6, 10).
							AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer)
						if row.Hovered() {
							row.Background(tk.FillTertiary)
						}
						row.Children(func() {
							ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Basis(0).MinWidth(0).Children(func() {
								ui.Icon(c, lucide.Hash()).FontSize(13).TextColor(tk.TextDescription).Shrink(0)
								ui.Text(c, b.Content).FontSize(13).TextColor(tk.Text).SingleLine()
							})
							if pageTitle != "" {
								ui.Text(c, pageTitle).FontSize(11).TextColor(tk.TextDescription).Shrink(0)
							}
						})
						if row.Clicked() && pageTitle != "" {
							s.OpenPage(pageTitle)
							doc := s.OutlineForPage(pageTitle, false)
							doc.RequestFocus(b.ID, -1)
							s.CmdKOpen = false
						}
					}
				}
				if showTasks {
					todayStr := s.TodayJournalTitle()
					ui.Text(c, m.CmdkSectionTasks()).FontSize(11).FontWeight(600).TextColor(tk.TextDescription).Padding(8, 10, 2, 10)
					for _, t := range taskHits {
						row := ui.ButtonBase(c.Key("cmdk-t-"+t.BlockID)).Label(t.Title).Row().MinHeight(38).Padding(6, 10).
							AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer)
						if row.Hovered() {
							row.Background(tk.FillTertiary)
						}
						row.Children(func() {
							ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Basis(0).MinWidth(0).Children(func() {
								ui.Icon(c, lucide.ListTodo()).FontSize(13).TextColor(tk.TextDescription).Shrink(0)
								ui.Text(c, t.Title).FontSize(13).TextColor(tk.Text).SingleLine()
							})
							ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
								if t.Priority > 0 {
									renderPriorityTag(c, t.Priority)
								}
								if t.Due != "" {
									renderDueTag(c, m, t.Due, todayStr, t.Status == "done")
								}
							})
						})
						if row.Clicked() {
							s.OpenPage(t.PageTitle)
							doc := s.OutlineForPage(t.PageTitle, t.IsJournal)
							doc.RequestFocus(t.BlockID, -1)
							s.CmdKOpen = false
						}
					}
				}
			})
		})
	})
}

func newPageModal(c *ui.Context, s *app.State, tk *theme.Tokens) {
	m := tr(c, s)
	if feedback.Modal(c, &s.NewPageOpen, feedback.ModalProps{
		Title:      m.NewPageModalTitle(),
		Width:      420,
		OkText:     m.ActionCreate(),
		CancelText: m.ActionCancel(),
	}, func() {
		ui.Column(c).Gap(8).Children(func() {
			ui.Text(c, m.NewPageTitleLabel()).FontSize(12).TextColor(tk.TextDescription)
			field.Input(c, &s.NewPageTitle, field.InputProps{Placeholder: m.NewPageTitlePlaceholder()})
		})
	}) {
		if strings.TrimSpace(s.NewPageTitle) != "" {
			if err := s.CreateAndOpenPage(s.NewPageTitle); err != nil {
				feedback.ShowToast(c, feedback.ToastProps{Title: m.NewPageCreateFailed(), Description: err.Error(), Type: feedback.ToastError})
				return
			}
			s.NewPageTitle = ""
			s.NewPageOpen = false
		}
	}
}

func deletePageModal(c *ui.Context, s *app.State, tk *theme.Tokens) {
	m := tr(c, s)
	if feedback.Modal(c, &s.DeletePageOpen, feedback.ModalProps{
		Title:      m.DeletePageModalTitle(),
		Width:      420,
		OkText:     m.ActionDelete(),
		CancelText: m.ActionCancel(),
	}, func() {
		ui.Text(c, m.DeletePageConfirm(s.DeletePageTitle)).FontSize(13).TextColor(tk.TextSecondary)
	}) {
		if err := s.ConfirmDeletePage(); err != nil {
			feedback.ShowToast(c, feedback.ToastProps{Title: m.DeletePageFailed(), Description: err.Error(), Type: feedback.ToastError})
		}
	}
}
