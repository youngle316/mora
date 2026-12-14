package syncengine

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"
)

// WebDAVConfig configures a WebDAV RemoteStore (compatible with ZSpace NAS, Jianguoyun, Nextcloud, Caddy, etc.).
type WebDAVConfig struct {
	Endpoint string // e.g. "https://dav.example.com/mora"
	Username string
	Password string
	Prefix   string // optional sub-folder inside Endpoint, e.g. "mora-sync"
}

// WebDAVRemote implements RemoteStore over standard HTTP/WebDAV (PROPFIND, MKCOL, GET, PUT, DELETE).
type WebDAVRemote struct {
	baseURL  *url.URL
	username string
	password string
	client   *http.Client
}

// NewWebDAVRemote validates cfg and constructs a WebDAVRemote.
func NewWebDAVRemote(cfg WebDAVConfig) (*WebDAVRemote, error) {
	raw := strings.TrimSpace(cfg.Endpoint)
	if raw == "" {
		return nil, fmt.Errorf("webdav endpoint is required")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid webdav endpoint %q", raw)
	}
	p := strings.TrimRight(u.Path, "/")
	if pref := strings.Trim(strings.TrimSpace(cfg.Prefix), "/"); pref != "" {
		p = p + "/" + pref
	}
	u.Path = p + "/"
	u.RawQuery = ""
	u.Fragment = ""

	return &WebDAVRemote{
		baseURL:  u,
		username: cfg.Username,
		password: cfg.Password,
		client:   &http.Client{Timeout: 30 * time.Second},
	}, nil
}

func (w *WebDAVRemote) objectURL(key string) string {
	clean := strings.TrimLeft(path.Clean("/"+strings.TrimSpace(key)), "/")
	u := *w.baseURL
	if clean == "" || clean == "." {
		return u.String()
	}
	// Preserve slash separators while escaping individual path segments.
	segs := strings.Split(clean, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	u.RawPath = strings.TrimRight(w.baseURL.EscapedPath(), "/") + "/" + strings.Join(segs, "/")
	u.Path = strings.TrimRight(w.baseURL.Path, "/") + "/" + clean
	return u.String()
}

func (w *WebDAVRemote) do(ctx context.Context, method, targetURL string, body []byte, headers map[string]string) (*http.Response, error) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, r)
	if err != nil {
		return nil, err
	}
	if w.username != "" || w.password != "" {
		req.SetBasicAuth(w.username, w.password)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return w.client.Do(req)
}

