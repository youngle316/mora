package moraui

import (
	"fmt"
	"math"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/yanglele/mora/internal/app"
	"github.com/yanglele/mora/internal/parser"
	"github.com/yanglele/mora/locales"
)

// outlinerView renders a full dual-state interactive block tree for doc, supporting
// Zoom In breadcrumbs and live [[ page autocomplete.
func outlinerView(c *ui.Context, s *app.State, doc *app.OutlineDoc, pageTitle string, tk *theme.Tokens) {
	if doc == nil {
		return
	}
	m := tr(c, s)

	ui.Column(c.Key("outliner-"+doc.PageID)).Gap(2).AlignItems(ui.Stretch).Children(func() {
		// Zoom In breadcrumb bar when zoomed into a subtree
		if doc.ZoomBlockID != "" {
			chain := doc.BreadcrumbChain()
			if len(chain) == 0 {
				doc.ZoomBlockID = ""
			} else {
				renderZoomBreadcrumbs(c, m, doc, pageTitle, chain, tk)
			}
		}

		// Render either full page roots or the zoomed subtree
		if doc.ZoomBlockID != "" {
			if zoomed := doc.ByID[doc.ZoomBlockID]; zoomed != nil {
				renderBlockNode(c, s, doc, zoomed, tk)
			}
		} else {
			for _, root := range doc.Roots {
				renderBlockNode(c, s, doc, root, tk)
			}
		}

		// Quiet clickable tail space below the tree
		tail := ui.ButtonBase(c.Key("tail-"+doc.PageID)).Label(m.OutlinerContinue()).Row().Height(24).
			Cursor(ui.CursorText)
		if tail.Clicked() {
			rows := doc.VisibleRows()
			if len(rows) > 0 {
				last := rows[len(rows)-1].Node
				if last.Content == "" {
					doc.RequestFocus(last.ID, 0)
				} else {
					_, _, _ = doc.SplitBlock(last.ID, last.Content, len([]rune(last.Content)))
				}
			}
		}
	})
}

func renderZoomBreadcrumbs(c *ui.Context, m locales.Messages, doc *app.OutlineDoc, pageTitle string, chain []*app.BlockNode, tk *theme.Tokens) {
	ui.Row(c.Key("zoom-bc-"+doc.PageID)).Wrap().Gap(6).AlignItems(ui.Center).
		Padding(6, 10).Margin(0, 0, 8, 0).Radius(tk.BorderRadiusSM).
		Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).Children(func() {
		rootBtn := ui.ButtonBase(c.Key("bc-root")).Label(pageTitle).Row().Gap(4).AlignItems(ui.Center).
			Padding(2, 6).Radius(tk.BorderRadiusXS).Cursor(ui.CursorPointer)
		if rootBtn.Hovered() {
			rootBtn.Background(tk.FillTertiary)
		}
		rootBtn.Children(func() {
			ui.Icon(c, lucide.FileText()).FontSize(12).TextColor(tk.TextDescription)
			ui.Text(c, pageTitle).FontSize(12).FontWeight(500).TextColor(tk.Link)
		})
		if rootBtn.Clicked() {
			doc.ZoomBlockID = ""
		}

		for i, n := range chain {
			ui.Text(c.Key("sep-"+n.ID), "›").FontSize(12).TextColor(tk.TextQuaternary)
			label := strings.TrimSpace(n.Content)
			if label == "" {
				label = m.OutlinerEmptyBlock()
			}
			runes := []rune(label)
			if len(runes) > 22 {
				label = string(runes[:22]) + "…"
			}
			isLast := i == len(chain)-1
			if isLast {
				ui.Text(c.Key("bc-last-"+n.ID), label).FontSize(12).FontWeight(600).TextColor(tk.Text)
			} else {
				btn := ui.ButtonBase(c.Key("bc-"+n.ID)).Label(label).Row().
					Padding(2, 6).Radius(tk.BorderRadiusXS).Cursor(ui.CursorPointer)
				if btn.Hovered() {
					btn.Background(tk.FillTertiary)
				}
				btn.Children(func() {
					ui.Text(c, label).FontSize(12).TextColor(tk.TextSecondary)
				})
				if btn.Clicked() {
					doc.ZoomBlockID = n.ID
				}
			}
		}
	})
}

