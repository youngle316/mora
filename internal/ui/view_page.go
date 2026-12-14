package moraui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/yanglele/mora/internal/app"
	"github.com/yanglele/mora/internal/parser"
	"github.com/yanglele/mora/internal/store"
)

var attrPresetKeys = []struct {
	Key  string
	Type string
}{
	{Key: "Type", Type: "select"},
	{Key: "Status", Type: "select"},
	{Key: "Related", Type: "page_ref"},
	{Key: "Role", Type: "text"},
	{Key: "Company", Type: "page_ref"},
	{Key: "Date", Type: "date"},
	{Key: "URL", Type: "url"},
}

func pageDetailView(c *ui.Context, s *app.State, tk *theme.Tokens, title string) {
	m := tr(c, s)
	doc := s.OutlineForPage(title, false)
	page, hasPage := s.PageByTitle(title)
	blCount := 0
	if hasPage {
		blCount = s.BacklinkCounts[page.ID]
	}

	// Title row + backlink count badge
	ui.Row(c).Gap(12).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Text(c, title).FontSize(pageTitleFontSize(s)).FontWeight(700).TextColor(tk.Text)
		})
		ui.Row(c).Shrink(0).Gap(6).AlignItems(ui.Center).Children(func() {
			display.Tag(c, m.BlockCount(len(doc.ByID)), display.TagProps{Variant: display.TagFilled})
			if blCount > 0 {
				display.Tag(c, m.BacklinkCount(blCount), display.TagProps{Color: display.TagInfo, Variant: display.TagFilled})
			}
		})
	})

	// Structured Page Attributes Panel
	if hasPage {
		renderAttributesPanel(c, s, page.ID, tk)
	}

	// Live outliner body
	outlinerView(c, s, doc, title, tk)

	// Divider + Linked References section
	ui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary).Margin(16, 0, 12, 0)
	if hasPage {
		renderBacklinksSection(c, s, page.ID, tk)
	}
}

func renderAttributesPanel(c *ui.Context, s *app.State, pageID string, tk *theme.Tokens) {
	m := tr(c, s)
	attrs := s.AttributesForPage(pageID)

	ui.Column(c.Key("attrs-"+pageID)).Padding(10, 14).Gap(6).Radius(tk.BorderRadius).
		Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).AlignItems(ui.Stretch).Children(func() {
		for _, a := range attrs {
			renderAttributeRow(c, s, a, tk)
		}

		if s.AddingAttr {
			if len(attrs) > 0 {
				ui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary).Margin(4, 0)
			}
			renderAddAttributeForm(c, s, pageID, tk)
		} else {
			ui.Row(c).AlignItems(ui.Center).Justify(ui.Start).Padding(2, 0, 0, 0).Children(func() {
				addBtn := ui.ButtonBase(c.Key("add-attr-btn")).Label(m.PageAddAttribute()).Row().Gap(6).
					Padding(2, 6).Radius(tk.BorderRadiusXS).AlignItems(ui.Center).Cursor(ui.CursorPointer)
				if addBtn.Hovered() {
					addBtn.Background(tk.FillTertiary)
				}
				addBtn.Children(func() {
					ui.Icon(c, lucide.Plus()).FontSize(13).TextColor(tk.TextDescription)
					ui.Text(c, m.PageAddAttribute()).FontSize(12).TextColor(tk.TextSecondary)
				})
				if addBtn.Clicked() {
					s.AddingAttr = true
				}
			})
		}
	})
}

