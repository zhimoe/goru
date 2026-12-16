package gateway

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"uuid"
)

// ErrObjectTooLarge is returned when an upload exceeds its declared or configured limit.
var ErrObjectTooLarge = errors.New("object exceeds size limit")

// ObjectInfo describes a stored immutable object.
type ObjectInfo struct {
	Key    string `json:"key"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// ObjectStore abstracts object storage for uploads and archived artifacts.
type ObjectStore interface {
	Put(ctx context.Context, key string, r io.Reader, maxBytes int64) (ObjectInfo, error)
	Open(ctx context.Context, key string) (io.ReadCloser, ObjectInfo, error)
	Delete(ctx context.Context, key string) error
}

// LocalObjectStore stores objects as files under a private root directory.
type LocalObjectStore struct {
	root string
}

// NewLocalObjectStore creates the storage directory with owner-only permissions.
func NewLocalObjectStore(dir string) (*LocalObjectStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &LocalObjectStore{root: dir}, nil
}

// Put atomically writes data to key and returns its size and SHA-256.
func (s *LocalObjectStore) Put(ctx context.Context, key string, r io.Reader, maxBytes int64) (ObjectInfo, error) {
	if !validObjectKey(key) {
		return ObjectInfo{}, fmt.Errorf("invalid object key %q", key)
	}
	if maxBytes < 0 {
		return ObjectInfo{}, ErrObjectTooLarge
	}
	if err := os.MkdirAll(filepath.Join(s.root, filepath.Dir(key)), 0o700); err != nil {
		return ObjectInfo{}, err
	}
	tmp, err := os.CreateTemp(filepath.Join(s.root, filepath.Dir(key)), ".upload-*")
	if err != nil {
		return ObjectInfo{}, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return ObjectInfo{}, err
	}
	hash := sha256.New()
	limited := io.LimitReader(r, maxBytes+1)
	written, copyErr := io.Copy(io.MultiWriter(tmp, hash), limited)
	if copyErr == nil && written > maxBytes {
		copyErr = ErrObjectTooLarge
	}
	if copyErr == nil {
		if err := ctx.Err(); err != nil {
			copyErr = err
		}
	}
	syncErr := tmp.Sync()
	closeErr := tmp.Close()
	if err := errors.Join(copyErr, syncErr, closeErr); err != nil {
		return ObjectInfo{}, err
	}
	dest := filepath.Join(s.root, key)
	if err := os.Rename(tmpPath, dest); err != nil {
		return ObjectInfo{}, err
	}
	return ObjectInfo{Key: key, Size: written, SHA256: hex.EncodeToString(hash.Sum(nil))}, nil
}

// Open returns a readable stream and metadata for key.
func (s *LocalObjectStore) Open(_ context.Context, key string) (io.ReadCloser, ObjectInfo, error) {
	if !validObjectKey(key) {
		return nil, ObjectInfo{}, os.ErrNotExist
	}
	root, err := os.OpenRoot(s.root)
	if err != nil {
		return nil, ObjectInfo{}, err
	}
	defer root.Close()
	f, err := root.Open(key)
	if err != nil {
		return nil, ObjectInfo{}, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, ObjectInfo{}, os.ErrNotExist
	}
	return f, ObjectInfo{Key: key, Size: info.Size()}, nil
}

// Delete removes key if present.
func (s *LocalObjectStore) Delete(_ context.Context, key string) error {
	if !validObjectKey(key) {
		return nil
	}
	err := os.Remove(filepath.Join(s.root, key))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func validObjectKey(key string) bool {
	return key != "" && !strings.HasPrefix(key, "/") && filepath.IsLocal(key) && !strings.Contains(key, "\\")
}

type signedToken struct {
	Op          string `json:"op"`
	FileID      string `json:"file_id"`
	WorkspaceID string `json:"workspace_id,omitempty"`
	SessionID   string `json:"session_id,omitempty"`
	ExpiresUnix int64  `json:"exp"`
}

// SignedURLs issues and verifies short-lived capability URLs for object transfer.
type SignedURLs struct {
	secret []byte
	ttl    time.Duration
	now    func() time.Time
}

// NewSignedURLs creates a signer with a random secret when secret is empty.
func NewSignedURLs(secret []byte, ttl time.Duration) (*SignedURLs, error) {
	if len(secret) == 0 {
		secret = make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			return nil, err
		}
	}
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	return &SignedURLs{secret: append([]byte(nil), secret...), ttl: ttl, now: time.Now}, nil
}

// Sign returns an opaque URL-safe token for op and file.
func (u *SignedURLs) Sign(op string, f FileRecord) string {
	payload, _ := json.Marshal(signedToken{
		Op: op, FileID: f.ID, WorkspaceID: f.WorkspaceID, SessionID: f.SessionID,
		ExpiresUnix: u.now().Add(u.ttl).Unix(),
	})
	body := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, u.secret)
	mac.Write([]byte(body))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return body + "." + sig
}

// Verify checks token integrity, expiry, and expected operation.
func (u *SignedURLs) Verify(token, op string) (signedToken, error) {
	body, sig, ok := strings.Cut(token, ".")
	if !ok {
		return signedToken{}, errors.New("malformed token")
	}
	mac := hmac.New(sha256.New, u.secret)
	mac.Write([]byte(body))
	expected := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(sig), []byte(expected)) {
		return signedToken{}, errors.New("invalid signature")
	}
	payload, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return signedToken{}, errors.New("invalid payload")
	}
	var tok signedToken
	if err := json.Unmarshal(payload, &tok); err != nil {
		return signedToken{}, errors.New("invalid payload")
	}
	if tok.Op != op || tok.FileID == "" || u.now().Unix() > tok.ExpiresUnix {
		return signedToken{}, errors.New("expired or wrong token")
	}
	return tok, nil
}

func newID() string { return uuid.New().String() }

func objectKey(workspace Workspace, sessionID, fileID string) string {
	return fmt.Sprintf("tenants/%s/workspaces/%s/sessions/%s/%s", workspace.TenantID, workspace.ID, sessionID, fileID)
}

// WriteTempSpool copies r to a private temporary file while enforcing maxBytes.
func WriteTempSpool(dir string, r io.Reader, maxBytes int64) (string, int64, string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", 0, "", err
	}
	f, err := os.CreateTemp(dir, ".spool-*")
	if err != nil {
		return "", 0, "", err
	}
	path := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(path)
	}
	if err := f.Chmod(0o600); err != nil {
		cleanup()
		return "", 0, "", err
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, hash), io.LimitReader(r, maxBytes+1))
	if err == nil && n > maxBytes {
		err = ErrObjectTooLarge
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err := errors.Join(err, closeErr); err != nil {
		_ = os.Remove(path)
		return "", 0, "", err
	}
	return path, n, hex.EncodeToString(hash.Sum(nil)), nil
}