func renderBlockNode(c *ui.Context, s *app.State, doc *app.OutlineDoc, node *app.BlockNode, tk *theme.Tokens) {
	isEditing := doc.FocusedID == node.ID
	hasChildren := len(node.Children) > 0

	ui.Column(c.Key("node-"+node.ID)).AlignItems(ui.Stretch).Children(func() {
		row := ui.Row(c.Key("row-"+node.ID)).Gap(6).AlignItems(ui.Start).
			Padding(3, 6, 3, 2).Radius(tk.BorderRadiusSM)
		if isEditing {
			row.Background(tk.FillTertiary)
		} else if row.Hovered() {
			row.Background(tk.FillQuaternary)
		}

		row.Children(func() {
			// Bullet dot (single click collapses/expands, double click zooms into subtree)
			m := tr(c, s)
			bulletLabel := m.OutlinerCollapseBlock()
			if node.Collapsed {
				bulletLabel = m.OutlinerExpandBlock()
			}
			bulletW, bulletH := float32(20), float32(22)
			if runtime.GOOS == "ios" {
				bulletW, bulletH = 24, 26
			}
			bullet := ui.ButtonBase(c.Key("bul-"+node.ID)).Label(bulletLabel).Row().
				Size(bulletW, bulletH).Shrink(0).Center().Radius(bulletW / 2).Cursor(ui.CursorPointer)
			hovered := bullet.Hovered()
			bullet.Children(func() {
				dotColor := tk.TextDescription
				if hovered || isEditing || (hasChildren && node.Collapsed) {
					dotColor = tk.Text
				}
				if hasChildren && node.Collapsed {
					ui.Row(c).Size(14, 14).Center().Radius(7).Background(tk.FillSecondary).Children(func() {
						ui.Box(c).Size(5, 5).Radius(3).Background(dotColor)
					})
				} else {
					size := float32(5)
					if hovered {
						size = 6
					}
					ui.Box(c).Size(size, size).Radius(size / 2).Background(dotColor)
				}
			})
			if bullet.DoubleClicked() {
				doc.ZoomBlockID = node.ID
				_ = doc.SetCollapsed(node.ID, false)
			} else if bullet.Clicked() {
				if hasChildren {
					_ = doc.ToggleCollapse(node.ID)
				} else {
					doc.RequestFocus(node.ID, -1)
				}
			}

			// Dual-state content area
			if isEditing {
				renderEditingBlock(c, s, doc, node, tk)
			} else {
				renderDisplayBlock(c, s, doc, node, tk)
			}
		})

		// Live [[ page autocomplete suggestion panel directly below the editing row
		if isEditing {
			if query, openRune, active := parser.ActiveWikiQuery(node.Content, doc.LastSelEnd); active {
				renderWikiAutocomplete(c, s, doc, node, query, openRune, doc.LastSelEnd, tk)
			}
		}

		// Indented children with subtle vertical guide rail
		if hasChildren && !node.Collapsed {
			ui.Row(c.Key("ch-"+node.ID)).AlignItems(ui.Stretch).Margin(0, 0, 0, 11).Children(func() {
				ui.Box(c).Width(1).Shrink(0).Background(tk.BorderSecondary).Margin(2, 0, 4, 0)
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Padding(0, 0, 0, 13).Gap(2).AlignItems(ui.Stretch).Children(func() {
					for _, child := range node.Children {
						renderBlockNode(c, s, doc, child, tk)
					}
				})
			})
		}
	})
}

