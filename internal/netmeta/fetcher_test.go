package netmeta

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFetcherYouTubeXAndHTML(t *testing.T) {
	pngHeader := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0x00, 0x0d}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/yt-oembed":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"title":"Why Young Graduates Drive Taxis","author_name":"BBC News","provider_name":"YouTube"}`))
		case r.URL.Path == "/fx/jiayuan_jy/status/2132016967615967610":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tweet":{"text":"写了一个极简双链大纲工具，纯本地无依赖","author":{"name":"Jiayuan","screen_name":"jiayuan_jy"}}}`))
		case r.URL.Path == "/blog":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<html><head><link rel="icon" type="image/png" href="/icon.png"><meta property="og:title" content="Mora Architecture"><meta name="description" content="Pure Go outliner"></head></html>`))
		case r.URL.Path == "/icon.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngHeader)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	f := New()
	f.youtubeOEmbedBase = srv.URL + "/yt-oembed"
	f.fxTwitterAPIBase = srv.URL + "/fx"
	f.twitterOEmbedBase = srv.URL + "/tw-oembed"
	f.faviconFallbackBase = ""

	yt := f.Fetch(context.Background(), "https://www.youtube.com/watch?v=4QO1Io4IrOE")
	if yt.Status != "ok" || yt.Title != "Why Young Graduates Drive Taxis" || yt.Author != "BBC News" {
		t.Fatalf("YouTube meta = %+v", yt)
	}

	x := f.Fetch(context.Background(), "https://x.com/jiayuan_jy/status/2132016967615967610")
	if x.Status != "ok" || x.SiteName != "X" || x.Description == "" {
		t.Fatalf("X meta = %+v", x)
	}

	blog := f.Fetch(context.Background(), srv.URL+"/blog")
	if blog.Status != "ok" || blog.Title != "Mora Architecture" || blog.Description != "Pure Go outliner" || len(blog.FaviconData) == 0 {
		t.Fatalf("HTML meta = %+v", blog)
	}
}
