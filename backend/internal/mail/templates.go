package mail

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"
)

// Template 仅保存可复用的邮件文案，不保存收件人、发件账号或附件。
type Template struct {
	ID        int64  `db:"id" json:"id"`
	ResumeID  int64  `db:"resume_id" json:"resumeId"`
	Name      string `db:"name" json:"name"`
	Subject   string `db:"subject" json:"subject"`
	Intro     string `db:"intro" json:"intro"`
	Signature string `db:"signature" json:"signature"`
}

func (s *Service) ListTemplates(ctx context.Context, tenantID int64) ([]Template, error) {
	return s.repo.ListTemplates(ctx, tenantID)
}

func (s *Service) SaveTemplate(ctx context.Context, tenantID int64, in Template) (*Template, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Subject = strings.TrimSpace(in.Subject)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 60 || strings.ContainsAny(in.Name, "\r\n\x00") || in.Subject == "" || !validTemplate(in.Subject, in.Intro, in.Signature) {
		return nil, ErrInvalidFields
	}
	return s.repo.UpsertTemplate(ctx, tenantID, in)
}

func (s *Service) DeleteTemplate(ctx context.Context, tenantID, id int64) error {
	return s.repo.DeleteTemplate(ctx, tenantID, id)
}

func (r *SQLRepository) ListTemplates(ctx context.Context, tenantID int64) ([]Template, error) {
	out := []Template{}
	err := r.db.SelectContext(ctx, &out, `SELECT t.id,t.resume_id,t.name,t.subject,t.intro,t.signature FROM mail_templates t JOIN resumes r ON r.id=t.resume_id AND r.tenant_id=t.tenant_id WHERE t.tenant_id=? AND t.deleted_at IS NULL ORDER BY t.updated_at DESC,t.id DESC`, tenantID)
	return out, err
}

func (r *SQLRepository) UpsertTemplate(ctx context.Context, tenantID int64, in Template) (*Template, error) {
	now := time.Now().UTC()
	var saved Template
	err := r.db.GetContext(ctx, &saved, `INSERT INTO mail_templates(tenant_id,resume_id,name,subject,intro,signature,created_at,updated_at)
 SELECT tenant_id,id,?,?,?,?,?,? FROM resumes WHERE tenant_id=? AND id=?
 ON CONFLICT(tenant_id,resume_id,name) DO UPDATE SET subject=excluded.subject,intro=excluded.intro,signature=excluded.signature,updated_at=excluded.updated_at,deleted_at=NULL
 RETURNING id,resume_id,name,subject,intro,signature`, in.Name, in.Subject, in.Intro, in.Signature, now, now, tenantID, in.ResumeID)
	if err != nil {
		return nil, notFound(err)
	}
	return &saved, nil
}

func (r *SQLRepository) DeleteTemplate(ctx context.Context, tenantID, id int64) error {
	var removed int64
	return notFound(r.db.GetContext(ctx, &removed, `UPDATE mail_templates SET deleted_at=CURRENT_TIMESTAMP,updated_at=CURRENT_TIMESTAMP,subject='',intro='',signature='' WHERE tenant_id=? AND id=? AND deleted_at IS NULL RETURNING id`, tenantID, id))
}
