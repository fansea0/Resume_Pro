package targetjob

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"

	"resumepro/backend/internal/store"
)

type Repository struct{ db *sqlx.DB }

func NewRepository(db *sqlx.DB) *Repository { return &Repository{db: db} }

func (r *Repository) Create(ctx context.Context, tenantID int64, in CreateInput) (*TargetJob, error) {
	now := time.Now().UTC()
	res, err := r.db.ExecContext(ctx, `
		INSERT INTO target_jobs (tenant_id, company, position, requirements, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		tenantID, in.Company, in.Position, in.Requirements, now, now)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return r.Get(ctx, tenantID, id)
}

func (r *Repository) Get(ctx context.Context, tenantID, id int64) (*TargetJob, error) {
	var tj TargetJob
	err := r.db.GetContext(ctx, &tj, `
		SELECT id, tenant_id, company, position, requirements, created_at, updated_at
		FROM target_jobs WHERE id = ? AND tenant_id = ?`, id, tenantID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &tj, nil
}

func (r *Repository) List(ctx context.Context, tenantID int64) ([]TargetJob, error) {
	var list []TargetJob
	err := r.db.SelectContext(ctx, &list, `
		SELECT id, tenant_id, company, position, requirements, created_at, updated_at
		FROM target_jobs WHERE tenant_id = ? ORDER BY updated_at DESC`, tenantID)
	if err != nil {
		return nil, err
	}
	return list, nil
}

func (r *Repository) Update(ctx context.Context, tenantID, id int64, in UpdateInput) (*TargetJob, error) {
	tx, err := store.BeginSQLiteWriteTx(ctx, r.db)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var current TargetJob
	err = tx.GetContext(ctx, &current, `SELECT id, tenant_id, company, position, requirements, created_at, updated_at
		FROM target_jobs WHERE id = ? AND tenant_id = ?`, id, tenantID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if in.ExpectedUpdatedAt != nil && !current.UpdatedAt.Equal(*in.ExpectedUpdatedAt) {
		return nil, ErrConflict
	}
	if _, err := tx.ExecContext(ctx, `UPDATE target_jobs SET company = ?, position = ?, requirements = ?, updated_at = ? WHERE id = ? AND tenant_id = ?`,
		in.Company, in.Position, in.Requirements, time.Now().UTC(), id, tenantID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r.Get(ctx, tenantID, id)
}

func (r *Repository) Delete(ctx context.Context, tenantID, id int64) (int64, error) {
	tx, err := store.BeginSQLiteWriteTx(ctx, r.db)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	clearedResult, err := tx.ExecContext(ctx, `
		UPDATE resumes
		SET content = json_remove(content, '$.targetJobId'), updated_at = CURRENT_TIMESTAMP
		WHERE tenant_id = ?
		  AND CASE
			WHEN json_valid(content) THEN json_extract(content, '$.targetJobId')
		  END = ?`, tenantID, id)
	if err != nil {
		return 0, err
	}
	cleared, err := clearedResult.RowsAffected()
	if err != nil {
		return 0, err
	}

	deleteResult, err := tx.ExecContext(ctx,
		`DELETE FROM target_jobs WHERE id = ? AND tenant_id = ?`, id, tenantID)
	if err != nil {
		return 0, err
	}
	deleted, err := deleteResult.RowsAffected()
	if err != nil {
		return 0, err
	}
	if deleted == 0 {
		return 0, ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return cleared, nil
}

func (r *Repository) CountByTargetJob(ctx context.Context, tenantID, id int64) (int64, error) {
	var n int64
	err := r.db.GetContext(ctx, &n, `
		SELECT COUNT(*) FROM resumes AS r
		INNER JOIN target_jobs AS tj ON tj.id = ? AND tj.tenant_id = r.tenant_id
		WHERE r.tenant_id = ?
		  AND json_extract(r.content, '$.targetJobId') = ?`,
		id, tenantID, id)
	return n, err
}
