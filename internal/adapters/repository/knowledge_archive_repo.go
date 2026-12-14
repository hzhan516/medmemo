package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/domain/repository"
	"github.com/viant/sqlite-vec/vector"
)

var _ repository.KnowledgeArchiveRepository = (*KnowledgeRepoSQLite)(nil)

func (r *KnowledgeRepoSQLite) inTx(ctx context.Context, work func(*sql.Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin knowledge transaction: %w", err)
	}
	if err := work(tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit knowledge transaction: %w", err)
	}
	return nil
}

// inBulkTx 用于整库写入。默认情况下写入超过页缓存后会提前取得排他锁并持有到提交，
// 期间检索全部被挡住；禁止落盘后读者只在提交瞬间等待，代价是改动页暂存内存。
func (r *KnowledgeRepoSQLite) inBulkTx(ctx context.Context, work func(*sql.Tx) error) (err error) {
	conn, err := r.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("failed to reserve a connection: %w", err)
	}
	defer func() { err = errors.Join(err, conn.Close()) }()
	if _, err := conn.ExecContext(ctx, "PRAGMA cache_spill = OFF"); err != nil {
		return fmt.Errorf("failed to keep the bulk write in memory: %w", err)
	}
	// 连接归还连接池前恢复默认值。
	defer func() {
		_, resetErr := conn.ExecContext(context.WithoutCancel(ctx), "PRAGMA cache_spill = ON")
		err = errors.Join(err, resetErr)
	}()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin knowledge transaction: %w", err)
	}
	if err := work(tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit knowledge transaction: %w", err)
	}
	return nil
}

// ReadArchive 在一个事务内读出全部文档、片段和向量。
func (r *KnowledgeRepoSQLite) ReadArchive(ctx context.Context) ([]entity.ArchivedDocument, error) {
	var documents []entity.ArchivedDocument
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		var err error
		if documents, err = r.readDocuments(ctx, tx); err != nil {
			return err
		}
		return readChunks(ctx, tx, documents)
	})
	return documents, err
}

func (r *KnowledgeRepoSQLite) readDocuments(ctx context.Context, tx *sql.Tx) (documents []entity.ArchivedDocument, err error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT document_id, title, source_type, citation, url, language, checksum, metadata_json, created_at, updated_at
		FROM knowledge_documents ORDER BY created_at, document_id`)
	if err != nil {
		return nil, fmt.Errorf("failed to read documents: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		doc, err := r.scanDocument(rows)
		if err != nil {
			return nil, err
		}
		documents = append(documents, entity.ArchivedDocument{Document: *doc})
	}
	return documents, rows.Err()
}

func readChunks(ctx context.Context, tx *sql.Tx, documents []entity.ArchivedDocument) (err error) {
	byID := make(map[string]*entity.ArchivedDocument, len(documents))
	for i := range documents {
		byID[documents[i].Document.DocumentID] = &documents[i]
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT c.chunk_id, c.document_id, c.chunk_index, c.content, c.token_count, c.metadata_json, c.created_at,
		       e.model_version, e.embedding
		FROM knowledge_chunks c LEFT JOIN knowledge_embeddings e ON e.chunk_id = c.chunk_id
		ORDER BY c.document_id, c.chunk_index`)
	if err != nil {
		return fmt.Errorf("failed to read chunks: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var chunk entity.ArchivedChunk
		var documentID string
		var createdAt int64
		var model sql.NullString
		var blob []byte
		if err := rows.Scan(&chunk.ChunkID, &documentID, &chunk.ChunkIndex, &chunk.Content, &chunk.TokenCount,
			&chunk.MetadataJSON, &createdAt, &model, &blob); err != nil {
			return fmt.Errorf("failed to scan chunk: %w", err)
		}
		chunk.CreatedAt = time.UnixMilli(createdAt)
		if model.Valid {
			values, err := vector.DecodeEmbedding(blob)
			if err != nil {
				return fmt.Errorf("failed to decode vector of chunk %s: %w", chunk.ChunkID, err)
			}
			chunk.Embedding = &entity.ArchivedEmbedding{ModelVersion: model.String, Vector: values}
		}
		if doc := byID[documentID]; doc != nil {
			doc.Chunks = append(doc.Chunks, chunk)
		}
	}
	return rows.Err()
}

