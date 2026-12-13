package netmeta

import (
	"bytes"
	"context"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/yanglele/mora/internal/parser"
	"github.com/yanglele/mora/internal/store"
)

const (
	fetchTimeout    = 8 * time.Second
	maxHTMLBytes    = 256 * 1024
	maxImgBytes     = 450 * 1024
	maxFaviconBytes = 64 * 1024
	userAgent       = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

// Fetcher performs deduplicated, bounded background link metadata resolution.
type Fetcher struct {
	client *http.Client
	sem    chan struct{}

	mu       sync.Mutex
	inflight map[string]bool

	// Overridable endpoints for unit tests.
	youtubeOEmbedBase   string
	fxTwitterAPIBase    string
	twitterOEmbedBase   string
	faviconFallbackBase string
}

// New creates a Fetcher with a shared HTTP client and 4 concurrent workers.
func New() *Fetcher {
	return &Fetcher{
		client:              &http.Client{Timeout: fetchTimeout},
		sem:                 make(chan struct{}, 4),
		inflight:            map[string]bool{},
		youtubeOEmbedBase:   "https://www.youtube.com/oembed",
		fxTwitterAPIBase:    "https://api.fxtwitter.com",
		twitterOEmbedBase:   "https://publish.twitter.com/oembed",
		faviconFallbackBase: "https://www.google.com/s2/favicons",
	}
}

// FetchAsync resolves rawURL in the background and calls onDone with the resulting URLMeta.
// Duplicate in-flight requests for the same URL are coalesced.
func (f *Fetcher) FetchAsync(rawURL string, onDone func(store.URLMeta)) {
	f.mu.Lock()
	if f.inflight[rawURL] {
		f.mu.Unlock()
		return
	}
	f.inflight[rawURL] = true
	f.mu.Unlock()

	go func() {
		defer func() {
			f.mu.Lock()
			delete(f.inflight, rawURL)
			f.mu.Unlock()
		}()

		f.sem <- struct{}{}
		defer func() { <-f.sem }()

		ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
		defer cancel()

		meta := f.Fetch(ctx, rawURL)
		if onDone != nil {
			onDone(meta)
		}
	}()
}

// Fetch synchronously resolves link metadata for rawURL using site-specific resolvers
// (YouTube oEmbed, fxtwitter / Twitter oEmbed) or generic Open Graph / HTML parsing.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string) store.URLMeta {
	now := time.Now().UnixMilli()
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return store.URLMeta{URL: rawURL, Status: "failed", FetchedAt: now}
	}
	host := strings.ToLower(strings.TrimPrefix(u.Hostname(), "www."))

	var meta store.URLMeta
	var faviconURL string
	var ok bool

	switch host {
	case "youtube.com", "m.youtube.com", "youtu.be":
		meta, ok = f.fetchYouTube(ctx, rawURL)
	case "x.com", "twitter.com", "mobile.x.com", "mobile.twitter.com":
		meta, ok = f.fetchX(ctx, rawURL, u.Path)
	}
	if !ok {
		meta, faviconURL, ok = f.fetchHTML(ctx, rawURL)
	}

	meta.URL = rawURL
	meta.FetchedAt = now
	if !ok || (strings.TrimSpace(meta.Title) == "" && strings.TrimSpace(meta.Description) == "") {
		meta.Status = "failed"
		return meta
	}
	meta.Status = "ok"

	// Fetch thumbnail image bytes if an image URL was discovered.
	if meta.ImageURL != "" && len(meta.ImageData) == 0 {
		if data := f.fetchImage(ctx, meta.ImageURL, maxImgBytes); len(data) > 0 {
			meta.ImageData = data
		}
	}

	// Fetch website favicon for generic web sites (major brands use crisp built-in vector SVGs).
	siteKind, _, domain := parser.SmartURLLabel(rawURL)
	if siteKind == "web" && len(meta.FaviconData) == 0 {
		if faviconURL != "" {
			if data := f.fetchImage(ctx, faviconURL, maxFaviconBytes); len(data) > 0 {
				meta.FaviconData = data
			}
		}
		if len(meta.FaviconData) == 0 && f.faviconFallbackBase != "" && domain != "" {
			fbURL := f.faviconFallbackBase + "?domain=" + url.QueryEscape(domain) + "&sz=64"
			if data := f.fetchImage(ctx, fbURL, maxFaviconBytes); len(data) > 0 {
				meta.FaviconData = data
			}
		}
	}
	return meta
}

