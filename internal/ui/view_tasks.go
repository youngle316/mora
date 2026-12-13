package moraui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/yanglele/mora/internal/app"
	"github.com/yanglele/mora/internal/parser"
	"github.com/yanglele/mora/locales"
)

func tasksView(c *ui.Context, s *app.State, tk *theme.Tokens) {
	m := tr(c, s)
	todayStr := s.TodayJournalTitle()
	groups, totalShown, tabCounts := s.TaskGroups()

	// Natural-language quick capture bar
	renderQuickTaskCapture(c, s, todayStr, tk)

	// Segmented tabs + Priority & Source Page filters
	ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Gap(10).Children(func() {
		tabLabels := []string{
			m.TasksTabToday(tabCounts[0]),
			m.TasksTabUpcoming(tabCounts[1]),
			m.TasksTabAllOpen(tabCounts[2]),
			m.TasksTabCompleted(tabCounts[3]),
		}
		action.Segmented(c, &s.TasksTab, tabLabels, action.SegmentedProps{})

		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			prioLabel := m.TasksPrioAll()
			if s.TaskPrioFilter > 0 {
				prioLabel = m.TasksPrioOnly(s.TaskPrioFilter)
			}
			if action.Button(c, prioLabel, action.ButtonProps{}).Clicked() {
				s.TaskPrioFilter = (s.TaskPrioFilter + 1) % 4
			}

			pageOpts := make([]field.SelectOption, 0, len(s.Pages)+1)
			pageOpts = append(pageOpts, field.SelectOption{Value: "", Label: m.TasksPageAll()})
			for _, p := range s.Pages {
				pageOpts = append(pageOpts, field.SelectOption{Value: p.ID, Label: p.Title})
			}
			ui.Column(c).Width(175).AlignItems(ui.Stretch).Children(func() {
				field.Select(c, &s.TaskPageFilter, field.SelectProps{Options: pageOpts})
			})
		})
	})

	if totalShown == 0 {
		ui.Column(c).Padding(28).Center().Gap(8).Radius(tk.BorderRadius).
			Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).Children(func() {
			ui.Icon(c, lucide.ListTodo()).FontSize(22).TextColor(tk.TextDescription)
			ui.Text(c, m.TasksEmpty()).FontSize(14).FontWeight(600).TextColor(tk.Text)
		})
		return
	}

	for _, g := range groups {
		ui.Column(c.Key("tg-"+g.Key)).Gap(6).AlignItems(ui.Stretch).Children(func() {
			headColor := tk.TextSecondary
			if g.Overdue {
				headColor = tk.ErrorText
			}
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Padding(6, 4, 4, 4).Children(func() {
				ui.Text(c, localizedTaskGroupTitle(m, g.Key, todayStr)).FontSize(12).FontWeight(600).TextColor(headColor)
				ui.Text(c, fmt.Sprintf("%d", len(g.Items))).FontSize(11).TextColor(tk.TextDescription)
			})
			ui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)

			for _, item := range g.Items {
				checked := item.Status == "done"
				prevChecked := checked
				ui.Row(c.Key("ti-"+item.BlockID)).Padding(8, 8).Gap(10).Radius(tk.BorderRadiusSM).
					AlignItems(ui.Start).Justify(ui.SpaceBetween).Children(func() {
					ui.Row(c).Gap(10).AlignItems(ui.Start).Grow(1).Basis(0).MinWidth(0).Children(func() {
						ui.Box(c).Margin(2, 0, 0, 0).Shrink(0).Children(func() {
							choice.Checkbox(c.Key("tchk-"+item.BlockID), &checked, "", choice.CheckboxProps{}).Label(item.Title)
						})

						ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(3).AlignItems(ui.Stretch).Children(func() {
							if checked {
								ui.Text(c, item.Title).FontSize(bodyFontSize(s)).TextColor(tk.TextDescription)
							} else {
								clicked, urlClicked := renderInlineTokens(c, s, item.Title, tk)
								if clicked != "" {
									s.OpenOrCreatePage(clicked)
								} else if urlClicked != "" {
									s.OpenExternalURL(urlClicked)
								}
							}

							crumbBtn := ui.ButtonBase(c.Key("tcrumb-"+item.BlockID)).Label(item.PageTitle).Row().
								Gap(5).AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer)
							crumbBtn.Children(func() {
								icon := lucide.FileText()
								if item.IsJournal {
									icon = lucide.Calendar()
								}
								ui.Icon(c, icon).FontSize(11).TextColor(tk.TextQuaternary)
								crumbText := item.PageTitle
								if pt := strings.TrimSpace(item.ParentText); pt != "" {
									runes := []rune(pt)
									if len(runes) > 28 {
										pt = string(runes[:28]) + "…"
									}
									crumbText += " › " + pt
								}
								ui.Text(c, crumbText).FontSize(11).TextColor(tk.TextDescription).SingleLine()
							})
							if crumbBtn.Clicked() {
								s.OpenPage(item.PageTitle)
								doc := s.OutlineForPage(item.PageTitle, item.IsJournal)
								doc.RequestFocus(item.BlockID, -1)
							}
						})
					})

					ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
						if item.Priority > 0 {
							renderPriorityTag(c, item.Priority)
						}
						if item.Due != "" {
							renderDueTag(c, m, item.Due, todayStr, checked)
						}
					})
				})

				if checked != prevChecked {
					s.ToggleTaskBlock(item.BlockID, item.PageID)
				}
			}
		})
	}
}

func localizedTaskGroupTitle(m locales.Messages, key, todayStr string) string {
	switch key {
	case "overdue":
		return m.TasksGroupOverdue()
	case "today":
		return m.TasksGroupToday(todayStr)
	case "week":
		return m.TasksGroupThisWeek()
	case "later":
		return m.TasksGroupLater()
	case "nodate":
		return m.TasksGroupNoDate()
	case "done":
		return m.TasksGroupCompleted()
	default:
		return key
	}
}

func renderQuickTaskCapture(c *ui.Context, s *app.State, todayStr string, tk *theme.Tokens) {
	m := tr(c, s)
	submit := func() {
		if strings.TrimSpace(s.QuickTaskInput) == "" {
			return
		}
		if err := s.AddQuickTask(s.QuickTaskInput); err == nil {
			s.QuickTaskInput = ""
		}
	}

	ui.Column(c.Key("quick-task-box")).Padding(10, 12).Gap(8).Radius(tk.BorderRadius).
		Background(tk.BgContainerSecondary).Border(1, tk.Border).AlignItems(ui.Stretch).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, lucide.Plus()).FontSize(15).TextColor(tk.TextDescription).Shrink(0)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
				in := field.Input(c, &s.QuickTaskInput, field.InputProps{
					Placeholder: m.TasksQuickPlaceholder(),
					Size:        theme.Middle,
				})
				if in.Submitted() {
					submit()
				}
			})
			if action.Button(c, m.TasksAdd(), action.ButtonProps{Variant: action.Primary, Size: theme.Middle}).Clicked() {
				submit()
			}
		})

		if strings.TrimSpace(s.QuickTaskInput) != "" {
			meta := parser.ParseQuickTask(s.QuickTaskInput, time.Now())
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				if meta.Due != "" {
					renderDueTag(c, m, meta.Due, todayStr, false)
				}
				if meta.Priority > 0 {
					renderPriorityTag(c, meta.Priority)
				}
				display.Tag(c, todayStr, display.TagProps{Variant: display.TagFilled})
			})
		}
	})
}
