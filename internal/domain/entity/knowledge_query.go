package entity

// KnowledgeQuery 是布尔检索条件：任一子句成立即匹配。
type KnowledgeQuery []KnowledgeClause

// KnowledgeClause 要求 Must 全部出现且 MustNot 全部不出现；匹配按小写子串。
type KnowledgeClause struct {
	Must    []KnowledgeTerm
	MustNot []KnowledgeTerm
}

// KnowledgeTerm 是一个检索词及它可用的词项索引。
type KnowledgeTerm struct {
	Text string
	// Grams 是含有 Text 的片段必定带有的索引词项，用于缩小扫描范围。
	Grams []string
	// Exact 表示 Text 本身就是索引词项，索引命中即子串命中。
	Exact bool
}
