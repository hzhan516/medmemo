// Package config 封装配置加载，将外部配置映射为领域 Config 对象。
// 当前使用标准库 encoding/json + gopkg.in/yaml.v3 解析，Viper 待后续引入 [Issue#022]。
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/hzhan516/medmemo/pkg/models"
	"gopkg.in/yaml.v3"
)

const (
	defaultModel                = "kimi-lite"
	defaultLanguage             = "zh-CN"
	defaultEnableCloud          = true
	defaultProviderType         = models.ProviderKimi
	defaultModelDir             = "resources/models/distilbert-ner"
	defaultDesensitizationLevel = string(models.DesensitizationStandard)
	defaultDataRetentionDays    = 30
)

// Loader 配置加载器，负责从文件/环境变量/默认值加载配置。
type Loader struct {
	configPath     string
	defaultChannel models.UpdateChannel
}

// NewLoader 构造函数。
// defaultChannel 由构建版本推导，作为更新通道的兜底默认值。
func NewLoader(configPath string, defaultChannel models.UpdateChannel) *Loader {
	return &Loader{
		configPath:     configPath,
		defaultChannel: defaultChannel,
	}
}

// rawConfig 表示配置文件中的原始结构。
type rawConfig struct {
	DataDir               string                     `json:"data_dir" yaml:"data_dir"`
	DefaultModel          string                     `json:"default_model" yaml:"default_model"`
	Language              string                     `json:"language" yaml:"language"`
	EnableCloud           *bool                      `json:"enable_cloud" yaml:"enable_cloud"`
	ProviderType          string                     `json:"provider_type" yaml:"provider_type"`
	APIEndpoint           string                     `json:"api_endpoint" yaml:"api_endpoint"`
	APIKeyFile            string                     `json:"api_key_file" yaml:"api_key_file"`
	ModelDir              string                     `json:"model_dir" yaml:"model_dir"`
	UpdateCheckEnabled    *bool                      `json:"update_check_enabled" yaml:"update_check_enabled"`
	UpdateChannel         string                     `json:"update_channel" yaml:"update_channel"`
	DesensitizationLevel  string                     `json:"desensitization_level" yaml:"desensitization_level"`
	DataRetentionDays     *int                       `json:"data_retention_days" yaml:"data_retention_days"`
	SemanticSearchEnabled bool                       `json:"semantic_search_enabled" yaml:"semantic_search_enabled"`
	RerankEnabled         bool                       `json:"rerank_enabled" yaml:"rerank_enabled"`
	ModelDownloadBaseURL  string                     `json:"model_download_base_url" yaml:"model_download_base_url"`
	CompressionSettings   models.CompressionSettings `json:"compression_settings" yaml:"compression_settings"`
	KeywordSearchWeight   *float64                   `json:"keyword_search_weight" yaml:"keyword_search_weight"`
	VectorSearchWeight    *float64                   `json:"vector_search_weight" yaml:"vector_search_weight"`
	KnowledgeScoreFusion  *string                    `json:"knowledge_score_fusion" yaml:"knowledge_score_fusion"`
	MemoryTrashDays       *int                       `json:"memory_trash_days" yaml:"memory_trash_days"`
	MemoryRecallLimit     *int                       `json:"memory_recall_limit" yaml:"memory_recall_limit"`
}

// Load 加载并校验配置，返回领域层 AppConfig。
// 加载优先级：显式 configPath > ~/.medmemo/config.{yaml|json} > ./config.{yaml|json} > 硬编码默认值。
func (l *Loader) Load() (*models.AppConfig, error) {
	raw := l.loadDefaults()

	// 尝试从文件加载
	if l.configPath != "" {
		if err := l.loadFromFile(l.configPath, raw); err != nil {
			return nil, fmt.Errorf("failed to load config from %s: %w", l.configPath, err)
		}
	} else {
		// 按优先级搜索配置文件
		paths := l.searchPaths()
		for _, p := range paths {
			if _, err := os.Stat(p); err == nil {
				if err := l.loadFromFile(p, raw); err != nil {
					return nil, fmt.Errorf("failed to load config from %s: %w", p, err)
				}
				break
			}
		}
	}

	// 环境变量覆盖
	l.applyEnvOverrides(raw)

	cfg := l.toDomain(raw)
	if cfg.KeywordSearchWeight == 0 && cfg.VectorSearchWeight == 0 {
		return nil, fmt.Errorf("both knowledge search weights are zero: %w", models.ErrInvalidConfig)
	}
	if cfg.MemoryRecallLimit == 0 {
		return nil, fmt.Errorf("memory_recall_limit must be at least 1: %w", models.ErrInvalidConfig)
	}
	if cfg.MemoryTrashDays == 0 {
		return nil, fmt.Errorf("memory_trash_days must be at least 1: %w", models.ErrInvalidConfig)
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("config validation failed: %w", err)
	}
	return cfg, nil
}