func (f *Fetcher) fetchYouTube(ctx context.Context, rawURL string) (store.URLMeta, bool) {
	endpoint := f.youtubeOEmbedBase + "?url=" + url.QueryEscape(rawURL) + "&format=json"
	body, err := f.httpGet(ctx, endpoint, 64*1024)
	if err != nil {
		return store.URLMeta{}, false
	}
	var res struct {
		Title        string `json:"title"`
		AuthorName   string `json:"author_name"`
		ProviderName string `json:"provider_name"`
		ThumbnailURL string `json:"thumbnail_url"`
	}
	if err := json.Unmarshal(body, &res); err != nil || strings.TrimSpace(res.Title) == "" {
		return store.URLMeta{}, false
	}
	site := res.ProviderName
	if site == "" {
		site = "YouTube"
	}
	return store.URLMeta{
		Title:       strings.TrimSpace(res.Title),
		Author:      strings.TrimSpace(res.AuthorName),
		SiteName:    site,
		Description: strings.TrimSpace(res.AuthorName),
		ImageURL:    strings.TrimSpace(res.ThumbnailURL),
	}, true
}

func (f *Fetcher) fetchX(ctx context.Context, rawURL, urlPath string) (store.URLMeta, bool) {
	// Parse /<user>/status/<id> for fxtwitter API
	segs := splitPath(urlPath)
	if len(segs) >= 3 && strings.EqualFold(segs[1], "status") {
		apiURL := strings.TrimRight(f.fxTwitterAPIBase, "/") + "/" + segs[0] + "/status/" + segs[2]
		if body, err := f.httpGet(ctx, apiURL, 128*1024); err == nil {
			var res struct {
				Tweet struct {
					Text   string `json:"text"`
					Author struct {
						Name       string `json:"name"`
						ScreenName string `json:"screen_name"`
					} `json:"author"`
					Media *struct {
						Photos []struct {
							URL string `json:"url"`
						} `json:"photos"`
						Videos []struct {
							ThumbnailURL string `json:"thumbnail_url"`
						} `json:"videos"`
					} `json:"media"`
				} `json:"tweet"`
			}
			if err := json.Unmarshal(body, &res); err == nil && (res.Tweet.Text != "" || res.Tweet.Author.ScreenName != "") {
				cleanText := cleanWhitespace(res.Tweet.Text)
				handle := res.Tweet.Author.ScreenName
				if handle == "" {
					handle = segs[0]
				}
				author := "@" + handle
				if res.Tweet.Author.Name != "" {
					author = res.Tweet.Author.Name + " (@" + handle + ")"
				}
				title := "@" + handle
				if cleanText != "" {
					title = "@" + handle + " · " + truncateRunes(cleanText, 48)
				}
				imgURL := ""
				if res.Tweet.Media != nil {
					if len(res.Tweet.Media.Photos) > 0 {
						imgURL = res.Tweet.Media.Photos[0].URL
					} else if len(res.Tweet.Media.Videos) > 0 {
						imgURL = res.Tweet.Media.Videos[0].ThumbnailURL
					}
				}
				return store.URLMeta{
					Title:       title,
					Description: truncateRunes(cleanText, 160),
					Author:      author,
					SiteName:    "X",
					ImageURL:    imgURL,
				}, true
			}
		}
	}

	// Fallback: official Twitter oEmbed endpoint
	endpoint := f.twitterOEmbedBase + "?url=" + url.QueryEscape(rawURL) + "&omit_script=true"
	body, err := f.httpGet(ctx, endpoint, 64*1024)
	if err != nil {
		return store.URLMeta{}, false
	}
	var res struct {
		AuthorName string `json:"author_name"`
		HTML       string `json:"html"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return store.URLMeta{}, false
	}
	excerpt := extractBlockquoteParagraph(res.HTML)
	if res.AuthorName == "" && excerpt == "" {
		return store.URLMeta{}, false
	}
	title := res.AuthorName
	if excerpt != "" {
		if title != "" {
			title = title + " · " + truncateRunes(excerpt, 44)
		} else {
			title = truncateRunes(excerpt, 52)
		}
	}
	return store.URLMeta{
		Title:       title,
		Description: truncateRunes(excerpt, 160),
		Author:      res.AuthorName,
		SiteName:    "X",
	}, true
}

func (f *Fetcher) fetchHTML(ctx context.Context, rawURL string) (store.URLMeta, string, bool) {
	body, err := f.httpGet(ctx, rawURL, maxHTMLBytes)
	if err != nil || len(body) == 0 {
		return store.URLMeta{}, "", false
	}
	doc := string(body)
	meta, faviconURL := parseHTMLMetadata(rawURL, doc)
	if meta.Title == "" && meta.Description == "" {
		return store.URLMeta{}, "", false
	}
	return meta, faviconURL, true
}

func (f *Fetcher) fetchImage(ctx context.Context, imgURL string, maxBytes int64) []byte {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imgURL, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := f.client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil || len(data) == 0 || int64(len(data)) > maxBytes {
		return nil
	}
	if !isSupportedRasterImage(data) {
		return nil
	}
	return data
}

// isSupportedRasterImage checks magic bytes for PNG, JPEG, or WebP (formats supported by ui.DecodeBitmapScaled).
func isSupportedRasterImage(data []byte) bool {
	if len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return true
	}
	if len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff {
		return true
	}
	if len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")) {
		return true
	}
	return false
}

func (f *Fetcher) httpGet(ctx context.Context, target string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/json;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")

	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, http.ErrNotSupported
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBytes))
}

var (
	reTitleTag  = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reMetaTag   = regexp.MustCompile(`(?is)<meta\b[^>]*>`)
	reLinkTag   = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	reAttrPair  = regexp.MustCompile(`(?is)([a-zA-Z0-9:_-]+)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	reStripTags = regexp.MustCompile(`(?is)<[^>]+>`)
	reFirstP    = regexp.MustCompile(`(?is)<p[^>]*>(.*?)</p>`)
)

func parseHTMLMetadata(baseURL, doc string) (store.URLMeta, string) {
	var ogTitle, ogDesc, ogSite, ogImg, metaDesc, titleTag string
	var bestIcon, fallbackIcon string

	if m := reTitleTag.FindStringSubmatch(doc); len(m) > 1 {
		titleTag = cleanWhitespace(html.UnescapeString(m[1]))
	}
	for _, tag := range reMetaTag.FindAllString(doc, 80) {
		attrs := parseTagAttrs(tag)
		key := strings.ToLower(attrs["property"])
		if key == "" {
			key = strings.ToLower(attrs["name"])
		}
		val := cleanWhitespace(attrs["content"])
		if val == "" {
			continue
		}
		switch key {
		case "og:title", "twitter:title":
			if ogTitle == "" {
				ogTitle = val
			}
		case "og:description", "twitter:description":
			if ogDesc == "" {
				ogDesc = val
			}
		case "description":
			if metaDesc == "" {
				metaDesc = val
			}
		case "og:site_name":
			if ogSite == "" {
				ogSite = val
			}
		case "og:image", "twitter:image":
			if ogImg == "" {
				ogImg = resolveURL(baseURL, val)
			}
		}
	}

	for _, tag := range reLinkTag.FindAllString(doc, 60) {
		attrs := parseTagAttrs(tag)
		rel := strings.ToLower(strings.TrimSpace(attrs["rel"]))
		href := strings.TrimSpace(attrs["href"])
		if href == "" || rel == "" {
			continue
		}
		if !strings.Contains(rel, "icon") {
			continue
		}
		resolved := resolveURL(baseURL, href)
		lowerHref := strings.ToLower(href)
		typ := strings.ToLower(attrs["type"])
		isPNG := strings.Contains(typ, "png") || strings.HasSuffix(lowerHref, ".png") || strings.Contains(rel, "apple-touch-icon")
		if isPNG && bestIcon == "" {
			bestIcon = resolved
		} else if fallbackIcon == "" {
			fallbackIcon = resolved
		}
	}

	title := ogTitle
	if title == "" {
		title = titleTag
	}
	desc := ogDesc
	if desc == "" {
		desc = metaDesc
	}
	faviconURL := bestIcon
	if faviconURL == "" {
		faviconURL = fallbackIcon
	}
	return store.URLMeta{
		Title:       truncateRunes(title, 120),
		Description: truncateRunes(desc, 180),
		SiteName:    truncateRunes(ogSite, 40),
		ImageURL:    ogImg,
	}, faviconURL
}

func parseTagAttrs(tag string) map[string]string {
	attrs := map[string]string{}
	for _, pair := range reAttrPair.FindAllStringSubmatch(tag, -1) {
		k := strings.ToLower(pair[1])
		v := pair[2]
		if v == "" {
			v = pair[3]
		}
		if v == "" {
			v = pair[4]
		}
		attrs[k] = html.UnescapeString(v)
	}
	return attrs
}

func resolveURL(base, ref string) string {
	bu, err := url.Parse(base)
	if err != nil {
		return ref
	}
	ru, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return bu.ResolveReference(ru).String()
}

func extractBlockquoteParagraph(rawHTML string) string {
	if m := reFirstP.FindStringSubmatch(rawHTML); len(m) > 1 {
		txt := reStripTags.ReplaceAllString(m[1], " ")
		return cleanWhitespace(html.UnescapeString(txt))
	}
	txt := reStripTags.ReplaceAllString(rawHTML, " ")
	return cleanWhitespace(html.UnescapeString(txt))
}

func splitPath(p string) []string {
	parts := strings.Split(p, "/")
	var out []string
	for _, s := range parts {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func cleanWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func truncateRunes(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	return string(r[:maxLen-1]) + "…"
}