// EnsureDir creates nested WebDAV collections up to dirKey (empty creates baseURL itself).
func (w *WebDAVRemote) ensureDir(ctx context.Context, dirKey string) error {
	basePath := strings.TrimRight(w.baseURL.Path, "/")
	parts := strings.Split(strings.Trim(dirKey, "/"), "/")
	cur := basePath
	// Always ensure base root first, then each segment.
	paths := []string{cur + "/"}
	for _, seg := range parts {
		if seg == "" || seg == "." {
			continue
		}
		cur = cur + "/" + seg
		paths = append(paths, cur+"/")
	}
	for _, p := range paths {
		u := *w.baseURL
		u.Path = p
		u.RawPath = ""
		resp, err := w.do(ctx, "MKCOL", u.String(), nil, nil)
		if err != nil {
			return err
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		// 201 Created, 405 Method Not Allowed (already exists), 301/409 (exists or parent exists)
		if resp.StatusCode == http.StatusCreated ||
			resp.StatusCode == http.StatusMethodNotAllowed ||
			resp.StatusCode == http.StatusOK ||
			resp.StatusCode == http.StatusNoContent ||
			resp.StatusCode == http.StatusMovedPermanently {
			continue
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return fmt.Errorf("webdav MKCOL %q unauthorized (HTTP %d)", p, resp.StatusCode)
		}
	}
	return nil
}

func (w *WebDAVRemote) Get(ctx context.Context, key string) ([]byte, error) {
	resp, err := w.do(ctx, http.MethodGet, w.objectURL(key), nil, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("webdav GET %q returned HTTP %d: %s", key, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return io.ReadAll(resp.Body)
}

func (w *WebDAVRemote) Put(ctx context.Context, key string, data []byte) error {
	dir := path.Dir(strings.TrimLeft(key, "/"))
	if dir == "." {
		dir = ""
	}
	if err := w.ensureDir(ctx, dir); err != nil {
		return err
	}
	resp, err := w.do(ctx, http.MethodPut, w.objectURL(key), data, map[string]string{
		"Content-Type": "application/octet-stream",
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("webdav PUT %q returned HTTP %d: %s", key, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

func (w *WebDAVRemote) Delete(ctx context.Context, key string) error {
	resp, err := w.do(ctx, http.MethodDelete, w.objectURL(key), nil, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("webdav DELETE %q returned HTTP %d: %s", key, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

// List recursively traverses WebDAV collections under prefix using Depth: 1 PROPFIND
// (widely supported even on servers that disable Depth: infinity).
func (w *WebDAVRemote) List(ctx context.Context, prefix string) ([]RemoteObject, error) {
	normPrefix := strings.TrimLeft(prefix, "/")
	startDir := strings.TrimRight(normPrefix, "/")
	if normPrefix != "" && !strings.HasSuffix(normPrefix, "/") {
		startDir = path.Dir(normPrefix)
		if startDir == "." {
			startDir = ""
		}
	}

	var out []RemoteObject
	visited := map[string]bool{}
	queue := []string{startDir}

	for len(queue) > 0 {
		curDir := queue[0]
		queue = queue[1:]
		if visited[curDir] {
			continue
		}
		visited[curDir] = true

		target := w.objectURL(curDir)
		if !strings.HasSuffix(target, "/") {
			target += "/"
		}
		entries, err := w.propfindDepth1(ctx, target)
		if err != nil {
			if errorsIsNotFound(err) {
				continue
			}
			return nil, err
		}

		for _, e := range entries {
			rel, ok := w.hrefToRelKey(e.Href)
			if !ok {
				continue
			}
			cleanRel := strings.Trim(rel, "/")
			if cleanRel == strings.Trim(curDir, "/") {
				continue // skip self collection entry
			}
			if e.IsDir {
				if !visited[cleanRel] {
					queue = append(queue, cleanRel)
				}
				continue
			}
			if normPrefix == "" || strings.HasPrefix(cleanRel, normPrefix) {
				out = append(out, RemoteObject{
					Key:          cleanRel,
					Size:         e.Size,
					LastModified: e.ModTime,
				})
			}
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

type davEntry struct {
	Href    string
	IsDir   bool
	Size    int64
	ModTime time.Time
}

const propfindBody = `<?xml version="1.0" encoding="utf-8" ?>
<D:propfind xmlns:D="DAV:">
  <D:prop>
    <D:resourcetype/>
    <D:getcontentlength/>
    <D:getlastmodified/>
  </D:prop>
</D:propfind>`

type davMultistatus struct {
	Responses []davResponse `xml:"response"`
}

type davResponse struct {
	Href      string        `xml:"href"`
	Propstats []davPropstat `xml:"propstat"`
}

type davPropstat struct {
	Status string  `xml:"status"`
	Prop   davProp `xml:"prop"`
}

type davProp struct {
	ResourceType struct {
		Collection *struct{} `xml:"collection"`
	} `xml:"resourcetype"`
	ContentLength int64  `xml:"getcontentlength"`
	LastModified  string `xml:"getlastmodified"`
}

func (w *WebDAVRemote) propfindDepth1(ctx context.Context, targetURL string) ([]davEntry, error) {
	resp, err := w.do(ctx, "PROPFIND", targetURL, []byte(propfindBody), map[string]string{
		"Depth":        "1",
		"Content-Type": "application/xml; charset=utf-8",
	})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if resp.StatusCode != http.StatusMultiStatus && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("webdav PROPFIND %q returned HTTP %d: %s", targetURL, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if err != nil {
		return nil, err
	}
	var ms davMultistatus
	if err := xml.Unmarshal(raw, &ms); err != nil {
		return nil, fmt.Errorf("parse webdav PROPFIND XML: %w", err)
	}
	out := make([]davEntry, 0, len(ms.Responses))
	for _, r := range ms.Responses {
		entry := davEntry{Href: strings.TrimSpace(r.Href)}
		for _, ps := range r.Propstats {
			if ps.Status != "" && !strings.Contains(ps.Status, "200") {
				continue
			}
			if ps.Prop.ResourceType.Collection != nil {
				entry.IsDir = true
			}
			if ps.Prop.ContentLength > 0 {
				entry.Size = ps.Prop.ContentLength
			}
			if ps.Prop.LastModified != "" {
				if t, err := http.ParseTime(ps.Prop.LastModified); err == nil {
					entry.ModTime = t
				}
			}
		}
		if strings.HasSuffix(entry.Href, "/") {
			entry.IsDir = true
		}
		out = append(out, entry)
	}
	return out, nil
}

func (w *WebDAVRemote) hrefToRelKey(href string) (string, bool) {
	if href == "" {
		return "", false
	}
	u, err := url.Parse(href)
	if err != nil {
		return "", false
	}
	p := u.Path
	if unesc, err := url.PathUnescape(p); err == nil {
		p = unesc
	}
	base := strings.TrimRight(w.baseURL.Path, "/")
	if !strings.HasPrefix(p, base) {
		return "", false
	}
	rel := strings.TrimPrefix(p, base)
	return strings.TrimLeft(rel, "/"), true
}

func errorsIsNotFound(err error) bool {
	return err == ErrNotFound
}