func (l *Loader) loadDefaults() *rawConfig {
	updateChannel := string(l.defaultChannel)
	if updateChannel == "" {
		// 异常兜底：构建版本未注入时保持 beta，避免正式版用户误收测试版
		updateChannel = string(models.ChannelBeta)
	}
	desensitizationLevel := defaultDesensitizationLevel
	dataDir := defaultDataDirPath()
	if dataDir == "" {
		// 兜底：若无法解析主目录，使用当前工作目录下的 .medmemo/data
		dataDir = ".medmemo/data"
	}
	return &rawConfig{
		DataDir:              dataDir,
		DefaultModel:         defaultModel,
		Language:             defaultLanguage,
		EnableCloud:          new(defaultEnableCloud),
		ProviderType:         string(defaultProviderType),
		APIEndpoint:          "",
		APIKeyFile:           "",
		ModelDir:             defaultModelDir,
		UpdateCheckEnabled:   new(true),
		UpdateChannel:        updateChannel,
		DesensitizationLevel: desensitizationLevel,
		DataRetentionDays:    new(defaultDataRetentionDays),
		KeywordSearchWeight:  new(1.0),
		VectorSearchWeight:   new(2.0),
		KnowledgeScoreFusion: new(models.ScoreFusionRRF),
	}
}

func (l *Loader) searchPaths() []string {
	home, _ := os.UserHomeDir()
	return []string{
		filepath.Join(home, ".medmemo", "config.yaml"),
		filepath.Join(home, ".medmemo", "config.json"),
		"config.yaml",
		"config.json",
	}
}

func (l *Loader) loadFromFile(path string, raw *rawConfig) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read file failed: %w", err)
	}

	ext := filepath.Ext(path)
	switch ext {
	case ".yaml", ".yml":
		if err := yaml.Unmarshal(data, raw); err != nil {
			return fmt.Errorf("yaml unmarshal failed: %w", err)
		}
	case ".json":
		if err := json.Unmarshal(data, raw); err != nil {
			return fmt.Errorf("json unmarshal failed: %w", err)
		}
	default:
		return fmt.Errorf("unsupported config format: %s", ext)
	}
	return nil
}

func (l *Loader) applyEnvOverrides(raw *rawConfig) {
	if v := os.Getenv("MEDMEMO_DATA_DIR"); v != "" {
		raw.DataDir = v
	}
	if v := os.Getenv("MEDMEMO_DEFAULT_MODEL"); v != "" {
		raw.DefaultModel = v
	}
	if v := os.Getenv("MEDMEMO_PROVIDER_TYPE"); v != "" {
		raw.ProviderType = v
	}
	if v := os.Getenv("MEDMEMO_API_ENDPOINT"); v != "" {
		raw.APIEndpoint = v
	}
	if v := os.Getenv("MEDMEMO_API_KEY_FILE"); v != "" {
		raw.APIKeyFile = v
	}
	if v := os.Getenv("MEDMEMO_MODEL_DIR"); v != "" {
		raw.ModelDir = v
	}
	if v := os.Getenv("MEDMEMO_UPDATE_CHECK"); v != "" {
		raw.UpdateCheckEnabled = new(v == "true" || v == "1")
	}
	if v := os.Getenv("MEDMEMO_UPDATE_CHANNEL"); v != "" {
		raw.UpdateChannel = v
	}
	if v := os.Getenv("MEDMEMO_DESENSITIZATION_LEVEL"); v != "" {
		raw.DesensitizationLevel = v
	}
	if v := os.Getenv("MEDMEMO_DATA_RETENTION_DAYS"); v != "" {
		if d, err := strconv.Atoi(v); err == nil {
			raw.DataRetentionDays = &d
		}
	}
	if v := os.Getenv("MEDMEMO_MODEL_DOWNLOAD_URL"); v != "" {
		raw.ModelDownloadBaseURL = v
	}
}

func (l *Loader) toDomain(raw *rawConfig) *models.AppConfig {
	cfg := &models.AppConfig{
		DataDir:               ExpandTilde(raw.DataDir),
		DefaultModel:          raw.DefaultModel,
		Language:              raw.Language,
		APIEndpoint:           raw.APIEndpoint,
		ModelDir:              ExpandTilde(raw.ModelDir),
		UpdateChannel:         models.UpdateChannel(raw.UpdateChannel),
		DesensitizationLevel:  models.DesensitizationLevel(raw.DesensitizationLevel),
		SemanticSearchEnabled: raw.SemanticSearchEnabled,
		RerankEnabled:         raw.RerankEnabled,
		ModelDownloadBaseURL:  raw.ModelDownloadBaseURL,
		CompressionSettings:   raw.CompressionSettings,
	}
	if raw.EnableCloud != nil {
		cfg.EnableCloud = *raw.EnableCloud
	}
	if raw.UpdateCheckEnabled != nil {
		cfg.UpdateCheckEnabled = *raw.UpdateCheckEnabled
	}
	cfg.ProviderType = models.ProviderType(raw.ProviderType)
	if cfg.ProviderType == "" {
		cfg.ProviderType = defaultProviderType
	}
	if cfg.UpdateChannel == "" {
		cfg.UpdateChannel = l.defaultChannel
	}
	if cfg.UpdateChannel == "" {
		// 构建版本未注入时保守回退 beta
		cfg.UpdateChannel = models.ChannelBeta
	}
	if cfg.DesensitizationLevel == "" {
		cfg.DesensitizationLevel = models.DesensitizationStandard
	}
	cfg.DesensitizationLevel = cfg.DesensitizationLevel.Normalize()
	if raw.DataRetentionDays != nil {
		cfg.DataRetentionDays = *raw.DataRetentionDays
	}
	if raw.KeywordSearchWeight != nil {
		cfg.KeywordSearchWeight = *raw.KeywordSearchWeight
	}
	if raw.VectorSearchWeight != nil {
		cfg.VectorSearchWeight = *raw.VectorSearchWeight
	}
	if raw.KnowledgeScoreFusion != nil {
		cfg.KnowledgeScoreFusion = *raw.KnowledgeScoreFusion
	}
	cfg.MemoryRecallLimit = models.DefaultMemoryRecallLimit
	if raw.MemoryRecallLimit != nil {
		cfg.MemoryRecallLimit = *raw.MemoryRecallLimit
	}
	cfg.MemoryTrashDays = models.DefaultMemoryTrashDays
	if raw.MemoryTrashDays != nil {
		cfg.MemoryTrashDays = *raw.MemoryTrashDays
	}
	return cfg
}

