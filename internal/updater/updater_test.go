package updater

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/egoist/mygo"
)

func TestIsNewerVersion(t *testing.T) {
	cases := []struct {
		cand, cur string
		want      bool
	}{
		{"0.1.2", "0.1.1", true},
		{"v0.2.0", "v0.1.9", true},
		{"1.0.0", "0.9.9", true},
		{"0.1.1", "0.1.1", false},
		{"0.1.0", "0.1.1", false},
		{"v0.1.1", "0.1.1", false},
	}
	for _, tc := range cases {
		if got := IsNewerVersion(tc.cand, tc.cur); got != tc.want {
			t.Errorf("IsNewerVersion(%q, %q) = %v, want %v", tc.cand, tc.cur, got, tc.want)
		}
	}
}

func TestServiceCheckGitHubFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/youngle316/mora/releases/latest" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"tag_name": "v0.1.2",
			"body": "- Added built-in updater",
			"html_url": "https://github.com/youngle316/mora/releases/tag/v0.1.2",
			"assets": [
				{"name": "mora-0.1.2.dmg", "browser_download_url": "https://github.com/youngle316/mora/releases/download/v0.1.2/mora-0.1.2.dmg"}
			]
		}`))
	}))
	defer srv.Close()

	svc := New("0.1.1")
	svc.apiBase = srv.URL
	svc.nativeCheck = func(ctx context.Context) (*mygo.Update, error) {
		return nil, mygo.ErrUpdatesDisabled
	}

	res, err := svc.Check(context.Background())
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !res.Available || res.Version != "0.1.2" || res.CanAutoInstall {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.DownloadURL != "https://github.com/youngle316/mora/releases/download/v0.1.2/mora-0.1.2.dmg" {
		t.Fatalf("DownloadURL = %q", res.DownloadURL)
	}

	// Up-to-date case
	svcSame := New("0.1.2")
	svcSame.apiBase = srv.URL
	svcSame.nativeCheck = func(ctx context.Context) (*mygo.Update, error) {
		return nil, mygo.ErrUpdatesDisabled
	}
	resSame, err := svcSame.Check(context.Background())
	if err != nil || resSame.Available {
		t.Fatalf("expected up-to-date, got res=%+v err=%v", resSame, err)
	}
}