func renderAttributeRow(c *ui.Context, s *app.State, a store.PageAttribute, tk *theme.Tokens) {
	m := tr(c, s)
	usage := s.AttrUsage[a.Key]
	ui.Row(c.Key("arow-"+a.ID)).MinHeight(28).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Width(112).Shrink(0).Gap(6).AlignItems(ui.Center).TextColor(tk.TextDescription).Children(func() {
			ui.Icon(c, attributeIcon(a.Type)).FontSize(13)
			ui.Text(c, a.Key).FontSize(13).FontWeight(500).SingleLine()
		})

		ui.Row(c).Grow(1).Basis(0).MinWidth(0).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			renderAttributeValue(c, s, a, tk)
		})

		ui.Row(c).Shrink(0).Gap(6).AlignItems(ui.Center).Children(func() {
			if usage > 0 {
				ui.Text(c, m.PageAttrUsage(usage)).FontSize(11).TextColor(tk.TextQuaternary)
			}
			if action.ActionIcon(c.Key("adel-"+a.ID), lucide.X(), action.ActionIconProps{
				Size:  theme.Small,
				Title: m.PageAttrDelete(),
			}).Clicked() {
				s.DeleteAttribute(a.ID)
			}
		})
	})
}

func renderAttributeValue(c *ui.Context, s *app.State, a store.PageAttribute, tk *theme.Tokens) {
	if a.Value == "" {
		ui.Text(c, "—").FontSize(13).TextColor(tk.TextQuaternary)
		return
	}

	links := parser.ExtractPageLinks(a.Value)
	if len(links) > 0 {
		clicked, urlClicked := renderInlineTokens(c, s, a.Value, tk)
		if clicked != "" {
			s.OpenOrCreatePage(clicked)
		} else if urlClicked != "" {
			s.OpenExternalURL(urlClicked)
		}
		return
	}
	if a.Type == "page_ref" {
		for i, part := range strings.Split(a.Value, ",") {
			title := strings.TrimSpace(part)
			if title == "" {
				continue
			}
			pill := ui.ButtonBase(c.Key(i)).Label(title).Row().Padding(1, 6).Radius(tk.BorderRadiusXS).
				Background(tk.InfoFillTertiary).Cursor(ui.CursorPointer)
			if pill.Hovered() {
				pill.Background(tk.InfoFillSecondary)
			}
			pill.Children(func() {
				label := title
				if s.ShowBrackets {
					label = "[[" + title + "]]"
				}
				ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(tk.Link)
			})
			if pill.Clicked() {
				s.OpenOrCreatePage(title)
			}
		}
		return
	}

	switch a.Type {
	case "select":
		color := display.TagGray
		lower := strings.ToLower(a.Value)
		switch {
		case lower == "active" || lower == "done" || lower == "in progress":
			color = display.TagSuccess
		case lower == "architecture" || lower == "design" || lower == "guide":
			color = display.TagInfo
		}
		display.Tag(c, a.Value, display.TagProps{Color: color, Variant: display.TagFilled})
	case "url":
		if renderInlineURLPill(c, s, a.Value, "", tk) {
			s.OpenExternalURL(a.Value)
		}
	default:
		ui.Text(c, a.Value).FontSize(13).TextColor(tk.Text)
	}
}

