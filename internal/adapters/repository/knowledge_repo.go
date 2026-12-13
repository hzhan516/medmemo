// Package repository 实现数据持久化适配器。
package repository

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/domain/repository"
	"github.com/hzhan516/medmemo/internal/infrastructure/database"
	"github.com/viant/sqlite-vec/vector"
)

// KnowledgeRepoSQLite 基于 SQLite/SQLCipher 的知识库实现。
type KnowledgeRepoSQLite struct {
	db                 *sql.DB
	vectorSQLAvailable bool
}

// NewKnowledgeRepoSQLite 构造函数。
func NewKnowledgeRepoSQLite(connector database.DBConnector) *KnowledgeRepoSQLite {
	db := connector.DB()
	return &KnowledgeRepoSQLite{db: db, vectorSQLAvailable: detectVectorSQLAvailable(db)}
}

// SaveDocument 保存或更新文档。
func (r *KnowledgeRepoSQLite) SaveDocument(ctx context.Context, doc *entity.KnowledgeDocument) error {
	now := doc.UpdatedAt.UnixMilli()
	_, err := r.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO knowledge_documents
		(document_id, title, source_type, citation, url, language, checksum, metadata_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, doc.DocumentID, doc.Title, string(doc.SourceType), doc.Citation, doc.URL, doc.Language, doc.Checksum, doc.MetadataJSON, doc.CreatedAt.UnixMilli(), now)
	if err != nil {
		return fmt.Errorf("failed to save knowledge document: %w", err)
	}
	return nil
}

