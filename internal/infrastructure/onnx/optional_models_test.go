package onnx

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testResourceDir = "../../../resources"

// 真实模型体积大，不入库；设置 MEDMEMO_TEST_MODELS 指向含 embedding/ 与 reranker/ 的目录时运行。
func TestOptionalModels_MatchReferenceOutputs(t *testing.T) {
	dir := os.Getenv("MEDMEMO_TEST_MODELS")
	if dir == "" {
		t.Skip("MEDMEMO_TEST_MODELS not set")
	}
	engine, err := NewEngine(EngineConfig{ResourceDir: testResourceDir, ModelPath: filepath.Join(dir, "absent")})
	require.NoError(t, err)
	defer func() { require.NoError(t, engine.Close()) }()
	ctx := context.Background()
	assert.False(t, engine.HasEmbeddingPipeline())
	assert.False(t, engine.RerankerAvailable())

	require.NoError(t, engine.LoadEmbedding(filepath.Join(dir, "embedding")))
	require.NoError(t, engine.LoadReranker(filepath.Join(dir, "reranker")))

	// 参考值来自同一模型文件在自带版本 ONNX Runtime 1.26.0 上的 Python 参考实现
	vectors, err := engine.Embed(ctx, []string{"我现在多重"})
	require.NoError(t, err)
	require.Len(t, vectors[0], 512)
	assert.InDeltaSlice(t, []float32{0.04072, 0.01698, 0.05376, 0.00925}, vectors[0][:4], 0.001)

	related, err := engine.Score(ctx, "感冒了嗓子疼怎么办", "普通感冒常见咽痛，可以多喝温水、注意休息。")
	require.NoError(t, err)
	unrelated, err := engine.Score(ctx, "感冒了嗓子疼怎么办", "高血压患者应定期监测血压。")
	require.NoError(t, err)
	assert.InDelta(t, -0.8952, related, 0.01)
	assert.InDelta(t, -3.4316, unrelated, 0.01)

	long := ""
	for range 400 {
		long += "血压记录很长。"
	}
	_, err = engine.Embed(ctx, []string{long})
	require.NoError(t, err, "over-long input must be truncated, not fail")
	_, err = engine.Score(ctx, long, long)
	require.NoError(t, err)

	engine.SetEmbeddingEnabled(false)
	engine.SetRerankerEnabled(false)
	assert.False(t, engine.HasEmbeddingPipeline())
	assert.False(t, engine.RerankerAvailable())
}