// ReplaceArchive 原子地用给定内容替换整个知识库。
func (r *KnowledgeRepoSQLite) ReplaceArchive(ctx context.Context, documents []entity.ArchivedDocument, index []entity.ChunkIndexEntry) error {
	return r.inBulkTx(ctx, func(tx *sql.Tx) error {
		for _, table := range []string{"knowledge_terms", "knowledge_embeddings", "knowledge_chunks", "knowledge_documents"} {
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+table); err != nil {
				return fmt.Errorf("failed to clear %s: %w", table, err)
			}
		}
		for _, doc := range documents {
			if err := insertDocument(ctx, tx, doc); err != nil {
				return err
			}
		}
		return writeIndex(ctx, tx, index)
	})
}

func insertDocument(ctx context.Context, tx *sql.Tx, archived entity.ArchivedDocument) error {
	doc := archived.Document
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO knowledge_documents
		(document_id, title, source_type, citation, url, language, checksum, metadata_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		doc.DocumentID, doc.Title, string(doc.SourceType), doc.Citation, doc.URL, doc.Language, doc.Checksum,
		doc.MetadataJSON, doc.CreatedAt.UnixMilli(), doc.UpdatedAt.UnixMilli()); err != nil {
		return fmt.Errorf("failed to restore document %s: %w", doc.DocumentID, err)
	}
	for _, c := range archived.Chunks {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO knowledge_chunks (chunk_id, document_id, chunk_index, content, token_count, metadata_json, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			c.ChunkID, doc.DocumentID, c.ChunkIndex, c.Content, c.TokenCount, c.MetadataJSON, c.CreatedAt.UnixMilli()); err != nil {
			return fmt.Errorf("failed to restore chunk %s: %w", c.ChunkID, err)
		}
	}
	return nil
}

const (
	indexSwapBatch = 200
	// SQLite 的锁等待是轮询，批次之间不留空隙会让其他写入方一直抢不到。
	indexSwapPause = 50 * time.Millisecond
)

// ReplaceIndex 分批换入已经算好的索引。每个片段的词项和向量在同一事务内替换，
// 检索任何时刻看到的都是完整的旧索引或新索引；分批是为了不长时间占住写锁。
func (r *KnowledgeRepoSQLite) ReplaceIndex(ctx context.Context, index []entity.ChunkIndexEntry) error {
	for start := 0; start < len(index); start += indexSwapBatch {
		batch := index[start:min(start+indexSwapBatch, len(index))]
		if err := r.inTx(ctx, func(tx *sql.Tx) error { return writeIndex(ctx, tx, batch) }); err != nil {
			return fmt.Errorf("failed to swap index after %d of %d chunks: %w", start, len(index), err)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("index swap interrupted: %w", ctx.Err())
		case <-time.After(indexSwapPause):
		}
	}
	return nil
}

// indexWriter 复用预编译语句：逐行重新解析会让持锁时间成倍增加。
type indexWriter struct {
	exists, clearTerms, addTerm, putVector *sql.Stmt
}

func newIndexWriter(ctx context.Context, tx *sql.Tx) (*indexWriter, error) {
	w := &indexWriter{}
	for target, query := range map[**sql.Stmt]string{
		&w.exists:     `SELECT COUNT(*) FROM knowledge_chunks WHERE chunk_id = ?`,
		&w.clearTerms: `DELETE FROM knowledge_terms WHERE chunk_id = ?`,
		&w.addTerm:    `INSERT INTO knowledge_terms (term, chunk_id, tf, document_id) VALUES (?, ?, ?, ?)`,
		&w.putVector: `INSERT OR REPLACE INTO knowledge_embeddings (chunk_id, model_version, dimension, embedding, created_at)
			VALUES (?, ?, ?, ?, ?)`,
	} {
		statement, err := tx.PrepareContext(ctx, query) // 事务结束时由驱动关闭
		if err != nil {
			return nil, fmt.Errorf("failed to prepare index statement: %w", err)
		}
		*target = statement
	}
	return w, nil
}