// SaveChunks 批量保存片段。
func (r *KnowledgeRepoSQLite) SaveChunks(ctx context.Context, chunks []*entity.KnowledgeChunk) error {
	if len(chunks) == 0 {
		return nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin chunks transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT OR REPLACE INTO knowledge_chunks
		(chunk_id, document_id, chunk_index, content, token_count, metadata_json, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return fmt.Errorf("failed to prepare chunks statement: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	for _, c := range chunks {
		if _, err := stmt.ExecContext(ctx, c.ChunkID, c.DocumentID, c.ChunkIndex, c.Content, c.TokenCount, c.MetadataJSON, c.CreatedAt.UnixMilli()); err != nil {
			return fmt.Errorf("failed to save chunk %s: %w", c.ChunkID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit chunks transaction: %w", err)
	}
	return nil
}

// FindDocument 按 ID 查询文档。
func (r *KnowledgeRepoSQLite) FindDocument(ctx context.Context, id string) (*entity.KnowledgeDocument, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT document_id, title, source_type, citation, url, language, checksum, metadata_json, created_at, updated_at
		FROM knowledge_documents
		WHERE document_id = ?
	`, id)
	return r.scanDocument(row)
}

// ListDocuments 列出全部文档。
func (r *KnowledgeRepoSQLite) ListDocuments(ctx context.Context) ([]*entity.KnowledgeDocument, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT document_id, title, source_type, citation, url, language, checksum, metadata_json, created_at, updated_at
		FROM knowledge_documents
		ORDER BY updated_at DESC
	`)
	if err != nil {
		return nil, fmt.Errorf("failed to list knowledge documents: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var result []*entity.KnowledgeDocument
	for rows.Next() {
		doc, err := r.scanDocument(rows)
		if err != nil {
			return nil, fmt.Errorf("failed to scan knowledge document: %w", err)
		}
		result = append(result, doc)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate knowledge documents: %w", err)
	}
	return result, nil
}

// DeleteDocument 级联删除文档及其关联数据。
func (r *KnowledgeRepoSQLite) DeleteDocument(ctx context.Context, id string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin delete transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_terms WHERE document_id = ?`, id); err != nil {
		return fmt.Errorf("failed to delete knowledge terms: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_embeddings WHERE chunk_id IN (SELECT chunk_id FROM knowledge_chunks WHERE document_id = ?)`, id); err != nil {
		return fmt.Errorf("failed to delete knowledge embeddings: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_chunks WHERE document_id = ?`, id); err != nil {
		return fmt.Errorf("failed to delete knowledge chunks: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_documents WHERE document_id = ?`, id); err != nil {
		return fmt.Errorf("failed to delete knowledge document: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit delete transaction: %w", err)
	}
	return nil
}

// FindDocumentByChecksum 按 checksum 查询文档。
func (r *KnowledgeRepoSQLite) FindDocumentByChecksum(ctx context.Context, checksum string) (*entity.KnowledgeDocument, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT document_id, title, source_type, citation, url, language, checksum, metadata_json, created_at, updated_at
		FROM knowledge_documents
		WHERE checksum = ?
	`, checksum)
	return r.scanDocument(row)
}

// CountChunks 返回片段总数。
func (r *KnowledgeRepoSQLite) CountChunks(ctx context.Context) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM knowledge_chunks`).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("failed to count chunks: %w", err)
	}
	return count, nil
}

// CountTermDF 返回词项的文档频率。
func (r *KnowledgeRepoSQLite) CountTermDF(ctx context.Context, term string) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT chunk_id) FROM knowledge_terms WHERE term = ?`, term).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("failed to count term df: %w", err)
	}
	return count, nil
}

// AverageChunkTokenCount 返回平均 token 数。
func (r *KnowledgeRepoSQLite) AverageChunkTokenCount(ctx context.Context) (float64, error) {
	var avg sql.NullFloat64
	err := r.db.QueryRowContext(ctx, `SELECT AVG(token_count) FROM knowledge_chunks`).Scan(&avg)
	if err != nil {
		return 0, fmt.Errorf("failed to get average chunk token count: %w", err)
	}
	if !avg.Valid {
		return 0, nil
	}
	return avg.Float64, nil
}

// GetChunkTokenCount 返回指定片段的 token 数。
func (r *KnowledgeRepoSQLite) GetChunkTokenCount(ctx context.Context, chunkID string) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx, `SELECT token_count FROM knowledge_chunks WHERE chunk_id = ?`, chunkID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("failed to get chunk token count: %w", err)
	}
	return count, nil
}

const (
	bm25K1 = 1.5
	bm25B  = 0.75
)

// SearchKeyword 基于 BM25-like 评分检索；limit <= 0 表示返回全部命中。
func (r *KnowledgeRepoSQLite) SearchKeyword(ctx context.Context, terms []string, limit int) (results []*repository.KnowledgeSearchResult, err error) {
	ranking, args, err := r.rankingQuery(ctx, terms, limit)
	if err != nil || ranking == "" {
		return nil, err
	}
	// 只为排名靠前的片段读取正文；逐词读取全部命中正文在 1 万篇时需要数秒。
	rows, err := r.db.QueryContext(ctx, `SELECT c.chunk_id, c.document_id, c.chunk_index, c.content, ranked.score
		FROM (`+ranking+`) AS ranked JOIN knowledge_chunks c ON c.chunk_id = ranked.chunk_id
		ORDER BY ranked.score DESC, c.chunk_id`, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to rank keyword matches: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		result := &repository.KnowledgeSearchResult{SourceType: "keyword"}
		if err := rows.Scan(&result.ChunkID, &result.DocumentID, &result.ChunkIndex, &result.Content, &result.Score); err != nil {
			return nil, fmt.Errorf("failed to scan keyword match: %w", err)
		}
		results = append(results, result)
	}
	return results, rows.Err()
}

// rankingQuery 构造在数据库内完成 BM25 汇总的查询；没有任何词项命中时返回空串。
func (r *KnowledgeRepoSQLite) rankingQuery(ctx context.Context, terms []string, limit int) (string, []any, error) {
	if len(terms) == 0 {
		return "", nil, nil
	}
	total, err := r.CountChunks(ctx)
	if err != nil {
		return "", nil, fmt.Errorf("failed to count chunks for keyword search: %w", err)
	}
	averageLength, err := r.AverageChunkTokenCount(ctx)
	if err != nil {
		return "", nil, fmt.Errorf("failed to get average chunk length for keyword search: %w", err)
	}
	frequencies, err := r.documentFrequencies(ctx, terms)
	if err != nil || len(frequencies) == 0 {
		return "", nil, err
	}
	var values []string
	var args []any
	for term, df := range frequencies {
		values = append(values, "(?, ?)")
		args = append(args, term, math.Log((float64(total)-float64(df)+0.5)/(float64(df)+0.5)+1))
	}
	if limit <= 0 {
		limit = -1
	}
	args = append(args, bm25K1+1, bm25K1, 1-bm25B, bm25B, max(averageLength, 1), limit)
	// 拼接的只有占位符；CROSS JOIN 固定以检索词驱动词项索引。
	return `WITH query(term, idf) AS (VALUES ` + strings.Join(values, ",") + `)
		SELECT t.chunk_id AS chunk_id,
			SUM(query.idf * t.tf * ? / (t.tf + ? * (? + ? * c.token_count / ?))) AS score
		FROM query
		CROSS JOIN knowledge_terms t ON t.term = query.term
		CROSS JOIN knowledge_chunks c INDEXED BY idx_knowledge_chunks_length ON c.chunk_id = t.chunk_id
		GROUP BY t.chunk_id ORDER BY score DESC, t.chunk_id LIMIT ?`, args, nil
}

func (r *KnowledgeRepoSQLite) documentFrequencies(ctx context.Context, terms []string) (frequencies map[string]int, err error) {
	args := make([]any, len(terms))
	for i, term := range terms {
		args[i] = term
	}
	rows, err := r.db.QueryContext(ctx, `SELECT term, COUNT(*) FROM knowledge_terms WHERE term IN (`+
		strings.TrimSuffix(strings.Repeat("?,", len(terms)), ",")+`) GROUP BY term`, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to count document frequencies: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	frequencies = map[string]int{}
	for rows.Next() {
		var term string
		var count int
		if err := rows.Scan(&term, &count); err != nil {
			return nil, fmt.Errorf("failed to scan document frequency: %w", err)
		}
		frequencies[term] = count
	}
	return frequencies, rows.Err()
}

// SaveEmbedding 保存片段向量。
func (r *KnowledgeRepoSQLite) SaveEmbedding(ctx context.Context, chunkID, modelVersion string, dimension int, embedding []float32) error {
	buf := new(bytes.Buffer)
	for _, v := range embedding {
		if err := binary.Write(buf, binary.LittleEndian, v); err != nil {
			return fmt.Errorf("failed to serialize embedding: %w", err)
		}
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO knowledge_embeddings (chunk_id, model_version, dimension, embedding, created_at)
		VALUES (?, ?, ?, ?, ?)
	`, chunkID, modelVersion, dimension, buf.Bytes(), time.Now().UnixMilli())
	if err != nil {
		return fmt.Errorf("failed to save embedding: %w", err)
	}
	return nil
}

// SearchVector 基于余弦相似度检索；sqlite-vec 不可用时在 Go 端计算兜底。
func (r *KnowledgeRepoSQLite) SearchVector(ctx context.Context, embedding []float32, limit int) ([]*repository.KnowledgeSearchResult, error) {
	if len(embedding) == 0 {
		return nil, nil
	}
	if r.vectorSQLAvailable {
		return r.searchVectorSQL(ctx, embedding, limit)
	}
	return r.searchVectorGo(ctx, embedding, limit)
}

// searchVectorSQL 通过 sqlite-vec 的 vec_cosine 计算相似度并排序。
func (r *KnowledgeRepoSQLite) searchVectorSQL(ctx context.Context, embedding []float32, limit int) ([]*repository.KnowledgeSearchResult, error) {
	queryBlob, err := vector.EncodeEmbedding(embedding)
	if err != nil {
		return nil, fmt.Errorf("failed to encode query vector: %w", err)
	}

	limitClause := ""
	// 换模型后旧向量维度不同，参与运算会使整个查询报错
	args := []any{queryBlob, len(embedding)}
	if limit > 0 {
		limitClause = "LIMIT ?"
		args = append(args, limit)
	}

	rows, err := r.db.QueryContext(ctx, fmt.Sprintf(`
		SELECT e.chunk_id, c.document_id, c.chunk_index, c.content, vec_cosine(?, e.embedding) AS score
		FROM knowledge_embeddings e
		JOIN knowledge_chunks c ON e.chunk_id = c.chunk_id
		WHERE e.dimension = ?
		ORDER BY score DESC
		%s
	`, limitClause), args...)
	if err != nil {
		return nil, fmt.Errorf("failed to execute vector search: %w", err)
	}
	defer func() { _ = rows.Close() }()

	return r.scanVectorResults(rows)
}

// searchVectorGo 在 sqlite-vec 不可用时用 Go 计算余弦相似度，避免功能完全退化。
func (r *KnowledgeRepoSQLite) searchVectorGo(ctx context.Context, embedding []float32, limit int) ([]*repository.KnowledgeSearchResult, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT e.chunk_id, c.document_id, c.chunk_index, c.content, e.embedding
		FROM knowledge_embeddings e
		JOIN knowledge_chunks c ON e.chunk_id = c.chunk_id
	`)
	if err != nil {
		return nil, fmt.Errorf("failed to list embeddings: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var results []*repository.KnowledgeSearchResult
	for rows.Next() {
		var chunkID, documentID, content string
		var chunkIndex int
		var embeddingBytes []byte
		if err := rows.Scan(&chunkID, &documentID, &chunkIndex, &content, &embeddingBytes); err != nil {
			return nil, fmt.Errorf("failed to scan embedding row: %w", err)
		}
		vec, err := vector.DecodeEmbedding(embeddingBytes)
		if err != nil || len(vec) == 0 {
			continue
		}
		score, err := cosineSimilarity(embedding, vec)
		if err != nil {
			continue
		}
		results = append(results, &repository.KnowledgeSearchResult{
			ChunkID:    chunkID,
			ChunkIndex: chunkIndex,
			DocumentID: documentID,
			Content:    content,
			Score:      score,
			SourceType: "vector",
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate embeddings: %w", err)
	}

	sort.Slice(results, func(i, j int) bool { return results[i].Score > results[j].Score })
	if limit > 0 && limit < len(results) {
		results = results[:limit]
	}
	return results, nil
}

// scanVectorResults 扫描向量搜索结果行。
func (r *KnowledgeRepoSQLite) scanVectorResults(rows *sql.Rows) ([]*repository.KnowledgeSearchResult, error) {
	var results []*repository.KnowledgeSearchResult
	for rows.Next() {
		var chunkID, documentID, content string
		var chunkIndex int
		var score float64
		if err := rows.Scan(&chunkID, &documentID, &chunkIndex, &content, &score); err != nil {
			return nil, fmt.Errorf("failed to scan vector result: %w", err)
		}
		results = append(results, &repository.KnowledgeSearchResult{
			ChunkID:    chunkID,
			ChunkIndex: chunkIndex,
			DocumentID: documentID,
			Content:    content,
			Score:      score,
			SourceType: "vector",
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate vector results: %w", err)
	}
	return results, nil
}

// SaveTerms 保存片段词项频率。
func (r *KnowledgeRepoSQLite) SaveTerms(ctx context.Context, chunkID, documentID string, termFreq map[string]int) error {
	if len(termFreq) == 0 {
		return nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin terms transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_terms WHERE chunk_id = ?`, chunkID); err != nil {
		return fmt.Errorf("failed to clear old terms: %w", err)
	}

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO knowledge_terms (term, chunk_id, tf, document_id)
		VALUES (?, ?, ?, ?)
	`)
	if err != nil {
		return fmt.Errorf("failed to prepare terms statement: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	for term, tf := range termFreq {
		if _, err := stmt.ExecContext(ctx, term, chunkID, tf, documentID); err != nil {
			return fmt.Errorf("failed to save term %s: %w", term, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit terms transaction: %w", err)
	}
	return nil
}

// SaveImportJob 保存导入任务及其进度。
func (r *KnowledgeRepoSQLite) SaveImportJob(ctx context.Context, job *entity.KnowledgeImportJob) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO knowledge_import_jobs
		(`+importJobColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, job.JobID, string(job.Status), job.Total, job.Processed, job.ErrorMessage,
		job.CreatedAt.UnixMilli(), job.UpdatedAt.UnixMilli(), job.FilePath, job.Checksum, job.DocumentID)
	if err != nil {
		return fmt.Errorf("failed to save knowledge import job: %w", err)
	}
	return nil
}

