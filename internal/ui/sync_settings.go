package moraui

import (
	"runtime"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/yanglele/mora/internal/app"
	syncengine "github.com/yanglele/mora/internal/sync"
)

// renderSyncSettingsCard renders the Cloud Sync configuration card for both desktop
// (stacked == false) and iOS (stacked == true), using LobeHub default controls.
func renderSyncSettingsCard(c *ui.Context, s *app.State, tk *theme.Tokens, stacked bool) {
	m := tr(c, s)

	providerOpts := []field.SelectOption{
		{Value: syncengine.ProviderOff, Label: m.SyncProviderOff()},
		{Value: syncengine.ProviderWebDAV, Label: m.SyncProviderWebDAV()},
		{Value: syncengine.ProviderS3, Label: m.SyncProviderS3()},
	}
	if runtime.GOOS != "ios" {
		providerOpts = append(providerOpts, field.SelectOption{
			Value: syncengine.ProviderFolder,
			Label: m.SyncProviderFolder(),
		})
	}

	renderLabeledField := func(key, label string, control func()) {
		if stacked {
			ui.Column(c.Key(key)).Gap(6).AlignItems(ui.Stretch).Children(func() {
				ui.Text(c, label).FontSize(13).FontWeight(500).TextColor(tk.Text)
				control()
			})
			return
		}
		ui.Row(c.Key(key)).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(16).Children(func() {
			ui.Column(c).Width(210).Shrink(0).Children(func() {
				ui.Text(c, label).FontSize(13).FontWeight(500).TextColor(tk.Text)
			})
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Stretch).Children(control)
		})
	}

	ui.Column(c.Key("settings-sync")).Gap(10).AlignItems(ui.Stretch).Children(func() {
		// Section header + live status badge
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Gap(8).Children(func() {
			ui.Text(c, m.SyncHeading()).FontSize(16).FontWeight(600).TextColor(tk.Text)
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				switch {
				case !s.SyncEnabled:
					display.Tag(c, m.SyncStatusOff(), display.TagProps{Variant: display.TagFilled})
				case s.SyncInProgress:
					display.Tag(c, m.SyncSyncing(), display.TagProps{Color: display.TagInfo, Variant: display.TagFilled})
				case s.SyncLastError != "":
					display.Tag(c, m.SyncStatusError(), display.TagProps{Color: display.TagError, Variant: display.TagFilled})
				default:
					display.Tag(c, m.SyncStatusSynced(), display.TagProps{Color: display.TagSuccess, Variant: display.TagFilled})
				}
				if s.SyncEnabled && s.SyncPendingOps > 0 {
					display.Tag(c, m.SyncStatusPending(s.SyncPendingOps), display.TagProps{Color: display.TagWarning, Variant: display.TagFilled})
				}
			})
		})

		ui.Column(c).Padding(16).Gap(14).Radius(tk.BorderRadiusLG).
			Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).AlignItems(ui.Stretch).Children(func() {
			// Provider selector
			renderLabeledField("sync-provider", m.SyncProvider(), func() {
				if s.SyncProvider == "" {
					s.SyncProvider = syncengine.ProviderOff
				}
				field.Select(c.Key("sel-sync-provider"), &s.SyncProvider, field.SelectProps{
					Options: providerOpts,
				})
			})

			if s.SyncProvider != syncengine.ProviderOff && s.SyncProvider != "" {
				ui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)

				switch s.SyncProvider {
				case syncengine.ProviderWebDAV:
					renderLabeledField("sync-endpoint", m.SyncEndpointWebDAV(), func() {
						field.Input(c.Key("in-sync-ep"), &s.SyncEndpoint, field.InputProps{
							Placeholder: "https://nas.example.com:5006/mora",
						})
					})
					renderLabeledField("sync-user", m.SyncUsername(), func() {
						field.Input(c.Key("in-sync-user"), &s.SyncUsername, field.InputProps{
							Placeholder: "username",
						})
					})
					renderLabeledField("sync-secret", m.SyncPassword(), func() {
						field.InputPassword(c.Key("in-sync-pass"), &s.SyncSecret, field.InputProps{
							Placeholder: "••••••••",
						})
					})
					renderLabeledField("sync-prefix", m.SyncPrefix(), func() {
						field.Input(c.Key("in-sync-prefix"), &s.SyncPrefix, field.InputProps{
							Placeholder: "mora-sync",
						})
					})

				case syncengine.ProviderS3:
					renderLabeledField("sync-endpoint", m.SyncEndpointS3(), func() {
						field.Input(c.Key("in-sync-ep"), &s.SyncEndpoint, field.InputProps{
							Placeholder: "https://<account>.r2.cloudflarestorage.com",
						})
					})
					renderLabeledField("sync-bucket", m.SyncBucket(), func() {
						field.Input(c.Key("in-sync-bucket"), &s.SyncBucket, field.InputProps{
							Placeholder: "mora-notes",
						})
					})
					renderLabeledField("sync-region", m.SyncRegion(), func() {
						field.Input(c.Key("in-sync-region"), &s.SyncRegion, field.InputProps{
							Placeholder: "auto",
						})
					})
					renderLabeledField("sync-ak", m.SyncAccessKey(), func() {
						field.Input(c.Key("in-sync-ak"), &s.SyncUsername, field.InputProps{
							Placeholder: "Access Key ID",
						})
					})
					renderLabeledField("sync-sk", m.SyncSecretKey(), func() {
						field.InputPassword(c.Key("in-sync-sk"), &s.SyncSecret, field.InputProps{
							Placeholder: "Secret Access Key",
						})
					})
					renderLabeledField("sync-prefix", m.SyncPrefix(), func() {
						field.Input(c.Key("in-sync-prefix"), &s.SyncPrefix, field.InputProps{
							Placeholder: "mora-sync",
						})
					})

				case syncengine.ProviderFolder:
					renderLabeledField("sync-endpoint", m.SyncEndpointFolder(), func() {
						field.Input(c.Key("in-sync-dir"), &s.SyncEndpoint, field.InputProps{
							Placeholder: "/Users/.../iCloud Drive/MoraSync",
						})
					})
				}

				// Optional AES-256-GCM end-to-end encryption passphrase
				renderLabeledField("sync-e2ee", m.SyncPassphrase(), func() {
					field.InputPassword(c.Key("in-sync-e2ee"), &s.SyncPassphrase, field.InputProps{
						Placeholder: m.SyncPassphrasePlaceholder(),
					})
				})
			}

			// Action buttons row
			ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
					if action.Button(c.Key("btn-sync-save"), m.SyncSave(), action.ButtonProps{
						Variant: action.Primary,
					}).Clicked() && s.OnSyncSave != nil {
						s.OnSyncSave(s.CurrentSyncConfig())
					}

					if s.SyncProvider != syncengine.ProviderOff && s.SyncProvider != "" {
						testLabel := m.SyncTest()
						if s.SyncTesting {
							testLabel = m.SyncTesting()
						}
						testBtn := action.Button(c.Key("btn-sync-test"), testLabel, action.ButtonProps{})
						if s.SyncTesting {
							testBtn.Disabled(true)
						}
						if testBtn.Clicked() && !s.SyncTesting && s.OnSyncTest != nil {
							s.OnSyncTest(s.CurrentSyncConfig())
						}
					}

					if s.SyncEnabled {
						nowLabel := m.SyncNow()
						if s.SyncInProgress {
							nowLabel = m.SyncSyncing()
						}
						nowBtn := action.Button(c.Key("btn-sync-now"), nowLabel, action.ButtonProps{})
						if s.SyncInProgress {
							nowBtn.Disabled(true)
						}
						if nowBtn.Clicked() && !s.SyncInProgress && s.OnSyncNow != nil {
							s.OnSyncNow()
						}
					}
				})

				if s.SyncEnabled {
					statusText := m.SyncNeverSynced()
					if !s.SyncLastSyncedAt.IsZero() {
						statusText = m.SyncLastSynced(s.SyncLastSyncedAt.Format("15:04:05"))
					}
					ui.Text(c, statusText).FontSize(12).TextColor(tk.TextDescription)
				}
			})

			// Inline notice / last error feedback
			if s.SyncLastError != "" {
				ui.Row(c).Padding(8, 12).Radius(tk.BorderRadius).
					Background(tk.ErrorFillTertiary).Border(1, tk.ErrorBorder).Children(func() {
					ui.Text(c, s.SyncLastError).FontSize(12).TextColor(tk.ErrorText)
				})
			} else if s.SyncNotice != "" {
				bg := tk.SuccessFillTertiary
				border := tk.SuccessBorder
				fg := tk.SuccessText
				if s.SyncNoticeIsError {
					bg = tk.ErrorFillTertiary
					border = tk.ErrorBorder
					fg = tk.ErrorText
				}
				ui.Row(c).Padding(8, 12).Radius(tk.BorderRadius).Background(bg).Border(1, border).Children(func() {
					ui.Text(c, s.SyncNotice).FontSize(12).TextColor(fg)
				})
			}

			ui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)

			// Quick cross-device pairing section (Copy on Mac -> Paste on iPhone)
			ui.Column(c.Key("sync-pairing")).Gap(8).AlignItems(ui.Stretch).Children(func() {
				ui.Row(c).Wrap().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
					ui.Text(c, m.SyncPairingHeading()).FontSize(13).FontWeight(500).TextColor(tk.Text)
					if s.SyncProvider != syncengine.ProviderOff && s.SyncProvider != "" {
						if action.Button(c.Key("btn-sync-copy-pair"), m.SyncCopyPairing(), action.ButtonProps{
							Size: theme.Small,
						}).Clicked() && s.OnSyncCopyPairing != nil {
							s.OnSyncCopyPairing(s.CurrentSyncConfig())
						}
					}
				})

				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
						field.Input(c.Key("in-sync-pair"), &s.SyncPairInput, field.InputProps{
							Placeholder: m.SyncPairingPlaceholder(),
						})
					})
					if action.Button(c.Key("btn-sync-import-pair"), m.SyncImportPairing(), action.ButtonProps{}).Clicked() && s.OnSyncImportPairing != nil {
						s.OnSyncImportPairing(s.SyncPairInput)
					}
				})
			})
		})
	})
}
