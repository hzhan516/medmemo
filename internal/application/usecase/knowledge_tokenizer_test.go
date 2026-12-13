package usecase

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestKnowledgeTokenizer_Tokenize(t *testing.T) {
	tok := NewKnowledgeTokenizer()
	freq := tok.Tokenize("感冒和发热症状")
	assert.Greater(t, freq["感冒"], 0)
	assert.Greater(t, freq["发热"], 0)
	assert.Greater(t, freq["症状"], 0)
}

func TestKnowledgeTokenizer_TokenizeASCII(t *testing.T) {
	tok := NewKnowledgeTokenizer()
	freq := tok.Tokenize("cold and fever symptoms")
	assert.Greater(t, freq["cold"], 0)
	assert.Greater(t, freq["fever"], 0)
	assert.Greater(t, freq["symptoms"], 0)
	assert.Equal(t, 0, freq["and"]) // stopword
}

// 问句里的虚词若进入检索词，会让毫不相关的资料排进前几名。
func TestKnowledgeTokenizer_DropsQuestionFillerWords(t *testing.T) {
	terms := NewKnowledgeTokenizer().Tokenize("我最近应该注意什么，有时候怎么办，能不能或者可以需要")

	for _, filler := range []string{"最近", "应该", "注意", "什么", "有时", "时候", "怎么", "怎么办", "么办", "能不能", "不能", "或者", "可以", "需要"} {
		assert.NotContains(t, terms, filler)
	}
	assert.Contains(t, NewKnowledgeTokenizer().Tokenize("血压需要注意"), "血压")
}

// “缓解”“偏高”这类词很多主题都有，参与排序会让别的主题排到前面。
func TestKnowledgeTokenizer_QueryTermsPreferSpecificWords(t *testing.T) {
	tokenizer := NewKnowledgeTokenizer()

	terms := tokenizer.QueryTerms("便秘有什么缓解办法")
	assert.Contains(t, terms, "便秘")
	assert.NotContains(t, terms, "缓解")
	assert.NotContains(t, terms, "办法")

	assert.Contains(t, tokenizer.QueryTerms("缓解办法"), "缓解", "a query made only of generic words still searches")
	assert.Contains(t, tokenizer.Tokenize("缓解便秘"), "缓解", "documents keep every term in the index")
}
