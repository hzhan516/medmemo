package usecase

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/hzhan516/medmemo/internal/domain/entity"
)

// KnowledgeChunker 将原始文档内容切分为适合检索的片段。
type KnowledgeChunker struct {
	chunkSize      int
	overlap        int
	tokenEstimator func(string) int
}

// NewKnowledgeChunker 构造函数。
// chunkSize 为每个片段的目标字符数，overlap 为相邻片段的重叠字符数。
func NewKnowledgeChunker(chunkSize, overlap int) *KnowledgeChunker {
	if chunkSize <= 0 {
		chunkSize = 512
	}
	if overlap < 0 || overlap >= chunkSize {
		overlap = chunkSize / 8
	}
	return &KnowledgeChunker{
		chunkSize:      chunkSize,
		overlap:        overlap,
		tokenEstimator: defaultTokenEstimator,
	}
}

// NewDefaultKnowledgeChunker 返回默认参数的片段切分器，供 Wire 注入。
func NewDefaultKnowledgeChunker() *KnowledgeChunker {
	return NewKnowledgeChunker(200, 20)
}

// defaultTokenEstimator 使用字符数粗略估计 token 数（中文约 1.5 字符/token）。
func defaultTokenEstimator(s string) int {
	length := len([]rune(s))
	return length*2/3 + 1
}

// ChunkMarkdown 按 Markdown 标题或段落边界切分。
func (c *KnowledgeChunker) ChunkMarkdown(_ string, content []byte) []*entity.KnowledgeChunk {
	text := string(content)
	// 按二级及以下标题切分
	sections := splitByHeaders(text)
	if len(sections) == 0 {
		sections = []string{text}
	}

	var chunks []*entity.KnowledgeChunk
	for _, sec := range sections {
		sec = strings.TrimSpace(sec)
		if sec == "" {
			continue
		}
		for _, piece := range splitRunes(sec, c.chunkSize, c.overlap) {
			chunks = c.appendChunk(chunks, piece, "")
		}
	}
	return chunks
}

// maxJSONLLineBytes 限制单行大小；bufio 默认的 64KB 放不下长篇问答记录。
const maxJSONLLineBytes = 4 << 20

// ChunkJSONL 解析 JSON Lines：问答记录按问答对切分，其余提取 text/content/title 字段。
func (c *KnowledgeChunker) ChunkJSONL(content []byte) ([]*entity.KnowledgeChunk, error) {
	var chunks []*entity.KnowledgeChunk
	scanner := bufio.NewScanner(bytes.NewReader(content))
	scanner.Buffer(nil, maxJSONLLineBytes)
	for line := 1; scanner.Scan(); line++ {
		raw := strings.TrimSpace(scanner.Text())
		if raw == "" {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(raw), &obj); err != nil {
			return nil, fmt.Errorf("failed to parse JSONL line %d: %w", line, err)
		}
		pieces, err := c.recordPieces(obj)
		if err != nil {
			return nil, fmt.Errorf("JSONL line %d: %w", line, err)
		}
		metadata, err := recordMetadata(obj, line)
		if err != nil {
			return nil, fmt.Errorf("JSONL line %d: %w", line, err)
		}
		for _, piece := range pieces {
			chunks = c.appendChunk(chunks, piece, metadata)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("failed to scan JSONL content: %w", err)
	}
	return chunks, nil
}

func (c *KnowledgeChunker) appendChunk(chunks []*entity.KnowledgeChunk, content, metadata string) []*entity.KnowledgeChunk {
	return append(chunks, &entity.KnowledgeChunk{
		ChunkIndex:   len(chunks),
		Content:      content,
		TokenCount:   c.tokenEstimator(content),
		MetadataJSON: metadata,
	})
}

// recordPieces 切分一条记录。长答案的每一段都带上问题，避免检索到脱离问题的答案。
func (c *KnowledgeChunker) recordPieces(obj map[string]any) ([]string, error) {
	questions := stringsIn(obj["question"], obj["questions"])
	if len(questions) == 0 {
		text := extractTextField(obj)
		if text == "" {
			return nil, errors.New("missing question/answer or text/content/title field")
		}
		return splitRunes(text, c.chunkSize, c.overlap), nil
	}
	answers := stringsIn(obj["answer"], obj["answers"])
	if len(answers) == 0 {
		return nil, errors.New("question without an answer")
	}

	var prefix strings.Builder
	for _, q := range questions {
		prefix.WriteString("问：" + q + "\n")
	}
	prefix.WriteString("答：")

	// 问题本身超过分片长度时，仍给答案留出可读的长度。
	room := max(c.chunkSize-utf8.RuneCountInString(prefix.String()), c.chunkSize/2)
	var pieces []string
	for _, part := range splitRunes(strings.Join(answers, "\n"), room, c.overlap) {
		pieces = append(pieces, prefix.String()+part)
	}
	return pieces, nil
}

// stringsIn 收集字符串、字符串数组及嵌套数组里的非空文本。
func stringsIn(values ...any) []string {
	var out []string
	for _, value := range values {
		switch v := value.(type) {
		case string:
			if text := strings.TrimSpace(v); text != "" {
				out = append(out, text)
			}
		case []any:
			out = append(out, stringsIn(v...)...)
		}
	}
	return out
}

func recordMetadata(obj map[string]any, line int) (string, error) {
	metadata := map[string]any{"line": line}
	if source := stringsIn(obj["source"]); len(source) > 0 {
		metadata["source"] = source[0]
	}
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return "", fmt.Errorf("failed to encode chunk metadata: %w", err)
	}
	return string(encoded), nil
}

// splitRunes 按字符而非字节切分，中文不会被截断成非法 UTF-8。
func splitRunes(s string, size, overlap int) []string {
	runes := []rune(s)
	step := max(size-overlap, 1)
	var pieces []string
	for start := 0; ; start += step {
		end := min(start+size, len(runes))
		pieces = append(pieces, string(runes[start:end]))
		if end >= len(runes) {
			return pieces
		}
	}
}

// splitByHeaders 按 Markdown 标题切分文本。
func splitByHeaders(text string) []string {
	lines := strings.Split(text, "\n")
	var sections []string
	var current strings.Builder
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			if current.Len() > 0 {
				sections = append(sections, current.String())
				current.Reset()
			}
		}
		current.WriteString(line)
		current.WriteString("\n")
	}
	if current.Len() > 0 {
		sections = append(sections, current.String())
	}
	return sections
}

// extractTextField 从 JSON 对象中提取文本字段。
func extractTextField(obj map[string]interface{}) string {
	for _, key := range []string{"text", "content", "title", "snippet"} {
		if v, ok := obj[key]; ok {
			if s, ok := v.(string); ok {
				return s
			}
		}
	}
	return ""
}
