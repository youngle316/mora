package moraui

import (
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/yanglele/mora/internal/app"
	"github.com/yanglele/mora/internal/parser"
)

// thumbCache caches decoded *ui.Bitmap thumbnails keyed by URL so frames never re-decode.
var thumbCache sync.Map // string -> *ui.Bitmap

func cachedThumbnail(rawURL string, data []byte) *ui.Bitmap {
	if len(data) == 0 {
		return nil
	}
	if v, ok := thumbCache.Load(rawURL); ok {
		bm, _ := v.(*ui.Bitmap)
		return bm
	}
	bm, err := ui.DecodeBitmapScaled(data, 260)
	if err != nil {
		thumbCache.Store(rawURL, (*ui.Bitmap)(nil))
		return nil
	}
	thumbCache.Store(rawURL, bm)
	return bm
}

func evictThumbnail(rawURL string) {
	thumbCache.Delete(rawURL)
	evictFavicon(rawURL)
}

func truncateText(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes-1]) + "…"
}

func resolveInlineURLDisplay(s *app.State, rawURL, customLabel string) (siteKind, displayText, tooltip string, faviconData []byte) {
	meta, hasMeta := s.LookupURLMeta(rawURL)
	siteKind, shortLabel, domain := parser.SmartURLLabel(rawURL)
	faviconData = meta.FaviconData

	displayText = shortLabel
	tooltip = rawURL
	if customLabel != "" {
		displayText = customLabel
		tooltip = customLabel + "\n" + rawURL
	} else if hasMeta && meta.Status == "ok" && meta.Title != "" {
		displayText = truncateText(meta.Title, 32)
		if domain != "" {
			tooltip = meta.Title + "\n" + domain
		} else {
			tooltip = meta.Title + "\n" + rawURL
		}
	}
	return siteKind, displayText, tooltip, faviconData
}

// renderInlineURLPill renders an external URL as a standalone clickable pill (used for
// collapsed standalone URL lines and Page URL attributes).
// Returns true if the pill was clicked this frame.
func renderInlineURLPill(c *ui.Context, s *app.State, rawURL, customLabel string, tk *theme.Tokens) bool {
	siteKind, displayText, tooltip, faviconData := resolveInlineURLDisplay(s, rawURL, customLabel)

	pill := ui.ButtonBase(c).Label(displayText).Tooltip(tooltip).Row().
		Padding(1, 6).Gap(5).AlignItems(ui.Center).
		Radius(tk.BorderRadiusXS).
		Background(tk.FillTertiary).Border(1, tk.BorderSecondary).
		Cursor(ui.CursorPointer)
	if pill.Hovered() {
		pill.Background(tk.FillSecondary).Border(1, tk.Border)
	}
	pill.Children(func() {
		renderSiteIcon(c, siteKind, rawURL, faviconData, max(bodyFontSize(s), 14), tk)
		ui.Text(c, displayText).FontSize(max(bodyFontSize(s)-1, 11)).FontWeight(500).TextColor(tk.Text).SingleLine()
		ui.Icon(c, lucide.ExternalLink()).FontSize(10).TextColor(tk.TextQuaternary).Shrink(0)
	})
	return pill.Clicked()
}

// renderBookmarkCard renders a standalone external URL line as a compact horizontal bookmark card.
// cardKey uniquely identifies this card (e.g. node.ID or node.ID+"#lineIdx") for UI state and pill toggling.
func renderBookmarkCard(c *ui.Context, s *app.State, doc *app.OutlineDoc, node *app.BlockNode, cardKey, rawURL, customLabel string, tk *theme.Tokens) {
	m := tr(c, s)
	meta, hasMeta := s.LookupURLMeta(rawURL)
	siteKind, shortLabel, domain := parser.SmartURLLabel(rawURL)

	title := shortLabel
	if customLabel != "" {
		title = customLabel
	} else if hasMeta && meta.Status == "ok" && meta.Title != "" {
		title = meta.Title
	}

	desc := ""
	if hasMeta && meta.Status == "ok" && meta.Description != "" &&
		meta.Description != title && meta.Description != meta.Author {
		desc = meta.Description
	}

	footerLabel := domain
	if hasMeta && meta.Status == "ok" {
		if meta.SiteName != "" && meta.Author != "" && meta.Author != meta.SiteName {
			footerLabel = meta.SiteName + " · " + meta.Author
		} else if meta.Author != "" && domain != "" {
			footerLabel = domain + " · " + meta.Author
		} else if meta.SiteName != "" {
			footerLabel = meta.SiteName
		}
	}
	if footerLabel == "" {
		footerLabel = rawURL
	}

	var bm *ui.Bitmap
	if hasMeta && len(meta.ImageData) > 0 {
		bm = cachedThumbnail(rawURL, meta.ImageData)
	}

	openClicked := false
	actionTaken := false

	card := ui.ButtonBase(c.Key("bcard-"+cardKey)).Label(title).Tooltip(rawURL).Row().
		AlignSelf(ui.Stretch).MinWidth(0).
		Padding(10, 14).Gap(14).AlignItems(ui.Center).Justify(ui.SpaceBetween).
		Radius(tk.BorderRadius).Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).
		Cursor(ui.CursorPointer)
	if card.Hovered() {
		card.Border(1, tk.Border).Background(tk.FillTertiary)
	}

	card.Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).AlignItems(ui.Stretch).Children(func() {
			// Title
			ui.Text(c, title).FontSize(bodyFontSize(s)).FontWeight(600).TextColor(tk.Text).MaxLines(1)

			// Optional 1-2 line description / tweet excerpt
			if desc != "" {
				ui.Text(c, desc).FontSize(12).LineHeight(1.45).TextColor(tk.TextSecondary).MaxLines(2)
			}

			// Footer: site icon + domain/author + quiet utility controls
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Margin(2, 0, 0, 0).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Grow(1).Basis(0).MinWidth(0).Children(func() {
					renderSiteIcon(c, siteKind, rawURL, meta.FaviconData, 13, tk)
					ui.Text(c, footerLabel).FontSize(11).TextColor(tk.TextDescription).SingleLine()
				})

				ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
					if action.ActionIcon(c.Key("bc-pill-"+cardKey), lucide.Minimize2(), action.ActionIconProps{
						Size:  theme.Small,
						Title: m.LinkSwitchToPill(),
					}).Clicked() {
						s.URLCardAsPill[cardKey] = true
						actionTaken = true
					}
					if action.ActionIcon(c.Key("bc-ref-"+cardKey), lucide.RefreshCw(), action.ActionIconProps{
						Size:  theme.Small,
						Title: m.LinkRefreshMeta(),
					}).Clicked() {
						evictThumbnail(rawURL)
						s.RefreshURLMeta(rawURL)
						actionTaken = true
					}
					if action.ActionIcon(c.Key("bc-ed-"+cardKey), lucide.Pencil(), action.ActionIconProps{
						Size:  theme.Small,
						Title: m.LinkEditRaw(),
					}).Clicked() {
						doc.RequestFocus(node.ID, -1)
						actionTaken = true
					}
				})
			})
		})

		// Right 16:9 thumbnail preview when available
		if bm != nil {
			ui.Image(c, bm).Size(124, 70).Radius(tk.BorderRadiusSM).Clip().Shrink(0)
		}
	})

	if card.Clicked() && !actionTaken {
		openClicked = true
	}
	if openClicked {
		s.OpenExternalURL(rawURL)
	}
}
