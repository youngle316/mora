package syncengine

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"

	"golang.org/x/crypto/argon2"
)

var (
	// ErrWrongPassphrase is returned when an encrypted sync file cannot be decrypted with the configured passphrase.
	ErrWrongPassphrase = errors.New("sync e2ee: decryption failed (wrong passphrase or corrupted object)")
	// ErrUnencryptedRemote is returned when E2EE is enabled locally but a remote file is plaintext.
	ErrUnencryptedRemote = errors.New("sync e2ee: remote object is not encrypted with Mora E2EE")

	e2eeMagic = []byte("MORAENC1")
)

const (
	e2eeSaltLen  = 16
	e2eeNonceLen = 12
	e2eeHeader   = 8 + e2eeSaltLen + e2eeNonceLen
)

// EncryptedRemote wraps any RemoteStore with authenticated AES-256-GCM end-to-end encryption.
// Keys are derived from the user passphrase via Argon2id and cached per salt; each object uses
// a fresh 96-bit random nonce and binds its object key as GCM AAD to prevent object swapping.
type EncryptedRemote struct {
	inner      RemoteStore
	passphrase string
	writeSalt  []byte

	mu       sync.RWMutex
	keyCache map[string][]byte // hex(salt) -> 32-byte AES-256 key
}

// NewEncryptedRemote wraps inner with AES-256-GCM encryption derived from passphrase.
func NewEncryptedRemote(inner RemoteStore, passphrase string) (*EncryptedRemote, error) {
	if inner == nil {
		return nil, errors.New("sync e2ee: inner remote store is required")
	}
	if passphrase == "" {
		return nil, errors.New("sync e2ee: passphrase cannot be empty")
	}
	salt := make([]byte, e2eeSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("generate e2ee salt: %w", err)
	}
	return &EncryptedRemote{
		inner:      inner,
		passphrase: passphrase,
		writeSalt:  salt,
		keyCache:   map[string][]byte{},
	}, nil
}

func (e *EncryptedRemote) deriveKey(salt []byte) []byte {
	sk := hex.EncodeToString(salt)
	e.mu.RLock()
	if k, ok := e.keyCache[sk]; ok {
		e.mu.RUnlock()
		return k
	}
	e.mu.RUnlock()

	// Argon2id parameters tuned for fast responsive mobile/desktop sync while staying memory-hard.
	key := argon2.IDKey([]byte(e.passphrase), salt, 2, 32*1024, 2, 32)
	e.mu.Lock()
	e.keyCache[sk] = key
	e.mu.Unlock()
	return key
}

func (e *EncryptedRemote) List(ctx context.Context, prefix string) ([]RemoteObject, error) {
	return e.inner.List(ctx, prefix)
}

func (e *EncryptedRemote) Delete(ctx context.Context, key string) error {
	return e.inner.Delete(ctx, key)
}

func (e *EncryptedRemote) Put(ctx context.Context, key string, plaintext []byte) error {
	aesKey := e.deriveKey(e.writeSalt)
	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	nonce := make([]byte, e2eeNonceLen)
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	sealed := gcm.Seal(nil, nonce, plaintext, []byte(key))

	out := make([]byte, 0, e2eeHeader+len(sealed))
	out = append(out, e2eeMagic...)
	out = append(out, e.writeSalt...)
	out = append(out, nonce...)
	out = append(out, sealed...)
	return e.inner.Put(ctx, key, out)
}

func (e *EncryptedRemote) Get(ctx context.Context, key string) ([]byte, error) {
	raw, err := e.inner.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	if len(raw) < e2eeHeader || !bytes.Equal(raw[:len(e2eeMagic)], e2eeMagic) {
		return nil, ErrUnencryptedRemote
	}
	salt := raw[len(e2eeMagic) : len(e2eeMagic)+e2eeSaltLen]
	nonce := raw[len(e2eeMagic)+e2eeSaltLen : e2eeHeader]
	ciphertext := raw[e2eeHeader:]

	aesKey := e.deriveKey(salt)
	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, nonce, ciphertext, []byte(key))
	if err != nil {
		return nil, ErrWrongPassphrase
	}
	return plain, nil
}
