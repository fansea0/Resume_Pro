package agentkey

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"resumepro/backend/internal/logging"
)

var (
	ErrValidation       = errors.New("invalid agent api key input")
	ErrMissingScope     = errors.New("at least one scope is required")
	ErrUnknownScope     = errors.New("unknown agent api key scope")
	ErrInvalidExpiresAt = errors.New("expiresAt must be a future RFC3339 timestamp")
)

type Service struct {
	repo       *Repository
	writeMutex sync.Mutex
	now        func() time.Time
}

func NewService(repo *Repository) *Service {
	return &Service{repo: repo, now: time.Now}
}

var allowedScopes = map[string]struct{}{
	ScopeResumeRead: {}, ScopeResumeWrite: {}, ScopeTargetJobRead: {}, ScopeTargetJobWrite: {},
}

func NormalizeScopes(values []string) ([]string, error) {
	if len(values) == 0 {
		return nil, ErrMissingScope
	}
	seen := map[string]struct{}{}
	result := make([]string, 0, len(values))
	for _, value := range values {
		if _, ok := allowedScopes[value]; !ok {
			return nil, fmt.Errorf("%w: %s", ErrUnknownScope, value)
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	sort.Strings(result)
	return result, nil
}

func (s *Service) Create(ctx context.Context, in CreateKeyInput) (CreatedKey, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 100 {
		return CreatedKey{}, fmt.Errorf("%w: name must be between 1 and 100 characters", ErrValidation)
	}
	scopes, err := NormalizeScopes(in.Scopes)
	if err != nil {
		return CreatedKey{}, err
	}
	if in.ExpiresAt != nil && !in.ExpiresAt.After(s.now()) {
		return CreatedKey{}, ErrInvalidExpiresAt
	}
	for attempt := 0; attempt < 5; attempt++ {
		prefixBytes := make([]byte, 6)
		tokenBytes := make([]byte, 32)
		if _, err := rand.Read(prefixBytes); err != nil {
			return CreatedKey{}, err
		}
		if _, err := rand.Read(tokenBytes); err != nil {
			return CreatedKey{}, err
		}
		prefix := "rpa_" + hex.EncodeToString(prefixBytes)
		secret := prefix + "_" + base64.RawURLEncoding.EncodeToString(tokenBytes)
		item, err := s.repo.Create(ctx, in, prefix, hashSecret(secret), scopes)
		if isUniqueConstraint(err) {
			continue
		}
		if err != nil {
			return CreatedKey{}, err
		}
		return CreatedKey{Key: item, Secret: secret}, nil
	}
	return CreatedKey{}, errors.New("could not allocate a unique agent api key prefix")
}

func (s *Service) List(ctx context.Context, tenantID, userID int64) ([]APIKey, error) {
	return s.repo.List(ctx, tenantID, userID)
}

func (s *Service) ListAudit(ctx context.Context, tenantID int64, limit int) ([]AuditLog, error) {
	return s.repo.ListAudit(ctx, tenantID, limit)
}

func (s *Service) Revoke(ctx context.Context, tenantID, userID, id int64) error {
	return s.repo.Revoke(ctx, tenantID, userID, id, s.now().UTC())
}

func (s *Service) Authenticate(ctx context.Context, secret string) (APIKey, error) {
	prefix, ok := secretPrefix(secret)
	if !ok {
		return APIKey{}, ErrInvalidCredentials
	}
	item, err := s.repo.Authenticate(ctx, prefix)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return APIKey{}, ErrInvalidCredentials
		}
		return APIKey{}, err
	}
	presentedHash := hashSecret(secret)
	if subtle.ConstantTimeCompare([]byte(item.SecretHash), []byte(presentedHash)) != 1 {
		return item, ErrInvalidCredentials
	}
	if item.Status != StatusActive || (item.ExpiresAt != nil && !item.ExpiresAt.After(s.now().UTC())) {
		return item, ErrInvalidCredentials
	}
	if err := s.repo.Touch(ctx, item.ID, s.now().UTC()); err != nil {
		logging.WithError(err).WithFields(logging.Fields{"module": "agent", "api_key_id": item.ID}).Warn("agent: update api key last used time failed")
	}
	return item, nil
}

