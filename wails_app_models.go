package main

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"

	"github.com/hzhan516/medmemo/internal/infrastructure/config"
	"github.com/hzhan516/medmemo/internal/infrastructure/modelstore"
)

const (
	modelSemantic = "semantic"
	modelReranker = "reranker"
)

// modelEngine 是可选模型在运行中加载与开关的能力。
type modelEngine interface {
	LoadEmbedding(dir string) error
	LoadReranker(dir string) error
	SetEmbeddingEnabled(enabled bool)
	SetRerankerEnabled(enabled bool)
	IsEmbeddingAvailable() bool
	RerankerAvailable() bool
}

// OptionalModelStatus 是可选模型的界面状态。
type OptionalModelStatus struct {
	ID          string `json:"id"`
	Enabled     bool   `json:"enabled"`
	Installed   bool   `json:"installed"`
	Ready       bool   `json:"ready"`
	Downloading bool   `json:"downloading"`
	DoneBytes   int64  `json:"done_bytes"`
	TotalBytes  int64  `json:"total_bytes"`
	Error       string `json:"error"`
}

type modelState struct {
	enabled bool
	done    int64
	err     string
	cancel  context.CancelFunc // 非 nil 表示正在下载或加载
	// transfer 保证同一模型只有一个协程写部分文件，即使刚取消又重新启用
	transfer sync.Mutex
}

// modelManager 按用户开关下载并启用可选模型。
type modelManager struct {
	engine  modelEngine
	store   modelstore.Store
	models  map[string]modelstore.Model
	onReady func(id string)

	mu     sync.Mutex
	states map[string]*modelState
}

func newModelManager(engine modelEngine, store modelstore.Store, models map[string]modelstore.Model, onReady func(string)) *modelManager {
	m := &modelManager{engine: engine, store: store, models: models, onReady: onReady, states: map[string]*modelState{}}
	for id := range models {
		m.states[id] = &modelState{}
	}
	return m
}

func (m *modelManager) setEnabled(ctx context.Context, id string, enabled bool) error {
	spec, ok := m.models[id]
	if !ok {
		return fmt.Errorf("unknown model %q", id)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	state := m.states[id]
	state.enabled, state.err = enabled, ""
	if !enabled {
		if state.cancel != nil {
			state.cancel()
			state.cancel = nil
		}
		m.gate(id, false)
		return nil
	}
	if state.cancel == nil {
		m.start(ctx, id, spec, state)
	}
	return nil
}

// start 启动后台下载；调用方持有 m.mu。
func (m *modelManager) start(ctx context.Context, id string, spec modelstore.Model, state *modelState) {
	runCtx, cancel := context.WithCancel(ctx)
	state.cancel = cancel
	go m.activate(runCtx, id, spec, state, m.store)
}

func (m *modelManager) source() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.store.BaseURL
}

// setSource 切换下载源，并让进行中或失败的下载改从新源继续。
func (m *modelManager) setSource(ctx context.Context, baseURL string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.store.BaseURL = baseURL
	for id, state := range m.states {
		if !state.enabled || (state.cancel == nil && state.err == "") {
			continue
		}
		if state.cancel != nil {
			state.cancel()
		}
		state.err = ""
		m.start(ctx, id, m.models[id], state)
	}
}

func (m *modelManager) activate(ctx context.Context, id string, spec modelstore.Model, state *modelState, store modelstore.Store) {
	state.transfer.Lock()
	defer state.transfer.Unlock()

	err := store.Download(ctx, spec, func(done, _ int64) {
		m.mu.Lock()
		state.done = done
		m.mu.Unlock()
	})
	if err == nil && ctx.Err() == nil {
		err = m.load(id, store.Dir(spec))
	}

	m.mu.Lock()
	// 期间被关闭：关闭操作已清理状态，这里只需保证加载结果不生效
	if ctx.Err() != nil {
		if !state.enabled {
			m.gate(id, false)
		}
		m.mu.Unlock()
		return
	}
	state.cancel = nil
	if err != nil {
		state.err = err.Error()
	}
	m.mu.Unlock()

	if err != nil {
		fmt.Printf("[models] failed to enable %s: %v\n", id, err)
		return
	}
	if m.onReady != nil {
		m.onReady(id)
	}
}

