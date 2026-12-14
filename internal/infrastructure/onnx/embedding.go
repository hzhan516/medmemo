package onnx

import (
	"context"
	"fmt"
	"math"
	"sync"

	"github.com/knights-analytics/hugot/pipelines"
)

// EmbeddingWorker ONNX 嵌入推理 Worker，通过 sync.Mutex 保护 pipeline.Run 的串行调用。
type EmbeddingWorker struct {
	id       int
	pipeline *pipelines.FeatureExtractionPipeline
	mu       sync.Mutex
}

// NewEmbeddingWorker 创建嵌入推理 Worker。
func NewEmbeddingWorker(id int, pipeline *pipelines.FeatureExtractionPipeline) *EmbeddingWorker {
	return &EmbeddingWorker{id: id, pipeline: pipeline}
}

// Embed 执行嵌入推理，必须在单 Worker 内串行调用。
func (w *EmbeddingWorker) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	output, err := runModel(ctx, w.pipeline, texts)
	if err != nil {
		return nil, fmt.Errorf("embedding pipeline run failed: %w", err)
	}
	return clsPooling(output)
}

// clsPooling 取每条文本首个词元的向量：BGE 系列按此方式训练，平均池化会降低检索质量。
func clsPooling(output any) ([][]float32, error) {
	tokens, ok := output.([][][]float32)
	if !ok {
		return nil, fmt.Errorf("unexpected embedding output %T", output)
	}
	vectors := make([][]float32, len(tokens))
	for i := range tokens {
		vectors[i] = normalizeL2(tokens[i][0])
	}
	return vectors, nil
}

// normalizeL2 对向量进行 L2 归一化。
func normalizeL2(v []float32) []float32 {
	var norm float64
	for _, x := range v {
		norm += float64(x) * float64(x)
	}
	norm = math.Sqrt(norm)
	if norm == 0 {
		return v
	}
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = float32(float64(x) / norm)
	}
	return out
}
