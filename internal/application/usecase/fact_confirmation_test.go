package usecase

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/pkg/models"
)

// 虚构数据。
func oldWeight() *entity.ExtractedFact {
	f := entity.NewExtractedFact("用户", "体重是", "110公斤", 0.9, nil)
	f.Status = entity.FactStatusApproved
	f.CreatedAt = time.Now().Add(-90 * 24 * time.Hour)
	return f
}

type confirmationFixture struct {
	orch *ChatOrchestrator
	llm  *mockLLMClient
	repo *mockFactRepository
	fact *entity.ExtractedFact
}

func newConfirmationFixture(t *testing.T) confirmationFixture {
	t.Helper()
	fact := oldWeight()
	repo := &mockFactRepository{
		facts:       map[string]*entity.ExtractedFact{fact.FactID: fact},
		byPredicate: map[string][]*entity.ExtractedFact{"体重是": {fact}},
	}
	llm := &mockLLMClient{chatReply: "收到"}
	retriever := &mockMemoryQuerier{memories: []*entity.HealthMemory{{
		ID: models.MemoryID(fact.FactID), Content: "用户 体重是 110公斤", CreatedAt: fact.CreatedAt,
	}}}
	orch := newTestOrchestrator(llm, newTestComplianceChecker(t, mustEmptyRulesPath(t)), phoneMasker{}, retriever, repo)
	return confirmationFixture{orch: orch, llm: llm, repo: repo, fact: fact}
}

func (f confirmationFixture) pending(t *testing.T, conv, query string) []*entity.ExtractedFact {
	t.Helper()
	pending, err := f.orch.PendingFacts(context.Background(), models.ConversationID(conv), query)
	require.NoError(t, err)
	return pending
}

func (f confirmationFixture) resolve(t *testing.T, conv string, choice FactChoice) {
	t.Helper()
	require.NoError(t, f.orch.ResolveFact(context.Background(), FactResolution{
		ConversationID: models.ConversationID(conv), FactID: f.fact.FactID, Choice: choice,
	}))
}

func (f confirmationFixture) prompt(conv, query string) string {
	prepared := f.orch.PreparePrompt(context.Background(), ChatRequest{
		ConversationID: models.ConversationID(conv),
		ProviderID:     "p",
		Messages: []models.Message{
			{Role: models.RoleUser, Content: "我体重110公斤"},
			{Role: models.RoleAssistant, Content: "已记录 110公斤"},
			{Role: models.RoleUser, Content: query},
		},
	})
	var all string
	for _, m := range prepared.Messages[:len(prepared.Messages)-3] {
		all += m.Content
	}
	for _, m := range prepared.Messages[len(prepared.Messages)-3:] {
		all += "\n" + m.Content
	}
	return all
}

func TestStaleFactIsAskedOnlyWhenTheQuestionNeedsIt(t *testing.T) {
	f := newConfirmationFixture(t)
	require.Len(t, f.pending(t, "c1", "帮我算一下 BMI"), 1)
	assert.Empty(t, f.pending(t, "c1", "今天天气怎么样"))
	assert.Empty(t, f.pending(t, "c1", "我上次体重多少"))
	assert.NotContains(t, f.prompt("c1", "今天天气怎么样"), "体重是 110公斤", "unconfirmed stale facts are not injected")
}

func TestConfirmKeepsTheOriginalDates(t *testing.T) {
	f := newConfirmationFixture(t)
	f.resolve(t, "c1", FactConfirm)
	f.resolve(t, "c1", FactConfirm)

	assert.Empty(t, f.pending(t, "c1", "帮我算一下 BMI"))
	assert.Nil(t, f.fact.ObservedAt)
	assert.Contains(t, f.prompt("c1", "帮我算一下 BMI"), "本人本次确认仍大致如此")
}

func TestSkipRemovesTheValueFromEveryEntryPoint(t *testing.T) {
	f := newConfirmationFixture(t)
	f.resolve(t, "c1", FactSkip)

	assert.Empty(t, f.pending(t, "c1", "我现在多重"))
	assert.NotContains(t, f.prompt("c1", "帮我制定运动计划"), "110公斤")

	resp, err := f.orch.Execute(context.Background(), ChatRequest{
		ConversationID: "c1", Messages: []models.Message{{Role: models.RoleUser, Content: "我现在多重"}},
	})
	require.NoError(t, err)
	assert.NotContains(t, resp.Reply, "110公斤")
}

func TestConfirmationEndsWithConsultationRevocationOrTime(t *testing.T) {
	f := newConfirmationFixture(t)

	f.resolve(t, "c1", FactConfirm)
	require.Len(t, f.pending(t, "c2", "我现在多重"), 1, "another conversation")
	require.Len(t, f.pending(t, "c1", "我现在多重"), 1, "switching conversations ended the consultation")

	f.resolve(t, "c1", FactConfirm)
	f.resolve(t, "c1", FactRevoke)
	require.Len(t, f.pending(t, "c1", "我现在多重"), 1, "revoked")

	f.resolve(t, "c1", FactConfirm)
	f.orch.confirmations.now = func() time.Time { return time.Now().Add(24 * time.Hour) }
	require.Len(t, f.pending(t, "c1", "我现在多重"), 1, "24 hours passed")
}

