package moraui

import (
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/yanglele/mora/internal/app"
)

var fontSizeChoices = []int{12, 13, 14, 15, 16, 17, 18, 20}

var preferredBodyFonts = []string{
	"PingFang SC",
	"SF Pro",
	"SF Pro Text",
	"Allo Variable",
	"Inter",
	"Helvetica Neue",
	"Hiragino Sans GB",
	"LXGW WenKai",
	"Noto Sans SC",
	"Georgia",
	"New York",
}

var preferredCodeFonts = []string{
	"JetBrains Mono",
	"SF Mono",
	"Fira Code",
	"Maple Mono",
	"Cascadia Code",
	"Geist Mono",
	"Menlo",
	"Monaco",
	"Iosevka",
	"Hack",
	"Courier New",
}

type discoveredFonts struct {
	body []string
	code []string
}

var systemFonts = sync.OnceValue(func() discoveredFonts {
	all := ui.FontFamilies()
	installed := make(map[string]ui.FontFamily, len(all))
	for _, f := range all {
		if f.Name == "" || strings.HasPrefix(f.Name, ".") {
			continue
		}
		installed[f.Name] = f
	}

	pickList := func(preferred []string, monoOnly bool) []string {
		seen := map[string]bool{}
		var out []string
		for _, name := range preferred {
			if f, ok := installed[name]; ok && (!monoOnly || f.Monospaced) {
				out = append(out, name)
				seen[name] = true
			}
		}
		var rest []string
		for name, f := range installed {
			if seen[name] {
				continue
			}
			if monoOnly && !f.Monospaced {
				continue
			}
			if !monoOnly && f.Monospaced {
				continue
			}
			rest = append(rest, name)
		}
		sort.Strings(rest)
		return append(out, rest...)
	}

	return discoveredFonts{
		body: pickList(preferredBodyFonts, false),
		code: pickList(preferredCodeFonts, true),
	}
})

func bodyFontSize(s *app.State) float32 {
	if s.FontSize < 12 || s.FontSize > 20 {
		return 14
	}
	return float32(s.FontSize)
}

func codeFontSize(s *app.State) float32 {
	return max(bodyFontSize(s)-1, 11)
}

func pageTitleFontSize(s *app.State) float32 {
	return bodyFontSize(s) + 12
}

func journalDayFontSize(s *app.State, isFirst bool) float32 {
	if isFirst {
		return bodyFontSize(s) + 10
	}
	return bodyFontSize(s) + 8
}

func applyBodyFont(el ui.Element, s *app.State) ui.Element {
	if s.BodyFont != "" {
		el.Font(s.BodyFont)
	}
	return el
}

func applyCodeFont(el ui.Element, s *app.State) ui.Element {
	return el.Font(s.EffectiveCodeFont())
}

// renderTypographySettingsCard draws the PopAgent-inspired Typography settings card
// with Font Size, Body Font, Code Font, and a live prose + code preview.
func renderTypographySettingsCard(c *ui.Context, s *app.State, tk *theme.Tokens) {
	m := tr(c, s)
	fonts := systemFonts()

	sizeOpts := make([]field.SelectOption, 0, len(fontSizeChoices))
	for _, pt := range fontSizeChoices {
		label := m.SettingsFontSizePt(pt)
		if pt == 14 {
			label = m.SettingsFontSizeDefault(pt)
		}
		sizeOpts = append(sizeOpts, field.SelectOption{Value: strconv.Itoa(pt), Label: label})
	}

	bodyOpts := make([]field.SelectOption, 0, len(fonts.body)+1)
	bodyOpts = append(bodyOpts, field.SelectOption{Value: "", Label: m.SettingsFontSystem()})
	for _, name := range fonts.body {
		bodyOpts = append(bodyOpts, field.SelectOption{Value: name, Label: name})
	}

	codeOpts := make([]field.SelectOption, 0, len(fonts.code)+1)
	codeOpts = append(codeOpts, field.SelectOption{Value: "", Label: m.SettingsFontSystemMono()})
	for _, name := range fonts.code {
		codeOpts = append(codeOpts, field.SelectOption{Value: name, Label: name})
	}

	ui.Column(c.Key("settings-typography")).Gap(10).AlignItems(ui.Stretch).Children(func() {
		ui.Text(c, m.SettingsTypography()).FontSize(16).FontWeight(600).TextColor(tk.Text)

		ui.Column(c).Padding(16).Gap(14).Radius(tk.BorderRadiusLG).
			Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).AlignItems(ui.Stretch).Children(func() {
			// Row 1: Font size
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(16).Children(func() {
				ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(func() {
					ui.Text(c, m.SettingsFontSize()).FontSize(14).FontWeight(500).TextColor(tk.Text)
					ui.Text(c, m.SettingsFontSizeDesc()).FontSize(12).TextColor(tk.TextDescription)
				})
				sizeStr := strconv.Itoa(s.FontSize)
				ui.Column(c).Width(200).Shrink(0).AlignItems(ui.Stretch).Children(func() {
					field.Select(c.Key("sel-fontsize"), &sizeStr, field.SelectProps{
						Options: sizeOpts,
						Size:    theme.Small,
					})
				})
				if pt, err := strconv.Atoi(sizeStr); err == nil && pt != s.FontSize {
					s.SetFontSize(pt)
				}
			})

			ui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)

			// Row 2: Body font
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(16).Children(func() {
				ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(func() {
					ui.Text(c, m.SettingsBodyFont()).FontSize(14).FontWeight(500).TextColor(tk.Text)
					ui.Text(c, m.SettingsBodyFontDesc()).FontSize(12).TextColor(tk.TextDescription)
				})
				bodyFont := s.BodyFont
				ui.Column(c).Width(200).Shrink(0).AlignItems(ui.Stretch).Children(func() {
					field.Select(c.Key("sel-bodyfont"), &bodyFont, field.SelectProps{
						Options: bodyOpts,
						Size:    theme.Small,
					})
				})
				if bodyFont != s.BodyFont {
					s.SetBodyFont(bodyFont)
				}
			})

			ui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)

			// Row 3: Code font
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(16).Children(func() {
				ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(func() {
					ui.Text(c, m.SettingsCodeFont()).FontSize(14).FontWeight(500).TextColor(tk.Text)
					ui.Text(c, m.SettingsCodeFontDesc()).FontSize(12).TextColor(tk.TextDescription)
				})
				codeFont := s.CodeFont
				ui.Column(c).Width(200).Shrink(0).AlignItems(ui.Stretch).Children(func() {
					field.Select(c.Key("sel-codefont"), &codeFont, field.SelectProps{
						Options: codeOpts,
						Size:    theme.Small,
					})
				})
				if codeFont != s.CodeFont {
					s.SetCodeFont(codeFont)
				}
			})

			ui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)

			// Live typography preview (prose + monospace code snippet)
			ui.Column(c.Key("typo-preview")).Gap(10).Padding(4, 0, 2, 0).AlignItems(ui.Stretch).Children(func() {
				prose := ui.Text(c, m.SettingsTypographyPreviewProse()).
					FontSize(bodyFontSize(s)).LineHeight(1.6).TextColor(tk.Text)
				applyBodyFont(prose, s)

				ui.Row(c).Padding(10, 14).Radius(tk.BorderRadius).
					Background(tk.BgContainer).Border(1, tk.BorderSecondary).Children(func() {
					code := ui.Text(c, "const readingWidth = 760 // code font preview").
						FontSize(codeFontSize(s)).TextColor(tk.TextSecondary).SingleLine()
					applyCodeFont(code, s)
				})
			})
		})
	})
}
