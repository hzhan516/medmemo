package usecase

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/domain/entity"
)

type staticFactLLM string

func (s staticFactLLM) Chat(context.Context, []string) (string, error) { return string(s), nil }

func TestParseFacts_KeepsKnownTypeAndNormalisesOthers(t *testing.T) {
	reply := `[{"subject":"用户","predicate":"服用","object":"合成药","confidence":0.9,"fact_type":"medication"},
	{"subject":"用户","predicate":"喜欢","object":"跑步","confidence":0.9,"fact_type":"hobby"},
	{"subject":"用户","predicate":"患有","object":"偏头痛","confidence":0.9}]`

	facts, err := NewFactExtractor(staticFactLLM(reply)).ParseFacts(context.Background(), "x")

	require.NoError(t, err)
	require.Len(t, facts, 3)
	assert.Equal(t, entity.FactTypeMedication, facts[0].FactType)
	assert.Equal(t, entity.FactTypeOther, facts[1].FactType)
	assert.Empty(t, facts[2].FactType)
}

func TestExtractionQueue_RecordsWhichMessageAFactCameFrom(t *testing.T) {
	f := newQueueFixture()
	withSource := job("m1")
	withSource.SourceMsgID = "raw_1"
	require.NoError(t, f.queue.Submit(context.Background(), withSource))
	f.runAfter(t, 0)

	require.Len(t, f.saved, 1)
	for _, fact := range f.saved {
		assert.Equal(t, []string{"raw_1"}, fact.SourceMsgIDs)
	}
}