func renderWikiAutocomplete(c *ui.Context, s *app.State, doc *app.OutlineDoc, node *app.BlockNode, query string, openRune, caretRune int, tk *theme.Tokens) {
	m := tr(c, s)
	matches := s.FilterPages(query)
	if len(matches) > 6 {
		matches = matches[:6]
	}
	trimmed := strings.TrimSpace(query)
	exactExists := false
	for _, p := range matches {
		if strings.EqualFold(p.Title, trimmed) {
			exactExists = true
			break
		}
	}

	ui.Column(c.Key("ac-"+node.ID)).Margin(4, 0, 6, 26).Padding(6).Gap(2).
		Width(340).MaxWidthPercent(94).Radius(tk.BorderRadius).
		Background(tk.BgElevated).Border(1, tk.Border).Children(func() {
		ui.Row(c).Padding(2, 8, 4, 8).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, m.OutlinerLinkToPage()).FontSize(11).FontWeight(600).TextColor(tk.TextDescription)
		})
		for _, p := range matches {
			row := ui.ButtonBase(c.Key("ac-item-"+p.ID)).Label(p.Title).Row().Height(30).Padding(0, 8).
				AlignItems(ui.Center).Justify(ui.SpaceBetween).Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer)
			if row.Hovered() {
				row.Background(tk.FillTertiary)
			}
			row.Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					icon := lucide.FileText()
					if p.IsJournal {
						icon = lucide.Calendar()
					}
					ui.Icon(c, icon).FontSize(13).TextColor(tk.TextDescription)
					ui.Text(c, p.Title).FontSize(13).TextColor(tk.Text).SingleLine()
				})
				if n := s.BacklinkCounts[p.ID]; n > 0 {
					ui.Text(c, fmt.Sprintf("%d", n)).FontSize(11).TextColor(tk.TextDescription)
				}
			})
			if row.Clicked() {
				doc.ApplyWikiCompletion(node.ID, node.Content, openRune, caretRune, p.Title)
			}
		}
		if trimmed != "" && !exactExists {
			createLabel := m.OutlinerCreateAndLink(trimmed)
			createRow := ui.ButtonBase(c.Key("ac-new")).Label(createLabel).Row().Height(30).Padding(0, 8).
				Gap(6).AlignItems(ui.Center).Justify(ui.Start).Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer)
			if createRow.Hovered() {
				createRow.Background(tk.FillTertiary)
			}
			createRow.Children(func() {
				ui.Icon(c, lucide.Plus()).FontSize(13).TextColor(tk.Link)
				ui.Text(c, createLabel).FontSize(13).TextColor(tk.Link).SingleLine()
			})
			if createRow.Clicked() {
				doc.ApplyWikiCompletion(node.ID, node.Content, openRune, caretRune, trimmed)
			}
		}
	})
}

