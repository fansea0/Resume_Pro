package mail

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"

	"resumepro/backend/internal/store"
)

// Repository 定义邮件业务的数据访问边界。
type Repository interface {
	ListTemplates(ctx context.Context, tenantID int64) ([]Template, error)
	UpsertTemplate(ctx context.Context, tenantID int64, in Template) (*Template, error)
	DeleteTemplate(ctx context.Context, tenantID, id int64) error
	GetSettings(ctx context.Context, tenantID int64) (*DeliverySettings, error)
	DeleteSettings(ctx context.Context, tenantID int64) error
	UpsertSettings(ctx context.Context, tenantID int64, in DeliverySettings) (*DeliverySettings, error)
	MarkEmailVerified(ctx context.Context, tenantID int64, email string, now time.Time) error
	CheckVerificationCooldown(ctx context.Context, tenantID int64, now time.Time) error
	CreateChallenge(ctx context.Context, tenantID int64, in VerificationChallenge) (*VerificationChallenge, error)
	GetChallenge(ctx context.Context, tenantID, id int64) (*VerificationChallenge, error)
	DeleteChallenge(ctx context.Context, tenantID, id int64) error
	GetActiveChallenge(ctx context.Context, tenantID int64, email string, now time.Time) (*VerificationChallenge, error)
	IncrementChallengeAttempts(ctx context.Context, tenantID, id int64, now time.Time) error
	ConsumeChallenge(ctx context.Context, tenantID, id int64, now time.Time) error
	ConfirmVerification(ctx context.Context, tenantID int64, challenge VerificationChallenge, now time.Time) (*DeliverySettings, error)
	CreateDelivery(ctx context.Context, tenantID int64, in Delivery) (*Delivery, error)
	GetDelivery(ctx context.Context, tenantID, id int64) (*Delivery, error)
	DeleteDelivery(ctx context.Context, tenantID, id int64) error
	GetDeliveryByIdempotencyKey(ctx context.Context, tenantID int64, key string) (*Delivery, error)
	ListDeliveries(ctx context.Context, tenantID int64) ([]Delivery, error)
	MarkDeliverySent(ctx context.Context, tenantID, id int64, providerMessageID string) error
	MarkDeliveryFailed(ctx context.Context, tenantID, id int64, errorMessage string) error
}

type SQLRepository struct{ db *sqlx.DB }

func NewRepository(db *sqlx.DB) *SQLRepository { return &SQLRepository{db: db} }

var _ Repository = (*SQLRepository)(nil)

const settingsColumns = `id, tenant_id, sender_email, sender_verified_at, default_subject, default_intro, default_signature, created_at, updated_at, deleted_at`
const challengeColumns = `id, tenant_id, email, code_hash, attempt_count, last_sent_at, expires_at, consumed_at, created_at, updated_at`
const deliveryColumns = `id, tenant_id, resume_id, recipient_email, sender_email, subject, attachment_name, status, idempotency_key, request_hash, provider_message_id, error_message, sent_at, failed_at, created_at, updated_at`

func (r *SQLRepository) GetSettings(ctx context.Context, tenantID int64) (*DeliverySettings, error) {
	var settings DeliverySettings
	if err := r.db.GetContext(ctx, &settings, `SELECT `+settingsColumns+` FROM mail_delivery_settings WHERE tenant_id = ? AND deleted_at IS NULL`, tenantID); err != nil {
		return nil, notFound(err)
	}
	return &settings, nil
}

func (r *SQLRepository) UpsertSettings(ctx context.Context, tenantID int64, in DeliverySettings) (*DeliverySettings, error) {
	now := time.Now().UTC()
	var settings DeliverySettings
	err := r.db.GetContext(ctx, &settings, `INSERT INTO mail_delivery_settings (tenant_id,sender_email,default_subject,default_intro,default_signature,created_at,updated_at) VALUES (?,?,?,?,?,?,?)
        ON CONFLICT(tenant_id) DO UPDATE SET sender_email = excluded.sender_email,
        sender_verified_at = CASE WHEN mail_delivery_settings.deleted_at IS NULL AND mail_delivery_settings.sender_email = excluded.sender_email THEN mail_delivery_settings.sender_verified_at ELSE NULL END,
        default_subject = excluded.default_subject, default_intro = excluded.default_intro, default_signature = excluded.default_signature,
        updated_at = excluded.updated_at, deleted_at = NULL
        RETURNING `+settingsColumns, tenantID, normalizeEmail(in.Email), in.DefaultSubject, in.DefaultIntro, in.DefaultSignature, now, now)
	if err != nil {
		return nil, err
	}
	return &settings, nil
}

func (r *SQLRepository) MarkEmailVerified(ctx context.Context, tenantID int64, email string, now time.Time) error {
	return requireChanged(r.db.ExecContext(ctx, `UPDATE mail_delivery_settings SET sender_verified_at = ?, updated_at = ? WHERE tenant_id = ? AND sender_email = ? AND deleted_at IS NULL`, now.UTC(), now.UTC(), tenantID, normalizeEmail(email)))
}

