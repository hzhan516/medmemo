package entity

// KnowledgeQuery 是布尔检索条件：任一子句成立即匹配。
type KnowledgeQuery []KnowledgeClause

// KnowledgeClause 要求 Must 全部出现且 MustNot 全部不出现；匹配按小写子串。
type KnowledgeClause struct {
	Must    []string
	MustNot []string
}
