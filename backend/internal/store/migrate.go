// Package store manages database setup.
package store

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

const schema = `
CREATE TABLE IF NOT EXISTS tenants (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  display_name TEXT NOT NULL,
  created_at DATETIME NOT NULL,
  updated_at DATETIME NOT NULL
);
CREATE TABLE IF NOT EXISTS users (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  email TEXT NOT NULL COLLATE NOCASE UNIQUE,
  password_hash TEXT NOT NULL,
  tenant_id INTEGER NOT NULL REFERENCES tenants(id),
  is_admin INTEGER NOT NULL DEFAULT 0,
  created_at DATETIME NOT NULL,
  updated_at DATETIME NOT NULL
);
CREATE TABLE IF NOT EXISTS user_identities (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  provider TEXT NOT NULL,
  provider_subject TEXT NOT NULL,
  created_at DATETIME NOT NULL,
  UNIQUE (provider, provider_subject)
);
CREATE TABLE IF NOT EXISTS resumes (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  tenant_id INTEGER NOT NULL DEFAULT 1 REFERENCES tenants(id),
  title TEXT NOT NULL,
  template_id TEXT NOT NULL,
  content TEXT NOT NULL,
  created_at DATETIME NOT NULL,
  updated_at DATETIME NOT NULL
);
CREATE TABLE IF NOT EXISTS resume_versions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  resume_id INTEGER NOT NULL REFERENCES resumes(id) ON DELETE CASCADE,
  tenant_id INTEGER NOT NULL DEFAULT 1 REFERENCES tenants(id),
  title TEXT NOT NULL,
  template_id TEXT NOT NULL,
  content TEXT NOT NULL,
  created_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_resume_versions_resume_id ON resume_versions(resume_id);
CREATE INDEX IF NOT EXISTS idx_users_tenant_id ON users(tenant_id);
CREATE INDEX IF NOT EXISTS idx_user_identities_user_id ON user_identities(user_id);
CREATE TABLE IF NOT EXISTS resume_avatar_keys (
  tenant_id INTEGER NOT NULL REFERENCES tenants(id),
  avatar_storage_key TEXT NOT NULL,
  resume_id INTEGER NOT NULL REFERENCES resumes(id) ON DELETE CASCADE,
  PRIMARY KEY (tenant_id, avatar_storage_key),
  UNIQUE (resume_id)
);
CREATE TABLE IF NOT EXISTS avatar_upload_reservations (
  tenant_id INTEGER NOT NULL REFERENCES tenants(id),
  avatar_storage_key TEXT NOT NULL,
  owner TEXT NOT NULL,
  expires_at DATETIME NOT NULL,
  PRIMARY KEY (tenant_id, avatar_storage_key)
);
CREATE INDEX IF NOT EXISTS idx_avatar_upload_reservations_expires_at ON avatar_upload_reservations(expires_at);
CREATE TABLE IF NOT EXISTS disabled_templates (
  template_id TEXT PRIMARY KEY,
  disabled_at DATETIME NOT NULL
);
CREATE TABLE IF NOT EXISTS target_jobs (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    tenant_id    INTEGER NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    company      TEXT NOT NULL DEFAULT '',
    position     TEXT NOT NULL DEFAULT '',
    requirements TEXT NOT NULL,
    created_at   DATETIME NOT NULL,
    updated_at   DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_target_jobs_tenant ON target_jobs(tenant_id, updated_at DESC);
CREATE TABLE IF NOT EXISTS interviews (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  tenant_id INTEGER NOT NULL REFERENCES tenants(id),
  target_job_id INTEGER NOT NULL REFERENCES target_jobs(id),
  resume_id INTEGER NOT NULL REFERENCES resumes(id),
  config_snapshot TEXT NOT NULL,
  status TEXT NOT NULL,
  overall_grade TEXT,
  overall_review TEXT,
  created_at DATETIME NOT NULL,
  updated_at DATETIME NOT NULL,
  completed_at DATETIME
);
CREATE TABLE IF NOT EXISTS interview_questions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  interview_id INTEGER NOT NULL REFERENCES interviews(id) ON DELETE CASCADE,
  parent_id INTEGER REFERENCES interview_questions(id),
  follow_up_round INTEGER NOT NULL DEFAULT 0,
  label INTEGER NOT NULL,
  question TEXT NOT NULL,
  standard_answer TEXT,
  user_answer TEXT,
  extra TEXT,
  grade TEXT,
  created_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_interview_questions_interview ON interview_questions(interview_id);
CREATE TABLE IF NOT EXISTS agent_api_keys (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  tenant_id    INTEGER NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name         TEXT NOT NULL,
  prefix       TEXT NOT NULL UNIQUE,
  secret_hash  TEXT NOT NULL,
  scopes       TEXT NOT NULL,
  status       TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'revoked')),
  expires_at   DATETIME NULL,
  last_used_at DATETIME NULL,
  revoked_at   DATETIME NULL,
  created_at   DATETIME NOT NULL,
  updated_at   DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_agent_api_keys_tenant_status ON agent_api_keys(tenant_id, status);
CREATE TABLE IF NOT EXISTS agent_audit_logs (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  tenant_id     INTEGER NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  user_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  api_key_id    INTEGER NULL REFERENCES agent_api_keys(id) ON DELETE SET NULL,
  action        TEXT NOT NULL,
  resource_type TEXT NOT NULL,
  resource_id   INTEGER NULL,
  result        TEXT NOT NULL CHECK (result IN ('success', 'rejected', 'failed')),
  request_id    TEXT NOT NULL,
  metadata      TEXT NOT NULL DEFAULT '{}',
  created_at    DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_agent_audit_logs_tenant_created ON agent_audit_logs(tenant_id, created_at);
CREATE INDEX IF NOT EXISTS idx_agent_audit_logs_key_created ON agent_audit_logs(api_key_id, created_at);
CREATE TABLE IF NOT EXISTS agent_idempotency_keys (
  id               INTEGER PRIMARY KEY AUTOINCREMENT,
  tenant_id        INTEGER NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  api_key_id       INTEGER NOT NULL REFERENCES agent_api_keys(id) ON DELETE CASCADE,
  idempotency_key  TEXT NOT NULL,
  method           TEXT NOT NULL,
  path             TEXT NOT NULL,
  request_hash     TEXT NOT NULL,
  response_status  INTEGER NOT NULL DEFAULT 0,
  response_body    TEXT NOT NULL DEFAULT '',
  created_at       DATETIME NOT NULL,
  expires_at       DATETIME NOT NULL,
  UNIQUE (api_key_id, idempotency_key)
);
CREATE INDEX IF NOT EXISTS idx_agent_idempotency_keys_expires ON agent_idempotency_keys(expires_at);
CREATE TABLE IF NOT EXISTS mail_templates (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  tenant_id INTEGER NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  resume_id INTEGER NOT NULL REFERENCES resumes(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  subject TEXT NOT NULL,
  intro TEXT NOT NULL DEFAULT '',
  signature TEXT NOT NULL DEFAULT '',
  created_at DATETIME NOT NULL,
  updated_at DATETIME NOT NULL,
  deleted_at DATETIME,
  UNIQUE (tenant_id, resume_id, name)
);
CREATE INDEX IF NOT EXISTS idx_mail_templates_recent ON mail_templates(tenant_id, updated_at DESC, id DESC) WHERE deleted_at IS NULL;
CREATE TABLE IF NOT EXISTS mail_delivery_settings (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  tenant_id INTEGER NOT NULL UNIQUE REFERENCES tenants(id) ON DELETE CASCADE,
  sender_email TEXT NOT NULL,
  sender_verified_at DATETIME,
  default_subject TEXT NOT NULL DEFAULT '',
  default_intro TEXT NOT NULL DEFAULT '',
  default_signature TEXT NOT NULL DEFAULT '',
  created_at DATETIME NOT NULL,
  updated_at DATETIME NOT NULL,
  deleted_at DATETIME
);
CREATE TABLE IF NOT EXISTS mail_verification_challenges (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  tenant_id INTEGER NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  email TEXT NOT NULL,
  code_hash TEXT NOT NULL,
  attempt_count INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count BETWEEN 0 AND 5),
  last_sent_at DATETIME NOT NULL,
  expires_at DATETIME NOT NULL,
  consumed_at DATETIME,
  created_at DATETIME NOT NULL,
  updated_at DATETIME NOT NULL,
  deleted_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_mail_verification_lookup ON mail_verification_challenges(tenant_id, email, consumed_at, expires_at);
CREATE INDEX IF NOT EXISTS idx_mail_verification_last_sent ON mail_verification_challenges(tenant_id, email, last_sent_at);
CREATE INDEX IF NOT EXISTS idx_mail_verification_expires_at ON mail_verification_challenges(expires_at);
CREATE TABLE IF NOT EXISTS resume_email_deliveries (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  tenant_id INTEGER NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  resume_id INTEGER NOT NULL REFERENCES resumes(id) ON DELETE CASCADE,
  recipient_email TEXT NOT NULL,
  sender_email TEXT NOT NULL,
  subject TEXT NOT NULL,
  attachment_name TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'sent', 'failed')),
  idempotency_key TEXT NOT NULL CHECK (idempotency_key <> ''),
  request_hash TEXT NOT NULL DEFAULT '',
  provider_message_id TEXT,
  error_message TEXT,
  sent_at DATETIME,
  failed_at DATETIME,
  created_at DATETIME NOT NULL,
  updated_at DATETIME NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_resume_email_deliveries_idempotency_key ON resume_email_deliveries(tenant_id, idempotency_key);
CREATE INDEX IF NOT EXISTS idx_resume_email_deliveries_resume_id ON resume_email_deliveries(resume_id);
CREATE INDEX IF NOT EXISTS idx_resume_email_deliveries_status ON resume_email_deliveries(tenant_id, status, created_at);
CREATE INDEX IF NOT EXISTS idx_resume_email_deliveries_tenant_created ON resume_email_deliveries(tenant_id, created_at DESC);
`

