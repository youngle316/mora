package clipper

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yanglele/mora/internal/parser"
	"github.com/yanglele/mora/internal/store"
)

const (
	maxTitleRunes    = 200
	maxContentBlocks = 400
	maxBlockDepth    = 6
)

// AttributeInput represents a page attribute sent by the browser clipper.
type AttributeInput struct {
	Key   string `json:"key"`
	Type  string `json:"type"`
	Value string `json:"value"`
}

// BlockInput represents a hierarchical outliner block extracted from a web page.
type BlockInput struct {
	Content  string       `json:"content"`
	Children []BlockInput `json:"children,omitempty"`
}

// ClipRequest is the JSON payload submitted by the Chrome extension to save a web article.
type ClipRequest struct {
	Title          string           `json:"title"`
	URL            string           `json:"url"`
	RawURL         string           `json:"rawUrl,omitempty"`
	Attributes     []AttributeInput `json:"attributes,omitempty"`
	Description    string           `json:"description,omitempty"`
	SiteName       string           `json:"siteName,omitempty"`
	Author         string           `json:"author,omitempty"`
	ImageURL       string           `json:"imageUrl,omitempty"`
	Selection      string           `json:"selection,omitempty"`
	Note           string           `json:"note,omitempty"`
	IncludeContent bool             `json:"includeContent,omitempty"`
	Blocks         []BlockInput     `json:"blocks,omitempty"`
	LinkToJournal  bool             `json:"linkToJournal"`
	Favorite       bool             `json:"favorite,omitempty"`
	OpenInMora     bool             `json:"openInMora,omitempty"`
}

// ClipResult describes what was written to Mora's SQLite store.
type ClipResult struct {
	OK            bool           `json:"ok"`
	PageID        string         `json:"pageId"`
	Title         string         `json:"title"`
	URL           string         `json:"url,omitempty"`
	Created       bool           `json:"created"`
	JournalLinked bool           `json:"journalLinked"`
	JournalTitle  string         `json:"journalTitle,omitempty"`
	BlocksAdded   int            `json:"blocksAdded"`
	URLMeta       *store.URLMeta `json:"-"`
}

// ExistingPageInfo summarizes an already-clipped page returned by /api/v1/meta.
type ExistingPageInfo struct {
	PageID     string           `json:"pageId"`
	Title      string           `json:"title"`
	IsFavorite bool             `json:"isFavorite"`
	Attributes []AttributeInput `json:"attributes,omitempty"`
}

var trackingQueryParams = map[string]bool{
	"ref":         true,
	"ref_src":     true,
	"ref_url":     true,
	"fbclid":      true,
	"gclid":       true,
	"dclid":       true,
	"yclid":       true,
	"mc_cid":      true,
	"mc_eid":      true,
	"igshid":      true,
	"spm":         true,
	"si":          true,
	"feature":     true,
	"source":      true,
	"_hsenc":      true,
	"_hsmi":       true,
	"mkt_tok":     true,
	"vero_id":     true,
	"oly_anon_id": true,
	"oly_enc_id":  true,
	"rb_clickid":  true,
	"msclkid":     true,
	"ck_subscriber_id": true,
}

// NormalizeURL strips common tracking query parameters (utm_*, ref, fbclid, etc.)
// and cleans empty fragments while preserving meaningful URL parameters.
func NormalizeURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return raw
	}
	q := u.Query()
	changed := false
	for k := range q {
		lk := strings.ToLower(k)
		if strings.HasPrefix(lk, "utm_") || trackingQueryParams[lk] {
			q.Del(k)
			changed = true
		}
	}
	if changed {
		u.RawQuery = q.Encode()
	}
	if u.Fragment == "" {
		u.RawFragment = ""
	}
	return u.String()
}

func sanitizeTitle(title, fallbackURL string) string {
	t := strings.Join(strings.Fields(strings.TrimSpace(title)), " ")
	if t == "" && fallbackURL != "" {
		if u, err := url.Parse(fallbackURL); err == nil && u.Host != "" {
			t = strings.TrimPrefix(u.Host, "www.") + strings.TrimRight(u.Path, "/")
		} else {
			t = fallbackURL
		}
	}
	if utf8.RuneCountInString(t) > maxTitleRunes {
		runes := []rune(t)
		t = strings.TrimSpace(string(runes[:maxTitleRunes]))
	}
	return t
}

