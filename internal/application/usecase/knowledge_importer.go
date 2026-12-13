package usecase

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/hzhan516/medmemo/internal/application/port"
	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/domain/repository"
)

// KnowledgeImporter 编排知识库文件导入流程。
type KnowledgeImporter struct {
	repo         repository.KnowledgeRepository
	chunker      *KnowledgeChunker
	tokenizer    *KnowledgeTokenizer
	embeddingSvc port.EmbeddingService
}

// NewKnowledgeImporter 构造函数。
func NewKnowledgeImporter(repo repository.KnowledgeRepository, chunker *KnowledgeChunker, tokenizer *KnowledgeTokenizer, embeddingSvc port.EmbeddingService) *KnowledgeImporter {
	return &KnowledgeImporter{repo: repo, chunker: chunker, tokenizer: tokenizer, embeddingSvc: embeddingSvc}
}

// importBatchSize 是进度落盘与响应取消的粒度。
const importBatchSize = 32

// Enqueue 登记一个导入任务；相同内容已导入或正在排队时返回对应任务。
func (i *KnowledgeImporter) Enqueue(ctx context.Context, filePath string, content []byte, force bool) (*entity.KnowledgeImportJob, error) {
	checksum := fmt.Sprintf("%x", sha256.Sum256(content))
	pending, err := i.repo.ListPendingImportJobs(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to check pending imports: %w", err)
	}
	for _, job := range pending {
		if job.Checksum == checksum {
			return job, nil
		}
	}

	now := time.Now()
	job := &entity.KnowledgeImportJob{
		JobID: uuid.New().String(), DocumentID: uuid.New().String(), FilePath: filePath, Checksum: checksum,
		Status: entity.KnowledgeImportPending, CreatedAt: now, UpdatedAt: now,
	}
	if !force {
		if existing, err := i.repo.FindDocumentByChecksum(ctx, checksum); err == nil && existing != nil {
			job.Status, job.DocumentID, job.Total, job.Processed = entity.KnowledgeImportIndexed, existing.DocumentID, 1, 1
		}
	}
	if err := i.repo.SaveImportJob(ctx, job); err != nil {
		return nil, fmt.Errorf("failed to create import job: %w", err)
	}
	return job, nil
}

// ImportFile 登记并立即执行一次导入。
func (i *KnowledgeImporter) ImportFile(ctx context.Context, filePath string, content []byte, force bool) (*entity.KnowledgeImportJob, error) {
	job, err := i.Enqueue(ctx, filePath, content, force)
	if err != nil {
		return nil, err
	}
	if job.Status != entity.KnowledgeImportPending {
		return job, nil
	}
	return job, i.Run(ctx, job, content, nil)
}

// Run 从 job.Processed 处继续索引。
// ctx 取消时任务保持 pending 以便续传；其他错误会清除半成品并标记任务失败。
func (i *KnowledgeImporter) Run(ctx context.Context, job *entity.KnowledgeImportJob, content []byte, progress func(entity.KnowledgeImportJob)) error {
	err := i.index(ctx, job, content, progress)
	if err == nil || ctx.Err() != nil {
		return err
	}
	return errors.Join(err, i.abandon(context.WithoutCancel(ctx), job, entity.KnowledgeImportError, err.Error()))
}

// Discard 放弃任务并删除已写入的部分。
func (i *KnowledgeImporter) Discard(ctx context.Context, job *entity.KnowledgeImportJob) error {
	return i.abandon(ctx, job, entity.KnowledgeImportCancelled, "")
}

func (i *KnowledgeImporter) abandon(ctx context.Context, job *entity.KnowledgeImportJob, status entity.KnowledgeImportStatus, reason string) error {
	// 删除半成品，否则按 checksum 去重会把它当作已导入而无法重试。
	cleanupErr := i.repo.DeleteDocument(ctx, job.DocumentID)
	job.Status, job.ErrorMessage, job.UpdatedAt = status, reason, time.Now()
	if err := i.repo.SaveImportJob(ctx, job); err != nil {
		return errors.Join(cleanupErr, fmt.Errorf("failed to record import outcome: %w", err))
	}
	if cleanupErr != nil {
		return fmt.Errorf("failed to remove partial document: %w", cleanupErr)
	}
	return nil
}

func (i *KnowledgeImporter) index(ctx context.Context, job *entity.KnowledgeImportJob, content []byte, progress func(entity.KnowledgeImportJob)) error {
	if fmt.Sprintf("%x", sha256.Sum256(content)) != job.Checksum {
		return errors.New("file changed since it was queued; import it again")
	}
	doc, chunks, err := i.parseAndChunk(job.FilePath, content)
	if err != nil {
		return fmt.Errorf("failed to parse knowledge file: %w", err)
	}
	doc.DocumentID, doc.Checksum = job.DocumentID, job.Checksum
	if err := i.ensureDocument(ctx, doc); err != nil {
		return err
	}

	// 未启用向量服务属正常的纯关键词模式；只有启用后写入失败才算缺失。
	vectors := i.embeddingSvc != nil && i.embeddingSvc.IsAvailable()
	vectorsFailed := false
	job.Total = len(chunks)
	for start := job.Processed; start < len(chunks); start += importBatchSize {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("import interrupted: %w", err)
		}
		batch := chunks[start:min(start+importBatchSize, len(chunks))]
		if err := i.saveChunksAndTerms(ctx, doc.DocumentID, batch); err != nil {
			return fmt.Errorf("failed to index knowledge document: %w", err)
		}
		if vectors && !vectorsFailed {
			vectorsFailed = !i.saveVectors(ctx, batch)
		}
		job.Processed, job.UpdatedAt = start+len(batch), time.Now()
		// 进度必须落盘，即使恰好在此刻被取消。
		if err := i.repo.SaveImportJob(context.WithoutCancel(ctx), job); err != nil {
			return fmt.Errorf("failed to save import progress: %w", err)
		}
		if progress != nil {
			progress(*job)
		}
	}
	return i.finish(ctx, job, vectorsFailed)
}

