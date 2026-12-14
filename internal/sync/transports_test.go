package syncengine

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/yanglele/mora/internal/store"
)

type memSecretStore struct {
	mu   sync.Mutex
	data map[string][]byte
}

func newMemSecretStore() *memSecretStore {
	return &memSecretStore{data: map[string][]byte{}}
}

func (m *memSecretStore) Get(k string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.data[k]
	if !ok {
		return nil, errors.New("not found")
	}
	return append([]byte(nil), v...), nil
}

func (m *memSecretStore) Set(k string, v []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[k] = append([]byte(nil), v...)
	return nil
}

func (m *memSecretStore) Delete(k string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, k)
	return nil
}

// newMockWebDAVServer creates a standards-compliant WebDAV test server with Basic Auth.
func newMockWebDAVServer(t *testing.T, wantUser, wantPass string) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	dirs := map[string]bool{"/": true, "/dav": true}
	files := map[string][]byte{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != wantUser || p != wantPass {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		clean := path.Clean(r.URL.Path)
		mu.Lock()
		defer mu.Unlock()

		switch r.Method {
		case "MKCOL":
			if dirs[clean] {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			dirs[clean] = true
			w.WriteHeader(http.StatusCreated)
		case http.MethodPut:
			raw, _ := io.ReadAll(r.Body)
			files[clean] = raw
			// Ensure parent dirs exist in mock map
			for d := path.Dir(clean); d != "/" && d != "."; d = path.Dir(d) {
				dirs[d] = true
			}
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet:
			data, ok := files[clean]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		case http.MethodDelete:
			delete(files, clean)
			w.WriteHeader(http.StatusNoContent)
		case "PROPFIND":
			if !dirs[clean] {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			var b strings.Builder
			b.WriteString(`<?xml version="1.0" encoding="utf-8"?><D:multistatus xmlns:D="DAV:">`)
			b.WriteString(fmt.Sprintf(`<D:response><D:href>%s/</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`, clean))
			for d := range dirs {
				if d != clean && path.Dir(d) == clean {
					b.WriteString(fmt.Sprintf(`<D:response><D:href>%s/</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`, d))
				}
			}
			for f, data := range files {
				if path.Dir(f) == clean {
					b.WriteString(fmt.Sprintf(`<D:response><D:href>%s</D:href><D:propstat><D:prop><D:resourcetype/><D:getcontentlength>%d</D:getcontentlength></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`, f, len(data)))
				}
			}
			b.WriteString(`</D:multistatus>`)
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(b.String()))
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestWebDAVRemoteAndSyncEndToEnd(t *testing.T) {
	ctx := context.Background()
	srv := newMockWebDAVServer(t, "nasuser", "naspass")

	cfg := Config{
		Provider: ProviderWebDAV,
		Endpoint: srv.URL + "/dav",
		Username: "nasuser",
		Secret:   "naspass",
		Prefix:   "mora-sync",
	}
	if err := TestConnection(ctx, cfg); err != nil {
		t.Fatalf("WebDAV TestConnection failed: %v", err)
	}

	rMac, err := BuildRemote(cfg)
	if err != nil {
		t.Fatalf("BuildRemote mac: %v", err)
	}
	rIOS, err := BuildRemote(cfg)
	if err != nil {
		t.Fatalf("BuildRemote ios: %v", err)
	}

	mac := openTestDevice(t, "webdav-mac")
	iphone := openTestDevice(t, "webdav-ios")

	p, _ := mac.CreatePage("NAS WebDAV Note")
	_, _ = mac.InsertBlock(store.Block{PageID: p.ID, SortKey: "V", Content: "Synced through WebDAV!"})

	if _, err := New(mac, rMac, Options{}).SyncOnce(ctx); err != nil {
		t.Fatalf("mac WebDAV sync: %v", err)
	}
	if _, err := New(iphone, rIOS, Options{}).SyncOnce(ctx); err != nil {
		t.Fatalf("ios WebDAV sync: %v", err)
	}

	blks, err := iphone.ListBlocksByPage(p.ID)
	if err != nil || len(blks) != 1 || blks[0].Content != "Synced through WebDAV!" {
		t.Fatalf("iphone WebDAV blocks = %+v, err=%v", blks, err)
	}
}

// newMockS3Server simulates an S3 / Cloudflare R2 path-style endpoint with SigV4 header checks
// and 2-item pagination to exercise ListObjectsV2 continuation tokens.
func newMockS3Server(t *testing.T, bucket, wantAK string) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	objs := map[string][]byte{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential="+wantAK+"/") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Header.Get("x-amz-date") == "" || r.Header.Get("x-amz-content-sha256") == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		trimmed := strings.TrimPrefix(r.URL.Path, "/"+bucket)
		key := strings.TrimLeft(trimmed, "/")

		mu.Lock()
		defer mu.Unlock()

		if r.Method == http.MethodGet && r.URL.Query().Get("list-type") == "2" {
			prefix := r.URL.Query().Get("prefix")
			token := r.URL.Query().Get("continuation-token")
			var keys []string
			for k := range objs {
				if strings.HasPrefix(k, prefix) {
					keys = append(keys, k)
				}
			}
			sort.Strings(keys)
			start := 0
			if token != "" {
				for i, k := range keys {
					if k == token {
						start = i
						break
					}
				}
			}
			const pageSize = 2
			end := start + pageSize
			truncated := false
			nextTok := ""
			if end < len(keys) {
				truncated = true
				nextTok = keys[end]
			} else {
				end = len(keys)
			}
			type item struct {
				Key  string `xml:"Key"`
				Size int64  `xml:"Size"`
			}
			type respXML struct {
				XMLName               xml.Name `xml:"ListBucketResult"`
				IsTruncated           bool     `xml:"IsTruncated"`
				NextContinuationToken string   `xml:"NextContinuationToken,omitempty"`
				Contents              []item   `xml:"Contents"`
			}
			out := respXML{IsTruncated: truncated, NextContinuationToken: nextTok}
			for _, k := range keys[start:end] {
				out.Contents = append(out.Contents, item{Key: k, Size: int64(len(objs[k]))})
			}
			raw, _ := xml.Marshal(out)
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(raw)
			return
		}

		switch r.Method {
		case http.MethodPut:
			raw, _ := io.ReadAll(r.Body)
			objs[key] = raw
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			data, ok := objs[key]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		case http.MethodDelete:
			delete(objs, key)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestS3RemoteSigV4AndSyncEndToEnd(t *testing.T) {
	ctx := context.Background()
	srv := newMockS3Server(t, "mora-bucket", "AKIAEXAMPLE")

	cfg := Config{
		Provider: ProviderS3,
		Endpoint: srv.URL,
		Region:   "auto",
		Bucket:   "mora-bucket",
		Username: "AKIAEXAMPLE",
		Secret:   "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		Prefix:   "notes",
	}
	if err := TestConnection(ctx, cfg); err != nil {
		t.Fatalf("S3 TestConnection failed: %v", err)
	}

	rMac, err := BuildRemote(cfg)
	if err != nil {
		t.Fatalf("BuildRemote mac: %v", err)
	}
	rIOS, err := BuildRemote(cfg)
	if err != nil {
		t.Fatalf("BuildRemote ios: %v", err)
	}

	mac := openTestDevice(t, "s3-mac")
	iphone := openTestDevice(t, "s3-ios")
	macEng := New(mac, rMac, Options{})
	iosEng := New(iphone, rIOS, Options{})

	p, _ := mac.CreatePage("Cloudflare R2 Note")
	_, _ = mac.InsertBlock(store.Block{PageID: p.ID, SortKey: "V", Content: "Batch 1 via S3 SigV4"})
	if _, err := macEng.SyncOnce(ctx); err != nil {
		t.Fatalf("mac S3 sync 1: %v", err)
	}
	// Create 3 more separate op batches to force ListObjectsV2 pagination (pageSize=2).
	for i := 0; i < 3; i++ {
		_, _ = mac.InsertBlock(store.Block{PageID: p.ID, SortKey: store.KeyBetween("V", ""), Content: fmt.Sprintf("Extra %d", i)})
		if _, err := macEng.SyncOnce(ctx); err != nil {
			t.Fatalf("mac S3 sync %d: %v", i+2, err)
		}
	}

	if _, err := iosEng.SyncOnce(ctx); err != nil {
		t.Fatalf("ios S3 sync: %v", err)
	}
	blks, err := iphone.ListBlocksByPage(p.ID)
	if err != nil || len(blks) != 4 {
		t.Fatalf("iphone S3 blocks count = %d (want 4), err=%v", len(blks), err)
	}
}

func TestE2EEEncryptedSyncAndWrongPassphrase(t *testing.T) {
	ctx := context.Background()
	rawRemote := NewMemoryRemote()

	encMac, err := NewEncryptedRemote(rawRemote, "correct-horse-battery-staple")
	if err != nil {
		t.Fatalf("NewEncryptedRemote mac: %v", err)
	}
	encIOS, err := NewEncryptedRemote(rawRemote, "correct-horse-battery-staple")
	if err != nil {
		t.Fatalf("NewEncryptedRemote ios: %v", err)
	}
	encWrong, err := NewEncryptedRemote(rawRemote, "wrong-passphrase")
	if err != nil {
		t.Fatalf("NewEncryptedRemote wrong: %v", err)
	}

	mac := openTestDevice(t, "e2ee-mac")
	iphone := openTestDevice(t, "e2ee-ios")
	p, _ := mac.CreatePage("Top Secret Diary")
	_, _ = mac.InsertBlock(store.Block{PageID: p.ID, SortKey: "V", Content: "SUPER_SECRET_PLAINTEXT_TOKEN"})

	if _, err := New(mac, encMac, Options{}).SyncOnce(ctx); err != nil {
		t.Fatalf("encrypted mac sync: %v", err)
	}

	// Verify raw objects on remote are encrypted (MORAENC1 magic + zero plaintext leakage).
	objs, _ := rawRemote.List(ctx, "")
	if len(objs) == 0 {
		t.Fatalf("expected encrypted objects in remote")
	}
	for _, o := range objs {
		raw, err := rawRemote.Get(ctx, o.Key)
		if err != nil {
			t.Fatalf("rawRemote.Get(%q): %v", o.Key, err)
		}
		if !bytes.HasPrefix(raw, e2eeMagic) {
			t.Fatalf("remote object %q missing MORAENC1 magic prefix", o.Key)
		}
		if bytes.Contains(raw, []byte("SUPER_SECRET_PLAINTEXT_TOKEN")) || bytes.Contains(raw, []byte("Top Secret Diary")) {
			t.Fatalf("remote object %q leaked plaintext!", o.Key)
		}
	}

	// Correct passphrase syncs seamlessly to iPhone.
	if _, err := New(iphone, encIOS, Options{}).SyncOnce(ctx); err != nil {
		t.Fatalf("encrypted ios sync: %v", err)
	}
	blks, err := iphone.ListBlocksByPage(p.ID)
	if err != nil || len(blks) != 1 || blks[0].Content != "SUPER_SECRET_PLAINTEXT_TOKEN" {
		t.Fatalf("iphone decrypted blocks = %+v, err=%v", blks, err)
	}

	// Wrong passphrase fails with ErrWrongPassphrase.
	if _, err := encWrong.Get(ctx, manifestKey); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("expected ErrWrongPassphrase, got %v", err)
	}

	// Tampering / object key swap fails GCM AAD authentication.
	rawManifest, _ := rawRemote.Get(ctx, manifestKey)
	_ = rawRemote.Put(ctx, "swapped-key.json", rawManifest)
	if _, err := encIOS.Get(ctx, "swapped-key.json"); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("expected GCM AAD failure on swapped key, got %v", err)
	}
}

func TestConfigKeychainAndPairingRoundTrip(t *testing.T) {
	st := openTestDevice(t, "cfg-test")
	secrets := newMemSecretStore()

	orig := Config{
		Provider:   ProviderS3,
		Endpoint:   "https://abc.r2.cloudflarestorage.com",
		Region:     "auto",
		Bucket:     "mora",
		Username:   "ak-123",
		Secret:     "sk-super-secret",
		Prefix:     "sync",
		Passphrase: "my-e2ee-password",
	}

	if err := SaveConfig(st, secrets, orig); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	// Secrets must NOT be written into SQLite app_prefs.
	if st.GetPref("sync_secret", "") != "" || st.GetPref("sync_passphrase", "") != "" {
		t.Fatalf("secrets must never be stored in SQLite app_prefs")
	}

	loaded := LoadConfig(st, secrets)
	if loaded != orig {
		t.Fatalf("LoadConfig = %+v, want %+v", loaded, orig)
	}

	uri, err := EncodePairingURI(orig)
	if err != nil {
		t.Fatalf("EncodePairingURI: %v", err)
	}
	if !strings.HasPrefix(uri, pairingPrefix) {
		t.Fatalf("unexpected pairing URI prefix: %q", uri)
	}
	decoded, err := DecodePairingURI(uri)
	if err != nil {
		t.Fatalf("DecodePairingURI: %v", err)
	}
	if decoded != orig {
		t.Fatalf("DecodePairingURI = %+v, want %+v", decoded, orig)
	}
}

func TestManagerLifecycleAndSyncNow(t *testing.T) {
	ctx := context.Background()
	syncDir := t.TempDir()

	mac := openTestDevice(t, "mgr-mac")
	iphone := openTestDevice(t, "mgr-ios")
	secMac := newMemSecretStore()
	secIOS := newMemSecretStore()

	mgrMac := NewManager(mac, secMac)
	mgrIOS := NewManager(iphone, secIOS)

	var appliedCount int
	mgrIOS.OnRemoteApplied = func(r SyncReport) {
		appliedCount += r.AppliedOps
	}

	cfg := Config{
		Provider:   ProviderFolder,
		Endpoint:   syncDir,
		Passphrase: "manager-e2ee-pass",
	}
	if err := mgrMac.SaveAndConfigure(cfg); err != nil {
		t.Fatalf("mgrMac SaveAndConfigure: %v", err)
	}
	if err := mgrIOS.SaveAndConfigure(cfg); err != nil {
		t.Fatalf("mgrIOS SaveAndConfigure: %v", err)
	}

	p, _ := mac.CreatePage("Manager Synced Page")
	_, _ = mac.InsertBlock(store.Block{PageID: p.ID, SortKey: "V", Content: "Hello via Manager"})

	if _, err := mgrMac.SyncNow(ctx); err != nil {
		t.Fatalf("mgrMac SyncNow: %v", err)
	}
	if _, err := mgrIOS.SyncNow(ctx); err != nil {
		t.Fatalf("mgrIOS SyncNow: %v", err)
	}

	if appliedCount == 0 {
		t.Fatalf("expected mgrIOS.OnRemoteApplied to fire with applied ops > 0")
	}
	if st := mgrIOS.Status(); !st.Enabled || st.LastSyncedAt.IsZero() || st.LastError != "" {
		t.Fatalf("unexpected mgrIOS status: %+v", st)
	}
	blks, err := iphone.ListBlocksByPage(p.ID)
	if err != nil || len(blks) != 1 || blks[0].Content != "Hello via Manager" {
		t.Fatalf("iphone blocks = %+v, err=%v", blks, err)
	}
}
