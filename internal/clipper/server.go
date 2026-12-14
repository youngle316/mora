package clipper

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/yanglele/mora/internal/store"
)

// DefaultAddr is the loopback address listened on by Mora Desktop for browser clipper requests.
const DefaultAddr = "127.0.0.1:27123"

const maxRequestBodyBytes = 2 << 20 // 2 MiB

// Options configures the local HTTP clipper server.
type Options struct {
	Addr           string
	AppVersion     string
	GetStore       func() *store.Store
	OnClipped      func(res ClipResult, openInMora bool)
	OnOpenPage     func(title string)
	OnFetchURLMeta func(rawURL string)
}

// Server serves local loopback HTTP endpoints for the Mora browser extension.
type Server struct {
	opts     Options
	ln       net.Listener
	httpSrv  *http.Server
	bound    string
	nowFunc  func() time.Time
}

// New creates a configured Server without starting it yet.
func New(opts Options) *Server {
	if opts.Addr == "" {
		if env := strings.TrimSpace(os.Getenv("MORA_CLIPPER_ADDR")); env != "" {
			opts.Addr = env
		} else {
			opts.Addr = DefaultAddr
		}
	}
	s := &Server{
		opts:    opts,
		nowFunc: time.Now,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/health", s.handleHealth)
	mux.HandleFunc("/api/v1/meta", s.handleMeta)
	mux.HandleFunc("/api/v1/clip", s.handleClip)
	mux.HandleFunc("/api/v1/open", s.handleOpen)

	s.httpSrv = &http.Server{
		Handler:           s.originGuard(mux),
		ReadHeaderTimeout: 5 * time.Second,
	}
	return s
}

// Start binds the TCP listener on loopback and begins serving requests in the background.
func (s *Server) Start() error {
	ln, err := net.Listen("tcp", s.opts.Addr)
	if err != nil {
		return err
	}
	s.ln = ln
	s.bound = ln.Addr().String()
	go func() {
		_ = s.httpSrv.Serve(ln)
	}()
	return nil
}

// Addr returns the actual bound address (useful when started with ":0" in tests).
func (s *Server) Addr() string {
	return s.bound
}

// Close gracefully shuts down the local HTTP server.
func (s *Server) Close(ctx context.Context) error {
	if s.httpSrv == nil {
		return nil
	}
	return s.httpSrv.Shutdown(ctx)
}

func isAllowedOrigin(origin string) bool {
	if origin == "" {
		return true
	}
	lo := strings.ToLower(strings.TrimSpace(origin))
	switch {
	case strings.HasPrefix(lo, "chrome-extension://"):
		return true
	case strings.HasPrefix(lo, "moz-extension://"):
		return true
	case strings.HasPrefix(lo, "safari-web-extension://"):
		return true
	case strings.HasPrefix(lo, "http://127.0.0.1"), strings.HasPrefix(lo, "http://localhost"):
		return true
	default:
		return false
	}
}

func (s *Server) originGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if !isAllowedOrigin(origin) {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"ok":    false,
				"error": "origin not allowed",
			})
			return
		}
		if origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"app":     "Mora",
		"version": s.opts.AppVersion,
	})
}

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	st := s.currentStore()
	if st == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "store unavailable"})
		return
	}

	rawURL := strings.TrimSpace(r.URL.Query().Get("url"))
	cleanURL := NormalizeURL(rawURL)

	var existing *ExistingPageInfo
	if cleanURL != "" || rawURL != "" {
		if page, found, err := st.FindPageByAttributeURL(cleanURL, rawURL); err == nil && found {
			info := &ExistingPageInfo{
				PageID:     page.ID,
				Title:      page.Title,
				IsFavorite: page.IsFavorite,
			}
			if attrs, err := st.ListPageAttributes(page.ID); err == nil {
				for _, a := range attrs {
					info.Attributes = append(info.Attributes, AttributeInput{
						Key:   a.Key,
						Type:  a.Type,
						Value: a.Value,
					})
				}
			}
			existing = info
		}
	}

	pages := []string{}
	if list, err := st.ListPages(); err == nil {
		for _, p := range list {
			if p.IsJournal {
				continue
			}
			pages = append(pages, p.Title)
			if len(pages) >= 200 {
				break
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"today":    s.nowFunc().Format("2006-01-02"),
		"pages":    pages,
		"existing": existing,
	})
}

func (s *Server) handleClip(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	st := s.currentStore()
	if st == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "store unavailable"})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	var req ClipRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		status := http.StatusBadRequest
		if errors.As(err, &maxErr) {
			status = http.StatusRequestEntityTooLarge
		}
		writeJSON(w, status, map[string]any{"ok": false, "error": "invalid json payload"})
		return
	}

	res, err := Clip(st, req, s.nowFunc())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	if s.opts.OnClipped != nil {
		s.opts.OnClipped(res, req.OpenInMora)
	}
	if res.URL != "" && s.opts.OnFetchURLMeta != nil {
		s.opts.OnFetchURLMeta(res.URL)
	}

	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleOpen(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var req struct {
		Title string `json:"title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Title) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "title is required"})
		return
	}
	if s.opts.OnOpenPage != nil {
		s.opts.OnOpenPage(strings.TrimSpace(req.Title))
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) currentStore() *store.Store {
	if s.opts.GetStore == nil {
		return nil
	}
	return s.opts.GetStore()
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
