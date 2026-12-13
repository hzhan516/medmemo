package usecase

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/pkg/models"
)

const citeInstruction = "回答中某句话依据带编号的某一条时，在句末标注该编号（如 [1]）；没有依据任何一条时不要标注，也不要编造编号。"

// markerPattern 同时匹配全角括号和合并写法；末尾的 "(" 用于排除 Markdown 链接。
var (
	markerPattern = regexp.MustCompile(`[\[【]\d{1,2}(?:\s*[,，、]\s*\d{1,2})*[\]】]\(?`)
	numberPattern = regexp.MustCompile(`\d+`)
)

// rewriteMarkers 把标记统一为 [n] 形式，只保留 keep 认可的编号。
func rewriteMarkers(text string, keep func(int) bool) string {
	return markerPattern.ReplaceAllStringFunc(text, func(match string) string {
		if strings.HasSuffix(match, "(") {
			return match
		}
		var out strings.Builder
		for _, digits := range numberPattern.FindAllString(match, -1) {
			if n, err := strconv.Atoi(digits); err == nil && keep(n) {
				fmt.Fprintf(&out, "[%d]", n)
			}
		}
		return out.String()
	})
}

func stripMarkers(text string) string {
	return rewriteMarkers(text, func(int) bool { return false })
}

// resolveCitations 只保留回答实际标注过的来源。没有提供来源时不改动正文。
func resolveCitations(reply string, offered []entity.KnowledgeCitation) (string, []entity.KnowledgeCitation) {
	if len(offered) == 0 {
		return reply, nil
	}
	marked := make(map[int]bool)
	reply = rewriteMarkers(reply, func(n int) bool {
		known := slices.ContainsFunc(offered, func(c entity.KnowledgeCitation) bool { return c.Marker == n })
		marked[n] = marked[n] || known
		return known
	})
	var used []entity.KnowledgeCitation
	for _, c := range offered {
		if marked[c.Marker] {
			used = append(used, c)
		}
	}
	return reply, used
}

// withoutOldMarkers 去掉历史回答里的编号，避免模型把它们抄进新回答。
func withoutOldMarkers(messages []models.Message) []models.Message {
	out := slices.Clone(messages)
	for i := range out {
		if out[i].Role == models.RoleAssistant {
			out[i].Content = stripMarkers(out[i].Content)
		}
	}
	return out
}

func memoryContents(memories []*entity.HealthMemory) map[models.MemoryID]string {
	contents := make(map[models.MemoryID]string, len(memories))
	for _, m := range memories {
		contents[m.ID] = m.Content
	}
	return contents
}

func memoryCitation(marker int, m *entity.HealthMemory, local string) entity.KnowledgeCitation {
	return entity.KnowledgeCitation{
		Marker:     marker,
		SourceType: entity.CitationMemory,
		ID:         string(m.ID),
		Title:      "健康记录（" + recordedOn(m.CreatedAt) + "）",
		Snippet:    local,
	}
}

func keepText(text string) (string, bool) { return text, true }

// injectKnowledge 接着记忆的编号注入资料片段；无法出网的片段不编号、不可引用。
func injectKnowledge(msgs []models.Message, found knowledgeRecall, offered []entity.KnowledgeCitation, redact redactFunc) ([]models.Message, []entity.KnowledgeCitation) {
	var lines []string
	for i, snippet := range found.snippets {
		text, ok := redact(snippet)
		if !ok {
			continue
		}
		source := found.citations[i]
		source.Marker = len(offered) + 1
		offered = append(offered, source)
		lines = append(lines, fmt.Sprintf("[%d] %s", source.Marker, text))
	}
	if len(lines) == 0 {
		return msgs, offered
	}
	prefix := "以下是用户本地导入、未经医学核验的资料片段，仅供参考。" + citeInstruction + "\n" + strings.Join(lines, "\n")
	return injectSystemPrefix(msgs, prefix), offered
}

func knowledgeOnly(citations []entity.KnowledgeCitation) []entity.KnowledgeCitation {
	var out []entity.KnowledgeCitation
	for _, c := range citations {
		if c.SourceType != entity.CitationMemory {
			out = append(out, c)
		}
	}
	return out
}