func renderEditingBlock(c *ui.Context, s *app.State, doc *app.OutlineDoc, node *app.BlockNode, tk *theme.Tokens) {
	in := ui.TextAreaBase(c.Key("ed-"+node.ID), &node.Content).
		Lines(1, 50).
		Grow(1).Basis(0).MinWidth(0).
		FontSize(bodyFontSize(s)).LineHeight(1.6).
		TextColor(tk.Text).CaretColor(tk.Primary).
		FocusRing(false)
	applyBodyFont(in, s)

	if doc.PendingFocusID == node.ID {
		in.Focus()
		caret := doc.PendingCaret
		rlen := len([]rune(node.Content))
		if caret < 0 || caret > rlen {
			caret = rlen
		}
		selEnd := caret
		if doc.PendingSelEnd >= 0 {
			selEnd = min(max(doc.PendingSelEnd, caret), rlen)
		}
		in.SetTextSelection(caret, selEnd)
		doc.PendingFocusID = ""
		doc.PendingSelEnd = -2
		doc.LastSelStart, doc.LastSelEnd = caret, selEnd
		doc.LastFocusedText = node.Content
	}

	if in.Changed() {
		doc.RecordTextEditUndo(node.ID, doc.LastFocusedText, node.Content, doc.LastSelEnd)
		doc.LastFocusedText = node.Content
		if doc.Store != nil {
			_ = doc.Store.UpdateBlockContent(node.ID, node.Content)
			if doc.OnLinksChanged != nil {
				doc.OnLinksChanged()
			}
		}
	}

	if in.Focused() {
		s.ActiveOutlinePageID = doc.PageID
		doc.LastSelStart, doc.LastSelEnd = in.TextSelection()
		doc.LastFocusedText = node.Content
	} else if in.FocusLeft() && doc.PendingFocusID == "" && doc.FocusedID == node.ID {
		if doc.Store != nil {
			_ = doc.Store.UpdateBlockContent(node.ID, node.Content)
			if doc.OnLinksChanged != nil {
				doc.OnLinksChanged()
			}
		}
		doc.FocusedID = ""
	}

	in.OnTextKey(func(k ui.TextKey) bool {
		// Outline-level Undo / Redo (⌘Z / ⇧⌘Z): handles both intra-block text edits and deleted/split/moved blocks.
		if k.Key == ui.KeyZ && (k.Mods == ui.Cmd || k.Mods == ui.Cmd|ui.Shift) {
			if k.Mods == ui.Cmd {
				live := k.Text()
				if live != doc.LastFocusedText {
					doc.RecordTextEditUndo(node.ID, doc.LastFocusedText, live, doc.LastSelEnd)
					node.Content = live
					doc.LastFocusedText = live
				}
				if doc.Undo() {
					if doc.FocusedID == node.ID {
						if cur := doc.ByID[node.ID]; cur != nil {
							k.SetText(cur.Content)
						}
					}
					return true
				}
				return false
			}
			if doc.Redo() {
				if doc.FocusedID == node.ID {
					if cur := doc.ByID[node.ID]; cur != nil {
						k.SetText(cur.Content)
					}
				}
				return true
			}
			return false
		}

		// Markdown inline formatting shortcuts:
		// ⌘B (**bold**), ⌘I (*italic*), ⇧⌘X (~~strike~~), ⌘E (`code`), ⇧⌘H (==highlight==)
		var wrapDelim string
		switch {
		case k.Key == ui.KeyB && k.Mods == ui.Cmd:
			wrapDelim = "**"
		case k.Key == ui.KeyI && k.Mods == ui.Cmd:
			wrapDelim = "*"
		case k.Key == ui.KeyX && k.Mods == ui.Cmd|ui.Shift:
			wrapDelim = "~~"
		case k.Key == ui.KeyE && k.Mods == ui.Cmd:
			wrapDelim = "`"
		case k.Key == ui.KeyH && k.Mods == ui.Cmd|ui.Shift:
			wrapDelim = "=="
		}
		if wrapDelim != "" {
			live := k.Text()
			selStart, selEnd := doc.EstimateLiveCaret(live)
			next, _, _ := doc.ToggleWrapSelection(node.ID, live, selStart, selEnd, wrapDelim)
			k.SetText(next)
			return true
		}

		// Keyboard completion when typing inside an open [[query
		if k.Key == ui.KeyTab && k.Mods == 0 {
			live := k.Text()
			_, selEnd := doc.EstimateLiveCaret(live)
			if q, openRune, active := parser.ActiveWikiQuery(live, selEnd); active {
				matches := s.FilterPages(q)
				target := strings.TrimSpace(q)
				if len(matches) > 0 {
					target = matches[0].Title
				}
				if target != "" {
					next, _ := doc.ApplyWikiCompletion(node.ID, live, openRune, selEnd, target)
					k.SetText(next)
					return true
				}
			}
		}

		switch k.Key {
		case ui.KeyEnter:
			if k.Mods != 0 {
				return false // Shift+Enter inserts a soft newline inside the block
			}
			live := k.Text()
			selStart, selEnd := doc.EstimateLiveCaret(live)
			if selStart != selEnd {
				runes := []rune(live)
				live = string(runes[:selStart]) + string(runes[selEnd:])
			}
			newID, _, err := doc.SplitBlock(node.ID, live, selStart)
			if err != nil {
				return true
			}
			if cur := doc.ByID[node.ID]; cur != nil {
				k.SetText(cur.Content)
			}
			_ = newID
			return true

		case ui.KeyTab:
			if k.Mods == ui.Shift {
				if doc.OutdentBlock(node.ID, k.Text()) {
					selStart, _ := doc.EstimateLiveCaret(k.Text())
					doc.RequestFocus(node.ID, selStart)
				}
				return true
			}
			if k.Mods == 0 {
				if doc.IndentBlock(node.ID, k.Text()) {
					selStart, _ := doc.EstimateLiveCaret(k.Text())
					doc.RequestFocus(node.ID, selStart)
				}
				return true
			}

		case ui.KeyBackspace:
			if k.Mods != 0 {
				return false
			}
			live := k.Text()
			selStart, selEnd := doc.EstimateLiveCaret(live)
			if selStart == 0 && selEnd == 0 {
				if prevID, caret, ok := doc.BackspaceAtStart(node.ID, live); ok {
					doc.RequestFocus(prevID, caret)
					return true
				}
			}

		case ui.KeyUp:
			if k.Mods == ui.Cmd {
				_ = doc.SetCollapsed(node.ID, true)
				return true
			}
			if k.Mods == 0 {
				live := k.Text()
				selStart, _ := doc.EstimateLiveCaret(live)
				runes := []rune(live)
				before := string(runes[:min(selStart, len(runes))])
				if !strings.ContainsRune(before, '\n') {
					if prevID := doc.PrevVisible(node.ID); prevID != "" {
						_ = doc.SaveContent(node.ID, live)
						doc.RequestFocus(prevID, -1)
						return true
					}
				}
			}

		case ui.KeyDown:
			if k.Mods == ui.Cmd {
				_ = doc.SetCollapsed(node.ID, false)
				return true
			}
			if k.Mods == 0 {
				live := k.Text()
				_, selEnd := doc.EstimateLiveCaret(live)
				runes := []rune(live)
				after := string(runes[min(selEnd, len(runes)):])
				if !strings.ContainsRune(after, '\n') {
					if nextID := doc.NextVisible(node.ID); nextID != "" {
						_ = doc.SaveContent(node.ID, live)
						doc.RequestFocus(nextID, 0)
						return true
					}
				}
			}

		case ui.KeyEscape:
			_ = doc.SaveContent(node.ID, k.Text())
			doc.FocusedID = ""
			return true
		}
		return false
	})
}