// 无论是否换邮箱或软删除挑战，已有的发送时间都参与租户冷却。
const recentTenantChallenge = `EXISTS (SELECT 1 FROM mail_verification_challenges WHERE tenant_id = ? AND last_sent_at > ?)`

func (r *SQLRepository) CheckVerificationCooldown(ctx context.Context, tenantID int64, now time.Time) error {
	var recent bool
	if err := r.db.GetContext(ctx, &recent, `SELECT `+recentTenantChallenge, tenantID, now.UTC().Add(-VerificationResendInterval)); err != nil {
		return err
	}
	if recent {
		return ErrVerificationThrottled
	}
	return nil
}

func (r *SQLRepository) CreateChallenge(ctx context.Context, tenantID int64, in VerificationChallenge) (*VerificationChallenge, error) {
	now := in.LastSentAt.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	in.Email = normalizeEmail(in.Email)
	var challenge VerificationChallenge
	// 插入时再次原子校验，防止并发请求同时通过预检查。
	err := r.db.GetContext(ctx, &challenge, `INSERT INTO mail_verification_challenges (tenant_id,email,code_hash,expires_at,last_sent_at,created_at,updated_at)
        SELECT ?,?,?,?,?,?,? WHERE NOT `+recentTenantChallenge+`
        RETURNING `+challengeColumns, tenantID, in.Email, in.CodeHash, in.ExpiresAt.UTC(), now, now, now, tenantID, now.Add(-VerificationResendInterval))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrVerificationThrottled
	}
	if err != nil {
		return nil, err
	}
	return &challenge, nil
}

func (r *SQLRepository) GetChallenge(ctx context.Context, tenantID, id int64) (*VerificationChallenge, error) {
	var challenge VerificationChallenge
	if err := r.db.GetContext(ctx, &challenge, `SELECT `+challengeColumns+` FROM mail_verification_challenges WHERE tenant_id = ? AND id = ? AND deleted_at IS NULL`, tenantID, id); err != nil {
		return nil, notFound(err)
	}
	return &challenge, nil
}

func (r *SQLRepository) GetActiveChallenge(ctx context.Context, tenantID int64, email string, now time.Time) (*VerificationChallenge, error) {
	email = normalizeEmail(email)
	var challenge VerificationChallenge
	err := r.db.GetContext(ctx, &challenge, `SELECT `+challengeColumns+` FROM mail_verification_challenges WHERE tenant_id = ? AND email = ? AND deleted_at IS NULL AND consumed_at IS NULL AND expires_at > ? AND attempt_count < 5
        AND id = (SELECT MAX(id) FROM mail_verification_challenges WHERE tenant_id = ? AND email = ?)`, tenantID, email, now.UTC(), tenantID, email)
	if err != nil {
		return nil, notFound(err)
	}
	return &challenge, nil
}

func (r *SQLRepository) IncrementChallengeAttempts(ctx context.Context, tenantID, id int64, now time.Time) error {
	return requireChanged(r.db.ExecContext(ctx, `UPDATE mail_verification_challenges SET attempt_count = attempt_count + 1, updated_at = ? WHERE tenant_id = ? AND id = ? AND deleted_at IS NULL AND consumed_at IS NULL AND expires_at > ? AND attempt_count < 5
        AND NOT EXISTS (SELECT 1 FROM mail_verification_challenges newer WHERE newer.tenant_id = mail_verification_challenges.tenant_id AND newer.email = mail_verification_challenges.email AND newer.id > mail_verification_challenges.id)`, now.UTC(), tenantID, id, now.UTC()))
}

const consumeChallengeSQL = `UPDATE mail_verification_challenges SET consumed_at = ?, updated_at = ? WHERE tenant_id = ? AND id = ? AND deleted_at IS NULL AND consumed_at IS NULL AND expires_at > ? AND attempt_count < 5
        AND NOT EXISTS (SELECT 1 FROM mail_verification_challenges newer WHERE newer.tenant_id = mail_verification_challenges.tenant_id AND newer.email = mail_verification_challenges.email AND newer.id > mail_verification_challenges.id)`

func (r *SQLRepository) ConsumeChallenge(ctx context.Context, tenantID, id int64, now time.Time) error {
	now = now.UTC()
	return requireChanged(r.db.ExecContext(ctx, consumeChallengeSQL, now, now, tenantID, id, now))
}

// ConfirmVerification 仅提交当前挑战和当前发件设置都匹配的验证。
func (r *SQLRepository) ConfirmVerification(ctx context.Context, tenantID int64, challenge VerificationChallenge, now time.Time) (*DeliverySettings, error) {
	tx, err := store.BeginSQLiteWriteTx(ctx, r.db)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	now = now.UTC()
	if err := requireChanged(tx.ExecContext(ctx, consumeChallengeSQL+` AND email = ? AND code_hash = ?`, now, now, tenantID, challenge.ID, now, challenge.Email, challenge.CodeHash)); err != nil {
		return nil, err
	}
	var settings DeliverySettings
	err = tx.GetContext(ctx, &settings, `UPDATE mail_delivery_settings SET sender_verified_at = ?, updated_at = ? WHERE tenant_id = ? AND sender_email = ? AND deleted_at IS NULL RETURNING `+settingsColumns, now, now, tenantID, challenge.Email)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrConflict
	}
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &settings, nil
}

