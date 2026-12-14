// Package detector 实现敏感信息检测适配器，
// 将基础设施层的检测能力封装为 application/port 定义的接口。
package detector

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/google/wire"
	"github.com/hzhan516/medmemo/internal/infrastructure/onnx"
	"github.com/hzhan516/medmemo/pkg/models"
)

// defaultConfidenceThreshold 为 NER 实体置信度过滤阈值。
// DistilBERT 多语言模型在中文人名/地点上 F1 约 0.82–0.88，
// 0.75 可在召回与精确之间取得平衡，过滤大部分低置信度误报。
const defaultConfidenceThreshold float32 = 0.75

// strictConfidenceThreshold 为严格级专用的 NER 置信度阈值。
// 严格级以召回优先：将阈值降至 0.5 可捕获更多低置信度候选实体，
// 尽量减少出网 PII。代价是精确率下降、可能过度遮蔽（P3 不可逆），
// 并轻微影响 prompt 保真度；此权衡对严格级用户可接受，详见 docs/COMPLIANCE.md。
const strictConfidenceThreshold float32 = 0.5

const (
	nerChunkRunes   = 300
	nerOverlapRunes = 40
)

// ONNXNERDetector 基于 ONNX NER 模型的敏感信息检测器。
// 将 hugot/DistilBERT 推理结果适配为 application/port.NERDetector 接口。
type ONNXNERDetector struct {
	engine    *onnx.Engine
	threshold float32
}

// NewONNXNERDetector 创建标准级 ONNX NER 检测器（默认阈值 0.75）。
func NewONNXNERDetector(engine *onnx.Engine) *ONNXNERDetector {
	return newONNXNERDetectorWithThreshold(engine, defaultConfidenceThreshold)
}

// newONNXNERDetectorWithThreshold 以指定置信度阈值创建检测器。
func newONNXNERDetectorWithThreshold(engine *onnx.Engine, threshold float32) *ONNXNERDetector {
	return &ONNXNERDetector{
		engine:    engine,
		threshold: threshold,
	}
}

// StrictONNXNERDetector 是严格级 NER 检测器，复用与标准级相同的 *onnx.Engine，
// 仅将置信度阈值降至 strictConfidenceThreshold 以提升召回。
// 复用同一引擎可避免重复加载模型/占用额外内存，且引擎内部通过 Worker Pool 串行化推理，
// 满足 ONNX Session.Run 非线程安全的约束。
type StrictONNXNERDetector struct {
	*ONNXNERDetector
}

// NewStrictONNXNERDetector 创建严格级 NER 检测器，复用传入的同一 *onnx.Engine。
func NewStrictONNXNERDetector(engine *onnx.Engine) *StrictONNXNERDetector {
	return &StrictONNXNERDetector{
		ONNXNERDetector: newONNXNERDetectorWithThreshold(engine, strictConfidenceThreshold),
	}
}

// Predict 执行 NER 推理并返回标准化实体列表。
// 引擎不可用或推理出错时返回错误：空列表只能表示“检测过、没有命中”。
func (d *ONNXNERDetector) Predict(ctx context.Context, text string) ([]models.SensitiveEntity, error) {
	if d.engine == nil || !d.engine.IsNERAvailable() {
		return nil, errors.New("ner engine not available")
	}
	spans, err := predictChunked(ctx, text, d.engine.Predict)
	if err != nil {
		return nil, err
	}
	return filterSpansByThreshold(spans, d.threshold), nil
}

// predictChunked 分段推理：模型输入上限 512 token，超长文本会整段推理失败。
// 中日韩文字约一字一 token，按字符数切分留有余量；重叠区避免实体被切断。
func predictChunked(ctx context.Context, text string, predict func(context.Context, string) ([]onnx.EntitySpan, error)) ([]onnx.EntitySpan, error) {
	runes := []rune(text)
	var spans []onnx.EntitySpan
	for from, offset := 0, 0; from < len(runes); from += nerChunkRunes - nerOverlapRunes {
		to := min(from+nerChunkRunes, len(runes))
		found, err := predict(ctx, string(runes[from:to]))
		if err != nil {
			return nil, fmt.Errorf("ner predict failed: %w", err)
		}
		for _, span := range found {
			span.Start += offset
			span.End += offset
			spans = append(spans, span)
		}
		if to == len(runes) {
			break
		}
		offset += len(string(runes[from : from+nerChunkRunes-nerOverlapRunes]))
	}
	return mergeOverlapping(text, spans), nil
}

// mergeOverlapping 合并重叠区内的重复命中；下游按区间从后向前替换，区间不能交叠。
func mergeOverlapping(text string, spans []onnx.EntitySpan) []onnx.EntitySpan {
	sort.Slice(spans, func(i, j int) bool { return spans[i].Start < spans[j].Start })
	var merged []onnx.EntitySpan
	for _, span := range spans {
		last := len(merged) - 1
		if last < 0 || span.Start >= merged[last].End {
			merged = append(merged, span)
			continue
		}
		merged[last].End = max(merged[last].End, span.End)
		merged[last].Score = max(merged[last].Score, span.Score)
		merged[last].Text = text[merged[last].Start:merged[last].End]
	}
	return merged
}

// filterSpansByThreshold 按置信度阈值过滤 NER 结果并归一化为敏感实体（纯函数）。
// 低于阈值或无法映射类型的实体被丢弃。
func filterSpansByThreshold(spans []onnx.EntitySpan, threshold float32) []models.SensitiveEntity {
	var entities []models.SensitiveEntity
	for _, span := range spans {
		if span.Score < threshold {
			continue
		}
		entityType := mapNERLabel(span.Label)
		if entityType == "" {
			continue
		}
		entities = append(entities, models.SensitiveEntity{
			Text:     span.Text,
			Type:     entityType,
			Level:    models.P3Confidential,
			StartPos: span.Start,
			EndPos:   span.End,
			Score:    span.Score,
		})
	}
	return entities
}

// IsAvailable 返回底层 ONNX NER 引擎是否已就绪。
func (d *ONNXNERDetector) IsAvailable() bool {
	return d.engine != nil && d.engine.IsNERAvailable()
}

// mapNERLabel 将 hugot BIO 标签归一化为中文实体类型。
// 当前支持 PER(人名)、LOC(地点)、ORG(机构名)；
// 其他标签（如 MISC）返回空字符串，表示不参与脱敏替换。
func mapNERLabel(label string) string {
	switch label {
	case "PER":
		return "姓名"
	case "LOC":
		return "地点"
	case "ORG":
		return "机构名"
	default:
		return ""
	}
}

// ONNXNERSet 供 Wire 使用的 ProviderSet。
var ONNXNERSet = wire.NewSet(
	NewONNXNERDetector,
	NewStrictONNXNERDetector,
)