func renderAddAttributeForm(c *ui.Context, s *app.State, pageID string, tk *theme.Tokens) {
	m := tr(c, s)
	typeOptions := []field.SelectOption{
		{Value: "text", Label: m.AttrTypeText()},
		{Value: "select", Label: m.AttrTypeSelect()},
		{Value: "page_ref", Label: m.AttrTypePageRef()},
		{Value: "date", Label: m.AttrTypeDate()},
		{Value: "url", Label: m.AttrTypeURL()},
	}

	ui.Column(c.Key("add-attr-form")).Gap(8).AlignItems(ui.Stretch).Children(func() {
		ui.Row(c).Wrap().Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Text(c, m.PageAttrPresets()).FontSize(11).TextColor(tk.TextDescription)
			for _, preset := range attrPresetKeys {
				label := preset.Key
				if n := s.AttrUsage[preset.Key]; n > 0 {
					label = fmt.Sprintf("%s (%d)", preset.Key, n)
				}
				chip := ui.ButtonBase(c.Key("preset-"+preset.Key)).Label(preset.Key).Row().
					Padding(2, 7).Radius(99).Background(tk.FillTertiary).Cursor(ui.CursorPointer)
				if chip.Hovered() {
					chip.Background(tk.FillSecondary)
				}
				chip.Children(func() {
					ui.Text(c, label).FontSize(11).TextColor(tk.TextSecondary)
				})
				if chip.Clicked() {
					s.NewAttrKey = preset.Key
					s.NewAttrType = preset.Type
				}
			}
		})

		ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Width(120).AlignItems(ui.Stretch).Children(func() {
				field.Input(c, &s.NewAttrKey, field.InputProps{Placeholder: m.PageAttrKeyPlaceholder()})
			})
			ui.Column(c).Width(116).AlignItems(ui.Stretch).Children(func() {
				field.Select(c, &s.NewAttrType, field.SelectProps{Options: typeOptions})
			})
			ui.Column(c).Grow(1).Basis(140).MinWidth(120).AlignItems(ui.Stretch).Children(func() {
				placeholder := m.PageAttrValuePlaceholder()
				if s.NewAttrType == "date" {
					placeholder = "YYYY-MM-DD"
				} else if s.NewAttrType == "url" {
					placeholder = "https://..."
				}
				in := field.Input(c, &s.NewAttrValue, field.InputProps{Placeholder: placeholder})
				if in.Submitted() {
					_ = s.SaveNewAttribute(pageID)
				}
			})
			if action.Button(c, m.ActionSave(), action.ButtonProps{Variant: action.Primary}).Clicked() {
				_ = s.SaveNewAttribute(pageID)
			}
			if action.Button(c, m.ActionCancel(), action.ButtonProps{}).Clicked() {
				s.AddingAttr = false
				s.NewAttrKey = ""
				s.NewAttrValue = ""
			}
		})
	})
}

func attributeIcon(attrType string) *ui.SVG {
	switch attrType {
	case "select":
		return lucide.CircleCheck()
	case "date":
		return lucide.Calendar()
	case "url":
		return lucide.ExternalLink()
	case "page_ref":
		return lucide.Link()
	default:
		return lucide.Tag()
	}
}