func (s *Service) HasScope(item APIKey, scope string) bool {
	for _, value := range item.Scopes {
		if value == scope {
			return true
		}
	}
	return false
}

func (s *Service) Audit(ctx context.Context, in AuditInput) {
	if err := s.repo.AddAudit(ctx, in); err != nil {
		logging.WithError(err).WithFields(logging.Fields{
			"module": "agent", "request_id": in.RequestID, "api_key_id": in.APIKeyID, "action": in.Action,
		}).Error("agent: persist audit log failed")
	}
}

type IdempotentResult struct {
	Status int
	Body   string
	Replay bool
}

// RunIdempotent serializes writes in this process and persists the first
// response. The unique database key protects against duplicate execution by
// another process; an unfinished reservation is rejected rather than replayed.
func (s *Service) RunIdempotent(ctx context.Context, item APIKey, key, method, path, requestHash string, run func() (int, string)) (IdempotentResult, error) {
	s.writeMutex.Lock()
	defer s.writeMutex.Unlock()

	now := s.now().UTC()
	existing, err := s.repo.GetIdempotency(ctx, item.ID, key, now)
	logging.WithError(err).WithFields(logging.Fields{
		"module": "agent", "api_key_id": item.ID, "idempotency_found": err == nil, "response_status": existing.ResponseStatus, "response_bytes": len(existing.ResponseBody),
	}).Debug("agent: lookup idempotency record")
	if err == nil {
		return idempotencyResult(existing, requestHash)
	}
	if !errors.Is(err, ErrNotFound) {
		return IdempotentResult{}, err
	}
	recordID, err := s.repo.StartIdempotencyRecord(ctx, item.TenantID, item.ID, key, method, path, requestHash, now)
	if err != nil {
		if !isUniqueConstraint(err) {
			return IdempotentResult{}, err
		}
		existing, err = s.repo.GetIdempotency(ctx, item.ID, key, s.now().UTC())
		if err != nil {
			return IdempotentResult{}, err
		}
		return idempotencyResult(existing, requestHash)
	}
	status, body := run()
	logging.WithFields(logging.Fields{"module": "agent", "response_status": status, "response_bytes": len(body)}).Debug("agent: complete idempotency record")
	if err := s.repo.CompleteIdempotency(context.WithoutCancel(ctx), recordID, status, body); err != nil {
		logging.WithError(err).WithFields(logging.Fields{
			"module": "agent", "api_key_id": item.ID, "idempotency_record_id": recordID, "response_status": status, "response_bytes": len(body),
		}).Error("agent: complete idempotency record failed")
	}
	return IdempotentResult{Status: status, Body: body}, nil
}

func idempotencyResult(record IdempotencyRecord, requestHash string) (IdempotentResult, error) {
	if record.RequestHash != requestHash {
		return IdempotentResult{}, ErrIdempotencyConflict
	}
	if record.ResponseStatus == 0 {
		return IdempotentResult{}, ErrIdempotencyInProgress
	}
	return IdempotentResult{Status: record.ResponseStatus, Body: record.ResponseBody, Replay: true}, nil
}

// StartIdempotency returns the reservation ID so completion does not need a
// second lookup. Kept separate to make the repository contract explicit.
func (r *Repository) StartIdempotencyRecord(ctx context.Context, tenantID, apiKeyID int64, key, method, path, requestHash string, now time.Time) (int64, error) {
	result, err := r.db.ExecContext(ctx, `INSERT INTO agent_idempotency_keys
		(tenant_id, api_key_id, idempotency_key, method, path, request_hash, response_status, response_body, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, 0, '', ?, ?)`, tenantID, apiKeyID, key, method, path, requestHash, now, now.Add(idempotencyTTL))
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func secretPrefix(secret string) (string, bool) {
	if len(secret) < 20 || len(secret) > 256 {
		return "", false
	}
	parts := strings.SplitN(secret, "_", 3)
	if len(parts) != 3 || parts[0] != "rpa" || len(parts[1]) != 12 || parts[2] == "" {
		return "", false
	}
	if _, err := hex.DecodeString(parts[1]); err != nil {
		return "", false
	}
	return parts[0] + "_" + parts[1], true
}