// GetImportJob 按 ID 查询导入任务。
func (r *KnowledgeRepoSQLite) GetImportJob(ctx context.Context, id string) (*entity.KnowledgeImportJob, error) {
	row := r.db.QueryRowContext(ctx, `SELECT `+importJobColumns+` FROM knowledge_import_jobs WHERE job_id = ?`, id)
	job, err := scanImportJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("knowledge import job %s not found: %w", id, entity.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get knowledge import job: %w", err)
	}
	return job, nil
}

// ListImportJobs 返回最近的导入任务。
func (r *KnowledgeRepoSQLite) ListImportJobs(ctx context.Context, limit int) ([]*entity.KnowledgeImportJob, error) {
	return r.queryImportJobs(ctx,
		`SELECT `+importJobColumns+` FROM knowledge_import_jobs ORDER BY created_at DESC, job_id LIMIT ?`, limit)
}

// ListPendingImportJobs 返回待处理任务，含上次运行中断的任务。
func (r *KnowledgeRepoSQLite) ListPendingImportJobs(ctx context.Context) ([]*entity.KnowledgeImportJob, error) {
	return r.queryImportJobs(ctx,
		`SELECT `+importJobColumns+` FROM knowledge_import_jobs WHERE status = ? ORDER BY created_at, job_id`,
		string(entity.KnowledgeImportPending))
}

