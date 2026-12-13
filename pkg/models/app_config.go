package models

import (
	"errors"
	"fmt"
)

// ErrInvalidConfig 表示配置无效的哨兵错误。
var ErrInvalidConfig = errors.New("invalid configuration")

// 记忆回收站保留天数的默认值与上限；到期后记录永久删除。
const (
	DefaultMemoryTrashDays = 30
	MaxMemoryTrashDays     = 365
)

// 每次对话带入的记忆条数。上限 3 来自注入预算要求；过敏记录另外附带，不计入。
const (
	DefaultMemoryRecallLimit = 3
	MaxMemoryRecallLimit     = 3
)

// AppConfig 表示应用的核心配置数据对象。
// 知识库两路检索结果的融合方式。
const (
	ScoreFusionRRF    = "rrf"
	ScoreFusionMinMax = "minmax"
	ScoreFusionZScore = "zscore"
)

// 不绑定任何框架特定的配置结构，保持纯数据表达。
type AppConfig struct {
	DataDir               string               // 本地数据存储根目录
	DefaultModel          string               // 默认使用的模型标识
	Language              string               // 界面语言偏好
	EnableCloud           bool                 // 是否允许云端模型调用
	ProviderType          ProviderType         // LLM 提供商类型
	APIEndpoint           string               // 自定义 API 端点（可选，留空则使用提供商默认地址）
	ModelDir              string               // NER 模型目录路径（默认 resources/models/distilbert-ner）
	UpdateCheckEnabled    bool                 // 是否启用自动更新检测
	UpdateChannel         UpdateChannel        // 更新通道（stable / beta）
	DesensitizationLevel  DesensitizationLevel // 脱敏级别（standard / strict / off）
	DataRetentionDays     int                  // 本地数据留存天数，0 表示永久保留
	SemanticSearchEnabled bool                 // 是否启用可选的语义检索模型
	RerankEnabled         bool                 // 是否启用可选的重排序模型
	ModelDownloadBaseURL  string               // 模型下载源，空值使用默认源
	CompressionSettings   CompressionSettings  // 会话压缩设置
	KeywordSearchWeight   float64              // 知识库关键词检索权重，0 表示关闭
	VectorSearchWeight    float64              // 知识库向量检索权重，0 表示关闭
	KnowledgeScoreFusion  string               // 两路结果融合方式，见 ScoreFusion* 常量；空值等同 rrf
	MemoryTrashDays       int                  // 已删除记忆的保留天数
	MemoryRecallLimit     int                  // 每次对话带入的记忆条数，0 表示使用默认值
}

// Validate 校验配置合法性。
func (c *AppConfig) Validate() error {
	if c.DataDir == "" {
		return ErrInvalidConfig
	}
	switch c.KnowledgeScoreFusion {
	case "", ScoreFusionRRF, ScoreFusionMinMax, ScoreFusionZScore:
	default:
		return fmt.Errorf("unknown knowledge_score_fusion %q: %w", c.KnowledgeScoreFusion, ErrInvalidConfig)
	}
	if c.KeywordSearchWeight < 0 || c.VectorSearchWeight < 0 {
		return ErrInvalidConfig
	}
	if c.MemoryRecallLimit < 0 || c.MemoryRecallLimit > MaxMemoryRecallLimit {
		return ErrInvalidConfig
	}
	if c.MemoryTrashDays < 0 || c.MemoryTrashDays > MaxMemoryTrashDays {
		return ErrInvalidConfig
	}
	return nil
}
