package usecase

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/hzhan516/medmemo/internal/application/port"
	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/domain/repository"
)

const beforeRestoreNote = "恢复前自动保存"

// KnowledgeMaintenance 负责知识库导出、快照和索引重建。
type KnowledgeMaintenance struct {
	repo         repository.KnowledgeArchiveRepository
	tokenizer    *KnowledgeTokenizer
	embeddingSvc port.EmbeddingService
	// 恢复与重建都是整库写入，不能交错。
	mu sync.Mutex
}

// NewKnowledgeMaintenance 构造函数。
func NewKnowledgeMaintenance(repo repository.KnowledgeArchiveRepository, tokenizer *KnowledgeTokenizer, embeddingSvc port.EmbeddingService) *KnowledgeMaintenance {
	return &KnowledgeMaintenance{repo: repo, tokenizer: tokenizer, embeddingSvc: embeddingSvc}
}

// 快照主要是向量的十进制文本，压缩后明显变小。
func compress(data []byte) ([]byte, error) {
	var out bytes.Buffer
	w := gzip.NewWriter(&out)
	_, writeErr := w.Write(data)
	if err := errors.Join(writeErr, w.Close()); err != nil {
		return nil, fmt.Errorf("gzip: %w", err)
	}
	return out.Bytes(), nil
}

func decompress(payload []byte) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("gzip: %w", err)
	}
	data, readErr := io.ReadAll(r)
	if err := errors.Join(readErr, r.Close()); err != nil {
		return nil, fmt.Errorf("gzip: %w", err)
	}
	return data, nil
}

// Export 返回包含完整文档和向量的 JSON。
func (m *KnowledgeMaintenance) Export(ctx context.Context) ([]byte, error) {
	data, _, err := m.encode(ctx)
	return data, err
}

func (m *KnowledgeMaintenance) encode(ctx context.Context) ([]byte, int, error) {
	documents, err := m.repo.ReadArchive(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to read knowledge base: %w", err)
	}
	data, err := json.Marshal(entity.KnowledgeArchive{
		Format: entity.KnowledgeArchiveFormat, Version: entity.KnowledgeArchiveVersion,
		ExportedAt: time.Now().UTC(), Documents: documents,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("failed to encode knowledge base: %w", err)
	}
	return data, len(documents), nil
}

// CreateSnapshot 保存当前知识库为一个历史版本。
func (m *KnowledgeMaintenance) CreateSnapshot(ctx context.Context, note string) (entity.KnowledgeSnapshot, error) {
	data, count, err := m.encode(ctx)
	if err != nil {
		return entity.KnowledgeSnapshot{}, err
	}
	snapshot := entity.KnowledgeSnapshot{ID: uuid.New().String(), Note: note, Documents: count, CreatedAt: time.Now()}
	payload, err := compress(data)
	if err != nil {
		return entity.KnowledgeSnapshot{}, fmt.Errorf("failed to compress snapshot: %w", err)
	}
	if err := m.repo.SaveSnapshot(ctx, snapshot, payload); err != nil {
		return entity.KnowledgeSnapshot{}, err
	}
	return snapshot, nil
}

// ListSnapshots 按时间倒序列出历史版本。
func (m *KnowledgeMaintenance) ListSnapshots(ctx context.Context) ([]entity.KnowledgeSnapshot, error) {
	return m.repo.ListSnapshots(ctx)
}

// DeleteSnapshot 删除历史版本。
func (m *KnowledgeMaintenance) DeleteSnapshot(ctx context.Context, id string) error {
	return m.repo.DeleteSnapshot(ctx, id)
}

// PurgeSnapshotsBefore 删除早于 cutoff 的历史版本，避免快照让已删除内容长期滞留。
func (m *KnowledgeMaintenance) PurgeSnapshotsBefore(ctx context.Context, cutoff time.Time) error {
	return m.repo.PurgeSnapshotsBefore(ctx, cutoff)
}

// Restore 用历史版本替换当前知识库，替换前自动保存当前状态。
func (m *KnowledgeMaintenance) Restore(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	pending, err := m.repo.ListPendingImportJobs(ctx)
	if err != nil {
		return fmt.Errorf("failed to check pending imports: %w", err)
	}
	if len(pending) > 0 {
		return errors.New("an import is still running; wait for it or cancel it first")
	}
	payload, err := m.repo.LoadSnapshot(ctx, id)
	if err != nil {
		return err
	}
	data, err := decompress(payload)
	if err != nil {
		return fmt.Errorf("failed to read snapshot: %w", err)
	}
	var archive entity.KnowledgeArchive
	if err := json.Unmarshal(data, &archive); err != nil {
		return fmt.Errorf("failed to decode snapshot: %w", err)
	}
	if archive.Format != entity.KnowledgeArchiveFormat || archive.Version != entity.KnowledgeArchiveVersion {
		return fmt.Errorf("unsupported snapshot format %q version %d", archive.Format, archive.Version)
	}
	if _, err := m.CreateSnapshot(ctx, beforeRestoreNote); err != nil {
		return fmt.Errorf("failed to save the current state before restoring: %w", err)
	}
	var index []entity.ChunkIndexEntry
	for _, doc := range archive.Documents {
		for _, c := range doc.Chunks {
			index = append(index, entity.ChunkIndexEntry{
				ChunkID: c.ChunkID, DocumentID: doc.Document.DocumentID,
				Terms: m.tokenizer.Tokenize(c.Content), Embedding: c.Embedding,
			})
		}
	}
	return m.repo.ReplaceArchive(ctx, archive.Documents, index)
}

// RebuildIndex 重建关键词和向量索引并返回片段数。
// 全部算完并核对后才一次换入，此前检索一直使用旧索引。
func (m *KnowledgeMaintenance) RebuildIndex(ctx context.Context) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	documents, err := m.repo.ReadArchive(ctx)
	if err != nil {
		return 0, fmt.Errorf("failed to read knowledge base: %w", err)
	}
	var index []entity.ChunkIndexEntry
	var texts []string
	for _, doc := range documents {
		for _, c := range doc.Chunks {
			index = append(index, entity.ChunkIndexEntry{
				ChunkID: c.ChunkID, DocumentID: doc.Document.DocumentID, Terms: m.tokenizer.Tokenize(c.Content),
			})
			texts = append(texts, c.Content)
		}
	}
	if err := m.embed(ctx, index, texts); err != nil {
		return 0, fmt.Errorf("failed to rebuild vectors, old index kept: %w", err)
	}
	if err := m.repo.ReplaceIndex(ctx, index); err != nil {
		return 0, fmt.Errorf("failed to switch to the new index: %w", err)
	}
	return len(index), nil
}

// embed 在向量模型启用时为每个条目填入向量；未启用时保留现有向量。
func (m *KnowledgeMaintenance) embed(ctx context.Context, index []entity.ChunkIndexEntry, texts []string) error {
	if m.embeddingSvc == nil || !m.embeddingSvc.IsAvailable() {
		return nil
	}
	for start := 0; start < len(texts); start += importBatchSize {
		end := min(start+importBatchSize, len(texts))
		vectors, err := m.embeddingSvc.Embed(ctx, texts[start:end])
		if err != nil {
			return fmt.Errorf("embedding failed: %w", err)
		}
		if len(vectors) != end-start {
			return fmt.Errorf("embedding returned %d vectors for %d chunks", len(vectors), end-start)
		}
		for i, values := range vectors {
			index[start+i].Embedding = &entity.ArchivedEmbedding{ModelVersion: m.embeddingSvc.ModelVersion(), Vector: values}
		}
	}
	return nil
}
