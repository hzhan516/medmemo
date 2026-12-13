package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	domainRepo "github.com/hzhan516/medmemo/internal/domain/repository"
)

var _ domainRepo.ExtractionJobRepository = (*FactRepoSQLite)(nil)

// AddExtractionJob 登记任务；相同 job_id 忽略。
func (r *FactRepoSQLite) AddExtractionJob(ctx context.Context, job entity.ExtractionJob) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO extraction_jobs (job_id, conversation_id, content, provider_id, source_msg_id, attempts, dead, last_error, created_at, next_attempt_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(job_id) DO NOTHING
	`, job.JobID, job.ConversationID, job.Content, job.ProviderID, job.SourceMsgID, job.Attempts, boolToInt(job.Dead), job.LastError,
		job.CreatedAt.UnixMilli(), job.NextAttemptAt.UnixMilli())
	if err != nil {
		return fmt.Errorf("failed to add extraction job: %w", err)
	}
	return nil
}

// DueExtractionJobs 按登记顺序返回到期任务。
func (r *FactRepoSQLite) DueExtractionJobs(ctx context.Context, now time.Time) ([]entity.ExtractionJob, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT job_id, conversation_id, content, provider_id, source_msg_id, attempts, last_error, created_at, next_attempt_at
		FROM extraction_jobs
		WHERE dead = 0 AND next_attempt_at <= ?
		ORDER BY created_at, job_id
	`, now.UnixMilli())
	if err != nil {
		return nil, fmt.Errorf("failed to list extraction jobs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return scanExtractionJobs(rows)
}

func scanExtractionJobs(rows *sql.Rows) ([]entity.ExtractionJob, error) {
	var jobs []entity.ExtractionJob
	for rows.Next() {
		var job entity.ExtractionJob
		var createdAt, nextAttemptAt int64
		if err := rows.Scan(&job.JobID, &job.ConversationID, &job.Content, &job.ProviderID, &job.SourceMsgID,
			&job.Attempts, &job.LastError, &createdAt, &nextAttemptAt); err != nil {
			return nil, fmt.Errorf("failed to scan extraction job: %w", err)
		}
		job.CreatedAt = time.UnixMilli(createdAt)
		job.NextAttemptAt = time.UnixMilli(nextAttemptAt)
		jobs = append(jobs, job)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read extraction jobs: %w", err)
	}
	return jobs, nil
}

// UpdateExtractionJob 记录一次失败后的状态。
func (r *FactRepoSQLite) UpdateExtractionJob(ctx context.Context, job entity.ExtractionJob) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE extraction_jobs SET attempts = ?, dead = ?, last_error = ?, next_attempt_at = ? WHERE job_id = ?
	`, job.Attempts, boolToInt(job.Dead), job.LastError, job.NextAttemptAt.UnixMilli(), job.JobID)
	if err != nil {
		return fmt.Errorf("failed to update extraction job: %w", err)
	}
	return nil
}

// DeleteExtractionJob 删除完成的任务。
func (r *FactRepoSQLite) DeleteExtractionJob(ctx context.Context, jobID string) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM extraction_jobs WHERE job_id = ?`, jobID); err != nil {
		return fmt.Errorf("failed to delete extraction job: %w", err)
	}
	return nil
}

// CountExtractionJobs 统计待处理或死信任务数。
func (r *FactRepoSQLite) CountExtractionJobs(ctx context.Context, dead bool) (int, error) {
	var n int
	if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM extraction_jobs WHERE dead = ?`, boolToInt(dead)).Scan(&n); err != nil {
		return 0, fmt.Errorf("failed to count extraction jobs: %w", err)
	}
	return n, nil
}

// ReviveExtractionJobs 让全部死信重新排队。
func (r *FactRepoSQLite) ReviveExtractionJobs(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE extraction_jobs SET dead = 0, attempts = 0, next_attempt_at = 0 WHERE dead = 1
	`)
	if err != nil {
		return fmt.Errorf("failed to revive extraction jobs: %w", err)
	}
	return nil
}