// ensureDocument 只在首次写入文档：覆盖写入会级联删除已索引的片段。
func (i *KnowledgeImporter) ensureDocument(ctx context.Context, doc *entity.KnowledgeDocument) error {
	if existing, err := i.repo.FindDocument(ctx, doc.DocumentID); err == nil && existing != nil {
		return nil
	}
	doc.CreatedAt = time.Now()
	doc.UpdatedAt = doc.CreatedAt
	if err := i.repo.SaveDocument(ctx, doc); err != nil {
		return fmt.Errorf("failed to save knowledge document: %w", err)
	}
	return nil
}

func (i *KnowledgeImporter) finish(ctx context.Context, job *entity.KnowledgeImportJob, vectorsFailed bool) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("import interrupted: %w", err)
	}
	job.Status = entity.KnowledgeImportIndexed
	if vectorsFailed {
		job.Status = entity.KnowledgeImportVectorUnavailable
	}
	job.UpdatedAt = time.Now()
	if err := i.repo.SaveImportJob(ctx, job); err != nil {
		return fmt.Errorf("failed to save indexed import job: %w", err)
	}
	return nil
}

// saveVectors 报告向量是否仍然可用；失败时只保留关键词索引。
func (i *KnowledgeImporter) saveVectors(ctx context.Context, chunks []*entity.KnowledgeChunk) bool {
	texts := make([]string, len(chunks))
	for idx, c := range chunks {
		texts[idx] = c.Content
	}
	vectors, err := i.embeddingSvc.Embed(ctx, texts)
	if err != nil || len(vectors) != len(chunks) {
		return false
	}
	for idx, c := range chunks {
		if err := i.repo.SaveEmbedding(ctx, c.ChunkID, i.embeddingSvc.ModelVersion(), len(vectors[idx]), vectors[idx]); err != nil {
			return false
		}
	}
	return true
}

func (i *KnowledgeImporter) saveChunksAndTerms(ctx context.Context, documentID string, chunks []*entity.KnowledgeChunk) error {
	for _, c := range chunks {
		c.DocumentID = documentID
		c.ChunkID = fmt.Sprintf("%s-%d", documentID, c.ChunkIndex)
		c.CreatedAt = time.Now()
	}
	if err := i.repo.SaveChunks(ctx, chunks); err != nil {
		return fmt.Errorf("failed to save knowledge chunks: %w", err)
	}
	for _, c := range chunks {
		if err := i.repo.SaveTerms(ctx, c.ChunkID, documentID, i.tokenizer.Tokenize(c.Content)); err != nil {
			return fmt.Errorf("failed to save knowledge terms: %w", err)
		}
	}
	return nil
}

// parseAndChunk 根据扩展名解析文件并切分。
func (i *KnowledgeImporter) parseAndChunk(filePath string, content []byte) (*entity.KnowledgeDocument, []*entity.KnowledgeChunk, error) {
	ext := strings.ToLower(filepath.Ext(filePath))
	base := filepath.Base(filePath)
	title := strings.TrimSuffix(base, filepath.Ext(base))

	if !utf8.Valid(content) {
		return nil, nil, errors.New("knowledge file is not valid UTF-8")
	}

	switch ext {
	case ".md", ".markdown":
		chunks := i.chunker.ChunkMarkdown(title, content)
		return &entity.KnowledgeDocument{
			DocumentID: uuid.New().String(),
			Title:      title,
			SourceType: entity.KnowledgeSourceMarkdown,
			Citation:   base,
			Language:   detectLanguage(string(content)),
		}, chunks, nil
	case ".jsonl":
		chunks, err := i.chunker.ChunkJSONL(content)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to chunk JSONL knowledge file: %w", err)
		}
		return &entity.KnowledgeDocument{
			DocumentID: uuid.New().String(),
			Title:      title,
			SourceType: entity.KnowledgeSourceJSONL,
			Citation:   base,
			Language:   detectLanguage(string(content)),
		}, chunks, nil
	default:
		return nil, nil, fmt.Errorf("unsupported knowledge file format: %s", ext)
	}
}

// detectLanguage 简单根据字符判断语言。
func detectLanguage(s string) string {
	for _, r := range s {
		if r >= 0x4e00 && r <= 0x9fff {
			return "zh"
		}
	}
	return "en"
}
