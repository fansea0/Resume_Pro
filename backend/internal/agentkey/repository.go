package agentkey

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

var (
	ErrNotFound              = errors.New("agent api key not found")
	ErrInvalidCredentials    = errors.New("invalid agent api key")
	ErrIdempotencyConflict   = errors.New("idempotency key was already used for a different request")
	ErrIdempotencyInProgress = errors.New("idempotency request is already in progress")
)

type Repository struct{ db *sqlx.DB }

func NewRepository(db *sqlx.DB) *Repository { return &Repository{db: db} }

func (r *Repository) Create(ctx context.Context, in CreateKeyInput, prefix, secretHash string, scopes []string) (APIKey, error) {
	encodedScopes, err := json.Marshal(scopes)
	if err != nil {
		return APIKey{}, err
	}
	now := time.Now().UTC()
	result, err := r.db.ExecContext(ctx, `
		INSERT INTO agent_api_keys
			(tenant_id, user_id, name, prefix, secret_hash, scopes, status, expires_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, 'active', ?, ?, ?)`,
		in.TenantID, in.UserID, strings.TrimSpace(in.Name), prefix, secretHash, string(encodedScopes), in.ExpiresAt, now, now)
	if err != nil {
		return APIKey{}, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return APIKey{}, err
	}
	item, err := r.Get(ctx, in.TenantID, in.UserID, id)
	if err != nil {
		return APIKey{}, err
	}
	return item, nil
}

func (r *Repository) Get(ctx context.Context, tenantID, userID, id int64) (APIKey, error) {
	return r.get(ctx, `SELECT id, tenant_id, user_id, name, prefix, secret_hash, scopes, status, expires_at, last_used_at, revoked_at, created_at, updated_at
		FROM agent_api_keys WHERE id = ? AND tenant_id = ? AND user_id = ?`, id, tenantID, userID)
}

func (r *Repository) get(ctx context.Context, query string, args ...any) (APIKey, error) {
	var item APIKey
	err := r.db.GetContext(ctx, &item, query, args...)
	if errors.Is(err, sql.ErrNoRows) {
		return APIKey{}, ErrNotFound
	}
	if err != nil {
		return APIKey{}, err
	}
	if err := json.Unmarshal([]byte(item.ScopesJSON), &item.Scopes); err != nil {
		return APIKey{}, err
	}
	item.ScopesJSON = ""
	now := time.Now().UTC()
	if item.Status == StatusActive && item.ExpiresAt != nil && !item.ExpiresAt.After(now) {
		item.Status = "expired"
	}
	return item, nil
}

func (r *Repository) List(ctx context.Context, tenantID, userID int64) ([]APIKey, error) {
	items := []APIKey{}
	err := r.db.SelectContext(ctx, &items, `SELECT id, tenant_id, user_id, name, prefix, secret_hash, scopes, status, expires_at, last_used_at, revoked_at, created_at, updated_at
		FROM agent_api_keys WHERE tenant_id = ? AND user_id = ? ORDER BY created_at DESC, id DESC`, tenantID, userID)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	for index := range items {
		if err := json.Unmarshal([]byte(items[index].ScopesJSON), &items[index].Scopes); err != nil {
			return nil, err
		}
		items[index].ScopesJSON = ""
		items[index].SecretHash = ""
		if items[index].Status == StatusActive && items[index].ExpiresAt != nil && !items[index].ExpiresAt.After(now) {
			items[index].Status = "expired"
		}
	}
	return items, nil
}

func (r *Repository) Revoke(ctx context.Context, tenantID, userID, id int64, now time.Time) error {
	result, err := r.db.ExecContext(ctx, `UPDATE agent_api_keys SET status = 'revoked', revoked_at = COALESCE(revoked_at, ?), updated_at = ? WHERE id = ? AND tenant_id = ? AND user_id = ?`, now, now, id, tenantID, userID)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repository) Authenticate(ctx context.Context, prefix string) (APIKey, error) {
	return r.get(ctx, `SELECT id, tenant_id, user_id, name, prefix, secret_hash, scopes, status, expires_at, last_used_at, revoked_at, created_at, updated_at
		FROM agent_api_keys WHERE prefix = ?`, prefix)
}

func (r *Repository) Touch(ctx context.Context, id int64, now time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE agent_api_keys SET last_used_at = ?, updated_at = ? WHERE id = ?`, now, now, id)
	return err
}

func (r *Repository) AddAudit(ctx context.Context, in AuditInput) error {
	metadata := in.Metadata
	if metadata == nil {
		metadata = map[string]any{}
	}
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO agent_audit_logs
		(tenant_id, user_id, api_key_id, action, resource_type, resource_id, result, request_id, metadata, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.TenantID, in.UserID, in.APIKeyID, in.Action, in.ResourceType, in.ResourceID, in.Result, in.RequestID, string(encoded), time.Now().UTC())
	return err
}

func (r *Repository) ListAudit(ctx context.Context, tenantID int64, limit int) ([]AuditLog, error) {
	items := []AuditLog{}
	err := r.db.SelectContext(ctx, &items, `SELECT id, tenant_id, user_id, api_key_id, action, resource_type, resource_id, result, request_id, metadata, created_at
		FROM agent_audit_logs WHERE tenant_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`, tenantID, limit)
	if err != nil {
		return nil, err
	}
	for index := range items {
		if err := json.Unmarshal([]byte(items[index].MetadataJSON), &items[index].Metadata); err != nil {
			return nil, err
		}
		items[index].MetadataJSON = ""
	}
	return items, nil
}

func (r *Repository) GetIdempotency(ctx context.Context, apiKeyID int64, key string, now time.Time) (IdempotencyRecord, error) {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM agent_idempotency_keys WHERE expires_at <= ?`, now); err != nil {
		return IdempotencyRecord{}, err
	}
	var record IdempotencyRecord
	err := r.db.GetContext(ctx, &record, `SELECT id, tenant_id, api_key_id, idempotency_key, method, path, request_hash, response_status, response_body, created_at, expires_at
		FROM agent_idempotency_keys WHERE api_key_id = ? AND idempotency_key = ?`, apiKeyID, key)
	if errors.Is(err, sql.ErrNoRows) {
		return IdempotencyRecord{}, ErrNotFound
	}
	return record, err
}

func (r *Repository) CompleteIdempotency(ctx context.Context, id int64, status int, body string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE agent_idempotency_keys SET response_status = ?, response_body = ? WHERE id = ?`, status, body, id)
	return err
}

func isUniqueConstraint(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "unique constraint")
}
