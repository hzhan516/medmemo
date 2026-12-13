package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	domainRepo "github.com/hzhan516/medmemo/internal/domain/repository"
)

var _ domainRepo.FactCurator = (*FactRepoSQLite)(nil)

// ListFacts 按条件分页查询事实。
func (r *FactRepoSQLite) ListFacts(ctx context.Context, q domainRepo.FactQuery) ([]*entity.ExtractedFact, error) {
	byConfidence := q.SortBy == domainRepo.SortByConfidence
	rows, err := r.db.QueryContext(ctx, `
		SELECT `+factColumns+`
		FROM extracted_facts
		WHERE (? = '' OR status = ?) AND (? = '' OR fact_type = ?)
		ORDER BY CASE WHEN ? THEN confidence END DESC, created_at DESC, fact_id
		LIMIT ? OFFSET ?
	`, q.Status, q.Status, q.FactType, q.FactType, byConfidence, q.Limit, q.Offset)
	if err != nil {
		return nil, fmt.Errorf("failed to list facts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return scanFacts(rows)
}

// Revise 在同一事务里归档旧内容并写入新内容。
func (r *FactRepoSQLite) Revise(ctx context.Context, f *entity.ExtractedFact) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin revision: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // 提交成功后为空操作

	archived, err := tx.ExecContext(ctx, `
		INSERT INTO fact_versions (fact_id, subject, predicate, object, confidence, fact_type, replaced_at)
		SELECT fact_id, subject, predicate, object, confidence, fact_type, ?
		FROM extracted_facts WHERE fact_id = ?
	`, time.Now().UnixMilli(), f.FactID)
	if err != nil {
		return fmt.Errorf("failed to archive fact: %w", err)
	}
	if n, err := archived.RowsAffected(); err != nil {
		return fmt.Errorf("failed to confirm archive: %w", err)
	} else if n == 0 {
		return fmt.Errorf("fact %s: %w", f.FactID, entity.ErrFactNotFound)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE extracted_facts SET subject = ?, predicate = ?, object = ?, confidence = ?, fact_type = ?, is_sensitive = ?
		WHERE fact_id = ?
	`, f.Subject, f.Predicate, f.Object, f.Confidence, f.FactType, boolToInt(f.IsSensitive), f.FactID); err != nil {
		return fmt.Errorf("failed to revise fact: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit revision: %w", err)
	}
	return nil
}

// Versions 按时间倒序返回旧版本。
func (r *FactRepoSQLite) Versions(ctx context.Context, factID string) ([]entity.FactVersion, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT subject, predicate, object, confidence, fact_type, replaced_at
		FROM fact_versions WHERE fact_id = ? ORDER BY replaced_at DESC, id DESC
	`, factID)
	if err != nil {
		return nil, fmt.Errorf("failed to list fact versions: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var versions []entity.FactVersion
	for rows.Next() {
		var v entity.FactVersion
		var replaced int64
		if err := rows.Scan(&v.Subject, &v.Predicate, &v.Object, &v.Confidence, &v.FactType, &replaced); err != nil {
			return nil, fmt.Errorf("failed to scan fact version: %w", err)
		}
		v.ReplacedAt = time.UnixMilli(replaced).UTC()
		versions = append(versions, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read fact versions: %w", err)
	}
	return versions, nil
}

// Sources 返回产生该事实的用户原话，已删除对话中的内容不返回。
func (r *FactRepoSQLite) Sources(ctx context.Context, factID string) ([]entity.FactSource, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT d.session_id, d.content, d.timestamp
		FROM extracted_facts f, json_each(f.source_msg_ids) s
		JOIN raw_dialogues d ON d.message_id = s.value
		JOIN conversations c ON c.id = d.session_id AND c.deleted_at IS NULL
		WHERE f.fact_id = ?
		ORDER BY d.timestamp
	`, factID)
	if err != nil {
		return nil, fmt.Errorf("failed to list fact sources: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var sources []entity.FactSource
	for rows.Next() {
		var s entity.FactSource
		var said int64
		if err := rows.Scan(&s.ConversationID, &s.Content, &said); err != nil {
			return nil, fmt.Errorf("failed to scan fact source: %w", err)
		}
		s.SaidAt = time.UnixMilli(said).UTC()
		sources = append(sources, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read fact sources: %w", err)
	}
	return sources, nil
}
