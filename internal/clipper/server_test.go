package clipper

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/yanglele/mora/internal/store"
)

func TestNormalizeURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{
			in:   "https://blog.oup.com/2026/11/what-makes-language-memorable/?ref=refind",
			want: "https://blog.oup.com/2026/11/what-makes-language-memorable/",
		},
		{
			in:   "https://example.com/post?utm_source=twitter&utm_medium=social&id=42&fbclid=abc",
			want: "https://example.com/post?id=42",
		},
		{
			in:   "https://www.youtube.com/watch?v=dQw4w9WgXcQ&si=track123",
			want: "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		},
	}
	for _, tc := range cases {
		if got := NormalizeURL(tc.in); got != tc.want {
			t.Errorf("NormalizeURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestClipCreatesPageAttributesBlocksAndJournalLink(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	defer st.Close()

	now := time.Date(2026, 12, 14, 10, 30, 0, 0, time.UTC)
	res, err := Clip(st, ClipRequest{
		Title:  "What makes language memorable?",
		URL:    "https://blog.oup.com/2026/11/what-makes-language-memorable/?ref=refind",
		Author: "Jane Doe",
		SiteName: "OUPblog",
		Description: "An exploration of why certain phrases stick in memory.",
		Attributes: []AttributeInput{
			{Key: "Type", Type: "select", Value: "Article"},
			{Key: "Status", Type: "select", Value: "To Read"},
			{Key: "URL", Type: "url", Value: "https://blog.oup.com/2026/11/what-makes-language-memorable/?ref=refind"},
			{Key: "Author", Type: "text", Value: "Jane Doe"},
			{Key: "Source", Type: "text", Value: "OUPblog"},
			{Key: "Published", Type: "date", Value: "2026-11-12"},
			{Key: "Date", Type: "date", Value: "2026-12-14"},
			{Key: "Related", Type: "page_ref", Value: "[[Linguistics]], [[Memory]]"},
		},
		Selection:     "Rhythm and surprise anchor words in long-term memory.",
		Note:          "Great intro example\nFollow up with cognitive load paper",
		IncludeContent: true,
		Blocks: []BlockInput{
			{
				Content: "### The Role of Rhythm",
				Children: []BlockInput{
					{Content: "Metered speech is easier to recall."},
				},
			},
		},
		LinkToJournal: true,
		Favorite:      true,
	}, now)
	if err != nil {
		t.Fatalf("Clip failed: %v", err)
	}
	if !res.OK || !res.Created || !res.JournalLinked {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.URL != "https://blog.oup.com/2026/11/what-makes-language-memorable/" {
		t.Fatalf("cleaned URL mismatch: %q", res.URL)
	}

	attrs, err := st.ListPageAttributes(res.PageID)
	if err != nil {
		t.Fatalf("list attrs: %v", err)
	}
	if len(attrs) != 8 {
		t.Fatalf("got %d attrs, want 8: %+v", len(attrs), attrs)
	}
	for _, a := range attrs {
		if a.Key == "URL" && a.Value != "https://blog.oup.com/2026/11/what-makes-language-memorable/" {
			t.Fatalf("URL attribute was not normalized: %q", a.Value)
		}
	}

	blocks, err := st.ListBlocksByPage(res.PageID)
	if err != nil {
		t.Fatalf("list blocks: %v", err)
	}
	// Summary quote + ## Highlights + 1 highlight + ## Notes + 2 notes + ## Content + heading + child = 9
	if len(blocks) != 9 {
		t.Fatalf("got %d blocks, want 9: %+v", len(blocks), blocks)
	}

	// Verify today's journal received [[Title]] link.
	journal, err := st.GetOrCreatePageByTitle("2026-12-14", true, "2026-12-14")
	if err != nil {
		t.Fatalf("get journal: %v", err)
	}
	jBlocks, err := st.ListBlocksByPage(journal.ID)
	if err != nil {
		t.Fatalf("list journal blocks: %v", err)
	}
	foundLink := false
	for _, b := range jBlocks {
		if b.Content == "[[What makes language memorable?]]" {
			foundLink = true
		}
	}
	if !foundLink {
		t.Fatalf("expected journal backlink block, got: %+v", jBlocks)
	}

	// Re-clipping updates attributes in-place, appends new highlight, and does not duplicate journal link.
	res2, err := Clip(st, ClipRequest{
		Title: "What makes language memorable?",
		URL:   "https://blog.oup.com/2026/11/what-makes-language-memorable/",
		Attributes: []AttributeInput{
			{Key: "Status", Type: "select", Value: "Reading"},
		},
		Selection:     "Second memorable quote.",
		LinkToJournal: true,
	}, now)
	if err != nil {
		t.Fatalf("second Clip failed: %v", err)
	}
	if res2.Created {
		t.Fatalf("expected Created=false on re-clip")
	}
	if res2.JournalLinked {
		t.Fatalf("expected JournalLinked=false when already linked today")
	}
	attrs2, _ := st.ListPageAttributes(res.PageID)
	if len(attrs2) != 8 {
		t.Fatalf("expected attributes to update in place (8 rows), got %d", len(attrs2))
	}
	for _, a := range attrs2 {
		if a.Key == "Status" && a.Value != "Reading" {
			t.Fatalf("expected Status=Reading, got %q", a.Value)
		}
	}
	blocks2, _ := st.ListBlocksByPage(res.PageID)
	if len(blocks2) != 10 {
		t.Fatalf("expected 1 appended highlight block (total 10), got %d", len(blocks2))
	}
}

func TestServerHTTPAndOriginGuard(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	defer st.Close()

	var openedTitle string
	var clippedCount int
	srv := New(Options{
		Addr:       "127.0.0.1:0",
		AppVersion: "0.2.1-test",
		GetStore:   func() *store.Store { return st },
		OnClipped:  func(_ ClipResult, _ bool) { clippedCount++ },
		OnOpenPage: func(title string) { openedTitle = title },
	})
	if err := srv.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = srv.Close(ctx)
	}()

	base := "http://" + srv.Addr()
	client := &http.Client{Timeout: 3 * time.Second}

	// 1. Malicious website origin is blocked with 403.
	reqBad, _ := http.NewRequest(http.MethodGet, base+"/api/v1/health", nil)
	reqBad.Header.Set("Origin", "https://evil.example.com")
	respBad, err := client.Do(reqBad)
	if err != nil {
		t.Fatalf("bad origin request: %v", err)
	}
	respBad.Body.Close()
	if respBad.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for untrusted origin, got %d", respBad.StatusCode)
	}

	// 2. Chrome extension origin is allowed with CORS header.
	extOrigin := "chrome-extension://abcdefghijklmnopabcdefghijklmnop"
	reqOK, _ := http.NewRequest(http.MethodGet, base+"/api/v1/health", nil)
	reqOK.Header.Set("Origin", extOrigin)
	respOK, err := client.Do(reqOK)
	if err != nil {
		t.Fatalf("health request: %v", err)
	}
	if respOK.StatusCode != http.StatusOK || respOK.Header.Get("Access-Control-Allow-Origin") != extOrigin {
		t.Fatalf("unexpected health response: status=%d cors=%q", respOK.StatusCode, respOK.Header.Get("Access-Control-Allow-Origin"))
	}
	respOK.Body.Close()

	// 3. POST /api/v1/clip creates page and fires OnClipped.
	body, _ := json.Marshal(ClipRequest{
		Title: "OUP Language Article",
		URL:   "https://blog.oup.com/2026/11/what-makes-language-memorable/?ref=refind",
		Attributes: []AttributeInput{
			{Key: "Type", Type: "select", Value: "Article"},
			{Key: "URL", Type: "url", Value: "https://blog.oup.com/2026/11/what-makes-language-memorable/?ref=refind"},
		},
		LinkToJournal: true,
	})
	reqClip, _ := http.NewRequest(http.MethodPost, base+"/api/v1/clip", bytes.NewReader(body))
	reqClip.Header.Set("Content-Type", "application/json")
	reqClip.Header.Set("Origin", extOrigin)
	respClip, err := client.Do(reqClip)
	if err != nil {
		t.Fatalf("clip request: %v", err)
	}
	respClip.Body.Close()
	if respClip.StatusCode != http.StatusOK || clippedCount != 1 {
		t.Fatalf("unexpected clip status=%d clippedCount=%d", respClip.StatusCode, clippedCount)
	}

	// 4. GET /api/v1/meta detects the already-clipped URL even with tracking params.
	metaURL := base + "/api/v1/meta?url=" + url.QueryEscape("https://blog.oup.com/2026/11/what-makes-language-memorable/?utm_source=hn")
	respMeta, err := client.Get(metaURL)
	if err != nil {
		t.Fatalf("meta request: %v", err)
	}
	var metaPayload struct {
		OK       bool              `json:"ok"`
		Existing *ExistingPageInfo `json:"existing"`
		Pages    []string          `json:"pages"`
	}
	if err := json.NewDecoder(respMeta.Body).Decode(&metaPayload); err != nil {
		t.Fatalf("decode meta: %v", err)
	}
	respMeta.Body.Close()
	if !metaPayload.OK || metaPayload.Existing == nil || metaPayload.Existing.Title != "OUP Language Article" {
		t.Fatalf("expected existing page match, got: %+v", metaPayload)
	}

	// 5. POST /api/v1/open invokes OnOpenPage.
	openBody := bytes.NewBufferString(`{"title":"OUP Language Article"}`)
	respOpen, err := client.Post(base+"/api/v1/open", "application/json", openBody)
	if err != nil {
		t.Fatalf("open request: %v", err)
	}
	respOpen.Body.Close()
	if respOpen.StatusCode != http.StatusOK || openedTitle != "OUP Language Article" {
		t.Fatalf("expected OnOpenPage to receive title, got status=%d title=%q", respOpen.StatusCode, openedTitle)
	}
}

func TestClipSkipsDuplicateDescriptionMatchingFirstBlock(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	defer st.Close()

	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	res, err := Clip(st, ClipRequest{
		Title:       "Writing by Hand is Good for your Brain",
		URL:         "https://nealstephenson.substack.com/p/writing-by-hand",
		Description: "Because I am known to write using a fountain pen on paper, a number of people have pointed me to this post and its underlying research.",
		IncludeContent: true,
		Blocks: []BlockInput{
			{Content: "Because I am known to write using a fountain pen on paper, a number of people have pointed me to [this post](https://example.com/1) and [its underlying research](https://example.com/2). I won’t rehash what is said in those sources."},
			{Content: "Second paragraph here."},
		},
	}, now)
	if err != nil {
		t.Fatalf("Clip failed: %v", err)
	}

	blocks, err := st.ListBlocksByPage(res.PageID)
	if err != nil {
		t.Fatalf("ListBlocksByPage: %v", err)
	}
	// Expect only ## Content + 2 content paragraphs (no duplicate > description quote).
	if len(blocks) != 3 {
		t.Fatalf("expected 3 blocks without duplicate summary quote, got %d: %+v", len(blocks), blocks)
	}
	if blocks[0].Content != "## Content" {
		t.Fatalf("expected first block to be ## Content, got %q", blocks[0].Content)
	}
}
