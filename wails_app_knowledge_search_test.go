package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearchKnowledge_BooleanAndPhraseQueries(t *testing.T) {
	app, _ := archiveApp(t)
	importNote(t, app, "bp", "高血压的人应限制食盐摄入，定期测量血压。")
	importNote(t, app, "sleep", "规律作息有助于睡眠，也有助于控制血压。")
	importNote(t, app, "pickle", "腌制食品含盐多。Low Salt diet helps.")

	for query, want := range map[string][]string{
		"血压":              {"bp", "sleep"},
		"血压 食盐":           {"bp"},
		"血压 AND 食盐":       {"bp"},
		"食盐 OR 作息":        {"bp", "sleep"},
		"血压 NOT 食盐":       {"sleep"},
		"血压 AND NOT 作息":   {"bp"},
		"睡眠 OR 食盐 AND 血压": {"bp", "sleep"},
		`"控制血压"`:          {"sleep"},
		`“限制食盐” OR "含盐多"`: {"bp", "pickle"},
		`"low salt"`:      {"pickle"},
		`"salt low"`:      nil,
		"盐":               {"bp", "pickle"},
		`"AND"`:           nil,
		"%":               nil,
	} {
		hits, err := app.SearchKnowledge(query)
		require.NoError(t, err, query)
		var got []string
		for _, h := range hits {
			got = append(got, h.Title)
			assert.NotEmpty(t, h.Snippet, query)
		}
		assert.ElementsMatch(t, want, got, query)
	}
}

func TestSearchKnowledge_RanksByRelevance(t *testing.T) {
	app, _ := archiveApp(t)
	importNote(t, app, "once", "偶尔提到食盐。其余内容都在讲作息、运动和饮水。")
	importNote(t, app, "often", "食盐，食盐，还是食盐。")

	hits, err := app.SearchKnowledge("食盐")

	require.NoError(t, err)
	require.Len(t, hits, 2)
	assert.Equal(t, "often", hits[0].Title)
}

func TestSearchKnowledge_RejectsMalformedQueries(t *testing.T) {
	app, _ := archiveApp(t)

	for _, query := range []string{"", "   ", `"没有结束`, "AND 血压", "血压 OR", "血压 AND OR 食盐", "NOT 食盐", "血压 OR NOT 食盐", "血压 NOT", `""`} {
		_, err := app.SearchKnowledge(query)
		assert.Error(t, err, "%q", query)
	}
}