func writeIndex(ctx context.Context, tx *sql.Tx, index []entity.ChunkIndexEntry) error {
	w, err := newIndexWriter(ctx, tx)
	if err != nil {
		return err
	}
	for _, entry := range index {
		var exists int
		if err := w.exists.QueryRowContext(ctx, entry.ChunkID).Scan(&exists); err != nil {
			return fmt.Errorf("failed to check chunk %s: %w", entry.ChunkID, err)
		}
		if exists == 0 {
			continue
		}
		if err := w.terms(ctx, entry); err != nil {
			return err
		}
		if err := w.vector(ctx, entry); err != nil {
			return err
		}
	}
	return nil
}

func (w *indexWriter) terms(ctx context.Context, entry entity.ChunkIndexEntry) error {
	if _, err := w.clearTerms.ExecContext(ctx, entry.ChunkID); err != nil {
		return fmt.Errorf("failed to clear terms of chunk %s: %w", entry.ChunkID, err)
	}
	for term, frequency := range entry.Terms {
		if _, err := w.addTerm.ExecContext(ctx, term, entry.ChunkID, frequency, entry.DocumentID); err != nil {
			return fmt.Errorf("failed to write terms of chunk %s: %w", entry.ChunkID, err)
		}
	}
	return nil
}

func (w *indexWriter) vector(ctx context.Context, entry entity.ChunkIndexEntry) error {
	if entry.Embedding == nil {
		return nil
	}
	blob, err := vector.EncodeEmbedding(entry.Embedding.Vector)
	if err != nil {
		return fmt.Errorf("failed to encode vector of chunk %s: %w", entry.ChunkID, err)
	}
	if _, err := w.putVector.ExecContext(ctx,
		entry.ChunkID, entry.Embedding.ModelVersion, len(entry.Embedding.Vector), blob, time.Now().UnixMilli()); err != nil {
		return fmt.Errorf("failed to write vector of chunk %s: %w", entry.ChunkID, err)
	}
	return nil
}

// SaveSnapshot 保存一个历史版本。
func (r *KnowledgeRepoSQLite) SaveSnapshot(ctx context.Context, s entity.KnowledgeSnapshot, payload []byte) error {
	if _, err := r.db.ExecContext(ctx, `
		INSERT INTO knowledge_snapshots (snapshot_id, note, documents, payload, created_at) VALUES (?, ?, ?, ?, ?)`,
		s.ID, s.Note, s.Documents, payload, s.CreatedAt.UnixNano()); err != nil {
		return fmt.Errorf("failed to save snapshot: %w", err)
	}
	return nil
}

// ListSnapshots 按时间倒序列出历史版本。
func (r *KnowledgeRepoSQLite) ListSnapshots(ctx context.Context) (snapshots []entity.KnowledgeSnapshot, err error) {
	rows, err := r.db.QueryContext(ctx, `SELECT snapshot_id, note, documents, created_at FROM knowledge_snapshots ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("failed to list snapshots: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var s entity.KnowledgeSnapshot
		var createdAt int64
		if err := rows.Scan(&s.ID, &s.Note, &s.Documents, &createdAt); err != nil {
			return nil, fmt.Errorf("failed to scan snapshot: %w", err)
		}
		s.CreatedAt = time.Unix(0, createdAt)
		snapshots = append(snapshots, s)
	}
	return snapshots, rows.Err()
}

// LoadSnapshot 读取历史版本内容。
func (r *KnowledgeRepoSQLite) LoadSnapshot(ctx context.Context, id string) ([]byte, error) {
	var payload []byte
	if err := r.db.QueryRowContext(ctx, `SELECT payload FROM knowledge_snapshots WHERE snapshot_id = ?`, id).Scan(&payload); err != nil {
		return nil, fmt.Errorf("failed to load snapshot %s: %w", id, err)
	}
	return payload, nil
}

// DeleteSnapshot 删除历史版本。
func (r *KnowledgeRepoSQLite) DeleteSnapshot(ctx context.Context, id string) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM knowledge_snapshots WHERE snapshot_id = ?`, id); err != nil {
		return fmt.Errorf("failed to delete snapshot %s: %w", id, err)
	}
	return nil
}

// PurgeSnapshotsBefore 删除早于 cutoff 的历史版本。
func (r *KnowledgeRepoSQLite) PurgeSnapshotsBefore(ctx context.Context, cutoff time.Time) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM knowledge_snapshots WHERE created_at < ?`, cutoff.UnixNano()); err != nil {
		return fmt.Errorf("failed to expire snapshots: %w", err)
	}
	return nil
}
