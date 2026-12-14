package syncengine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/yanglele/mora/internal/store"
)

const (
	ProviderOff    = "off"
	ProviderWebDAV = "webdav"
	ProviderS3     = "s3"
	ProviderFolder = "folder"

	pairingPrefix = "mora-sync://v1/"
)

// Config holds user-facing cloud sync configuration.
// Non-sensitive fields persist in SQLite app_prefs; Secret and Passphrase are stored
// in the OS credential store (macOS/iOS Keychain) via SecretStore.
type Config struct {
	Provider   string `json:"provider"`             // "off" | "webdav" | "s3" | "folder"
	Endpoint   string `json:"endpoint,omitempty"`   // WebDAV URL, S3 endpoint URL, or local directory path
	Region     string `json:"region,omitempty"`     // S3 region (default "auto")
	Bucket     string `json:"bucket,omitempty"`     // S3 bucket name
	Username   string `json:"username,omitempty"`   // WebDAV username or S3 Access Key ID
	Secret     string `json:"secret,omitempty"`     // WebDAV password or S3 Secret Access Key (Keychain)
	Prefix     string `json:"prefix,omitempty"`     // optional remote folder/key prefix
	Passphrase string `json:"passphrase,omitempty"` // optional E2EE passphrase (Keychain)
}

// SecretStore abstracts OS Keychain storage so tests can swap an in-memory implementation.
type SecretStore interface {
	Get(key string) ([]byte, error)
	Set(key string, val []byte) error
	Delete(key string) error
}

const (
	prefSyncProvider = "sync_provider"
	prefSyncEndpoint = "sync_endpoint"
	prefSyncRegion   = "sync_region"
	prefSyncBucket   = "sync_bucket"
	prefSyncUsername = "sync_username"
	prefSyncPrefix   = "sync_prefix"

	secretKeySyncAuth = "mora-sync-secret"
	secretKeySyncE2EE = "mora-sync-passphrase"
)

// Enabled reports whether cfg has an active sync provider configured.
func (c Config) Enabled() bool {
	return c.Provider != "" && c.Provider != ProviderOff
}

// Normalized returns a cleaned copy of c with defaults applied.
func (c Config) Normalized() Config {
	out := c
	out.Provider = strings.ToLower(strings.TrimSpace(out.Provider))
	if out.Provider == "" {
		out.Provider = ProviderOff
	}
	out.Endpoint = strings.TrimSpace(out.Endpoint)
	out.Region = strings.TrimSpace(out.Region)
	if out.Provider == ProviderS3 && out.Region == "" {
		out.Region = "auto"
	}
	out.Bucket = strings.TrimSpace(out.Bucket)
	out.Username = strings.TrimSpace(out.Username)
	out.Prefix = strings.TrimSpace(out.Prefix)
	return out
}

// LoadConfig reads non-sensitive sync fields from st and credentials from secrets (if non-nil).
func LoadConfig(st *store.Store, secrets SecretStore) Config {
	if st == nil {
		return Config{Provider: ProviderOff}
	}
	cfg := Config{
		Provider: st.GetPref(prefSyncProvider, ProviderOff),
		Endpoint: st.GetPref(prefSyncEndpoint, ""),
		Region:   st.GetPref(prefSyncRegion, "auto"),
		Bucket:   st.GetPref(prefSyncBucket, ""),
		Username: st.GetPref(prefSyncUsername, ""),
		Prefix:   st.GetPref(prefSyncPrefix, ""),
	}
	if secrets != nil {
		if b, err := secrets.Get(secretKeySyncAuth); err == nil {
			cfg.Secret = string(b)
		}
		if b, err := secrets.Get(secretKeySyncE2EE); err == nil {
			cfg.Passphrase = string(b)
		}
	}
	return cfg.Normalized()
}

