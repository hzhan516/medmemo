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

// ParseKnowledgeQuery 解析检索式。优先级 NOT > AND > OR，相邻词视为 AND。
// ponytail: 不支持括号；需要嵌套分组时再换成递归下降解析。
func ParseKnowledgeQuery(expression string) (entity.KnowledgeQuery, error) {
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
			term := strings.ToLower(token.text)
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
	query, err := ParseKnowledgeQuery(expression)
	if err != nil {
		return nil, err
	}
	matched, err := s.repo.MatchChunks(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("boolean search failed: %w", err)
	}
	if err := s.scoreMatches(ctx, query, matched); err != nil {
		return nil, err
	}
	sort.SliceStable(matched, func(i, j int) bool { return matched[i].Score > matched[j].Score })
	return matched[:min(limit, len(matched))], nil
}

// scoreMatches 复用词项索引的 BM25 分数；单字等未入索引的词保持 0 分。
func (s *KnowledgeSearchService) scoreMatches(ctx context.Context, query entity.KnowledgeQuery, matched []*repository.KnowledgeSearchResult) error {
	var positive []string
	for _, clause := range query {
		positive = append(positive, clause.Must...)
	}
	scored, err := s.SearchKeyword(ctx, strings.Join(positive, " "), 0)
	if err != nil {
		return fmt.Errorf("failed to rank matches: %w", err)
	}
	scores := make(map[string]float64, len(scored))
	for _, r := range scored {
		scores[r.ChunkID] = r.Score
	}
	for _, r := range matched {
		r.Score = scores[r.ChunkID]
	}
	return nil
}
