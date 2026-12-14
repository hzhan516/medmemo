package usecase

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/domain/repository"
)

const (
	maxGramRunes = 3 // Tokenize 为汉字生成二元和三元词项

	opAnd = "AND"
	opOr  = "OR"
	opNot = "NOT"
)

// ErrKnowledgeQuerySyntax 表示检索式写法错误。
var ErrKnowledgeQuerySyntax = errors.New("invalid search expression")

type queryToken struct {
	text   string
	quoted bool // 引号内的 AND/OR/NOT 是普通文字
}

func (t queryToken) is(operator string) bool { return !t.quoted && t.text == operator }

func (t queryToken) isOperator() bool { return t.is(opAnd) || t.is(opOr) || t.is(opNot) }

func scanKnowledgeQuery(expression string) ([]queryToken, error) {
	expression = strings.NewReplacer("“", `"`, "”", `"`).Replace(expression)
	var tokens []queryToken
	for i, part := range strings.Split(expression, `"`) {
		if i%2 == 1 {
			if strings.TrimSpace(part) == "" {
				return nil, fmt.Errorf("%w: empty phrase", ErrKnowledgeQuerySyntax)
			}
			tokens = append(tokens, queryToken{text: part, quoted: true})
			continue
		}
		for _, word := range strings.FieldsFunc(part, unicode.IsSpace) {
			tokens = append(tokens, queryToken{text: word})
		}
	}
	if strings.Count(expression, `"`)%2 != 0 {
		return nil, fmt.Errorf("%w: unterminated quote", ErrKnowledgeQuerySyntax)
	}
	return tokens, nil
}

// queryTerm 标注检索词能否借助词项索引。只有连续汉字可以：
// 英文按整词索引，而匹配语义是子串。
func (t *KnowledgeTokenizer) queryTerm(text string) entity.KnowledgeTerm {
	term := entity.KnowledgeTerm{Text: strings.ToLower(text)}
	runes := []rune(term.Text)
	for _, r := range runes {
		if !isCJK(r) {
			return term
		}
	}
	grams := t.Tokenize(term.Text)
	if _, indexed := grams[term.Text]; indexed && len(runes) <= maxGramRunes {
		term.Grams, term.Exact = []string{term.Text}, true
		return term
	}
	for gram := range grams {
		term.Grams = append(term.Grams, gram)
	}
	sort.Strings(term.Grams)
	return term
}

// ParseKnowledgeQuery 解析检索式。优先级 NOT > AND > OR，相邻词视为 AND。
// ponytail: 不支持括号；需要嵌套分组时再换成递归下降解析。
func (t *KnowledgeTokenizer) ParseKnowledgeQuery(expression string) (entity.KnowledgeQuery, error) {
	tokens, err := scanKnowledgeQuery(expression)
	if err != nil {
		return nil, err
	}
	var query entity.KnowledgeQuery
	var clause entity.KnowledgeClause
	negated, needOperand := false, true
	for _, token := range tokens {
		switch {
		case token.is(opNot):
			if negated {
				return nil, fmt.Errorf("%w: repeated NOT", ErrKnowledgeQuerySyntax)
			}
			negated, needOperand = true, true
		case token.isOperator():
			if needOperand {
				return nil, fmt.Errorf("%w: %s needs a term on both sides", ErrKnowledgeQuerySyntax, token.text)
			}
			if token.is(opOr) {
				query, clause = append(query, clause), entity.KnowledgeClause{}
			}
			needOperand = true
		default:
			term := t.queryTerm(token.text)
			if negated {
				clause.MustNot = append(clause.MustNot, term)
			} else {
				clause.Must = append(clause.Must, term)
			}
			negated, needOperand = false, false
		}
	}
	if needOperand {
		return nil, fmt.Errorf("%w: missing term", ErrKnowledgeQuerySyntax)
	}
	query = append(query, clause)
	for _, c := range query {
		if len(c.Must) == 0 {
			return nil, fmt.Errorf("%w: each alternative needs a term without NOT", ErrKnowledgeQuerySyntax)
		}
	}
	return query, nil
}

// SearchExpression 按布尔/短语检索式查找片段，按 BM25 相关度排序。
func (s *KnowledgeSearchService) SearchExpression(ctx context.Context, expression string, limit int) ([]*repository.KnowledgeSearchResult, error) {
	query, err := s.tokenizer.ParseKnowledgeQuery(expression)
	if err != nil {
		return nil, err
	}
	var positive []string
	for _, clause := range query {
		for _, term := range clause.Must {
			positive = append(positive, term.Text)
		}
	}
	matched, err := s.repo.MatchChunks(ctx, query, tokenizeToSlice(s.tokenizer, strings.Join(positive, " ")), limit)
	if err != nil {
		return nil, fmt.Errorf("boolean search failed: %w", err)
	}
	return matched, nil
}
