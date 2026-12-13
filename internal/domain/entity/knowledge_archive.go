package entity

import "time"

// KnowledgeArchiveFormat 标识知识库导出文件与快照内容。
const (
	KnowledgeArchiveFormat  = "medmemo-knowledge"
	KnowledgeArchiveVersion = 1
)

// KnowledgeArchive 是知识库的完整内容：文档、片段和向量。
type KnowledgeArchive struct {
	Format     string             `json:"format"`
	Version    int                `json:"version"`
	ExportedAt time.Time          `json:"exported_at"`
	Documents  []ArchivedDocument `json:"documents"`
}

// ArchivedDocument 是一篇文档及其片段。
type ArchivedDocument struct {
	Document KnowledgeDocument `json:"document"`
	Chunks   []ArchivedChunk   `json:"chunks"`
}

// ArchivedChunk 是一个片段及其向量（未启用向量模型时为空）。
type ArchivedChunk struct {
	ChunkID      string             `json:"chunk_id"`
	ChunkIndex   int                `json:"chunk_index"`
	Content      string             `json:"content"`
	TokenCount   int                `json:"token_count"`
	MetadataJSON string             `json:"metadata_json"`
	CreatedAt    time.Time          `json:"created_at"`
	Embedding    *ArchivedEmbedding `json:"embedding,omitempty"`
}

// ArchivedEmbedding 是片段向量及生成它的模型版本。
type ArchivedEmbedding struct {
	ModelVersion string    `json:"model_version"`
	Vector       []float32 `json:"vector"`
}

// KnowledgeSnapshot 描述一个可恢复的历史版本。
type KnowledgeSnapshot struct {
	ID        string
	Note      string
	Documents int
	CreatedAt time.Time
}

// ChunkIndexEntry 是一个片段重建后的索引内容；Embedding 为空表示保留现有向量。
type ChunkIndexEntry struct {
	ChunkID    string
	DocumentID string
	Terms      map[string]int
	Embedding  *ArchivedEmbedding
}
