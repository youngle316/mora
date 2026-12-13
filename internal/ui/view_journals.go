package moraui

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/yanglele/mora/internal/app"
)

func journalsView(c *ui.Context, s *app.State, tk *theme.Tokens) {
	m := tr(c, s)
	todayStr := s.TodayJournalTitle()
	yesterdayStr := time.Now().AddDate(0, 0, -1).Format("2006-01-02")

	// Collapsible live Today's Tasks aggregation card
	renderTodayTasksCard(c, s, todayStr, tk)

	// Reverse-chronological continuous daily journal stream
	days := s.JournalDays()
	for i, day := range days {
		dayStr := day.Format("2006-01-02")
		doc := s.OutlineForPage(dayStr, true)

		ui.Column(c.Key("jday-"+dayStr)).Gap(10).Padding(8, 0, 20, 0).AlignItems(ui.Stretch).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				titleBtn := ui.ButtonBase(c.Key("jtitle-"+dayStr)).Label(dayStr).Row().
					Gap(10).AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer)
				titleBtn.Children(func() {
					ui.Text(c, dayStr).FontSize(journalDayFontSize(s, i == 0)).FontWeight(700).TextColor(tk.Text)
					ui.Text(c, m.Weekday(day)).FontSize(13).TextColor(tk.TextDescription)
				})
				if titleBtn.Clicked() {
					s.OpenPage(dayStr)
				}

				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					display.Tag(c, m.BlockCount(len(doc.ByID)), display.TagProps{Variant: display.TagFilled})
					if dayStr == todayStr {
						display.Tag(c, m.Today(), display.TagProps{Color: display.TagInfo, Variant: display.TagFilled})
					} else if dayStr == yesterdayStr {
						display.Tag(c, m.Yesterday(), display.TagProps{Variant: display.TagFilled})
					}
				})
			})

			outlinerView(c, s, doc, dayStr, tk)

			if i < len(days)-1 {
				ui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary).Margin(8, 0, 0, 0)
			}
		})
	}

	// Load earlier days button
	ui.Row(c).Center().Padding(4, 0, 12, 0).Children(func() {
		if action.Button(c, m.JournalLoadMore(), action.ButtonProps{Size: theme.Small}).Clicked() {
			s.LoadMoreJournals()
		}
	})
}

func renderTodayTasksCard(c *ui.Context, s *app.State, todayStr string, tk *theme.Tokens) {
	m := tr(c, s)
	tasks := s.TodayOpenTasks()

	ui.Column(c.Key("today-tasks-card")).Radius(tk.BorderRadius).
		Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).Clip().
		AlignItems(ui.Stretch).Children(func() {
		head := ui.ButtonBase(c.Key("today-tasks-toggle")).Label(m.JournalTodayTasks()).Row().
			Padding(10, 14).AlignItems(ui.Center).Justify(ui.SpaceBetween).Cursor(ui.CursorPointer)
		if head.Hovered() {
			head.Background(tk.FillTertiary)
		}
		head.Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				turn := float32(90)
				if s.TodayTasksCollapsed {
					turn = 0
				}
				ui.Row(c).Size(14, 14).Center().Children(func() {
					ui.Icon(c, caretSVG).FontSize(7).Rotate(turn).TextColor(tk.TextDescription)
				})
				ui.Icon(c, lucide.ListTodo()).FontSize(14).TextColor(tk.TextDescription)
				ui.Text(c, m.JournalTodayTasks()).FontSize(13).FontWeight(600).TextColor(tk.Text)
				badgeColor := display.TagGray
				if len(tasks) > 0 {
					badgeColor = display.TagInfo
				}
				display.Tag(c, m.JournalOpenCount(len(tasks)), display.TagProps{Color: badgeColor, Variant: display.TagFilled})
			})
		})
		if head.Clicked() {
			s.TodayTasksCollapsed = !s.TodayTasksCollapsed
		}

		if s.TodayTasksCollapsed {
			return
		}

		ui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
		ui.Column(c).Background(tk.BgContainer).Padding(8, 12).Gap(4).AlignItems(ui.Stretch).Children(func() {
			if len(tasks) == 0 {
				ui.Text(c, m.JournalNoTodayTasks()).FontSize(12).TextColor(tk.TextDescription).Padding(4, 2)
				return
			}
			for _, t := range tasks {
				checked := false
				ui.Row(c.Key("tt-"+t.BlockID)).Gap(8).Padding(4, 6).Radius(tk.BorderRadiusSM).
					AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Basis(0).MinWidth(0).Children(func() {
						choice.Checkbox(c.Key("tt-chk-"+t.BlockID), &checked, "", choice.CheckboxProps{}).Label(t.Title)
						btn := ui.ButtonBase(c.Key("tt-open-"+t.BlockID)).Label(t.Title).Row().
							Grow(1).Basis(0).MinWidth(0).Justify(ui.Start).Cursor(ui.CursorPointer)
						btn.Children(func() {
							ui.Text(c, t.Title).FontSize(13).TextColor(tk.Text).SingleLine()
						})
						if btn.Clicked() {
							s.OpenPage(t.PageTitle)
							doc := s.OutlineForPage(t.PageTitle, t.IsJournal)
							doc.RequestFocus(t.BlockID, -1)
						}
					})
					ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
						ui.Text(c, t.PageTitle).FontSize(11).TextColor(tk.TextDescription)
						if t.Priority > 0 {
							renderPriorityTag(c, t.Priority)
						}
						renderDueTag(c, m, t.Due, todayStr, false)
					})
				})
				if checked {
					s.ToggleTaskBlock(t.BlockID, t.PageID)
				}
			}
		})
	})
}
