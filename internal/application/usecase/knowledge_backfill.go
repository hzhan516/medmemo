package usecase

import (
	"context"
	"fmt"
)

// BackfillEmbeddings 为缺少当前模型向量的片段补建向量：模型在导入之后才启用时需要。
func (i *KnowledgeImporter) BackfillEmbeddings(ctx context.Context) (int, error) {
	if i.embeddingSvc == nil || !i.embeddingSvc.IsAvailable() {
		return 0, nil
	}
	added := 0
	for {
		chunks, err := i.repo.ListChunksMissingEmbedding(ctx, i.embeddingSvc.ModelVersion(), importBatchSize)
		if err != nil {
			return added, fmt.Errorf("failed to list chunks without vectors: %w", err)
		}
		if len(chunks) == 0 {
			break
		}
		// 保存失败时必须退出，否则同一批会被反复取出
		if !i.saveVectors(ctx, chunks) {
			return added, fmt.Errorf("failed to vectorise %d chunks", len(chunks))
		}
		added += len(chunks)
	}
	if err := i.repo.MarkVectorsRestored(ctx); err != nil {
		return added, fmt.Errorf("failed to update import status: %w", err)
	}
	return added, nil
}