// SaveCompressionSettings 将会话压缩设置持久化到配置文件。
// 优先写入 ~/.medmemo/config.yaml，不丢失文件中已有其他字段。
func SaveCompressionSettings(settings models.CompressionSettings) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("failed to get home dir: %w", err)
	}
	path := filepath.Join(home, ".medmemo", "config.yaml")

	var m map[string]interface{}
	if data, err := os.ReadFile(path); err == nil {
		_ = yaml.Unmarshal(data, &m)
	}
	if m == nil {
		m = make(map[string]interface{})
	}
	m["compression_settings"] = settings

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create config dir: %w", err)
	}

	data, err := yaml.Marshal(m)
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}
	return os.WriteFile(path, data, 0600)
}

// ExpandTilde 将路径中的 ~ 替换为用户主目录。
func ExpandTilde(path string) string {
	if len(path) > 0 && path[0] == '~' {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, path[1:])
		}
	}
	return path
}

// SaveDataRetentionDays 将数据留存期限持久化到配置文件。
func SaveDataRetentionDays(days int) error {
	return saveSetting("data_retention_days", days)
}

// SaveMemoryTrashDays 将记忆回收站保留天数持久化到配置文件。
func SaveMemoryTrashDays(days int) error {
	return saveSetting("memory_trash_days", days)
}

// SaveMemoryRecallLimit 将每次带入的记忆条数持久化到配置文件。
func SaveMemoryRecallLimit(limit int) error {
	return saveSetting("memory_recall_limit", limit)
}

// SaveSemanticSearchEnabled 持久化语义检索模型开关。
func SaveSemanticSearchEnabled(enabled bool) error {
	return saveSetting("semantic_search_enabled", enabled)
}

// SaveRerankEnabled 持久化重排序模型开关。
func SaveRerankEnabled(enabled bool) error {
	return saveSetting("rerank_enabled", enabled)
}

// SaveModelDownloadBaseURL 持久化模型下载源。
func SaveModelDownloadBaseURL(baseURL string) error {
	return saveSetting("model_download_base_url", baseURL)
}

// saveSetting 改写 ~/.medmemo/config.yaml 中的一项，保留其他字段。
func saveSetting(key string, value any) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("failed to get home dir: %w", err)
	}
	path := filepath.Join(home, ".medmemo", "config.yaml")

	m := map[string]any{}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to read config: %w", err)
	}
	// 无法解析时拒绝改写，避免覆盖用户手工维护的内容。
	if err := yaml.Unmarshal(data, &m); err != nil {
		return fmt.Errorf("failed to parse config: %w", err)
	}
	m[key] = value

	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return fmt.Errorf("failed to create config dir: %w", err)
	}
	out, err := yaml.Marshal(m)
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}
	return os.WriteFile(path, out, 0600)
}

// SaveDesensitizationLevel 将脱敏级别持久化到配置文件。
// 优先写入 ~/.medmemo/config.yaml，不丢失文件中已有其他字段。
func SaveDesensitizationLevel(level string) error {
	normalized, ok := models.CanonicalizeDesensitizationLevel(level)
	if !ok {
		return fmt.Errorf("invalid desensitization level: %s", level)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("failed to get home dir: %w", err)
	}
	path := filepath.Join(home, ".medmemo", "config.yaml")

	// 以 map 读取现有配置，避免丢失其他字段
	var m map[string]interface{}
	if data, err := os.ReadFile(path); err == nil {
		_ = yaml.Unmarshal(data, &m)
	}
	if m == nil {
		m = make(map[string]interface{})
	}
	m["desensitization_level"] = string(normalized)

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create config dir: %w", err)
	}

	data, err := yaml.Marshal(m)
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}
	return os.WriteFile(path, data, 0600)
}
