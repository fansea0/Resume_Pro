package mail

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/textproto"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
	"resumepro/backend/internal/auth"
	"resumepro/backend/internal/logging"
	"resumepro/backend/internal/resume"
)

const (
	MaxPDFBytes                = 10 * 1024 * 1024
	VerificationTTL            = 10 * time.Minute
	VerificationResendInterval = time.Minute
	maxEmailLength             = 254
	maxSubjectLength           = 200
	maxIntroLength             = 4000
	maxSignatureLength         = 1000
	maxKeyLength               = 128
	maxAttachmentNameLength    = 255
)

var (
	ErrInvalidSender       = errors.New("sender email is invalid")
	ErrVerificationInvalid = errors.New("verification code is invalid or expired")
	ErrInvalidFields       = errors.New("mail fields are invalid")
	ErrInvalidRecipient    = errors.New("recipient email is invalid")
	ErrInvalidPDF          = errors.New("a valid PDF of at most 10 MiB is required")
	ErrSenderUnverified    = errors.New("sender email has not been verified")
	ErrIdempotencyConflict = errors.New("idempotency key was already used for another resume")
	ErrUnavailable         = errors.New("mail service is unavailable")
	ErrSMTPFailed          = errors.New("SMTP send failed")
	ErrDeliveryUnknown     = errors.New("SMTP delivery outcome is unknown")
)

type resumeReader interface {
	Get(ctx context.Context, tenantID, id int64) (resume.Resume, error)
}

type Service struct {
	repo    Repository
	resumes resumeReader
	mailer  Mailer
	config  Config
}

func NewService(repo Repository, resumes resumeReader, mailer Mailer, config Config) *Service {
	return &Service{repo: repo, resumes: resumes, mailer: mailer, config: config}
}

func (s *Service) GetSettings(ctx context.Context, tenantID int64) (*DeliverySettings, error) {
	settings, err := s.repo.GetSettings(ctx, tenantID)
	if errors.Is(err, ErrNotFound) {
		return &DeliverySettings{}, nil
	}
	return settings, err
}

func (s *Service) SaveSettings(ctx context.Context, tenantID int64, settings DeliverySettings) (*DeliverySettings, error) {
	settings.Email = normalizeEmail(settings.Email)
	if !validDeliveryEmail(settings.Email) {
		return nil, ErrInvalidSender
	}
	settings.DefaultSubject = strings.TrimSpace(settings.DefaultSubject)
	if !validTemplate(settings.DefaultSubject, settings.DefaultIntro, settings.DefaultSignature) {
		return nil, ErrInvalidFields
	}
	return s.repo.UpsertSettings(ctx, tenantID, settings)
}

func (s *Service) SendVerificationCode(ctx context.Context, tenantID int64) error {
	if !s.canSend() {
		return ErrUnavailable
	}
	settings, err := s.GetSettings(ctx, tenantID)
	if err != nil {
		return err
	}
	if !validDeliveryEmail(settings.Email) {
		return ErrInvalidSender
	}
	if err := s.repo.CheckVerificationCooldown(ctx, tenantID, time.Now().UTC()); err != nil {
		return err
	}
	number, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return fmt.Errorf("mail: generate verification code: %w", err)
	}
	code := fmt.Sprintf("%06d", number.Int64())
	// bcrypt 自带随机盐；低熵验证码不落明文。
	hash, err := bcrypt.GenerateFromPassword([]byte(code), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("mail: hash verification code: %w", err)
	}
	now := time.Now().UTC()
	challenge, err := s.repo.CreateChallenge(ctx, tenantID, VerificationChallenge{
		Email: settings.Email, CodeHash: string(hash), LastSentAt: now, ExpiresAt: now.Add(VerificationTTL),
	})
	if err != nil {
		return err
	}
	_, err = s.send(ctx, tenantID, 0, Message{
		From: s.config.FromAddress, To: settings.Email, Subject: "Resume Pro 邮箱验证码",
		Text: "你的验证码是 " + code + "，10 分钟内有效。",
	})
	if err == nil || errors.Is(err, ErrDeliveryUnknown) {
		// 回执不明时邮件仍可能到达，允许验证，并保留重发频控。
		return err
	}
	// 仅确定发送失败时作废本次挑战，仍保留重发频控。
	cleanup, cancel := persistenceContext(ctx)
	defer cancel()
	if cleanupErr := s.repo.DeleteChallenge(cleanup, tenantID, challenge.ID); cleanupErr != nil {
		logging.WithError(cleanupErr).WithFields(logging.Fields{"tenant_id": tenantID, "challenge_id": challenge.ID}).Error("mail: failed to invalidate unsent verification challenge")
	}
	return err
}