const importJobColumns = `job_id, status, total, processed, error_message, created_at, updated_at, file_path, checksum, document_id`

func (r *KnowledgeRepoSQLite) queryImportJobs(ctx context.Context, query string, args ...any) ([]*entity.KnowledgeImportJob, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to list knowledge import jobs: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var jobs []*entity.KnowledgeImportJob
	for rows.Next() {
		job, err := scanImportJob(rows)
		if err != nil {
			return nil, fmt.Errorf("failed to scan knowledge import job: %w", err)
		}
		jobs = append(jobs, job)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read knowledge import jobs: %w", err)
	}
	return jobs, nil
}

func scanImportJob(row interface{ Scan(dest ...any) error }) (*entity.KnowledgeImportJob, error) {
	var job entity.KnowledgeImportJob
	var status string
	var createdAt, updatedAt int64
	if err := row.Scan(&job.JobID, &status, &job.Total, &job.Processed, &job.ErrorMessage,
		&createdAt, &updatedAt, &job.FilePath, &job.Checksum, &job.DocumentID); err != nil {
		return nil, err
	}
	job.Status = entity.KnowledgeImportStatus(status)
	job.CreatedAt = time.UnixMilli(createdAt)
	job.UpdatedAt = time.UnixMilli(updatedAt)
	return &job, nil
}

