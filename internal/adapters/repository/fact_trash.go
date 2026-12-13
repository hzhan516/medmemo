package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/hzhan516/medmemo/internal/domain/entity"
)

// moveFact 在一个事务里把事实从一张表搬到另一张表。
func (r *FactRepoSQLite) moveFact(ctx context.Context, factID, insert string, args []any, remove ...string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin move: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // 提交成功后为空操作

	moved, err := tx.ExecContext(ctx, insert, args...)
	if err != nil {
		return fmt.Errorf("failed to copy fact: %w", err)
	}
	if err := requireAffected(moved, factID); err != nil {
		return err
	}
	for _, statement := range remove {
		if _, err := tx.ExecContext(ctx, statement, factID); err != nil {
			return fmt.Errorf("failed to remove moved fact: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit move: %w", err)
	}
	return nil
}

func requireAffected(result sql.Result, factID string) error {
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to confirm change: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("fact %s: %w", factID, entity.ErrFactNotFound)
	}
	return nil
}

// Trash 移入回收站并丢弃向量。
func (r *FactRepoSQLite) Trash(ctx context.Context, factID string, deletedAt time.Time) error {
	return r.moveFact(ctx, factID,
		`INSERT INTO fact_trash (`+factColumns+`, deleted_at) SELECT `+factColumns+`, ? FROM extracted_facts WHERE fact_id = ?`,
		[]any{deletedAt.UnixMilli(), factID},
		`DELETE FROM semantic_embeddings WHERE fact_id = ?`,
		`DELETE FROM extracted_facts WHERE fact_id = ?`)
}

// Restore 从回收站放回原处。
func (r *FactRepoSQLite) Restore(ctx context.Context, factID string) error {
	return r.moveFact(ctx, factID,
		`INSERT INTO extracted_facts (`+factColumns+`) SELECT `+factColumns+` FROM fact_trash WHERE fact_id = ?`,
		[]any{factID},
		`DELETE FROM fact_trash WHERE fact_id = ?`)
}

// ListTrash 按删除时间倒序返回回收站内容。
func (r *FactRepoSQLite) ListTrash(ctx context.Context, limit int) ([]*entity.ExtractedFact, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+factColumns+` FROM fact_trash ORDER BY deleted_at DESC, fact_id LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to list trash: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return scanFacts(rows)
}

// PurgeTrash 永久擦除一条已删除记录。
func (r *FactRepoSQLite) PurgeTrash(ctx context.Context, factID string) error {
	result, err := r.db.ExecContext(ctx, `DELETE FROM fact_trash WHERE fact_id = ?`, factID)
	if err != nil {
		return fmt.Errorf("failed to erase fact: %w", err)
	}
	return requireAffected(result, factID)
}

// PurgeTrashBefore 永久擦除超过保留期的记录。
func (r *FactRepoSQLite) PurgeTrashBefore(ctx context.Context, cutoff time.Time) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM fact_trash WHERE deleted_at < ?`, cutoff.UnixMilli()); err != nil {
		return fmt.Errorf("failed to erase expired facts: %w", err)
	}
	return nil
}