func validAttrType(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "text", "select", "date", "url", "page_ref":
		return strings.ToLower(strings.TrimSpace(t))
	default:
		return "text"
	}
}

// Clip persists a clipped web article as a Mora page with structured attributes,
// outliner blocks, cached URL metadata, and an optional backlink in today's journal.
func Clip(st *store.Store, req ClipRequest, now time.Time) (ClipResult, error) {
	if st == nil {
		return ClipResult{}, errors.New("store is unavailable")
	}
	if now.IsZero() {
		now = time.Now()
	}

	cleanURL := NormalizeURL(req.URL)
	if cleanURL == "" && req.RawURL != "" {
		cleanURL = NormalizeURL(req.RawURL)
	}
	title := sanitizeTitle(req.Title, cleanURL)
	if title == "" {
		return ClipResult{}, errors.New("title or url is required")
	}

	// Determine whether a page with this title already exists.
	existed := false
	if pages, err := st.ListPages(); err == nil {
		for _, p := range pages {
			if p.Title == title {
				existed = true
				break
			}
		}
	}

	page, err := st.GetOrCreatePageByTitle(title, false, "")
	if err != nil {
		return ClipResult{}, err
	}
	created := !existed

	if req.Favorite && !page.IsFavorite {
		_ = st.SetPageFavorite(page.ID, true)
	}

	// Upsert attributes in-place by case-insensitive key so re-clipping never duplicates rows.
	existingAttrs, err := st.ListPageAttributes(page.ID)
	if err != nil {
		return ClipResult{}, err
	}
	attrIDByKey := make(map[string]string, len(existingAttrs))
	for _, a := range existingAttrs {
		attrIDByKey[strings.ToLower(strings.TrimSpace(a.Key))] = a.ID
	}

	hasURLAttr := false
	for _, a := range req.Attributes {
		key := strings.TrimSpace(a.Key)
		val := strings.TrimSpace(a.Value)
		if key == "" || val == "" {
			continue
		}
		lk := strings.ToLower(key)
		attrType := validAttrType(a.Type)
		if lk == "url" {
			hasURLAttr = true
			val = NormalizeURL(val)
			attrType = "url"
		}
		saved, err := st.UpsertPageAttribute(store.PageAttribute{
			ID:     attrIDByKey[lk],
			PageID: page.ID,
			Key:    key,
			Type:   attrType,
			Value:  val,
		})
		if err != nil {
			return ClipResult{}, err
		}
		attrIDByKey[lk] = saved.ID
	}
	if cleanURL != "" && !hasURLAttr {
		if _, exists := attrIDByKey["url"]; !exists {
			saved, err := st.UpsertPageAttribute(store.PageAttribute{
				PageID: page.ID,
				Key:    "URL",
				Type:   "url",
				Value:  cleanURL,
			})
			if err != nil {
				return ClipResult{}, err
			}
			attrIDByKey["url"] = saved.ID
		}
	}

	// Seed url_meta from browser-extracted metadata while preserving any cached image/favicon bytes.
	var savedMeta *store.URLMeta
	if cleanURL != "" {
		meta := store.URLMeta{
			URL:         cleanURL,
			Title:       strings.TrimSpace(req.Title),
			Description: strings.TrimSpace(req.Description),
			SiteName:    strings.TrimSpace(req.SiteName),
			Author:      strings.TrimSpace(req.Author),
			ImageURL:    strings.TrimSpace(req.ImageURL),
			Status:      "ok",
			FetchedAt:   now.UnixMilli(),
		}
		if prev, ok, _ := st.GetURLMeta(cleanURL); ok {
			if meta.Title == "" {
				meta.Title = prev.Title
			}
			if meta.Description == "" {
				meta.Description = prev.Description
			}
			if meta.SiteName == "" {
				meta.SiteName = prev.SiteName
			}
			if meta.Author == "" {
				meta.Author = prev.Author
			}
			if meta.ImageURL == "" {
				meta.ImageURL = prev.ImageURL
			}
			meta.ImageData = prev.ImageData
			meta.FaviconData = prev.FaviconData
		}
		if meta.Title != "" || meta.Description != "" {
			if err := st.UpsertURLMeta(meta); err == nil {
				savedMeta = &meta
			}
		}
	}

	// Populate outliner blocks on the article page.
	blocksAdded, err := appendClipBlocks(st, page.ID, cleanURL, req)
	if err != nil {
		return ClipResult{}, err
	}

	// Optionally append [[Title]] to today's journal if not already referenced there.
	journalLinked := false
	journalTitle := ""
	if req.LinkToJournal {
		today := now.Format("2006-01-02")
		linked, err := appendJournalBacklink(st, today, page.Title)
		if err != nil {
			return ClipResult{}, err
		}
		journalLinked = linked
		journalTitle = today
	}

	return ClipResult{
		OK:            true,
		PageID:        page.ID,
		Title:         page.Title,
		URL:           cleanURL,
		Created:       created,
		JournalLinked: journalLinked,
		JournalTitle:  journalTitle,
		BlocksAdded:   blocksAdded,
		URLMeta:       savedMeta,
	}, nil
}