// SaveConfig persists non-sensitive fields to SQLite app_prefs and secrets to OS Keychain.
func SaveConfig(st *store.Store, secrets SecretStore, cfg Config) error {
	cfg = cfg.Normalized()
	if st != nil {
		pairs := [][2]string{
			{prefSyncProvider, cfg.Provider},
			{prefSyncEndpoint, cfg.Endpoint},
			{prefSyncRegion, cfg.Region},
			{prefSyncBucket, cfg.Bucket},
			{prefSyncUsername, cfg.Username},
			{prefSyncPrefix, cfg.Prefix},
		}
		for _, kv := range pairs {
			if err := st.SetPref(kv[0], kv[1]); err != nil {
				return err
			}
		}
	}
	if secrets != nil {
		if cfg.Secret != "" {
			if err := secrets.Set(secretKeySyncAuth, []byte(cfg.Secret)); err != nil {
				return fmt.Errorf("store sync secret in keychain: %w", err)
			}
		} else {
			_ = secrets.Delete(secretKeySyncAuth)
		}
		if cfg.Passphrase != "" {
			if err := secrets.Set(secretKeySyncE2EE, []byte(cfg.Passphrase)); err != nil {
				return fmt.Errorf("store e2ee passphrase in keychain: %w", err)
			}
		} else {
			_ = secrets.Delete(secretKeySyncE2EE)
		}
	}
	return nil
}

// BuildRemote constructs the RemoteStore described by cfg, wrapping with AES-256-GCM E2EE
// automatically when cfg.Passphrase is non-empty.
func BuildRemote(cfg Config) (RemoteStore, error) {
	cfg = cfg.Normalized()
	var remote RemoteStore
	var err error
	switch cfg.Provider {
	case ProviderOff, "":
		return nil, nil
	case ProviderWebDAV:
		remote, err = NewWebDAVRemote(WebDAVConfig{
			Endpoint: cfg.Endpoint,
			Username: cfg.Username,
			Password: cfg.Secret,
			Prefix:   cfg.Prefix,
		})
	case ProviderS3:
		remote, err = NewS3Remote(S3Config{
			Endpoint:        cfg.Endpoint,
			Region:          cfg.Region,
			Bucket:          cfg.Bucket,
			AccessKeyID:     cfg.Username,
			SecretAccessKey: cfg.Secret,
			Prefix:          cfg.Prefix,
		})
	case ProviderFolder:
		if cfg.Endpoint == "" {
			return nil, errors.New("sync folder path is required")
		}
		remote = NewLocalDirRemote(cfg.Endpoint)
	default:
		return nil, fmt.Errorf("unsupported sync provider %q", cfg.Provider)
	}
	if err != nil {
		return nil, err
	}
	if cfg.Passphrase != "" {
		remote, err = NewEncryptedRemote(remote, cfg.Passphrase)
		if err != nil {
			return nil, err
		}
	}
	return remote, nil
}

// TestConnection verifies credentials, reachability, and E2EE passphrase compatibility
// (if manifest.json already exists on the remote).
func TestConnection(ctx context.Context, cfg Config) error {
	remote, err := BuildRemote(cfg)
	if err != nil {
		return err
	}
	if remote == nil {
		return errors.New("sync is disabled")
	}
	if _, err := remote.List(ctx, ""); err != nil {
		return err
	}
	// If a manifest already exists, attempt to read/decrypt it to verify E2EE passphrase match.
	raw, err := remote.Get(ctx, manifestKey)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("remote manifest is unreadable: %w", err)
	}
	return nil
}

// EncodePairingURI packs cfg into a compact "mora-sync://v1/..." string that can be copied
// on Mac and pasted directly into iOS Settings for one-tap device pairing.
func EncodePairingURI(cfg Config) (string, error) {
	cfg = cfg.Normalized()
	if !cfg.Enabled() {
		return "", errors.New("configure a sync provider before exporting a pairing code")
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	return pairingPrefix + base64.RawURLEncoding.EncodeToString(raw), nil
}

// DecodePairingURI parses a "mora-sync://v1/..." pairing string back into a Config.
func DecodePairingURI(uri string) (Config, error) {
	trimmed := strings.TrimSpace(uri)
	if !strings.HasPrefix(trimmed, pairingPrefix) {
		return Config{}, errors.New("invalid pairing code (must start with mora-sync://v1/)")
	}
	encoded := strings.TrimPrefix(trimmed, pairingPrefix)
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return Config{}, fmt.Errorf("decode pairing code: %w", err)
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse pairing code: %w", err)
	}
	cfg = cfg.Normalized()
	if !cfg.Enabled() {
		return Config{}, errors.New("pairing code contains no enabled sync provider")
	}
	return cfg, nil
}
