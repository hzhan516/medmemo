// Package repository 实现数据持久化适配器。
package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/infrastructure/database"
	"github.com/hzhan516/medmemo/pkg/models"
)

// ConversationRepoSQLite 基于 SQLite 的会话仓库实现。
type ConversationRepoSQLite struct {
	db *sql.DB
}

// NewConversationRepoSQLite 构造函数。
func NewConversationRepoSQLite(connector database.DBConnector) *ConversationRepoSQLite {
	return &ConversationRepoSQLite{db: connector.DB()}
}

// Save 保存或更新会话。采用 UPDATE + INSERT 回退模式，避免 INSERT OR REPLACE
// 在多连接 SQLite 场景下可能触发的冲突行为。
func (r *ConversationRepoSQLite) Save(ctx context.Context, conv *entity.Conversation) error {
	res, err := r.db.ExecContext(ctx, `
		UPDATE conversations
		SET title = ?, model = ?, created_at = ?, updated_at = ?, archived_at = ?, deleted_at = ?
		WHERE id = ?
	`, conv.Title, conv.Model, conv.CreatedAt.UnixMilli(), conv.UpdatedAt.UnixMilli(), nil, nil, conv.ID)
	if err != nil {
		return fmt.Errorf("failed to update conversation: %w", err)
	}

	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to check rows affected: %w", err)
	}

	if rowsAffected == 0 {
		_, err = r.db.ExecContext(ctx, `
			INSERT INTO conversations (id, title, model, created_at, updated_at, archived_at, deleted_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)
		`, conv.ID, conv.Title, conv.Model, conv.CreatedAt.UnixMilli(), conv.UpdatedAt.UnixMilli(), nil, nil)
		if err != nil {
			return fmt.Errorf("failed to insert conversation: %w", err)
		}
	}
	return nil
}

// GetByID 按 ID 查询会话（不包含已软删除的）。
func (r *ConversationRepoSQLite) GetByID(ctx context.Context, id models.ConversationID) (*entity.Conversation, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT id, title, model, created_at, updated_at
		FROM conversations
		WHERE id = ? AND deleted_at IS NULL
	`, id)

	var conv entity.Conversation
	var createdAt, updatedAt int64
	if err := row.Scan(&conv.ID, &conv.Title, &conv.Model, &createdAt, &updatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("conversation %s not found: %w", id, entity.ErrNotFound)
		}
		return nil, fmt.Errorf("failed to get conversation: %w", err)
	}
	conv.CreatedAt = time.UnixMilli(createdAt)
	conv.UpdatedAt = time.UnixMilli(updatedAt)
	conv.Messages = make([]entity.Message, 0)
	return &conv, nil
}

// ListRecent 查询最近的会话列表（不包含已软删除的）。
func (r *ConversationRepoSQLite) ListRecent(ctx context.Context, limit int) ([]*entity.Conversation, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, title, model, created_at, updated_at
		FROM conversations
		WHERE deleted_at IS NULL
		ORDER BY updated_at DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to list conversations: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var result []*entity.Conversation
	for rows.Next() {
		var conv entity.Conversation
		var createdAt, updatedAt int64
		if err := rows.Scan(&conv.ID, &conv.Title, &conv.Model, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("failed to scan conversation: %w", err)
		}
		conv.CreatedAt = time.UnixMilli(createdAt)
		conv.UpdatedAt = time.UnixMilli(updatedAt)
		conv.Messages = make([]entity.Message, 0)
		result = append(result, &conv)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate conversations: %w", err)
	}
	return result, nil
}

// ListDeleted 查询已软删除的会话列表（回收站）。
func (r *ConversationRepoSQLite) ListDeleted(ctx context.Context, limit int) ([]*entity.Conversation, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, title, model, created_at, updated_at, deleted_at
		FROM conversations
		WHERE deleted_at IS NOT NULL
		ORDER BY deleted_at DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to list deleted conversations: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var result []*entity.Conversation
	for rows.Next() {
		var conv entity.Conversation
		var createdAt, updatedAt, deletedAt int64
		if err := rows.Scan(&conv.ID, &conv.Title, &conv.Model, &createdAt, &updatedAt, &deletedAt); err != nil {
			return nil, fmt.Errorf("failed to scan deleted conversation: %w", err)
		}
		conv.CreatedAt = time.UnixMilli(createdAt)
		conv.UpdatedAt = time.UnixMilli(updatedAt)
		dt := time.UnixMilli(deletedAt)
		conv.DeletedAt = new(time.Time)
		*conv.DeletedAt = dt
		conv.Messages = make([]entity.Message, 0)
		result = append(result, &conv)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate deleted conversations: %w", err)
	}
	return result, nil
}

// Delete 软删除会话。使用显式事务确保写操作在单连接上完成并提交，
// 避免多连接连接池下的读不一致问题。
func (r *ConversationRepoSQLite) Delete(ctx context.Context, id models.ConversationID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction for soft delete: %w", err)
	}
	defer func() {
		// 事务已提交后 Rollback 会返回 sql.ErrTxDone，属正常情况
		_ = tx.Rollback()
	}()

	_, err = tx.ExecContext(ctx, `
		UPDATE conversations SET deleted_at = ?,
			title_state = CASE WHEN title_state LIKE 'claim:%' THEN 'dropped' ELSE title_state END
		WHERE id = ?
	`, time.Now().UnixMilli(), id)
	if err != nil {
		return fmt.Errorf("failed to soft delete conversation: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit soft delete transaction: %w", err)
	}
	return nil
}

// ArchiveOlderThan 将 cutoff 时间之前更新的所有未删除会话移入回收站（软删除）。
// 与用户手动删除共用 deleted_at 语义，确保 cleanup 流程统一。
func (r *ConversationRepoSQLite) ArchiveOlderThan(ctx context.Context, cutoff time.Time) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE conversations SET deleted_at = ?
		WHERE updated_at < ? AND deleted_at IS NULL
	`, time.Now().UnixMilli(), cutoff.UnixMilli())
	if err != nil {
		return fmt.Errorf("failed to archive conversations older than %v: %w", cutoff, err)
	}
	return nil
}

