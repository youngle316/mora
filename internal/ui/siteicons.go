package moraui

import (
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// Built-in crisp brand SVGs (parsed once at init so they stay razor-sharp at any DPI and work offline).
var (
	svgBrandX = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="24" height="24"><path fill="currentColor" fill-rule="evenodd" d="M18.244 2.25h3.308l-7.227 8.26 8.502 11.24H16.17l-5.214-6.817L4.99 21.75H1.68l7.73-8.835L1.254 2.25H8.08l4.713 6.231zm-1.161 17.52h1.833L7.084 4.126H5.117z"/></svg>`,
	))

	svgBrandYouTube = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="24" height="24"><path fill="#FF0000" d="M23.498 6.186a3.016 3.016 0 0 0-2.122-2.136C19.505 3.545 12 3.545 12 3.545s-7.505 0-9.377.505A3.017 3.017 0 0 0 .502 6.186C0 8.07 0 12 0 12s0 3.93.502 5.814a3.016 3.016 0 0 0 2.122 2.136c1.871.505 9.376.505 9.376.505s7.505 0 9.377-.505a3.015 3.015 0 0 0 2.122-2.136C24 15.93 24 12 24 12s0-3.93-.502-5.814z"/><path fill="#FFFFFF" d="M9.545 15.568V8.432L15.818 12l-6.273 3.568z"/></svg>`,
	))

	svgBrandGitHub = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="24" height="24"><path fill="currentColor" d="M12 .297c-6.63 0-12 5.373-12 12 0 5.303 3.438 9.8 8.205 11.385.6.113.82-.258.82-.577 0-.285-.01-1.04-.015-2.04-3.338.724-4.042-1.61-4.042-1.61C4.422 18.07 3.633 17.7 3.633 17.7c-1.087-.744.084-.729.084-.729 1.205.084 1.838 1.236 1.838 1.236 1.07 1.835 2.809 1.305 3.495.998.108-.776.417-1.305.76-1.605-2.665-.3-5.466-1.332-5.466-5.93 0-1.31.465-2.38 1.235-3.22-.135-.303-.54-1.523.105-3.176 0 0 1.005-.322 3.3 1.23.96-.267 1.98-.399 3-.405 1.02.006 2.04.138 3 .405 2.28-1.552 3.285-1.23 3.285-1.23.645 1.653.24 2.873.12 3.176.765.84 1.23 1.91 1.23 3.22 0 4.61-2.805 5.625-5.475 5.92.42.36.81 1.096.81 2.22 0 1.606-.015 2.896-.015 3.286 0 .315.21.69.825.57C20.565 22.092 24 17.592 24 12.297c0-6.627-5.373-12-12-12"/></svg>`,
	))

	svgBrandBilibili = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="24" height="24"><path fill="#FB7299" d="M17.813 4.653h.854c1.51.054 2.769.578 3.773 1.574 1.004.995 1.524 2.249 1.56 3.76v7.36c-.036 1.51-.556 2.769-1.56 3.773s-2.262 1.524-3.773 1.56H5.333c-1.51-.036-2.769-.556-3.773-1.56S.036 18.858 0 17.347v-7.36c.036-1.511.556-2.765 1.56-3.76 1.004-.996 2.262-1.52 3.773-1.574h.774l-1.174-1.12a1.234 1.234 0 0 1-.373-.906c0-.356.124-.658.373-.907l.027-.027c.267-.249.573-.373.92-.373.347 0 .653.124.92.373L9.653 4.44c.071.071.134.142.187.213h4.267a.836.836 0 0 1 .16-.213l2.853-2.747c.267-.249.573-.373.92-.373.347 0 .662.151.929.4.267.249.391.551.391.907 0 .355-.124.657-.373.906zM5.333 7.24c-.746.018-1.373.276-1.88.773-.506.498-.769 1.13-.786 1.894v7.52c.017.764.28 1.395.786 1.893.507.498 1.134.756 1.88.773h13.334c.746-.017 1.373-.275 1.88-.773.506-.498.769-1.129.786-1.893v-7.52c-.017-.765-.28-1.396-.786-1.894-.507-.497-1.134-.755-1.88-.773zM8 11.107c.373 0 .684.124.933.373.25.249.383.569.4.96v1.173c-.017.391-.15.711-.4.96-.249.25-.56.374-.933.374s-.684-.125-.933-.374c-.25-.249-.383-.569-.4-.96V12.44c0-.373.129-.689.386-.947.258-.257.574-.386.947-.386zm8 0c.373 0 .684.124.933.373.25.249.383.569.4.96v1.173c-.017.391-.15.711-.4.96-.249.25-.56.374-.933.374s-.684-.125-.933-.374c-.25-.249-.383-.569-.4-.96V12.44c.017-.391.15-.711.4-.96.249-.249.56-.373.933-.373z"/></svg>`,
	))

	svgBrandReddit = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="24" height="24"><circle cx="12" cy="12" r="12" fill="#FF4500"/><path fill="#FFFFFF" d="M18.67 12.66c0-.8-.65-1.45-1.45-1.45-.39 0-.74.16-1 .41-1-.71-2.37-1.16-3.9-1.22l.67-3.13 2.17.46c.02.55.47.99 1.03.99.57 0 1.03-.46 1.03-1.03s-.46-1.03-1.03-1.03c-.41 0-.76.24-.92.59l-2.43-.52a.27.27 0 0 0-.32.2l-.75 3.49c-1.56.05-2.96.5-3.97 1.22-.26-.25-.61-.41-1-.41-.8 0-1.45.65-1.45 1.45 0 .59.35 1.09.86 1.32-.02.15-.04.31-.04.47 0 2.38 2.77 4.31 6.18 4.31s6.18-1.93 6.18-4.31c0-.16-.01-.31-.04-.46.52-.23.88-.73.88-1.33zM9.27 13.7c0-.57.46-1.03 1.03-1.03s1.03.46 1.03 1.03-.46 1.03-1.03 1.03-1.03-.46-1.03-1.03zm5.75 2.72c-.7.7-2.04.76-2.44.76h-.16c-.4 0-1.74-.05-2.44-.76a.26.26 0 0 1 .37-.37c.44.44 1.39.6 2.07.6h.16c.68 0 1.62-.16 2.07-.6a.26.26 0 0 1 .37.37zm-.19-1.69c-.57 0-1.03-.46-1.03-1.03s.46-1.03 1.03-1.03 1.03.46 1.03 1.03-.46 1.03-1.03 1.03z"/></svg>`,
	))

	svgBrandNotion = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="24" height="24"><path fill="currentColor" d="M4.459 4.208c.746.606 1.026.56 2.428.466l13.215-.793c.28 0 .047-.28-.046-.326L17.86 1.968c-.42-.326-.981-.7-2.055-.607L3.01 2.295c-.466.046-.56.28-.374.466zm.793 3.08v13.904c0 .747.373 1.027 1.214.98l14.523-.84c.841-.046.935-.56.935-1.167V6.354c0-.606-.233-.933-.748-.887l-15.177.887c-.56.047-.747.327-.747.933zm14.337.745c.093.42 0 .84-.42.888l-.7.14v10.264c-.608.327-1.168.514-1.635.514-.748 0-.935-.234-1.495-.933l-4.577-7.186v6.952L12.21 19s0 .84-1.168.84l-3.222.186c-.093-.186 0-.653.327-.746l.84-.233V9.854L7.822 9.76c-.094-.42.14-1.026.793-1.073l3.456-.233 4.764 7.279v-6.44l-1.215-.139c-.093-.514.28-.887.747-.933z"/></svg>`,
	))

	svgBrandFigma = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="24" height="24"><path fill="#0ACF83" d="M8.5 24c2.208 0 4-1.792 4-4v-4h-4c-2.208 0-4 1.792-4 4s1.792 4 4 4z"/><path fill="#A259FF" d="M4.5 12c0-2.208 1.792-4 4-4h4v8h-4c-2.208 0-4-1.792-4-4z"/><path fill="#F24E1E" d="M4.5 4c0-2.208 1.792-4 4-4h4v8h-4c-2.208 0-4-1.792-4-4z"/><path fill="#FF7262" d="M12.5 0h4c2.208 0 4 1.792 4 4s-1.792 4-4 4h-4V0z"/><path fill="#1ABCFE" d="M20.5 12c0 2.208-1.792 4-4 4s-4-1.792-4-4 1.792-4 4-4 4 1.792 4 4z"/></svg>`,
	))
)

// faviconCache caches decoded *ui.Bitmap favicons keyed by URL so frames never re-decode.
var faviconCache sync.Map // string -> *ui.Bitmap

func cachedFavicon(rawURL string, data []byte) *ui.Bitmap {
	if len(data) == 0 {
		return nil
	}
	if v, ok := faviconCache.Load(rawURL); ok {
		bm, _ := v.(*ui.Bitmap)
		return bm
	}
	bm, err := ui.DecodeBitmapScaled(data, 32)
	if err != nil {
		faviconCache.Store(rawURL, (*ui.Bitmap)(nil))
		return nil
	}
	faviconCache.Store(rawURL, bm)
	return bm
}

func evictFavicon(rawURL string) {
	faviconCache.Delete(rawURL)
}

// renderSiteIcon draws the best icon for an external link at the given square size:
// 1) Crisp built-in vector brand logo for major sites (X, YouTube, GitHub, Bilibili, Reddit, Notion, Figma)
// 2) Cached website favicon bitmap (PNG/JPEG/WebP fetched in the background)
// 3) Fallback Lucide Globe icon
func renderSiteIcon(c *ui.Context, siteKind, rawURL string, faviconData []byte, size float32, tk *theme.Tokens) {
	switch siteKind {
	case "youtube":
		ui.Image(c, svgBrandYouTube).Size(size+2, size).Shrink(0)
		return
	case "x":
		ui.Icon(c, svgBrandX).FontSize(size - 0.5).TextColor(tk.Text).Shrink(0)
		return
	case "github":
		ui.Icon(c, svgBrandGitHub).FontSize(size).TextColor(tk.Text).Shrink(0)
		return
	case "bilibili":
		ui.Image(c, svgBrandBilibili).Size(size+1, size).Shrink(0)
		return
	case "reddit":
		ui.Image(c, svgBrandReddit).Size(size, size).Shrink(0)
		return
	case "notion":
		ui.Icon(c, svgBrandNotion).FontSize(size).TextColor(tk.Text).Shrink(0)
		return
	case "figma":
		ui.Image(c, svgBrandFigma).Size(size, size).Shrink(0)
		return
	}

	if bm := cachedFavicon(rawURL, faviconData); bm != nil {
		ui.Image(c, bm).Size(size, size).Radius(3).Clip().Shrink(0)
		return
	}

	ui.Icon(c, lucide.Globe()).FontSize(size).TextColor(tk.TextDescription).Shrink(0)
}

// paintSiteIcon paints the brand vector SVG or cached favicon bitmap directly into rect r
// (used by ui.RichText.DrawObjects so inline URLs flow inside paragraphs without line breaks).
func paintSiteIcon(p *ui.Painter, siteKind, rawURL string, faviconData []byte, r ui.Rect, tk *theme.Tokens) {
	switch siteKind {
	case "youtube":
		p.Image(svgBrandYouTube, r, ui.Contain)
		return
	case "x":
		p.Icon(svgBrandX, insetRect(r, 0.5), tk.Text)
		return
	case "github":
		p.Icon(svgBrandGitHub, insetRect(r, 0.5), tk.Text)
		return
	case "bilibili":
		p.Image(svgBrandBilibili, r, ui.Contain)
		return
	case "reddit":
		p.Image(svgBrandReddit, r, ui.Contain)
		return
	case "notion":
		p.Icon(svgBrandNotion, insetRect(r, 0.5), tk.Text)
		return
	case "figma":
		p.Image(svgBrandFigma, r, ui.Contain)
		return
	}
	if bm := cachedFavicon(rawURL, faviconData); bm != nil {
		p.Image(bm, r, ui.Contain)
		return
	}
	p.Icon(lucide.Globe(), insetRect(r, 0.5), tk.TextDescription)
}

func insetRect(r ui.Rect, d float32) ui.Rect {
	if r.W <= 2*d || r.H <= 2*d {
		return r
	}
	return ui.Rect{X: r.X + d, Y: r.Y + d, W: r.W - 2*d, H: r.H - 2*d}
}
