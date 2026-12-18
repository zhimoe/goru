// Package gateway implements the independent multi-tenant web platform control plane.
// It owns users, tenants, RBAC, workspace ownership, quotas, object storage, and
// proxies authorized requests to isolated per-workspace mote serve workers.
package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"time"
)

// Role is a tenant/workspace membership role, ordered from least to most privileged.
type Role string

const (
	RoleViewer Role = "viewer"
	RoleMember Role = "member"
	RoleAdmin  Role = "admin"
	RoleOwner  Role = "owner"
)

// Rank returns a comparable privilege rank.
func (r Role) Rank() int {
	switch r {
	case RoleOwner:
		return 4
	case RoleAdmin:
		return 3
	case RoleMember:
		return 2
	case RoleViewer:
		return 1
	default:
		return 0
	}
}

// Valid reports whether r is a known role.
func (r Role) Valid() bool { return r.Rank() > 0 }

// Quotas bounds one workspace's resource usage. Zero uses the default.
type Quotas struct {
	MaxSessions     int   `json:"max_sessions,omitempty"`
	MaxStorageBytes int64 `json:"max_storage_bytes,omitempty"`
	MaxDailyPrompts int   `json:"max_daily_prompts,omitempty"`
	MaxUploadBytes  int64 `json:"max_upload_bytes,omitempty"`
}

// WithDefaults fills zero values and validates bounds.
func (q Quotas) WithDefaults() (Quotas, error) {
	if q.MaxSessions == 0 {
		q.MaxSessions = 50
	}
	if q.MaxStorageBytes == 0 {
		q.MaxStorageBytes = 512 << 20
	}
	if q.MaxDailyPrompts == 0 {
		q.MaxDailyPrompts = 500
	}
	if q.MaxUploadBytes == 0 {
		q.MaxUploadBytes = 50 << 20
	}
	if q.MaxSessions < 0 || q.MaxStorageBytes < 0 || q.MaxDailyPrompts < 0 || q.MaxUploadBytes < 0 {
		return Quotas{}, errors.New("quotas must be nonnegative")
	}
	if q.MaxUploadBytes > 1<<30 || q.MaxStorageBytes > 1<<40 {
		return Quotas{}, errors.New("quota exceeds supported bounds")
	}
	return q, nil
}

// User is a platform account.
type User struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Name      string    `json:"name,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// Tenant groups users and workspaces.
type Tenant struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

// Membership binds a user to a tenant with a role.
type Membership struct {
	UserID     string `json:"user_id"`
	TenantID   string `json:"tenant_id"`
	Role       Role   `json:"role"`
	Email      string `json:"email,omitempty"`
	Name       string `json:"name,omitempty"`
	TenantName string `json:"tenant_name,omitempty"`
}

// Workspace is a scheduled per-tenant execution unit backed by one mote serve worker.
type Workspace struct {
	ID          string    `json:"id"`
	TenantID    string    `json:"-"`
	Name        string    `json:"name"`
	WorkerURL   string    `json:"-"`
	WorkerToken string    `json:"-"`
	ContainerID string    `json:"-"`
	Volume      string    `json:"-"`
	Status      string    `json:"status"`
	Quotas      Quotas    `json:"quotas"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// WorkspaceView is the API-safe representation without worker credentials.
type WorkspaceView struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	Quotas    Quotas    `json:"quotas"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// View strips internal worker connection details.
func (w Workspace) View() WorkspaceView {
	return WorkspaceView{ID: w.ID, TenantID: w.TenantID, Name: w.Name, Status: w.Status, Quotas: w.Quotas, CreatedAt: w.CreatedAt, UpdatedAt: w.UpdatedAt}
}

// SessionRecord records which user owns a worker session.
type SessionRecord struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspace_id"`
	UserID      string    `json:"user_id,omitempty"`
	Title       string    `json:"title,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type FileStatus string

const (
	FilePending   FileStatus = "pending"
	FileUploading FileStatus = "uploading"
	FileStored    FileStatus = "stored"
	FileComplete  FileStatus = "complete"
)

func (s FileStatus) readable() bool { return s == FileStored || s == FileComplete }

// FileRecord mirrors a worker upload or artifact into gateway object storage.
type FileRecord struct {
	ID               string     `json:"id"`
	WorkspaceID      string     `json:"workspace_id"`
	SessionID        string     `json:"session_id"`
	UserID           string     `json:"user_id,omitempty"`
	Name             string     `json:"name"`
	Kind             string     `json:"kind"`
	Size             int64      `json:"size"`
	SHA256           string     `json:"sha256"`
	Path             string     `json:"path,omitempty"`
	Status           FileStatus `json:"status,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	ObjectKey        string     `json:"-"`
	WorkerArtifactID string     `json:"-"`
}

// Interaction records a pending approval or ask observed through the gateway
// so only its owning user can answer it.
type Interaction struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspace_id"`
	SessionID   string    `json:"session_id"`
	UserID      string    `json:"user_id"`
	Kind        string    `json:"kind"`
	CreatedAt   time.Time `json:"created_at"`
}

// Usage reports live workspace accounting.
type Usage struct {
	WorkspaceID  string `json:"workspace_id"`
	Sessions     int    `json:"sessions"`
	StorageBytes int64  `json:"storage_bytes"`
	DailyPrompts int    `json:"daily_prompts"`
	Day          string `json:"day"`
	Quotas       Quotas `json:"quotas"`
}

// APIError is a client-visible error with an HTTP status and stable code.
type APIError struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"error"`
}

func (e *APIError) Error() string { return e.Message }

func apiErr(status int, code, message string) *APIError {
	return &APIError{Status: status, Code: code, Message: message}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	body, err := marshalJSON(v)
	if err != nil {
		http.Error(w, `{"code":"encode_error","error":"response encoding failed"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"code": code, "error": message})
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