// Restore 恢复被软删除或归档的会话。
func (r *ConversationRepoSQLite) Restore(ctx context.Context, id models.ConversationID) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE conversations SET deleted_at = NULL, archived_at = NULL WHERE id = ?
	`, id)
	if err != nil {
		return fmt.Errorf("failed to restore conversation %s: %w", id, err)
	}
	return nil
}

// HardDelete 永久删除指定会话。
func (r *ConversationRepoSQLite) HardDelete(ctx context.Context, id models.ConversationID) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM conversations WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("failed to hard delete conversation %s: %w", id, err)
	}
	return nil
}

// PermanentlyDeleteOlderThan 永久删除早于 cutoff 的已软删除会话。
func (r *ConversationRepoSQLite) PermanentlyDeleteOlderThan(ctx context.Context, cutoff time.Time) error {
	_, err := r.db.ExecContext(ctx, `
		DELETE FROM conversations WHERE deleted_at IS NOT NULL AND deleted_at < ?
	`, cutoff.UnixMilli())
	if err != nil {
		return fmt.Errorf("failed to permanently delete conversations older than %v: %w", cutoff, err)
	}
	return nil
}

// UpdateTimestamp 仅更新会话的 updated_at 时间戳。
func (r *ConversationRepoSQLite) UpdateTimestamp(ctx context.Context, id models.ConversationID, updatedAt time.Time) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE conversations SET updated_at = ? WHERE id = ?
	`, updatedAt.UnixMilli(), id)
	if err != nil {
		return fmt.Errorf("failed to update timestamp for conversation %s: %w", id, err)
	}
	return nil
}

// ClaimAutoTitle 认领一个仍为默认标题、从未排过自动标题的会话。
func (r *ConversationRepoSQLite) ClaimAutoTitle(ctx context.Context, id models.ConversationID, claim string) (bool, error) {
	return r.changedOne(ctx, "claim auto title", `
		UPDATE conversations SET title_state = ?
		WHERE id = ? AND title_state = '' AND title = '' AND deleted_at IS NULL
	`, claim, id)
}

// ApplyAutoTitle 仅当认领仍有效时写入标题。
func (r *ConversationRepoSQLite) ApplyAutoTitle(ctx context.Context, id models.ConversationID, claim, title string) (bool, error) {
	return r.changedOne(ctx, "apply auto title", `
		UPDATE conversations SET title = ?, title_state = 'auto'
		WHERE id = ? AND title_state = ? AND deleted_at IS NULL
	`, title, id, claim)
}

// RenameTitle 写入手动标题；与默认值相同也视为用户的选择。
func (r *ConversationRepoSQLite) RenameTitle(ctx context.Context, id models.ConversationID, title string) error {
	changed, err := r.changedOne(ctx, "rename conversation", `
		UPDATE conversations SET title = ?, title_state = 'manual' WHERE id = ?
	`, title, id)
	if err == nil && !changed {
		return fmt.Errorf("conversation %s not found: %w", id, entity.ErrNotFound)
	}
	return err
}

func (r *ConversationRepoSQLite) changedOne(ctx context.Context, action, query string, args ...any) (bool, error) {
	result, err := r.db.ExecContext(ctx, query, args...)
	if err != nil {
		return false, fmt.Errorf("failed to %s: %w", action, err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to %s: %w", action, err)
	}
	return rows == 1, nil
}
