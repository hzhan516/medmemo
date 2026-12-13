package usecase

import (
	"slices"
	"strings"

	"github.com/hzhan516/medmemo/internal/domain/repository"
)

const (
	// exactTermRunes 以下的词多是主题词，向量检索已能覆盖。
	exactTermRunes = 3
	// exactMatchPosition 使保留的结果落在聊天引用的前 3 条之内（从 0 计）。
	exactMatchPosition = 2
	functionRunes      = "的了我你是吗呢啊么怎"
)

// exactTerms 返回可视为专名的检索词：不含虚词的三字汉语词项，或三个字符以上的字母数字词。
func (t *KnowledgeTokenizer) exactTerms(query string) []string {
	var exact []string
	for _, term := range t.QueryTerms(query) {
		runes := []rune(term)
		if len(runes) >= exactTermRunes && !strings.ContainsAny(term, functionRunes) && !t.containsFiller(runes) {
			exact = append(exact, term)
		}
	}
	return exact
}

func (t *KnowledgeTokenizer) containsFiller(runes []rune) bool {
	for i := 0; i+1 < len(runes); i++ {
		bigram := string(runes[i : i+2])
		if isCJK(runes[i]) && (t.isStopword(bigram) || genericQueryWords[bigram]) {
			return true
		}
	}
	return false
}

// keepExactMatch 在关键词第一名含有查询中的专名时，保证它不被向量结果挤出引用范围。
func (s *KnowledgeSearchService) keepExactMatch(candidates, keyword []*repository.KnowledgeSearchResult, query string, limit int) []*repository.KnowledgeSearchResult {
	if len(keyword) == 0 || len(candidates) == 0 {
		return candidates
	}
	best := keyword[0]
	content := strings.ToLower(best.Content)
	if !slices.ContainsFunc(s.tokenizer.exactTerms(query), func(term string) bool { return strings.Contains(content, term) }) {
		return candidates
	}
	position := min(exactMatchPosition, len(candidates)-1)
	current := slices.IndexFunc(candidates, func(r *repository.KnowledgeSearchResult) bool { return r.ChunkID == best.ChunkID })
	if current >= 0 && current <= position {
		return candidates
	}
	kept := *best
	if current >= 0 {
		kept = *candidates[current]
		candidates = slices.Delete(slices.Clone(candidates), current, current+1)
	} else {
		// 关键词分数与融合分数量纲不同，沿用末位分数以免下游误判来源质量。
		kept.Score = candidates[len(candidates)-1].Score
	}
	candidates = slices.Insert(slices.Clone(candidates), position, &kept)
	if limit > 0 && len(candidates) > limit {
		candidates = candidates[:limit]
	}
	return candidates
}