// Migrate applies the application's idempotent SQLite schema migrations.
func Migrate(ctx context.Context, db *sqlx.DB) error {
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	upgradeMail, err := prepareMailSchemaUpgrade(ctx, tx)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, schema); err != nil {
		return err
	}
	if upgradeMail {
		if err := restoreMailSchema(ctx, tx); err != nil {
			return err
		}
	}

	if err := addColumnIfMissing(ctx, tx, "mail_verification_challenges", "deleted_at", "DATETIME"); err != nil {
		return err
	}

	// A stable bootstrap tenant makes this migration safe for databases created
	// before authentication and for older repository callers during rollout.
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tenants (id, display_name, created_at, updated_at) VALUES (1, 'Legacy workspace', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`); err != nil {
		return err
	}
	if err := addColumnIfMissing(ctx, tx, "users", "is_admin", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := addColumnIfMissing(ctx, tx, "resumes", "tenant_id", "INTEGER NOT NULL DEFAULT 1"); err != nil {
		return err
	}
	// 题目语音状态：NULL=未入队，pending=生成中，ready=已就绪，failed=重试耗尽。
	if err := addColumnIfMissing(ctx, tx, "interview_questions", "audio_state", "TEXT"); err != nil {
		return err
	}
	if err := addColumnIfMissing(ctx, tx, "resume_versions", "tenant_id", "INTEGER NOT NULL DEFAULT 1"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE resumes SET tenant_id = 1 WHERE tenant_id IS NULL OR tenant_id = 0`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE resume_versions SET tenant_id = COALESCE((SELECT tenant_id FROM resumes WHERE resumes.id = resume_versions.resume_id), 1) WHERE tenant_id IS NULL OR tenant_id = 0`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_resumes_tenant_id ON resumes(tenant_id);
CREATE INDEX IF NOT EXISTS idx_resume_versions_tenant_id ON resume_versions(tenant_id);`); err != nil {
		return err
	}
	if err := backfillAvatarKeys(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// backfillAvatarKeys deterministically binds the lowest resume ID when legacy
// rows duplicate a key; later duplicates remain unbound and are repaired only
// after users select a different key.
func backfillAvatarKeys(ctx context.Context, tx *sqlx.Tx) error {
	rows, err := tx.QueryxContext(ctx, `SELECT id, tenant_id, content FROM resumes ORDER BY id ASC`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, tenantID int64
		var content string
		if err := rows.Scan(&id, &tenantID, &content); err != nil {
			return err
		}
		var doc struct {
			Profile struct {
				Key string `json:"avatarStorageKey"`
			} `json:"profile"`
		}
		if json.Unmarshal([]byte(content), &doc) != nil {
			continue
		}
		parsed, err := uuid.Parse(doc.Profile.Key)
		if err != nil || doc.Profile.Key == "" || parsed.String() != doc.Profile.Key {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO resume_avatar_keys (tenant_id, avatar_storage_key, resume_id) VALUES (?, ?, ?)`, tenantID, doc.Profile.Key, id); err != nil {
			return err
		}
	}
	return rows.Err()
}

func addColumnIfMissing(ctx context.Context, tx *sqlx.Tx, table, column, definition string) error {
	rows, err := tx.QueryxContext(ctx, fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid          int
			name         string
			columnType   string
			notNull      int
			defaultValue any
			primaryKey   int
		)
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, column, definition))
	return err
}

// prepareMailSchemaUpgrade 识别开发期间的旧邮件表，在同一迁移事务内暂存数据。
func prepareMailSchemaUpgrade(ctx context.Context, tx *sqlx.Tx) (bool, error) {
	var legacy int
	if err := tx.GetContext(ctx, &legacy, `SELECT COUNT(*) FROM pragma_table_info('mail_delivery_settings') WHERE name='email'`); err != nil {
		return false, err
	}
	if legacy == 0 {
		return false, nil
	}
	_, err := tx.ExecContext(ctx, `ALTER TABLE mail_delivery_settings RENAME TO old_mail_delivery_settings;
ALTER TABLE mail_verification_challenges RENAME TO old_mail_verification_challenges;
ALTER TABLE resume_email_deliveries RENAME TO old_resume_email_deliveries;
DROP INDEX IF EXISTS idx_mail_verification_lookup;
DROP INDEX IF EXISTS idx_resume_email_deliveries_idempotency_key;
DROP INDEX IF EXISTS idx_resume_email_deliveries_status;
DROP INDEX IF EXISTS idx_resume_email_deliveries_tenant_created;`)
	return err == nil, err
}

func restoreMailSchema(ctx context.Context, tx *sqlx.Tx) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO mail_delivery_settings(tenant_id,sender_email,sender_verified_at,created_at,updated_at)
SELECT tenant_id,lower(trim(email)),verified_at,created_at,updated_at FROM old_mail_delivery_settings;
INSERT INTO mail_verification_challenges(id,tenant_id,email,code_hash,attempt_count,last_sent_at,expires_at,consumed_at,created_at,updated_at)
SELECT id,tenant_id,lower(trim(email)),code_hash,min(max(attempts,0),5),created_at,expires_at,consumed_at,created_at,updated_at FROM old_mail_verification_challenges;
INSERT INTO resume_email_deliveries(id,tenant_id,resume_id,recipient_email,sender_email,subject,attachment_name,status,idempotency_key,request_hash,provider_message_id,error_message,sent_at,failed_at,created_at,updated_at)
SELECT id,tenant_id,resume_id,to_email,reply_to_email,subject,attachment_name,status,idempotency_key,request_hash,NULLIF(provider_message_id,''),NULLIF(error_message,''),sent_at,CASE WHEN status='failed' THEN updated_at END,created_at,updated_at FROM old_resume_email_deliveries;
DROP TABLE old_resume_email_deliveries;
DROP TABLE old_mail_verification_challenges;
DROP TABLE old_mail_delivery_settings;`)
	return err
}