func appendClipBlocks(st *store.Store, pageID, cleanURL string, req ClipRequest) (int, error) {
	existing, err := st.ListBlocksByPage(pageID)
	if err != nil {
		return 0, err
	}

	// Track existing root blocks, last sort key per parent, and lone empty placeholder block.
	var emptyPlaceholderID string
	hasNonEmpty := false
	lastSortKey := map[string]string{} // parentID -> last SortKey
	rootByText := map[string]store.Block{}
	for _, b := range existing {
		lastSortKey[b.ParentID] = b.SortKey
		if strings.TrimSpace(b.Content) != "" {
			hasNonEmpty = true
		}
		if b.ParentID == "" {
			rootByText[strings.TrimSpace(b.Content)] = b
		}
	}
	if len(existing) == 1 && existing[0].ParentID == "" && strings.TrimSpace(existing[0].Content) == "" {
		emptyPlaceholderID = existing[0].ID
	}

	added := 0
	insertBlock := func(parentID, content string) (store.Block, error) {
		content = strings.TrimSpace(content)
		if parentID == "" && emptyPlaceholderID != "" {
			id := emptyPlaceholderID
			emptyPlaceholderID = ""
			if err := st.UpdateBlockContent(id, content); err != nil {
				return store.Block{}, err
			}
			added++
			b := store.Block{ID: id, PageID: pageID, Content: content, SortKey: existing[0].SortKey}
			rootByText[content] = b
			return b, nil
		}
		key := store.KeyBetween(lastSortKey[parentID], "")
		b, err := st.InsertBlock(store.Block{
			PageID:   pageID,
			ParentID: parentID,
			SortKey:  key,
			Content:  content,
		})
		if err != nil {
			return store.Block{}, err
		}
		lastSortKey[parentID] = b.SortKey
		if parentID == "" {
			rootByText[content] = b
		}
		added++
		return b, nil
	}

	ensureSection := func(heading string) (string, error) {
		if b, ok := rootByText[heading]; ok {
			return b.ID, nil
		}
		b, err := insertBlock("", heading)
		if err != nil {
			return "", err
		}
		return b.ID, nil
	}

	desc := strings.Join(strings.Fields(strings.TrimSpace(req.Description)), " ")
	selection := strings.TrimSpace(req.Selection)
	note := strings.TrimSpace(req.Note)
	hasContentBlocks := req.IncludeContent && len(req.Blocks) > 0

	// On a fresh/empty page, add a clean summary quote unless it duplicates the opening content block
	// (e.g., Substack/Medium/WordPress often set meta description to the exact first paragraph).
	if !hasNonEmpty {
		if desc != "" && !(hasContentBlocks && isDuplicateOfFirstBlock(desc, req.Blocks)) {
			if _, err := insertBlock("", "> "+desc); err != nil {
				return added, err
			}
		} else if cleanURL != "" && selection == "" && note == "" && !hasContentBlocks {
			if _, err := insertBlock("", cleanURL); err != nil {
				return added, err
			}
		}
	}

	if selection != "" {
		secID, err := ensureSection("## Highlights")
		if err != nil {
			return added, err
		}
		for _, para := range splitParagraphs(selection) {
			if _, err := insertBlock(secID, "> "+para); err != nil {
				return added, err
			}
		}
	}

	if note != "" {
		secID, err := ensureSection("## Notes")
		if err != nil {
			return added, err
		}
		for _, line := range splitNonEmptyLines(note) {
			if _, err := insertBlock(secID, line); err != nil {
				return added, err
			}
		}
	}

	if hasContentBlocks {
		secID, err := ensureSection("## Content")
		if err != nil {
			return added, err
		}
		remaining := maxContentBlocks
		var walk func(parentID string, items []BlockInput, depth int) error
		walk = func(parentID string, items []BlockInput, depth int) error {
			if depth > maxBlockDepth {
				return nil
			}
			for _, item := range items {
				if remaining <= 0 {
					return nil
				}
				txt := strings.TrimSpace(item.Content)
				if txt == "" {
					if len(item.Children) > 0 {
						if err := walk(parentID, item.Children, depth); err != nil {
							return err
						}
					}
					continue
				}
				b, err := insertBlock(parentID, txt)
				if err != nil {
					return err
				}
				remaining--
				if len(item.Children) > 0 {
					if err := walk(b.ID, item.Children, depth+1); err != nil {
						return err
					}
				}
			}
			return nil
		}
		if err := walk(secID, req.Blocks, 1); err != nil {
			return added, err
		}
	}

	return added, nil
}

