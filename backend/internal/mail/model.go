package mail

import (
	"errors"
	"time"
)

var (
	ErrNotFound = errors.New("mail: record not found")
	ErrConflict = errors.New("mail: record state conflict")
)

const (
	StatusPending = "pending"
	StatusSent    = "sent"
	StatusFailed  = "failed"
)

type DeliverySettings struct {
	TenantID   int64      `db:"tenant_id" json:"-"`
	Email      string     `db:"email" json:"email"`
	VerifiedAt *time.Time `db:"verified_at" json:"verifiedAt"`
	CreatedAt  time.Time  `db:"created_at" json:"createdAt"`
	UpdatedAt  time.Time  `db:"updated_at" json:"updatedAt"`
}

type VerificationChallenge struct {
	ID         int64      `db:"id"`
	TenantID   int64      `db:"tenant_id"`
	Email      string     `db:"email"`
	CodeHash   string     `db:"code_hash" json:"-"`
	Attempts   int        `db:"attempts"`
	ExpiresAt  time.Time  `db:"expires_at"`
	ConsumedAt *time.Time `db:"consumed_at"`
	CreatedAt  time.Time  `db:"created_at"`
	UpdatedAt  time.Time  `db:"updated_at"`
}

type Delivery struct {
	ID                int64      `db:"id" json:"id"`
	TenantID          int64      `db:"tenant_id" json:"-"`
	ResumeID          int64      `db:"resume_id" json:"resumeId"`
	ToEmail           string     `db:"to_email" json:"toEmail"`
	ReplyToEmail      string     `db:"reply_to_email" json:"replyToEmail"`
	Subject           string     `db:"subject" json:"subject"`
	AttachmentName    string     `db:"attachment_name" json:"attachmentName"`
	Status            string     `db:"status" json:"status"`
	IdempotencyKey    string     `db:"idempotency_key" json:"-"`
	RequestHash       string     `db:"request_hash" json:"-"`
	ProviderMessageID string     `db:"provider_message_id" json:"-"`
	ErrorMessage      string     `db:"error_message" json:"-"`
	SentAt            *time.Time `db:"sent_at" json:"sentAt"`
	CreatedAt         time.Time  `db:"created_at" json:"createdAt"`
	UpdatedAt         time.Time  `db:"updated_at" json:"updatedAt"`
}