func TestUpdateSavesANewMeasurement(t *testing.T) {
	f := newConfirmationFixture(t)
	observed := time.Now()
	require.NoError(t, f.orch.ResolveFact(context.Background(), FactResolution{
		ConversationID: "c1", FactID: f.fact.FactID, Choice: FactUpdate, Value: "102公斤", ObservedAt: observed,
	}))

	assert.Equal(t, "110公斤", f.fact.Object, "history is kept")
	require.Len(t, f.repo.facts, 2)
	assert.Empty(t, f.pending(t, "c1", "我现在多重"))

	for _, fact := range f.repo.facts {
		if fact.Object == "102公斤" {
			f.repo.byPredicate["体重是"] = []*entity.ExtractedFact{fact}
		}
	}
	resp, err := f.orch.Execute(context.Background(), ChatRequest{
		ConversationID: "c1", Messages: []models.Message{{Role: models.RoleUser, Content: "我现在多重"}},
	})
	require.NoError(t, err)
	assert.Contains(t, resp.Reply, "测量日期 "+observed.Format(time.DateOnly))
	assert.NotContains(t, resp.Reply, "确认", "a new measurement is not a confirmation of an old one")
}

func TestResolveRejectsBadInput(t *testing.T) {
	f := newConfirmationFixture(t)
	ctx := context.Background()
	for _, r := range []FactResolution{
		{ConversationID: "c1", FactID: f.fact.FactID, Choice: "yes"},
		{ConversationID: "c1", FactID: "missing", Choice: FactConfirm},
		{ConversationID: "c1", FactID: f.fact.FactID, Choice: FactUpdate, Value: " ", ObservedAt: time.Now()},
		{ConversationID: "c1", FactID: f.fact.FactID, Choice: FactUpdate, Value: "1公斤", ObservedAt: time.Now().Add(48 * time.Hour)},
		{ConversationID: "c1", FactID: f.fact.FactID, Choice: FactUpdate, Value: strings.Repeat("长", 101), ObservedAt: time.Now()},
	} {
		assert.Error(t, f.orch.ResolveFact(ctx, r), "%+v", r)
	}
}

// 同一指标的旧值被新值取代后，无论确认还是跳过都不能再当现值发出。
func TestSupersededValuesNeverReachTheModel(t *testing.T) {
	for _, choice := range []FactChoice{FactConfirm, FactSkip} {
		newer := entity.NewExtractedFact("用户", "体重是", "101公斤", 1, nil)
		newer.Status = entity.FactStatusApproved
		observed := time.Now()
		newer.ObservedAt = &observed
		older := entity.NewExtractedFact("用户", "体重是", "102公斤", 1, nil)
		older.Status = entity.FactStatusApproved
		older.ObservedAt = &observed
		older.CreatedAt = newer.CreatedAt.Add(-time.Hour)

		var memories []*entity.HealthMemory
		for _, f := range []*entity.ExtractedFact{newer, older} {
			memories = append(memories, &entity.HealthMemory{ID: models.MemoryID(f.FactID), Content: "用户 体重是 " + f.Object, CreatedAt: f.CreatedAt})
		}
		repo := &mockFactRepository{facts: map[string]*entity.ExtractedFact{newer.FactID: newer, older.FactID: older}}
		orch := newTestOrchestrator(&mockLLMClient{}, newTestComplianceChecker(t, mustEmptyRulesPath(t)), phoneMasker{}, &mockMemoryQuerier{memories: memories}, repo)
		require.NoError(t, orch.ResolveFact(context.Background(), FactResolution{ConversationID: "c1", FactID: newer.FactID, Choice: choice}))

		prepared := orch.PreparePrompt(context.Background(), ChatRequest{ConversationID: "c1", ProviderID: "p", Messages: []models.Message{
			{Role: models.RoleUser, Content: "我之前说过 102公斤"},
			{Role: models.RoleUser, Content: "按现在的体重安排运动"},
		}})
		var sent string
		for _, m := range prepared.Messages {
			sent += m.Content + "\n"
		}
		assert.NotContains(t, sent, "体重是 102公斤", "choice %s", choice)
		if choice == FactSkip {
			assert.NotContains(t, sent, "102公斤", "skipping the item covers its older values")
			assert.NotContains(t, sent, "101公斤")
		} else {
			assert.Contains(t, sent, "101公斤")
			assert.Contains(t, sent, "测量日期 "+observed.Format(time.DateOnly))
		}
	}
}