func renderDisplayBlock(c *ui.Context, s *app.State, doc *app.OutlineDoc, node *app.BlockNode, tk *theme.Tokens) {
	m := tr(c, s)
	meta := parser.ParseBlockTask(node.Content, time.Now())

	if meta.IsTask {
		checked := meta.Status == "done"
		prevChecked := checked
		ui.Row(c.Key("trow-"+node.ID)).Grow(1).Basis(0).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
			choice.Checkbox(c.Key("chk-"+node.ID), &checked, "", choice.CheckboxProps{}).Label(meta.Title)

			box := ui.ButtonBase(c.Key("disp-"+node.ID)).Label(m.OutlinerEditTask()).Row().
				Grow(1).Basis(0).MinWidth(0).MinHeight(22).Gap(6).
				AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorText)
			linkClicked, urlClicked := "", ""
			box.Children(func() {
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
					if checked {
						ui.Text(c, meta.Title).FontSize(bodyFontSize(s)).LineHeight(1.6).TextColor(tk.TextDescription)
					} else {
						linkClicked, urlClicked = renderInlineTokens(c, s, meta.Title, tk)
					}
				})
				if meta.Priority > 0 {
					renderPriorityTag(c, meta.Priority)
				}
				if meta.Due != "" {
					renderDueTag(c, m, meta.Due, s.TodayJournalTitle(), checked)
				}
			})
			switch {
			case linkClicked != "":
				s.OpenOrCreatePage(linkClicked)
			case urlClicked != "":
				s.OpenExternalURL(urlClicked)
			case box.Clicked():
				doc.RequestFocus(node.ID, -1)
			}
		})
		if checked != prevChecked {
			s.ToggleTaskBlock(node.ID, node.PageID)
		}
		return
	}

	// Standalone external URL block -> compact horizontal Bookmark Card (toggleable to compact pill)
	if rawURL, customLabel, isStandalone := parser.StandaloneURL(node.Content); isStandalone {
		ui.Column(c.Key("scol-"+node.ID)).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
			renderStandaloneURLLine(c, s, doc, node, node.ID, rawURL, customLabel, tk)
		})
		return
	}

	// Multi-line block (Shift+Enter): preserve line breaks and upgrade any standalone URL line into a Bookmark Card
	if strings.Contains(node.Content, "\n") {
		lines := strings.Split(strings.ReplaceAll(node.Content, "\r\n", "\n"), "\n")
		ui.Column(c.Key("ml-"+node.ID)).Grow(1).Basis(0).MinWidth(0).Gap(6).AlignItems(ui.Stretch).Children(func() {
			for i, line := range lines {
				if rawURL, customLabel, isStandalone := parser.StandaloneURL(line); isStandalone {
					cardKey := fmt.Sprintf("%s#%d", node.ID, i)
					renderStandaloneURLLine(c, s, doc, node, cardKey, rawURL, customLabel, tk)
					continue
				}
				lineKey := fmt.Sprintf("disp-%s-%d", node.ID, i)
				row := ui.ButtonBase(c.Key(lineKey)).Label(m.OutlinerEditBlock()).Row().
					AlignSelf(ui.Stretch).MinWidth(0).MinHeight(20).
					AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorText)
				linkClicked, urlClicked := "", ""
				row.Children(func() {
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
						if strings.TrimSpace(line) == "" {
							ui.Text(c, " ").FontSize(bodyFontSize(s)).LineHeight(1.4)
							return
						}
						linkClicked, urlClicked = renderInlineTokens(c, s, line, tk)
					})
				})
				switch {
				case linkClicked != "":
					s.OpenOrCreatePage(linkClicked)
				case urlClicked != "":
					s.OpenExternalURL(urlClicked)
				case row.Clicked():
					doc.RequestFocus(node.ID, -1)
				}
			}
		})
		return
	}

	box := ui.ButtonBase(c.Key("disp-"+node.ID)).Label(m.OutlinerEditBlock()).Row().
		Grow(1).Basis(0).MinWidth(0).MinHeight(22).
		AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorText)

	linkClicked, urlClicked := "", ""
	box.Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
			if node.Content == "" {
				if len(doc.Roots) == 1 && len(node.Children) == 0 {
					ui.Text(c, m.OutlinerEmptyPlaceholder()).FontSize(bodyFontSize(s)).LineHeight(1.6).TextColor(tk.TextQuaternary)
				} else {
					ui.Text(c, " ").FontSize(bodyFontSize(s)).LineHeight(1.6)
				}
				return
			}
			linkClicked, urlClicked = renderInlineTokens(c, s, node.Content, tk)
		})
	})

	switch {
	case linkClicked != "":
		s.OpenOrCreatePage(linkClicked)
	case urlClicked != "":
		s.OpenExternalURL(urlClicked)
	case box.Clicked():
		doc.RequestFocus(node.ID, -1)
	}
}