func appendJournalBacklink(st *store.Store, today, targetTitle string) (bool, error) {
	journal, err := st.GetOrCreatePageByTitle(today, true, today)
	if err != nil {
		return false, err
	}
	blocks, err := st.ListBlocksByPage(journal.ID)
	if err != nil {
		return false, err
	}

	// Avoid duplicating the same [[Page Title]] backlink on the same day.
	for _, b := range blocks {
		for _, link := range parser.ExtractPageLinks(b.Content) {
			if link == targetTitle {
				return false, nil
			}
		}
	}

	content := "[[" + targetTitle + "]]"
	if len(blocks) == 1 && blocks[0].ParentID == "" && strings.TrimSpace(blocks[0].Content) == "" {
		if err := st.UpdateBlockContent(blocks[0].ID, content); err != nil {
			return false, err
		}
		return true, nil
	}

	lastRootKey := ""
	for _, b := range blocks {
		if b.ParentID == "" {
			lastRootKey = b.SortKey
		}
	}
	if _, err := st.InsertBlock(store.Block{
		PageID:  journal.ID,
		SortKey: store.KeyBetween(lastRootKey, ""),
		Content: content,
	}); err != nil {
		return false, err
	}
	return true, nil
}

var mdLinkStripRe = regexp.MustCompile(`\[([^\]]+)\]\(https?://[^)]+\)`)

func normalizeForCompare(s string) string {
	s = mdLinkStripRe.ReplaceAllString(s, "$1")
	s = strings.NewReplacer(
		"\u2019", "'",
		"\u2018", "'",
		"\u201c", `"`,
		"\u201d", `"`,
		"*", "",
		"~", "",
		"`", "",
	).Replace(s)
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), ">"))
	s = strings.ToLower(strings.Join(strings.Fields(s), " "))
	s = strings.TrimRight(s, ".… ")
	return s
}

func firstProseBlock(blocks []BlockInput) string {
	for _, b := range blocks {
		t := strings.TrimSpace(b.Content)
		if t != "" && !strings.HasPrefix(t, "# ") && !strings.HasPrefix(t, "## ") && !strings.HasPrefix(t, "### ") {
			return t
		}
		if len(b.Children) > 0 {
			if inner := firstProseBlock(b.Children); inner != "" {
				return inner
			}
		}
	}
	return ""
}

func isDuplicateOfFirstBlock(desc string, blocks []BlockInput) bool {
	d := normalizeForCompare(desc)
	if len(d) < 20 {
		return false
	}
	first := normalizeForCompare(firstProseBlock(blocks))
	if first == "" {
		return false
	}
	if first == d || strings.HasPrefix(first, d) || strings.HasPrefix(d, first) {
		return true
	}
	if len(d) >= 32 && strings.Contains(first, d) {
		return true
	}
	return false
}

func splitParagraphs(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	raw := strings.Split(s, "\n")
	var out []string
	var cur []string
	flush := func() {
		if len(cur) > 0 {
			joined := strings.TrimSpace(strings.Join(cur, " "))
			if joined != "" {
				out = append(out, joined)
			}
			cur = nil
		}
	}
	for _, line := range raw {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			flush()
			continue
		}
		cur = append(cur, trimmed)
	}
	flush()
	return out
}

func splitNonEmptyLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var out []string
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(line)
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}