func (s *Service) ConfirmVerificationCode(ctx context.Context, tenantID int64, code string) (*DeliverySettings, error) {
	settings, err := s.GetSettings(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if settings.Email == "" {
		return nil, invalidVerification(tenantID)
	}
	challenge, err := s.repo.GetActiveChallenge(ctx, tenantID, settings.Email, time.Now().UTC())
	if errors.Is(err, ErrNotFound) {
		return nil, invalidVerification(tenantID)
	}
	if err != nil {
		return nil, err
	}
	if !sixDigits(code) || bcrypt.CompareHashAndPassword([]byte(challenge.CodeHash), []byte(code)) != nil {
		err := s.repo.IncrementChallengeAttempts(ctx, tenantID, challenge.ID, time.Now().UTC())
		if err != nil && !errors.Is(err, ErrConflict) {
			return nil, err
		}
		return nil, invalidVerification(tenantID)
	}
	verified, err := s.repo.ConfirmVerification(ctx, tenantID, *challenge, time.Now().UTC())
	if errors.Is(err, ErrConflict) {
		return nil, invalidVerification(tenantID)
	}
	return verified, err
}

type ResumeEmailInput struct {
	ResumeID              int64
	RecipientEmail        string
	Subject               string
	Intro                 string
	Signature             string
	IdempotencyKey        string
	AttachmentName        string
	AttachmentContentType string
	PDF                   []byte
}

func (s *Service) SendResumeEmail(ctx context.Context, tenantID int64, in ResumeEmailInput) (*Delivery, error) {
	if _, err := s.resumes.Get(ctx, tenantID, in.ResumeID); err != nil {
		if errors.Is(err, resume.ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("mail: check resume ownership: %w", err)
	}
	in.IdempotencyKey = strings.TrimSpace(in.IdempotencyKey)
	if in.IdempotencyKey == "" || len(in.IdempotencyKey) > maxKeyLength || strings.ContainsAny(in.IdempotencyKey, "\r\n\x00") {
		return nil, ErrInvalidFields
	}
	prior, err := s.repo.GetDeliveryByIdempotencyKey(ctx, tenantID, in.IdempotencyKey)
	if err == nil {
		return replayDelivery(prior, in.ResumeID)
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	if !s.canSend() {
		return nil, ErrUnavailable
	}
	settings, err := s.GetSettings(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if settings.VerifiedAt == nil || !validDeliveryEmail(settings.Email) {
		return nil, ErrSenderUnverified
	}
	in.RecipientEmail = normalizeEmail(in.RecipientEmail)
	if !validDeliveryEmail(in.RecipientEmail) {
		return nil, ErrInvalidRecipient
	}
	in.Subject = strings.TrimSpace(in.Subject)
	if in.Subject == "" || !validTemplate(in.Subject, in.Intro, in.Signature) {
		return nil, ErrInvalidFields
	}
	in.AttachmentName = strings.TrimSpace(in.AttachmentName)
	if len(in.PDF) > MaxPDFBytes || in.AttachmentContentType != "application/pdf" || http.DetectContentType(in.PDF) != "application/pdf" ||
		len(in.AttachmentName) > maxAttachmentNameLength || !strings.HasSuffix(strings.ToLower(in.AttachmentName), ".pdf") || strings.ContainsAny(in.AttachmentName, "/\\\r\n\x00") {
		return nil, ErrInvalidPDF
	}
	// 原子插入重新检查简历归属和发件设置，并占用幂等键；不跨 SMTP 持锁。
	delivery, err := s.repo.CreateDelivery(ctx, tenantID, Delivery{
		ResumeID: in.ResumeID, ToEmail: in.RecipientEmail, ReplyToEmail: settings.Email, Subject: in.Subject,
		AttachmentName: in.AttachmentName, IdempotencyKey: in.IdempotencyKey,
	})
	if err != nil {
		// 并发请求可能在查询后先插入；只有插入成功的请求能调用 SMTP。
		prior, lookupErr := s.repo.GetDeliveryByIdempotencyKey(ctx, tenantID, in.IdempotencyKey)
		if lookupErr == nil {
			return replayDelivery(prior, in.ResumeID)
		}
		if !errors.Is(lookupErr, ErrNotFound) {
			return nil, errors.Join(err, lookupErr)
		}
		return nil, err
	}
	messageID, sendErr := s.send(ctx, tenantID, delivery.ID, Message{
		From: s.config.FromAddress, To: in.RecipientEmail, ReplyTo: delivery.ReplyToEmail, Subject: in.Subject,
		Text:           strings.TrimSpace(strings.TrimSpace(in.Intro) + "\n\n" + strings.TrimSpace(in.Signature)),
		AttachmentName: in.AttachmentName, AttachmentContentType: in.AttachmentContentType, Attachment: in.PDF,
	})
	if errors.Is(sendErr, ErrDeliveryUnknown) {
		// 保留 pending 和幂等键，重放只返回原记录，不再调用 SMTP。
		return delivery, sendErr
	}
	// 即使客户端已断开，也要尽量持久化 SMTP 的最终状态，避免错误重试。
	persist, cancel := persistenceContext(ctx)
	defer cancel()
	if sendErr != nil {
		if err := s.repo.MarkDeliveryFailed(persist, tenantID, delivery.ID, sendErr.Error()); err != nil {
			return nil, fmt.Errorf("mail: mark delivery %d failed: %w", delivery.ID, errors.Join(err, sendErr))
		}
	} else if err := s.repo.MarkDeliverySent(persist, tenantID, delivery.ID, messageID); err != nil {
		return nil, fmt.Errorf("mail: mark delivery %d sent: %w", delivery.ID, err)
	}
	result, err := s.repo.GetDelivery(persist, tenantID, delivery.ID)
	if err != nil {
		return nil, fmt.Errorf("mail: reload finalized delivery %d: %v", delivery.ID, errors.Join(err, sendErr))
	}
	return result, sendErr
}

func (s *Service) canSend() bool { return s.config.Enabled && s.mailer != nil }

func (s *Service) send(ctx context.Context, tenantID, deliveryID int64, message Message) (string, error) {
	id, err := s.mailer.Send(ctx, message)
	if err == nil {
		return id, nil
	}
	var accepted *AcceptedError
	if errors.As(err, &accepted) {
		closeErr := fmt.Errorf("SMTP close failed (%s)", redactedSMTPDetail(accepted.Err))
		logging.WithError(closeErr).WithFields(logging.Fields{"tenant_id": tenantID, "delivery_id": deliveryID}).Warn("mail: SMTP accepted message before connection close failed")
		return id, nil
	}
	var unknown *UnknownDeliveryError
	if errors.As(err, &unknown) {
		return "", fmt.Errorf("%w (DATA: %s)", ErrDeliveryUnknown, redactedSMTPDetail(unknown.Err))
	}
	return "", fmt.Errorf("%w (%s)", ErrSMTPFailed, redactedSMTPDetail(err))
}

func redactedSMTPDetail(err error) string {
	// SMTP 响应原文可能回显地址、凭据或正文，只保留类型与数值状态码。
	var reply *textproto.Error
	if errors.As(err, &reply) {
		return fmt.Sprintf("SMTP %d", reply.Code)
	}
	return fmt.Sprintf("%T", err)
}

func replayDelivery(delivery *Delivery, resumeID int64) (*Delivery, error) {
	if delivery.ResumeID != resumeID {
		return nil, ErrIdempotencyConflict
	}
	logging.WithFields(logging.Fields{"tenant_id": delivery.TenantID, "delivery_id": delivery.ID, "delivery_status": delivery.Status}).Info("mail: reused existing delivery")
	if delivery.Status == StatusFailed {
		return delivery, ErrSMTPFailed
	}
	return delivery, nil
}

func persistenceContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
}

func invalidVerification(tenantID int64) error {
	logging.WithFields(logging.Fields{"tenant_id": tenantID}).Warn("mail: verification challenge could not be confirmed")
	return ErrVerificationInvalid
}

func validDeliveryEmail(email string) bool {
	return len(email) <= maxEmailLength && auth.ValidEmail(email)
}

func validTemplate(subject, intro, signature string) bool {
	return utf8.RuneCountInString(subject) <= maxSubjectLength && !strings.ContainsAny(subject, "\r\n\x00") &&
		utf8.RuneCountInString(intro) <= maxIntroLength && utf8.RuneCountInString(signature) <= maxSignatureLength &&
		!strings.ContainsRune(intro, 0) && !strings.ContainsRune(signature, 0)
}

func sixDigits(value string) bool {
	if len(value) != 6 {
		return false
	}
	for i := range len(value) {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	return true
}
