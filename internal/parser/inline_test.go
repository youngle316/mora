package parser

import "testing"

func TestParseInlineURLsAndStandalone(t *testing.T) {
	// Sentence ending with bare X URL + trailing Chinese period
	tokens := ParseInline("今天看到 jiayuan 发了博客。https://x.com/jiayuan_jy/status/2132016967615967610。")
	if len(tokens) != 3 || tokens[1].Kind != TokenURL || tokens[1].URL != "https://x.com/jiayuan_jy/status/2132016967615967610" || tokens[2].Text != "。" {
		t.Fatalf("unexpected tokens for X URL: %+v", tokens)
	}

	// Sentence starting with YouTube URL followed by commentary
	yt := ParseInline("https://www.youtube.com/watch?v=4QO1Io4IrOE 不知道为什么 BBC 这个视频突然火起来了")
	if len(yt) != 2 || yt[0].Kind != TokenURL || yt[0].URL != "https://www.youtube.com/watch?v=4QO1Io4IrOE" {
		t.Fatalf("unexpected tokens for YT URL: %+v", yt)
	}

	// Markdown link
	md := ParseInline("看看 [Lobe MyGo](https://github.com/lobehub/lobe-mygo) 组件库")
	if len(md) != 3 || md[1].Kind != TokenURL || md[1].Text != "Lobe MyGo" || md[1].URL != "https://github.com/lobehub/lobe-mygo" {
		t.Fatalf("unexpected tokens for markdown link: %+v", md)
	}

	// Standalone URL detection
	u, lbl, ok := StandaloneURL("  https://www.youtube.com/watch?v=4QO1Io4IrOE  ")
	if !ok || u != "https://www.youtube.com/watch?v=4QO1Io4IrOE" || lbl != "" {
		t.Fatalf("StandaloneURL bare = (%q, %q, %v)", u, lbl, ok)
	}
	if _, _, ok := StandaloneURL("https://www.youtube.com/watch?v=4QO1Io4IrOE 评论"); ok {
		t.Errorf("inline URL with commentary must not be treated as standalone")
	}

	// Smart labels
	kind, short, dom := SmartURLLabel("https://x.com/jiayuan_jy/status/2132016967615967610")
	if kind != "x" || short != "@jiayuan_jy" || dom != "x.com" {
		t.Errorf("SmartURLLabel X = (%q, %q, %q)", kind, short, dom)
	}
	kind, short, dom = SmartURLLabel("https://www.youtube.com/watch?v=4QO1Io4IrOE")
	if kind != "youtube" || short != "YouTube · 4QO1Io4IrOE" || dom != "youtube.com" {
		t.Errorf("SmartURLLabel YT = (%q, %q, %q)", kind, short, dom)
	}
	kind, short, dom = SmartURLLabel("https://github.com/lobehub/lobe-mygo/tree/main")
	if kind != "github" || short != "lobehub/lobe-mygo" || dom != "github.com" {
		t.Errorf("SmartURLLabel GH = (%q, %q, %q)", kind, short, dom)
	}
}