func renderBacklinksSection(c *ui.Context, s *app.State, pageID string, tk *theme.Tokens) {
	m := tr(c, s)
	groups, totalMatched := s.BacklinkGroupsForPage(pageID, s.BacklinkQuery)
	totalAll := s.BacklinkCounts[pageID]

	ui.Column(c.Key("backlinks-"+pageID)).Gap(12).AlignItems(ui.Stretch).Children(func() {
		ui.Row(c).Wrap().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, lucide.Link()).FontSize(14).TextColor(tk.TextDescription)
				label := m.PageLinkedReferences(totalAll)
				if s.BacklinkQuery != "" {
					label = m.PageLinkedReferencesFiltered(totalMatched, totalAll)
				}
				ui.Text(c, label).FontSize(13).FontWeight(600).TextColor(tk.Text)
			})

			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Width(200).AlignItems(ui.Stretch).Children(func() {
					field.SearchBar(c, &s.BacklinkQuery, field.SearchBarProps{
						Placeholder: m.PageFilterBacklinks(),
						Size:        theme.Small,
					})
				})
				toggleLabel := m.PageCollapseAll()
				toggleIcon := lucide.ChevronsDownUp()
				if s.BacklinkAllCollapsed {
					toggleLabel = m.PageExpandAll()
					toggleIcon = lucide.ChevronsUpDown()
				}
				if action.ActionIcon(c.Key("bl-toggle-all"), toggleIcon, action.ActionIconProps{
					Size:  theme.Small,
					Title: toggleLabel,
				}).Clicked() {
					s.BacklinkAllCollapsed = !s.BacklinkAllCollapsed
					for _, g := range groups {
						s.BacklinkCollapsed[g.SourcePageID] = s.BacklinkAllCollapsed
					}
				}
			})
		})

		if len(groups) == 0 {
			emptyMsg := m.PageNoBacklinks()
			if s.BacklinkQuery != "" {
				emptyMsg = m.PageNoBacklinksMatch()
			}
			ui.Column(c).Padding(16).Radius(tk.BorderRadius).
				Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).Children(func() {
				ui.Text(c, emptyMsg).FontSize(12).TextColor(tk.TextDescription)
			})
			return
		}

		for _, g := range groups {
			collapsed := s.BacklinkCollapsed[g.SourcePageID]
			ui.Column(c.Key("blg-"+g.SourcePageID)).Radius(tk.BorderRadius).
				Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).Clip().
				AlignItems(ui.Stretch).Children(func() {
				head := ui.ButtonBase(c.Key("blh-"+g.SourcePageID)).Label(g.SourceTitle).Row().
					Padding(8, 12).AlignItems(ui.Center).Justify(ui.SpaceBetween).Cursor(ui.CursorPointer)
				if head.Hovered() {
					head.Background(tk.FillTertiary)
				}
				openSource := false
				head.Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						turn := float32(90)
						if collapsed {
							turn = 0
						}
						ui.Row(c).Size(14, 14).Center().Children(func() {
							ui.Icon(c, caretSVG).FontSize(7).Rotate(turn).TextColor(tk.TextDescription)
						})
						icon := lucide.FileText()
						if g.IsJournal {
							icon = lucide.Calendar()
						}
						ui.Icon(c, icon).FontSize(13).TextColor(tk.TextDescription)

						titleBtn := ui.ButtonBase(c.Key("blo-"+g.SourcePageID)).Label(g.SourceTitle).Row().
							Padding(0, 4).Radius(tk.BorderRadiusXS).Cursor(ui.CursorPointer)
						titleBtn.Children(func() {
							ui.Text(c, g.SourceTitle).FontSize(13).FontWeight(600).TextColor(tk.Text)
						})
						if titleBtn.Clicked() {
							openSource = true
						}
					})
					ui.Text(c, m.RefCountShort(len(g.Items))).FontSize(11).TextColor(tk.TextDescription)
				})
				if openSource {
					s.OpenPage(g.SourceTitle)
				} else if head.Clicked() {
					s.BacklinkCollapsed[g.SourcePageID] = !collapsed
				}

				if collapsed {
					return
				}

				ui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
				ui.Column(c).Background(tk.BgContainer).Padding(8, 12).Gap(6).AlignItems(ui.Stretch).Children(func() {
					for _, item := range g.Items {
						row := ui.ButtonBase(c.Key("bli-"+item.LinkID)).Label(item.SourceTitle).Row().
							Gap(8).AlignItems(ui.Start).Justify(ui.Start).Padding(4, 6).
							Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer)
						if row.Hovered() {
							row.Background(tk.FillTertiary)
						}
						linkClicked, urlClicked := "", ""
						row.Children(func() {
							ui.Box(c).Size(5, 5).Radius(3).Background(tk.TextDescription).Margin(8, 0, 0, 2).Shrink(0)
							ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).AlignItems(ui.Stretch).Children(func() {
								if item.ViaAttribute != "" {
									ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
										display.Tag(c, m.PageAttrVia(item.ViaAttribute), display.TagProps{Color: display.TagInfo, Variant: display.TagFilled})
										ui.Text(c, m.PageAttrViaDesc(item.ViaAttribute)).FontSize(13).TextColor(tk.TextSecondary)
									})
								} else if item.BlockContent != "" {
									linkClicked, urlClicked = renderInlineTokens(c, s, item.BlockContent, tk)
								}
							})
						})
						switch {
						case linkClicked != "":
							s.OpenOrCreatePage(linkClicked)
						case urlClicked != "":
							s.OpenExternalURL(urlClicked)
						case row.Clicked():
							s.OpenPage(g.SourceTitle)
							if item.BlockID != "" {
								doc := s.OutlineForPage(g.SourceTitle, g.IsJournal)
								doc.RequestFocus(item.BlockID, -1)
							}
						}
					}
				})
			})
		}
	})
}