func renderStandaloneURLLine(c *ui.Context, s *app.State, doc *app.OutlineDoc, node *app.BlockNode, cardKey, rawURL, customLabel string, tk *theme.Tokens) {
	m := tr(c, s)
	if !s.URLCardAsPill[cardKey] {
		renderBookmarkCard(c, s, doc, node, cardKey, rawURL, customLabel, tk)
		return
	}
	ui.Row(c.Key("upill-row-"+cardKey)).AlignSelf(ui.Stretch).MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
		if renderInlineURLPill(c.Key("upill-"+cardKey), s, rawURL, customLabel, tk) {
			s.OpenExternalURL(rawURL)
		}
		if action.ActionIcon(c.Key("upill-exp-"+cardKey), lucide.Maximize2(), action.ActionIconProps{
			Size:  theme.Small,
			Title: m.LinkSwitchToCard(),
		}).Clicked() {
			delete(s.URLCardAsPill, cardKey)
		}
		if action.ActionIcon(c.Key("upill-ed-"+cardKey), lucide.Pencil(), action.ActionIconProps{
			Size:  theme.Small,
			Title: m.LinkEditRaw(),
		}).Clicked() {
			doc.RequestFocus(node.ID, -1)
		}
	})
}

func renderPriorityTag(c *ui.Context, prio int) {
	switch prio {
	case 1:
		display.Tag(c, "P1", display.TagProps{Color: display.TagError, Variant: display.TagFilled})
	case 2:
		display.Tag(c, "P2", display.TagProps{Color: display.TagWarning, Variant: display.TagFilled})
	case 3:
		display.Tag(c, "P3", display.TagProps{Color: display.TagInfo, Variant: display.TagFilled})
	}
}

func renderDueTag(c *ui.Context, m locales.Messages, due, today string, done bool) {
	if due == "" {
		return
	}
	label := due
	color := display.TagGray
	switch {
	case !done && due < today:
		short := due
		if len(due) >= 10 {
			short = due[5:]
		}
		label = m.TasksOverdueDue(short)
		color = display.TagError
	case due == today:
		label = m.Today()
		if !done {
			color = display.TagInfo
		}
	default:
		if len(due) >= 10 {
			label = due[5:]
		}
	}
	display.Tag(c, label, display.TagProps{Color: color, Variant: display.TagFilled})
}

type inlineURLIconSpec struct {
	siteKind    string
	rawURL      string
	faviconData []byte
}

// inlineURLSpacer builds a non-breaking whitespace prefix placed inside the URL pill span
// so the site icon painted on top sits cleanly inside the same unified pill background,
// never splits across a line break from the link text, and never repeats on wrapped lines.
func inlineURLSpacer(c *ui.Context, font string, textSize, iconSize, iconGap float32) string {
	targetW := iconSize + iconGap
	nbspW, _ := c.MeasureText(0, ui.Span{Text: "\u00A0", Font: font, Size: textSize, Weight: 500})
	if nbspW <= 0.5 {
		nbspW = textSize * 0.28
	}
	nnbspW, _ := c.MeasureText(0, ui.Span{Text: "\u202F", Font: font, Size: textSize, Weight: 500})

	n := max(int(math.Ceil(float64(targetW/nbspW))), 1)
	n = min(n, 16)
	best := strings.Repeat("\u00A0", n)
	bestDiff := float32(n)*nbspW - targetW

	// If swapping the trailing NBSP for a Narrow NBSP (U+202F, also Unicode GL non-breaking)
	// gets closer to targetW while keeping at least 3px breathing room after the icon, prefer it.
	if n > 1 && nnbspW > 0.5 && nnbspW < nbspW {
		altW := float32(n-1)*nbspW + nnbspW
		if altW >= iconSize+3 && float32(math.Abs(float64(altW-targetW))) < float32(math.Abs(float64(bestDiff))) {
			best = strings.Repeat("\u00A0", n-1) + "\u202F"
		}
	}
	// Prefix with Word Joiner (U+2060) so the zero-width U+FFFC anchor before the span
	// stays glued to the start of the pill across line wraps.
	return "\u2060" + best
}

