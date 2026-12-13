package usecase

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/hzhan516/medmemo/pkg/desensitizer"
	"github.com/hzhan516/medmemo/pkg/models"
)

// 占位符映射只存于内存，仅用于本机显示；任何出网内容都不得经过还原。

const (
	maxPlaceholderBytes = 48
	// 单字原文（如只识别出姓氏）按字面扫除会破坏正常语句。
	minMaskableRunes = 2
)

// collectOriginals 记录占位符与原文的对应关系，包括 NER 产生的不可逆映射。
func collectOriginals(originals map[string]string, deid models.DeidentifyResult) {
	for _, mapping := range []map[string]string{deid.Placeholder, deid.LocalRestore} {
		for placeholder, original := range mapping {
			originals[placeholder] = original
		}
	}
}

// maskKnownOriginals 按本次已识别的原文再扫一遍全部出网消息：
// NER 依赖上下文，在一处认出的名字换到模型回复里可能认不出。
func maskKnownOriginals(messages []models.Message, originals map[string]string) []models.Message {
	placeholders := make([]string, 0, len(originals))
	for placeholder, original := range originals {
		if utf8.RuneCountInString(original) >= minMaskableRunes {
			placeholders = append(placeholders, placeholder)
		}
	}
	// 长的原文先替换，避免被它的子串拆开。
	sort.Slice(placeholders, func(i, j int) bool {
		return len(originals[placeholders[i]]) > len(originals[placeholders[j]])
	})
	out := make([]models.Message, len(messages))
	copy(out, messages)
	for i := range out {
		for _, placeholder := range placeholders {
			out[i].Content = strings.ReplaceAll(out[i].Content, originals[placeholder], placeholder)
		}
	}
	return out
}

func restoreLocally(text string, originals map[string]string) string {
	return desensitizer.Restore(models.DeidentifyResult{SafeText: text, Placeholder: originals})
}

// placeholderStream 边接收边还原，暂扣可能是半个占位符的尾部。
type placeholderStream struct {
	originals map[string]string
	emit      func(string)
	pending   string
}

func (s *placeholderStream) push(chunk string) {
	if len(s.originals) == 0 {
		s.emit(chunk)
		return
	}
	text := restoreLocally(s.pending+chunk, s.originals)
	cut := unfinishedPlaceholderStart(text)
	s.pending = text[cut:]
	if cut > 0 {
		s.emit(text[:cut])
	}
}

func (s *placeholderStream) flush() {
	if s.pending != "" {
		s.emit(s.pending)
		s.pending = ""
	}
}

func unfinishedPlaceholderStart(text string) int {
	open := strings.LastIndex(text, "{{")
	if open >= 0 && !strings.Contains(text[open:], "}}") && len(text)-open < maxPlaceholderBytes {
		return open
	}
	if strings.HasSuffix(text, "{") {
		return len(text) - 1
	}
	return len(text)
}
