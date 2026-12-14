package onnx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/knights-analytics/hugot"
	"github.com/knights-analytics/hugot/backends"
	"github.com/knights-analytics/hugot/options"
	"github.com/knights-analytics/hugot/pipelines"
)

const (
	embeddingWorkerCount = 2
	maxModelTokens       = 512
	// rerankDocumentRunes 限制单条重排文本：中文约一字一词元，兼顾耗时与上下文。
	rerankDocumentRunes = 256
	rerankQueryRunes    = 128
	// xlmPairSeparator 按 XLM-RoBERTa 的句对格式拼接：<s> 问题 </s></s> 文档 </s>。
	xlmPairSeparator = "</s></s>"
	// 首次推理会做图优化，低端机器上可能耗时数十秒。
	warmupTimeout = 5 * time.Minute
)

// LoadEmbedding 加载语义向量模型；已加载时只重新启用。
func (e *Engine) LoadEmbedding(dir string) error {
	e.loadMu.Lock()
	defer e.loadMu.Unlock()
	if e.embeddingPipeline == nil {
		pipeline, err := e.newModelPipeline(dir, "embedding")
		if err != nil {
			e.embeddingFailure = err.Error()
			return fmt.Errorf("failed to load embedding model: %w", err)
		}
		e.startEmbeddingWorkers(pipeline)
	}
	e.embeddingFailure = ""
	e.embeddingOff.Store(false)
	return nil
}

// LoadReranker 加载重排序模型；已加载时只重新启用。
func (e *Engine) LoadReranker(dir string) error {
	e.loadMu.Lock()
	defer e.loadMu.Unlock()
	if e.rerankPipeline == nil {
		pipeline, err := e.newModelPipeline(dir, "reranker")
		if err != nil {
			return fmt.Errorf("failed to load reranker model: %w", err)
		}
		e.rerankPipeline = pipeline
		e.rerankReady.Store(true)
	}
	e.rerankOff.Store(false)
	return nil
}

// SetEmbeddingEnabled 开关语义向量能力。
func (e *Engine) SetEmbeddingEnabled(enabled bool) { e.embeddingOff.Store(!enabled) }

// SetRerankerEnabled 开关重排能力。
func (e *Engine) SetRerankerEnabled(enabled bool) { e.rerankOff.Store(!enabled) }

// RerankerAvailable 返回重排模型是否已加载且启用。
func (e *Engine) RerankerAvailable() bool { return e.rerankReady.Load() && !e.rerankOff.Load() }

// Score 返回问题与文档的相关性分值（未归一化，越大越相关）。
func (e *Engine) Score(ctx context.Context, query, document string) (float32, error) {
	if !e.RerankerAvailable() {
		return 0, fmt.Errorf("reranker not available")
	}
	e.rerankMu.Lock()
	defer e.rerankMu.Unlock()

	text := truncateRunes(query, rerankQueryRunes) + xlmPairSeparator + truncateRunes(document, rerankDocumentRunes)
	output, err := runModel(ctx, e.rerankPipeline, []string{text})
	if err != nil {
		return 0, fmt.Errorf("rerank inference failed: %w", err)
	}
	logits, ok := output.([][]float32)
	if !ok || len(logits) != 1 || len(logits[0]) != 1 {
		return 0, fmt.Errorf("unexpected reranker output %T", output)
	}
	return logits[0][0], nil
}

func (e *Engine) ensureSession() error {
	if e.session != nil {
		return nil
	}
	if e.libPath == "" {
		return fmt.Errorf("ONNX Runtime library not found")
	}
	session, err := hugot.NewORTSession(context.Background(), options.WithOnnxLibraryPath(filepath.Dir(e.libPath)))
	if err != nil {
		return fmt.Errorf("ONNX Runtime session init failed: %w", err)
	}
	e.session = session
	return nil
}

// newModelPipeline 只借用 hugot 的模型加载与张量处理：它内置的池化和句对拼接与这两个模型不符。
func (e *Engine) newModelPipeline(dir, name string) (*pipelines.FeatureExtractionPipeline, error) {
	if err := e.ensureSession(); err != nil {
		return nil, err
	}
	modelFile := filepath.Join(dir, "model.onnx")
	if _, err := os.Stat(modelFile); err != nil {
		return nil, fmt.Errorf("model file not found: %w", err)
	}
	if err := verifyModelSHA256(modelFile); err != nil {
		return nil, err
	}
	pipeline, err := hugot.NewPipeline[*pipelines.FeatureExtractionPipeline](e.session, hugot.FeatureExtractionConfig{
		ModelPath: dir, OnnxFilename: "model.onnx", Name: name,
	})
	if err != nil {
		return nil, fmt.Errorf("pipeline creation failed: %w", err)
	}
	pipeline.Model.Tokenizer.MaxAllowedTokens = maxModelTokens

	ctx, cancel := context.WithTimeout(context.Background(), warmupTimeout)
	defer cancel()
	if _, err := runModel(ctx, pipeline, []string{"warmup"}); err != nil {
		return nil, fmt.Errorf("warmup failed: %w", err)
	}
	return pipeline, nil
}

func (e *Engine) startEmbeddingWorkers(pipeline *pipelines.FeatureExtractionPipeline) {
	e.embeddingPipeline = pipeline
	e.embeddingWorkers = make([]*EmbeddingWorker, embeddingWorkerCount)
	for i := range e.embeddingWorkers {
		e.embeddingWorkers[i] = NewEmbeddingWorker(i, pipeline)
		e.embeddingWg.Add(1)
		go e.embeddingWorkerLoop(e.embeddingWorkers[i])
	}
	e.embeddingAvailable.Store(true)
}

func runModel(ctx context.Context, p *pipelines.FeatureExtractionPipeline, texts []string) (output any, err error) {
	batch := backends.NewBatch(len(texts))
	defer func() { err = errors.Join(err, batch.Destroy()) }()
	backends.TokenizeInputs(batch, p.Model.Tokenizer, texts)
	if err := backends.CreateInputTensors(batch, p.Model, p.Runtime); err != nil {
		return nil, fmt.Errorf("failed to build input tensors: %w", err)
	}
	if err := backends.RunSessionOnBatch(ctx, batch, p.BasePipeline); err != nil {
		return nil, fmt.Errorf("session run failed: %w", err)
	}
	return batch.OutputValues[p.OutputIndex], nil
}

func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit])
}