func (r *KnowledgeRepoSQLite) scanDocument(scanner interface {
	Scan(dest ...interface{}) error
}) (*entity.KnowledgeDocument, error) {
	var doc entity.KnowledgeDocument
	var sourceType string
	var createdAt, updatedAt int64
	if err := scanner.Scan(&doc.DocumentID, &doc.Title, &sourceType, &doc.Citation, &doc.URL, &doc.Language, &doc.Checksum, &doc.MetadataJSON, &createdAt, &updatedAt); err != nil {
		return nil, fmt.Errorf("failed to scan knowledge document: %w", err)
	}
	doc.SourceType = entity.KnowledgeSourceType(sourceType)
	doc.CreatedAt = time.UnixMilli(createdAt)
	doc.UpdatedAt = time.UnixMilli(updatedAt)
	return &doc, nil
}

// Compile-time interface check.
var _ repository.KnowledgeRepository = (*KnowledgeRepoSQLite)(nil)

// ListChunksMissingEmbedding 返回缺少指定模型版本向量的片段。
func (r *KnowledgeRepoSQLite) ListChunksMissingEmbedding(ctx context.Context, modelVersion string, limit int) (chunks []*entity.KnowledgeChunk, err error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT c.chunk_id, c.document_id, c.chunk_index, c.content
		FROM knowledge_chunks c
		LEFT JOIN knowledge_embeddings e ON e.chunk_id = c.chunk_id AND e.model_version = ?
		WHERE e.chunk_id IS NULL
		ORDER BY c.document_id, c.chunk_index
		LIMIT ?
	`, modelVersion, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to query chunks without vectors: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var c entity.KnowledgeChunk
		if err := rows.Scan(&c.ChunkID, &c.DocumentID, &c.ChunkIndex, &c.Content); err != nil {
			return nil, fmt.Errorf("failed to scan chunk: %w", err)
		}
		chunks = append(chunks, &c)
	}
	return chunks, rows.Err()
}

// MarkVectorsRestored 将“仅关键词可检索”的导入任务改回已索引。
func (r *KnowledgeRepoSQLite) MarkVectorsRestored(ctx context.Context) error {
	if _, err := r.db.ExecContext(ctx, `UPDATE knowledge_import_jobs SET status = ?, updated_at = ? WHERE status = ?`,
		string(entity.KnowledgeImportIndexed), time.Now().UnixMilli(), string(entity.KnowledgeImportVectorUnavailable)); err != nil {
		return fmt.Errorf("failed to restore import status: %w", err)
	}
	return nil
}

// MatchChunks 返回满足布尔条件的片段，按 rankTerms 的 BM25 分数排序。
// 按正文子串匹配，短语和单个汉字都能命中。
// ponytail: 单字和英文词仍扫描全部正文；成为瓶颈时为它们另建索引。
func (r *KnowledgeRepoSQLite) MatchChunks(ctx context.Context, query entity.KnowledgeQuery, rankTerms []string, limit int) (results []*repository.KnowledgeSearchResult, err error) {
	condition, conditionArgs := matchCondition(query)
	if condition == "" {
		return nil, nil
	}
	ranking, rankingArgs, err := r.rankingQuery(ctx, rankTerms, 0)
	if err != nil {
		return nil, err
	}
	if ranking == "" {
		ranking = `SELECT '' AS chunk_id, 0.0 AS score`
	}
	if limit <= 0 {
		limit = -1
	}
	args := append(append(rankingArgs, conditionArgs...), limit)
	// 拼接的只有固定条件片段，检索词全部走参数。先选出前几名再读正文。
	rows, err := r.db.QueryContext(ctx, `SELECT c.chunk_id, c.document_id, c.chunk_index, c.content, top.score
		FROM (SELECT k.chunk_id, COALESCE(ranked.score, 0) AS score
			FROM knowledge_chunks k LEFT JOIN (`+ranking+`) AS ranked ON ranked.chunk_id = k.chunk_id
			WHERE `+condition+` ORDER BY score DESC, k.chunk_id LIMIT ?) AS top
		JOIN knowledge_chunks c ON c.chunk_id = top.chunk_id
		ORDER BY top.score DESC, c.chunk_id`, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to match chunks: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		result := &repository.KnowledgeSearchResult{SourceType: "keyword"}
		if err := rows.Scan(&result.ChunkID, &result.DocumentID, &result.ChunkIndex, &result.Content, &result.Score); err != nil {
			return nil, fmt.Errorf("failed to scan match: %w", err)
		}
		results = append(results, result)
	}
	return results, rows.Err()
}

func matchCondition(query entity.KnowledgeQuery) (string, []any) {
	var alternatives []string
	var args []any
	for _, clause := range query {
		var conditions []string
		for _, term := range clause.Must {
			condition, termArgs := termCondition(term)
			conditions, args = append(conditions, condition), append(args, termArgs...)
		}
		for _, term := range clause.MustNot {
			condition, termArgs := termCondition(term)
			conditions, args = append(conditions, "NOT "+condition), append(args, termArgs...)
		}
		alternatives = append(alternatives, "("+strings.Join(conditions, " AND ")+")")
	}
	return strings.Join(alternatives, " OR "), args
}

func termCondition(term entity.KnowledgeTerm) (string, []any) {
	const indexed = "k.chunk_id IN (SELECT chunk_id FROM knowledge_terms WHERE term = ?)"
	var conditions []string
	var args []any
	for _, gram := range term.Grams {
		conditions, args = append(conditions, indexed), append(args, gram)
	}
	if !term.Exact {
		conditions, args = append(conditions, "instr(lower(k.content), ?) > 0"), append(args, term.Text)
	}
	return "(" + strings.Join(conditions, " AND ") + ")", args
}