func (m *modelManager) load(id, dir string) error {
	if id == modelSemantic {
		return m.engine.LoadEmbedding(dir)
	}
	return m.engine.LoadReranker(dir)
}

func (m *modelManager) gate(id string, enabled bool) {
	if id == modelSemantic {
		m.engine.SetEmbeddingEnabled(enabled)
		return
	}
	m.engine.SetRerankerEnabled(enabled)
}

func (m *modelManager) status(id string) OptionalModelStatus {
	spec := m.models[id]
	ready := m.engine.IsEmbeddingAvailable
	if id == modelReranker {
		ready = m.engine.RerankerAvailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	state := m.states[id]
	return OptionalModelStatus{
		ID: id, Enabled: state.enabled, Installed: m.store.Installed(spec), Ready: state.enabled && ready(),
		Downloading: state.cancel != nil, DoneBytes: state.done, TotalBytes: spec.Size(), Error: state.err,
	}
}

// GetOptionalModels 返回语义检索与重排序两个可选模型的状态。
func (a *WailsApp) GetOptionalModels() ([]OptionalModelStatus, error) {
	if a.models == nil {
		return nil, fmt.Errorf("model manager not initialized")
	}
	return []OptionalModelStatus{a.models.status(modelSemantic), a.models.status(modelReranker)}, nil
}

// SetOptionalModelEnabled 保存用户选择；启用时在后台下载缺失文件并加载。
func (a *WailsApp) SetOptionalModelEnabled(id string, enabled bool) error {
	if a.models == nil {
		return fmt.Errorf("model manager not initialized")
	}
	if err := a.models.setEnabled(a.ctx, id, enabled); err != nil {
		return err
	}
	save := config.SaveSemanticSearchEnabled
	if id == modelReranker {
		save = config.SaveRerankEnabled
	}
	if err := save(enabled); err != nil {
		return fmt.Errorf("failed to save model setting: %w", err)
	}
	return nil
}

// GetModelDownloadSource 返回可选模型的下载源地址。
func (a *WailsApp) GetModelDownloadSource() (string, error) {
	if a.models == nil {
		return "", fmt.Errorf("model manager not initialized")
	}
	return a.models.source(), nil
}

// SetModelDownloadSource 保存下载源；空值恢复默认源。文件内容由 SHA-256 保证一致。
func (a *WailsApp) SetModelDownloadSource(address string) error {
	if a.models == nil {
		return fmt.Errorf("model manager not initialized")
	}
	source, err := normalizeModelSource(address)
	if err != nil {
		return err
	}
	if err := config.SaveModelDownloadBaseURL(source); err != nil {
		return fmt.Errorf("failed to save download source: %w", err)
	}
	a.models.setSource(a.ctx, source)
	return nil
}

// normalizeModelSource 只接受不带凭据和参数的 https 地址。
func normalizeModelSource(address string) (string, error) {
	address = strings.TrimRight(strings.TrimSpace(address), "/")
	if address == "" {
		return modelstore.DefaultBaseURL, nil
	}
	parsed, err := url.Parse(address)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("download source must be a plain https address")
	}
	return address, nil
}

// resumeOptionalModels 继续上次未下载完的模型。
func (a *WailsApp) resumeOptionalModels(ctx context.Context) {
	if a.models == nil || a.config == nil {
		return
	}
	for id, enabled := range map[string]bool{modelSemantic: a.config.SemanticSearchEnabled, modelReranker: a.config.RerankEnabled} {
		if !enabled {
			continue
		}
		if err := a.models.setEnabled(ctx, id, true); err != nil {
			fmt.Printf("[models] failed to resume %s: %v\n", id, err)
		}
	}
}

// onModelReady 语义模型可用后，为此前没有向量的记忆和知识补建向量。
func (a *WailsApp) onModelReady(id string) {
	if id != modelSemantic {
		return
	}
	a.runEmbeddingMigration()
	if a.knowledgeImporter == nil {
		return
	}
	if _, err := a.knowledgeImporter.BackfillEmbeddings(a.ctx); err != nil {
		fmt.Printf("[models] failed to vectorise knowledge: %v\n", err)
	}
}
