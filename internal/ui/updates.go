package moraui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/markdown"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/yanglele/mora/internal/app"
)

func renderUpdatesSettingsCard(c *ui.Context, s *app.State, tk *theme.Tokens) {
	m := tr(c, s)
	curVer := strings.TrimPrefix(strings.TrimSpace(s.AppVersion), "v")
	if curVer == "" {
		curVer = "dev"
	} else {
		curVer = "v" + curVer
	}

	ui.Column(c.Key("settings-updates")).Gap(10).AlignItems(ui.Stretch).Children(func() {
		ui.Text(c, m.SettingsUpdatesHeading()).FontSize(16).FontWeight(600).TextColor(tk.Text)

		ui.Column(c).Padding(16).Gap(14).Radius(tk.BorderRadiusLG).
			Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).AlignItems(ui.Stretch).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(16).Children(func() {
				ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "Mora").FontSize(14).FontWeight(600).TextColor(tk.Text)
						display.Tag(c, curVer, display.TagProps{Color: display.TagGray, Variant: display.TagFilled})
						if s.UpdateStatus == app.UpdateAvailable && s.UpdateVersion != "" {
							display.Tag(c, "→ v"+s.UpdateVersion, display.TagProps{Color: display.TagInfo, Variant: display.TagFilled})
						} else if s.UpdateStatus == app.UpdateReady && s.UpdateVersion != "" {
							display.Tag(c, "v"+s.UpdateVersion, display.TagProps{Color: display.TagSuccess, Variant: display.TagFilled})
						}
					})

					switch s.UpdateStatus {
					case app.UpdateChecking:
						ui.Text(c, m.SettingsCheckingUpdates()).FontSize(12).TextColor(tk.TextDescription)
					case app.UpdateUpToDate:
						ui.Text(c, m.SettingsUpToDate()).FontSize(12).TextColor(tk.Success)
					case app.UpdateAvailable:
						ui.Text(c, m.SettingsUpdateAvailable(s.UpdateVersion)).FontSize(12).TextColor(tk.Link)
					case app.UpdateDownloading:
						ui.Text(c, formatDownloadProgress(m.SettingsDownloading(), s.UpdateDownloaded, s.UpdateTotal)).
							FontSize(12).TextColor(tk.TextSecondary)
					case app.UpdateReady:
						ui.Text(c, m.SettingsUpdateReady(s.UpdateVersion)).FontSize(12).TextColor(tk.Success)
					case app.UpdateError:
						errText := m.SettingsUpdateFailed()
						if s.UpdateErrorMsg != "" {
							errText += " · " + s.UpdateErrorMsg
						}
						ui.Text(c, errText).FontSize(12).TextColor(tk.Error)
					}
				})

				ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
					switch s.UpdateStatus {
					case app.UpdateChecking:
						action.Button(c.Key("upd-checking"), m.SettingsCheckingUpdates(), action.ButtonProps{}).Disabled(true)
					case app.UpdateAvailable:
						if s.UpdateReleaseURL != "" && s.UpdateCanAutoInstall {
							if action.Button(c.Key("upd-notes-link"), m.SettingsViewReleaseNotes(), action.ButtonProps{}).Clicked() {
								s.OpenExternalURL(s.UpdateReleaseURL)
							}
						}
						btnLabel := m.SettingsDownloadInstall()
						if !s.UpdateCanAutoInstall {
							btnLabel = m.SettingsDownloadRelease(s.UpdateVersion)
						}
						if action.Button(c.Key("upd-install"), btnLabel, action.ButtonProps{Variant: action.Primary}).Clicked() {
							s.InstallUpdate()
						}
					case app.UpdateDownloading:
						action.Button(c.Key("upd-dl"), m.SettingsDownloading(), action.ButtonProps{}).Disabled(true)
					case app.UpdateReady:
						if action.Button(c.Key("upd-restart"), m.SettingsRestartNow(), action.ButtonProps{Variant: action.Primary}).Clicked() {
							s.RestartApp()
						}
					default:
						if action.Button(c.Key("upd-check"), m.SettingsCheckUpdates(), action.ButtonProps{}).Clicked() {
							s.CheckForUpdates(false)
						}
					}
				})
			})

			// Live download progress bar
			if s.UpdateStatus == app.UpdateDownloading {
				pct := float32(0)
				if s.UpdateTotal > 0 {
					pct = float32(s.UpdateDownloaded) / float32(s.UpdateTotal) * 100
					if pct > 100 {
						pct = 100
					}
				}
				ui.Box(c.Key("upd-bar-track")).Height(6).Radius(3).Background(tk.FillSecondary).Clip().Children(func() {
					if pct > 0 {
						ui.Box(c.Key("upd-bar-fill")).Height(6).WidthPercent(pct).Radius(3).Background(tk.Primary)
					}
				})
			}

			// Rendered Markdown release notes when a new version is found
			if notes := strings.TrimSpace(s.UpdateNotes); notes != "" && (s.UpdateStatus == app.UpdateAvailable || s.UpdateStatus == app.UpdateDownloading || s.UpdateStatus == app.UpdateReady) {
				ui.Column(c.Key("upd-notes")).Padding(12, 16).Radius(tk.BorderRadius).
					Background(tk.BgContainer).Border(1, tk.BorderSecondary).AlignItems(ui.Stretch).Children(func() {
					markdown.Markdown(c.Key("upd-notes-md"), notes, markdown.MarkdownProps{
						Variant:        markdown.Chat,
						FontSize:       13,
						HeaderMultiple: 0.25,
						MarginMultiple: 0.7,
						LineHeight:     1.6,
						OnLink:         s.OpenExternalURL,
					})
				})
			}
		})
	})
}

func formatDownloadProgress(prefix string, downloaded, total int64) string {
	if total <= 0 {
		if downloaded > 0 {
			return fmt.Sprintf("%s %.1f MB", prefix, float64(downloaded)/(1024*1024))
		}
		return prefix
	}
	pct := float64(downloaded) / float64(total) * 100
	if pct > 100 {
		pct = 100
	}
	return fmt.Sprintf("%s %.0f%% (%.1f / %.1f MB)", prefix, pct, float64(downloaded)/(1024*1024), float64(total)/(1024*1024))
}
