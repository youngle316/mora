package moraui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/yanglele/mora/internal/app"
	"github.com/yanglele/mora/internal/store"
)

func TestInlineURLUnifiedPillWrapAndClick(t *testing.T) {
	s, tt := newTestShell(t)
	s.SetLanguage("zh-Hans")

	today := s.TodayJournalTitle()
	page, err := s.Store.GetOrCreatePageByTitle(today, true, today)
	if err != nil {
		t.Fatalf("GetOrCreatePageByTitle: %v", err)
	}
	if existing, err := s.Store.ListBlocksByPage(page.ID); err == nil {
		for _, b := range existing {
			_ = s.Store.DeleteBlock(b.ID)
		}
	}

	xURL := "https://x.com/jiayuan_jy/status/2132016967615967610"
	ytURL := "https://www.youtube.com/watch?v=4QO1Io4IrOE"

	_, err = s.Store.InsertBlock(store.Block{
		PageID:  page.ID,
		SortKey: "a1",
		Content: "今天看到 jiayuan 发的博客，就想着自己也实现一个自己的版本。" + xURL,
	})
	if err != nil {
		t.Fatalf("InsertBlock x: %v", err)
	}
	_, err = s.Store.InsertBlock(store.Block{
		PageID:  page.ID,
		SortKey: "a2",
		Content: ytURL + " 不知道为什么 BBC 这个视频突然火起来了，刷 Thread 的时候看到很多相关的内容。",
	})
	if err != nil {
		t.Fatalf("InsertBlock yt: %v", err)
	}
	_, err = s.Store.InsertBlock(store.Block{
		PageID:  page.ID,
		SortKey: "a3",
		Content: "今天看到 jiayuan 发的博客，就想着自己也实现一个自己的版本，看看折行。" + xURL,
	})
	if err != nil {
		t.Fatalf("InsertBlock wrapped x: %v", err)
	}

	s.SetURLMeta(store.URLMeta{
		URL:      xURL,
		Title:    "@jiayuan_jy · Mex 现在已经成为了我的 Duo...",
		SiteName: "X",
		Author:   "@jiayuan_jy",
		Status:   "ok",
	})
	s.SetURLMeta(store.URLMeta{
		URL:      ytURL,
		Title:    "「上岸」：千萬中國畢業生求職記 揭開國企招聘騙局 – BBC News 中文",
		SiteName: "YouTube",
		Status:   "ok",
	})
	delete(s.Outlines, page.ID)
	s.Appearance = app.AppearanceLight
	s.Navigate(app.Route{Kind: app.RouteJournals})
	settle(tt)

	if !tt.HasText("@jiayuan_jy · Mex 现在已经成为了我的 Duo") {
		t.Fatalf("expected wrapped X pill title, texts=%q", tt.Texts())
	}
	if !tt.HasText("「上岸」：千萬中國畢業生求職記") {
		t.Fatalf("expected YouTube pill title, texts=%q", tt.Texts())
	}

	if outDir := os.Getenv("MORA_SNAPSHOT_DIR"); outDir != "" {
		img := tt.Image()
		// Save a zoomed crop of the two inline link blocks for visual inspection.
		sub := img.SubImage(image.Rect(370, 240, 1140, 440))
		b := sub.Bounds()
		zoomed := image.NewRGBA(image.Rect(0, 0, b.Dx()*2, b.Dy()*2))
		for y := 0; y < b.Dy(); y++ {
			for x := 0; x < b.Dx(); x++ {
				c := sub.At(b.Min.X+x, b.Min.Y+y)
				zoomed.Set(x*2, y*2, c)
				zoomed.Set(x*2+1, y*2, c)
				zoomed.Set(x*2, y*2+1, c)
				zoomed.Set(x*2+1, y*2+1, c)
			}
		}
		f, err := os.Create(filepath.Join(outDir, "inline-url-zoom.png"))
		if err != nil {
			t.Fatalf("create zoom: %v", err)
		}
		defer f.Close()
		if err := png.Encode(f, zoomed); err != nil {
			t.Fatalf("encode zoom: %v", err)
		}
	}
}