// renderInlineTokens draws block text as a single continuous flowing ui.RichText paragraph
// supporting headings (# / ## / ###), blockquotes (> ), **bold**, *italic*, ~~strike~~,
// ==highlight==, `code`, #tag, clickable [[Page]] links, and clickable external URLs with
// inline brand icons/favicons — wrapping naturally mid-sentence without forced line breaks.
// Returns (clickedPageTitle, clickedExternalURL).
func renderInlineTokens(c *ui.Context, s *app.State, content string, tk *theme.Tokens) (string, string) {
	fs := bodyFontSize(s)
	cs := codeFontSize(s)

	headingLevel, isQuote, body := parser.ParseLinePrefix(content)
	lineHeight := float32(1.6)
	baseWeight := 400
	baseColor := tk.Text
	switch headingLevel {
	case 1:
		fs += 6
		lineHeight = 1.35
		baseWeight = 700
	case 2:
		fs += 4
		lineHeight = 1.4
		baseWeight = 600
	case 3:
		fs += 2
		lineHeight = 1.45
		baseWeight = 600
	}
	if isQuote {
		baseColor = tk.TextSecondary
	}

	tokens := parser.ParseInline(body)
	if len(tokens) == 0 {
		el := ui.Text(c, " ").FontSize(fs).LineHeight(lineHeight).TextColor(baseColor)
		applyBodyFont(el, s)
		return "", ""
	}

	linkClicked := ""
	urlClicked := ""

	renderParagraph := func() {
		if len(tokens) == 1 && tokens[0].Kind == parser.TokenText {
			el := ui.Text(c, body).FontSize(fs).FontWeight(baseWeight).LineHeight(lineHeight).TextColor(baseColor)
			applyBodyFont(el, s)
			return
		}

		// Unified inline URL pill metrics:
		// An invisible U+FFFC anchor (0.01px wide) immediately precedes the URL text span so
		// DrawObjects knows the exact baseline & x coordinate of the pill's left edge, while
		// the icon itself is painted on top of the pill's unified rounded background inside
		// the leading non-breaking spacer.
		urlTextSize := max(fs-1, 11)
		urlIconSize := max(fs+1, 14)
		const (
			urlAnchorW = float32(0.01)
			urlPadX    = float32(6)
			urlPadY    = float32(1.5)
			urlIconGap = float32(4.5)
		)
		urlAnchorH := urlTextSize * 0.85
		urlSpacer := ""

		// Pre-index inline site icon rune offsets so DrawObjects paints each icon at its exact glyph position
		// even if parts of the paragraph are clipped off-screen.
		var iconByRune map[int]inlineURLIconSpec
		runeOff := 0
		type resolvedURL struct {
			siteKind    string
			displayText string
			tooltip     string
			faviconData []byte
		}
		urlInfo := map[int]resolvedURL{}
		for i, tok := range tokens {
			switch tok.Kind {
			case parser.TokenText, parser.TokenBold, parser.TokenItalic, parser.TokenStrike,
				parser.TokenCode, parser.TokenHighlight, parser.TokenTag:
				runeOff += utf8.RuneCountInString(tok.Text)
			case parser.TokenPageLink:
				label := tok.Text
				if s.ShowBrackets {
					label = "[[" + tok.Text + "]]"
				}
				runeOff += utf8.RuneCountInString(label)
			case parser.TokenURL:
				if urlSpacer == "" {
					urlSpacer = inlineURLSpacer(c, s.BodyFont, urlTextSize, urlIconSize, urlIconGap)
				}
				sk, dt, tip, fav := resolveInlineURLDisplay(s, tok.URL, tok.Text)
				urlInfo[i] = resolvedURL{siteKind: sk, displayText: dt, tooltip: tip, faviconData: fav}
				if iconByRune == nil {
					iconByRune = map[int]inlineURLIconSpec{}
				}
				iconByRune[runeOff] = inlineURLIconSpec{siteKind: sk, rawURL: tok.URL, faviconData: fav}
				// Matches the emitted "\uFFFC" + urlSpacer + displayText + " ↗"
				runeOff += 1 + utf8.RuneCountInString(urlSpacer) + utf8.RuneCountInString(dt) + 2
			}
		}

		rt := ui.RichText(c).FontSize(fs).FontWeight(baseWeight).LineHeight(lineHeight).
			TextColor(baseColor).AlignSelf(ui.Stretch)
		applyBodyFont(rt, s)
		if len(iconByRune) > 0 {
			icons := iconByRune
			rt.DrawObjects(func(p *ui.Painter, at int, r ui.Rect) {
				if spec, ok := icons[at]; ok {
					// Span background spans [baseline - size*0.98 - py, baseline + size*0.34 + py],
					// so its vertical center is baseline - size*0.32.
					baselineY := r.Y + urlAnchorH
					pillCenterY := baselineY - urlTextSize*0.32
					iconRect := ui.Rect{
						X: r.X + urlAnchorW + urlPadX,
						Y: pillCenterY - urlIconSize/2,
						W: urlIconSize,
						H: urlIconSize,
					}
					paintSiteIcon(p, spec.siteKind, spec.rawURL, spec.faviconData, iconRect, tk)
				}
			})
		}

		rt.Children(func() {
			for i, tok := range tokens {
				switch tok.Kind {
				case parser.TokenText:
					ui.Text(c.Key(i), tok.Text)

				case parser.TokenBold:
					ui.RichText(c.Key(i), ui.Span{
						Text:   tok.Text,
						Weight: 700,
					})

				case parser.TokenItalic:
					ui.RichText(c.Key(i), ui.Span{
						Text:   tok.Text,
						Italic: true,
					})

				case parser.TokenStrike:
					ui.RichText(c.Key(i), ui.Span{
						Text:          tok.Text,
						Strikethrough: true,
						Color:         tk.TextDescription,
					})

				case parser.TokenHighlight:
					ui.RichText(c.Key(i), ui.Span{
						Text:       tok.Text,
						Background: tk.WarningBg,
						Radius:     3,
						PaddingX:   4,
						PaddingY:   1,
					})

				case parser.TokenCode:
					ui.RichText(c.Key(i), ui.Span{
						Text:       tok.Text,
						Font:       s.EffectiveCodeFont(),
						Size:       cs,
						Background: tk.FillTertiary,
						Radius:     3,
						PaddingX:   5,
						PaddingY:   1,
					})

				case parser.TokenTag:
					ui.RichText(c.Key(i), ui.Span{
						Text:       tok.Text,
						Size:       max(fs-1, 11),
						Weight:     500,
						Color:      tk.TextSecondary,
						Background: tk.FillSecondary,
						Radius:     4,
						PaddingX:   6,
						PaddingY:   1,
					})

				case parser.TokenPageLink:
					label := tok.Text
					if s.ShowBrackets {
						label = "[[" + tok.Text + "]]"
					}
					el := ui.RichText(c.Key(i), ui.Span{
						Text:       label,
						Weight:     500,
						Color:      tk.Link,
						Background: tk.InfoFillTertiary,
						Radius:     3,
						PaddingX:   4,
						PaddingY:   1,
					}).Cursor(ui.CursorPointer)
					if el.Clicked() {
						linkClicked = tok.Text
					}

				case parser.TokenURL:
					info := urlInfo[i]
					el := ui.RichText(c.Key(i),
						ui.Span{
							Text:          "\uFFFC",
							ObjectWidth:   urlAnchorW,
							ObjectHeight:  urlAnchorH,
							ObjectDescent: 0,
						},
						ui.Span{
							Text:       urlSpacer + info.displayText + " ↗",
							Size:       urlTextSize,
							Weight:     500,
							Color:      tk.Text,
							Background: tk.FillTertiary,
							Radius:     4,
							PaddingX:   urlPadX,
							PaddingY:   urlPadY,
						},
					).Tooltip(info.tooltip).Cursor(ui.CursorPointer)
					if el.Clicked() {
						urlClicked = tok.URL
					}
				}
			}
		})
	}

	if isQuote {
		ui.Row(c.Key("bq")).AlignSelf(ui.Stretch).AlignItems(ui.Stretch).Gap(10).Padding(2, 0).Children(func() {
			ui.Box(c).Width(3).Shrink(0).Radius(2).Background(tk.Border)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
				renderParagraph()
			})
		})
	} else {
		renderParagraph()
	}

	return linkClicked, urlClicked
}