func (r *SQLRepository) CreateDelivery(ctx context.Context, tenantID int64, in Delivery) (*Delivery, error) {
	now := time.Now().UTC()
	var delivery Delivery
	err := r.db.GetContext(ctx, &delivery, `INSERT INTO resume_email_deliveries
        (tenant_id,resume_id,recipient_email,sender_email,subject,attachment_name,idempotency_key,request_hash,created_at,updated_at)
        SELECT r.tenant_id,r.id,?,s.sender_email,?,?,?,?,?,? FROM resumes r
        JOIN mail_delivery_settings s ON s.tenant_id = r.tenant_id
        WHERE r.tenant_id = ? AND r.id = ? AND s.sender_email = ? AND s.sender_verified_at IS NOT NULL AND s.deleted_at IS NULL
        RETURNING `+deliveryColumns, in.ToEmail, in.Subject, in.AttachmentName, in.IdempotencyKey, in.RequestHash, now, now, tenantID, in.ResumeID, in.ReplyToEmail)
	if errors.Is(err, sql.ErrNoRows) {
		var exists bool
		if err := r.db.GetContext(ctx, &exists, `SELECT EXISTS(SELECT 1 FROM resumes WHERE tenant_id = ? AND id = ?)`, tenantID, in.ResumeID); err != nil {
			return nil, err
		}
		if !exists {
			return nil, ErrNotFound
		}
		return nil, ErrSenderUnverified
	}
	if err != nil {
		return nil, err
	}
	return &delivery, nil
}

func (r *SQLRepository) GetDelivery(ctx context.Context, tenantID, id int64) (*Delivery, error) {
	var delivery Delivery
	if err := r.db.GetContext(ctx, &delivery, `SELECT `+deliveryColumns+` FROM resume_email_deliveries WHERE tenant_id = ? AND id = ?`, tenantID, id); err != nil {
		return nil, notFound(err)
	}
	return &delivery, nil
}

func (r *SQLRepository) GetDeliveryByIdempotencyKey(ctx context.Context, tenantID int64, key string) (*Delivery, error) {
	var delivery Delivery
	if err := r.db.GetContext(ctx, &delivery, `SELECT `+deliveryColumns+` FROM resume_email_deliveries WHERE tenant_id = ? AND idempotency_key = ?`, tenantID, key); err != nil {
		return nil, notFound(err)
	}
	return &delivery, nil
}

func (r *SQLRepository) ListDeliveries(ctx context.Context, tenantID int64) ([]Delivery, error) {
	deliveries := make([]Delivery, 0)
	err := r.db.SelectContext(ctx, &deliveries, `SELECT `+deliveryColumns+` FROM resume_email_deliveries WHERE tenant_id = ? ORDER BY created_at DESC, id DESC`, tenantID)
	return deliveries, err
}

func (r *SQLRepository) MarkDeliverySent(ctx context.Context, tenantID, id int64, providerMessageID string) error {
	now := time.Now().UTC()
	return requireChanged(r.db.ExecContext(ctx, `UPDATE resume_email_deliveries SET status = ?, provider_message_id = NULLIF(?,''), sent_at = ?, updated_at = ? WHERE tenant_id = ? AND id = ? AND status = ?`, StatusSent, providerMessageID, now, now, tenantID, id, StatusPending))
}

func (r *SQLRepository) MarkDeliveryFailed(ctx context.Context, tenantID, id int64, errorMessage string) error {
	now := time.Now().UTC()
	return requireChanged(r.db.ExecContext(ctx, `UPDATE resume_email_deliveries SET status = ?, error_message = NULLIF(?,''), failed_at = ?, updated_at = ? WHERE tenant_id = ? AND id = ? AND status = ?`, StatusFailed, errorMessage, now, now, tenantID, id, StatusPending))
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func requireChanged(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrConflict
	}
	return nil
}

func (r *SQLRepository) DeleteSettings(ctx context.Context, tenantID int64) error {
	now := time.Now().UTC()
	return requireChanged(r.db.ExecContext(ctx, `UPDATE mail_delivery_settings SET deleted_at = ?, updated_at = ? WHERE tenant_id = ? AND deleted_at IS NULL`, now, now, tenantID))
}

func (r *SQLRepository) DeleteChallenge(ctx context.Context, tenantID, id int64) error {
	// 保留 ID 与 last_sent_at，避免旧挑战复活或重发频控回退。
	now := time.Now().UTC()
	return requireChanged(r.db.ExecContext(ctx, `UPDATE mail_verification_challenges SET deleted_at = ?, updated_at = ?, code_hash = '' WHERE tenant_id = ? AND id = ? AND deleted_at IS NULL`, now, now, tenantID, id))
}

func (r *SQLRepository) DeleteDelivery(ctx context.Context, tenantID, id int64) error {
	return requireChanged(r.db.ExecContext(ctx, `DELETE FROM resume_email_deliveries WHERE tenant_id = ? AND id = ?`, tenantID, id))
}

func normalizeEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }
