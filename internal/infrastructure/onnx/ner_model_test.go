package onnx

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const bundledNERDir = "../../../resources/models/distilbert-ner"

// 模型不入库；运行 scripts/build/download-model.sh 后执行。
func TestBundledNERModel_FindsChineseNamesAndPlaces(t *testing.T) {
	if _, err := os.Stat(bundledNERDir + "/model.onnx"); err != nil {
		t.Skip("NER model not downloaded")
	}
	engine, err := NewEngine(EngineConfig{ResourceDir: testResourceDir, ModelPath: bundledNERDir})
	require.NoError(t, err)
	defer func() { require.NoError(t, engine.Close()) }()
	require.True(t, engine.IsNERAvailable())

	text := "王小明住在北京市朝阳区，今天去协和医院复查血压，正在吃二甲双胍。"
	spans, err := engine.Predict(context.Background(), text)
	require.NoError(t, err)

	found := map[string]string{}
	for _, span := range spans {
		// 脱敏按字节偏移替换，偏移错位会漏掉原文
		found[text[span.Start:span.End]] = span.Label
		assert.Equal(t, text[span.Start:span.End], span.Text)
	}
	assert.Equal(t, map[string]string{"王小明": "PER", "北京市": "LOC", "朝阳区": "LOC", "协和医院": "ORG"}, found)
}
