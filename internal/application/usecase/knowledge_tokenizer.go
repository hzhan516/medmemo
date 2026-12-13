package usecase

import (
	"strings"
	"unicode"
)

// KnowledgeTokenizer 将查询/文档切分为词项。
// CJK 使用 bigram/trigram，ASCII 使用单词切分。
type KnowledgeTokenizer struct {
	stopwords map[string]bool
}

// NewKnowledgeTokenizer 构造函数。
func NewKnowledgeTokenizer() *KnowledgeTokenizer {
	return &KnowledgeTokenizer{
		stopwords: map[string]bool{
			"the": true, "a": true, "an": true, "is": true, "are": true, "was": true, "were": true,
			"and": true, "or": true, "of": true, "to": true, "in": true, "for": true, "with": true,
			"的": true, "了": true, "和": true, "是": true, "在": true, "有": true, "我": true, "就": true,
			"不": true, "人": true, "都": true, "一": true, "一个": true, "上": true, "也": true, "很": true,
			"到": true, "说": true, "要": true, "去": true, "你": true, "会": true, "着": true, "没有": true,
			"看": true, "好": true, "自己": true, "这": true,
			// 疑问词与虚词：在二元、三元切分下会匹配到大量无关资料。
			"什么": true, "怎么": true, "怎么办": true, "么办": true, "怎么样": true, "如何": true,
			"应该": true, "可以": true, "需要": true, "注意": true, "能不": true, "不能": true, "能不能": true,
			"时候": true, "有时": true, "有时候": true, "现在": true, "最近": true, "一下": true, "一点": true, "有点": true,
			"或者": true, "还是": true, "因为": true, "所以": true, "但是": true, "如果": true,
			"这个": true, "那个": true, "这样": true, "那样": true, "我们": true, "你们": true, "知道": true,
		},
	}
}

// Tokenize 返回输入字符串的词项集合及词频。
func (t *KnowledgeTokenizer) Tokenize(s string) map[string]int {
	s = strings.ToLower(s)
	freq := make(map[string]int)
	runes := []rune(s)

	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if isCJK(r) {
			// CJK bigram + trigram
			if i+1 < len(runes) && isCJK(runes[i+1]) {
				bigram := string(runes[i : i+2])
				if !t.isStopword(bigram) {
					freq[bigram]++
				}
			}
			if i+2 < len(runes) && isCJK(runes[i+1]) && isCJK(runes[i+2]) {
				trigram := string(runes[i : i+3])
				if !t.isStopword(trigram) {
					freq[trigram]++
				}
			}
		} else if isASCIILetterOrDigit(r) {
			// 提取连续 ASCII 单词
			start := i
			for i < len(runes) && isASCIILetterOrDigit(runes[i]) {
				i++
			}
			word := string(runes[start:i])
			if !t.isStopword(word) && len(word) > 1 {
				freq[word]++
			}
			i-- // 回退一位，外层循环会 ++
		}
	}
	return freq
}

// genericQueryWords 在各主题资料中都会出现，不能代表提问的主题。
var genericQueryWords = map[string]bool{
	"缓解": true, "办法": true, "情况": true, "问题": true, "难受": true, "舒服": true, "困难": true,
	"偏高": true, "偏低": true, "平时": true, "日常": true, "怎样": true, "哪些": true,
	"是不是": true, "有没有": true, "要不要": true,
}

// QueryTerms 返回用于排序检索的词项：有具体词时忽略泛化词。只用于查询侧，索引保留全部词项。
func (t *KnowledgeTokenizer) QueryTerms(query string) []string {
	all := tokenizeToSlice(t, query)
	// 跨词切出的片段不算具体词，所以先从原文里去掉泛化词再判断。
	rest := query
	for word := range genericQueryWords {
		rest = strings.ReplaceAll(rest, word, " ")
	}
	if len(t.Tokenize(rest)) == 0 {
		return all
	}
	specific := make([]string, 0, len(all))
	for _, term := range all {
		if !genericQueryWords[term] {
			specific = append(specific, term)
		}
	}
	return specific
}

func (t *KnowledgeTokenizer) isStopword(s string) bool {
	return t.stopwords[s]
}

func isCJK(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		(r >= 0x3040 && r <= 0x309F) || // Hiragana
		(r >= 0x30A0 && r <= 0x30FF) || // Katakana
		(r >= 0xAC00 && r <= 0xD7AF) // Hangul
}

func isASCIILetterOrDigit(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
}
