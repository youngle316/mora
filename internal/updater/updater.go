package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

const (
	defaultGitHubRepo  = "youngle316/mora"
	defaultCheckTimeout = 15 * time.Second
)

// Result describes the outcome of checking for a newer Mora release.
type Result struct {
	Available      bool
	Version        string // normalized without leading "v", e.g. "0.1.2"
	Notes          string
	DownloadURL    string // direct .dmg or release page URL for manual fallback
	ReleaseURL     string
	CanAutoInstall bool
	Native         *mygo.Update
}

// Service coordinates checking and installing updates using MyGo's signed
// built-in updater, with a clean GitHub Releases API fallback for dev or
// single-arch local builds.
type Service struct {
	repo           string
	currentVersion string
	apiBase        string
	client         *http.Client
	nativeCheck    func(ctx context.Context) (*mygo.Update, error)
}

// New creates an updater Service targeting youngle316/mora.
func New(currentVersion string) *Service {
	return &Service{
		repo:           defaultGitHubRepo,
		currentVersion: normalizeVersion(currentVersion),
		apiBase:        "https://api.github.com",
		client:         &http.Client{Timeout: defaultCheckTimeout},
		nativeCheck:    mygo.Updater.Check,
	}
}

// Check looks for a newer version. It tries MyGo's native signed updater first;
// when running in dev mode or when the per-arch manifest is unavailable (e.g.
// a local arm64 build against a universal GitHub release), it falls back to the
// GitHub Releases API so the user can still see and download the latest DMG.
func (s *Service) Check(ctx context.Context) (Result, error) {
	if s.nativeCheck != nil {
		up, err := s.nativeCheck(ctx)
		if err == nil {
			if up == nil {
				return Result{Available: false}, nil
			}
			ver := normalizeVersion(up.Version)
			return Result{
				Available:      true,
				Version:        ver,
				Notes:          strings.TrimSpace(up.Notes),
				ReleaseURL:     fmt.Sprintf("https://github.com/%s/releases/tag/v%s", s.repo, ver),
				CanAutoInstall: true,
				Native:         up,
			}, nil
		}
		// Only fall back to GitHub Releases API when native updater is disabled
		// or the platform-specific manifest wasn't published (404).
		if !errors.Is(err, mygo.ErrUpdatesDisabled) && !strings.Contains(err.Error(), "404") {
			// Still try GitHub Releases API as a resilient fallback if native check failed.
			if ghRes, ghErr := s.checkGitHubRelease(ctx); ghErr == nil {
				return ghRes, nil
			}
			return Result{}, err
		}
	}
	return s.checkGitHubRelease(ctx)
}

func (s *Service) checkGitHubRelease(ctx context.Context) (Result, error) {
	endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", strings.TrimRight(s.apiBase, "/"), s.repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Mora-Updater")

	resp, err := s.client.Do(req)
	if err != nil {
		return Result{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Result{}, fmt.Errorf("github releases returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return Result{}, err
	}

	var rel struct {
		TagName string `json:"tag_name"`
		Body    string `json:"body"`
		HTMLURL string `json:"html_url"`
		Assets  []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(body, &rel); err != nil {
		return Result{}, err
	}
	latest := normalizeVersion(rel.TagName)
	if latest == "" || !IsNewerVersion(latest, s.currentVersion) {
		return Result{Available: false, Version: latest, ReleaseURL: rel.HTMLURL}, nil
	}

	dlURL := rel.HTMLURL
	for _, a := range rel.Assets {
		if strings.HasSuffix(strings.ToLower(a.Name), ".dmg") && a.BrowserDownloadURL != "" {
			dlURL = a.BrowserDownloadURL
			break
		}
	}
	return Result{
		Available:      true,
		Version:        latest,
		Notes:          strings.TrimSpace(rel.Body),
		DownloadURL:    dlURL,
		ReleaseURL:     rel.HTMLURL,
		CanAutoInstall: false,
	}, nil
}

// NormalizeVersion strips a leading "v" and whitespace from a version string.
func normalizeVersion(v string) string {
	return strings.TrimPrefix(strings.TrimSpace(v), "v")
}

// IsNewerVersion reports whether candidate is strictly greater than current
// using dot-separated numeric semver comparison (e.g. "0.1.2" > "0.1.1").
func IsNewerVersion(candidate, current string) bool {
	cParts := parseSemver(candidate)
	curParts := parseSemver(current)
	for i := 0; i < 3; i++ {
		if cParts[i] != curParts[i] {
			return cParts[i] > curParts[i]
		}
	}
	return false
}

func parseSemver(v string) [3]int {
	v = normalizeVersion(v)
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	var out [3]int
	for i := 0; i < len(parts) && i < 3; i++ {
		n, _ := strconv.Atoi(parts[i])
		out[i] = n
	}
	return out
}
