// Package agentkey owns API-key authorization, audit, and idempotency records.
package agentkey

import "time"

const (
	ScopeResumeRead     = "resume:read"
	ScopeResumeWrite    = "resume:write"
	ScopeTargetJobRead  = "target_job:read"
	ScopeTargetJobWrite = "target_job:write"

	StatusActive  = "active"
	StatusRevoked = "revoked"

	ResultSuccess  = "success"
	ResultRejected = "rejected"
	ResultFailed   = "failed"

	idempotencyTTL = 24 * time.Hour
)

// APIKey is safe to return to the browser. Secret and SecretHash are deliberately
// excluded from JSON; Create returns the plaintext secret separately exactly once.
type APIKey struct {
	ID         int64      `db:"id" json:"id"`
	TenantID   int64      `db:"tenant_id" json:"-"`
	UserID     int64      `db:"user_id" json:"-"`
	Name       string     `db:"name" json:"name"`
	Prefix     string     `db:"prefix" json:"prefix"`
	SecretHash string     `db:"secret_hash" json:"-"`
	ScopesJSON string     `db:"scopes" json:"-"`
	Scopes     []string   `db:"-" json:"scopes"`
	Status     string     `db:"status" json:"status"`
	ExpiresAt  *time.Time `db:"expires_at" json:"expiresAt"`
	LastUsedAt *time.Time `db:"last_used_at" json:"lastUsedAt"`
	RevokedAt  *time.Time `db:"revoked_at" json:"-"`
	CreatedAt  time.Time  `db:"created_at" json:"createdAt"`
	UpdatedAt  time.Time  `db:"updated_at" json:"-"`
}

type CreateKeyInput struct {
	TenantID  int64
	UserID    int64
	Name      string
	Scopes    []string
	ExpiresAt *time.Time
}

type CreatedKey struct {
	Key    APIKey
	Secret string
}

type AuditLog struct {
	ID           int64          `db:"id" json:"id"`
	TenantID     int64          `db:"tenant_id" json:"-"`
	UserID       int64          `db:"user_id" json:"-"`
	APIKeyID     *int64         `db:"api_key_id" json:"-"`
	Action       string         `db:"action" json:"action"`
	ResourceType string         `db:"resource_type" json:"resourceType"`
	ResourceID   *int64         `db:"resource_id" json:"resourceId"`
	Result       string         `db:"result" json:"result"`
	RequestID    string         `db:"request_id" json:"requestId"`
	Metadata     map[string]any `db:"-" json:"metadata"`
	MetadataJSON string         `db:"metadata" json:"-"`
	CreatedAt    time.Time      `db:"created_at" json:"createdAt"`
}

type AuditInput struct {
	TenantID     int64
	UserID       int64
	APIKeyID     *int64
	Action       string
	ResourceType string
	ResourceID   *int64
	Result       string
	RequestID    string
	Metadata     map[string]any
}

type IdempotencyRecord struct {
	ID             int64     `db:"id"`
	TenantID       int64     `db:"tenant_id"`
	APIKeyID       int64     `db:"api_key_id"`
	IdempotencyKey string    `db:"idempotency_key"`
	Method         string    `db:"method"`
	Path           string    `db:"path"`
	RequestHash    string    `db:"request_hash"`
	ResponseStatus int       `db:"response_status"`
	ResponseBody   string    `db:"response_body"`
	CreatedAt      time.Time `db:"created_at"`
	ExpiresAt      time.Time `db:"expires_at"`
}
