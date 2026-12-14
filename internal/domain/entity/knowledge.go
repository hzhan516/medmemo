package entity

import "time"

// KnowledgeSourceType 表示知识文档的来源格式。
type KnowledgeSourceType string

const (
	KnowledgeSourceMarkdown KnowledgeSourceType = "markdown"
	KnowledgeSourceJSONL    KnowledgeSourceType = "jsonl"
)

// KnowledgeDocument 表示导入知识库的一篇文档。
type KnowledgeDocument struct {
	DocumentID   string              `json:"document_id"`
	Title        string              `json:"title"`
	SourceType   KnowledgeSourceType `json:"source_type"`
	Citation     string              `json:"citation"`
	URL          string              `json:"url"`
	Language     string              `json:"language"`
	Checksum     string              `json:"checksum"`
	MetadataJSON string              `json:"metadata_json"`
	CreatedAt    time.Time           `json:"created_at"`
	UpdatedAt    time.Time           `json:"updated_at"`
}

// KnowledgeChunk 表示文档拆分后的片段。
type KnowledgeChunk struct {
	ChunkID      string
	DocumentID   string
	ChunkIndex   int
	Content      string
	TokenCount   int
	MetadataJSON string
	CreatedAt    time.Time
}

// KnowledgeCitation 表示聊天回答中引用知识库的条目。
type KnowledgeCitation struct {
	ID      string  `json:"id"`
	Title   string  `json:"title"`
	Source  string  `json:"source"`
	URL     string  `json:"url,omitempty"`
	Snippet string  `json:"snippet"`
	Score   float64 `json:"score"`
	// Marker 是回答正文中 [n] 标记的编号。
	Marker     int    `json:"marker,omitempty"`
	SourceType string `json:"source_type,omitempty"`
	ChunkID    string `json:"chunk_id,omitempty"`
	ChunkIndex int    `json:"chunk_index"`
}

// 引用的来源类型。
const (
	CitationKnowledge = "knowledge"
	CitationMemory    = "memory"
)

// KnowledgeImportStatus 表示导入作业状态。
type KnowledgeImportStatus string

const (
	KnowledgeImportPending           KnowledgeImportStatus = "pending"
	KnowledgeImportIndexed           KnowledgeImportStatus = "indexed"
	KnowledgeImportError             KnowledgeImportStatus = "error"
	KnowledgeImportVectorUnavailable KnowledgeImportStatus = "indexed_vector_unavailable"
	KnowledgeImportCancelled         KnowledgeImportStatus = "cancelled"
)

// KnowledgeImportJob 表示一次知识导入任务。
type KnowledgeImportJob struct {
	JobID        string
	FilePath     string // 续传时重新读取
	Checksum     string // 续传前确认文件未变
	DocumentID   string
	Status       KnowledgeImportStatus
	Total        int
	Processed    int
	ErrorMessage string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}
