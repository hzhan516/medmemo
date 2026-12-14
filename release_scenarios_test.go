// Ten end-to-end release scenarios through the app's own send binding, with a real encrypted
// database and the shipped compliance rules. Only the model and the name recognizer are stand-ins.
// All data is synthetic.
package main

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/adapters/repository"
	"github.com/hzhan516/medmemo/internal/application"
	"github.com/hzhan516/medmemo/internal/application/pipeline"
	"github.com/hzhan516/medmemo/internal/application/port"
	"github.com/hzhan516/medmemo/internal/application/usecase"
	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/infrastructure/database"
	"github.com/hzhan516/medmemo/pkg/models"
)

type scenarioModel struct {
	reply string
	err   error
	sent  string
}

// the reply may echo whatever placeholder the request carried, as a real model would
var placeholder = regexp.MustCompile(`\{\{[^{}]+\}\}`)

func (m *scenarioModel) Chat(_ context.Context, messages []models.Message) (string, error) {
	var all strings.Builder
	for _, message := range messages {
		all.WriteString(message.Content + "\n")
	}
	if strings.Contains(all.String(), "简短标题") {
		return "虚构标题", nil // 标题任务在后台进行，不计入本轮请求
	}
	m.sent = all.String()
	return strings.ReplaceAll(m.reply, "<echo>", placeholder.FindString(m.sent)), m.err
}
func (m *scenarioModel) StreamChat(context.Context, []models.Message, func(string)) (*models.TokenUsage, error) {
	return nil, errors.New("not used")
}
func (m *scenarioModel) CheckAvailability(context.Context) (bool, string) { return true, "" }
func (m *scenarioModel) CreateClient(*models.ProviderConfig) (port.LLMClient, error) {
	return m, nil
}

type scenarioProvider struct {
	port.ProviderStore
	kind models.ProviderType
}

func (p *scenarioProvider) Get(context.Context, string) (*models.ProviderConfig, error) {
	host := "https://example.invalid"
	if p.kind == models.ProviderOllama {
		host = "http://127.0.0.1:11434"
	}
	return &models.ProviderConfig{ID: "p", Type: p.kind, APIHost: host}, nil
}

type noNames struct{}

func (noNames) Predict(context.Context, string) ([]models.SensitiveEntity, error) { return nil, nil }
func (noNames) IsAvailable() bool                                                 { return true }

type noEmbeddings struct{ port.EmbeddingService }

func (noEmbeddings) IsAvailable() bool { return false }
func (noEmbeddings) EmbedSingle(context.Context, string) ([]float32, error) {
	return nil, errors.New("embedding model not enabled")
}

type scenario struct {
	app      *WailsApp
	model    *scenarioModel
	provider *scenarioProvider
	facts    *repository.FactRepoSQLite
}

func newScenario(t *testing.T) *scenario {
	t.Helper()
	connector, err := database.NewSQLCipherConnector(t.TempDir(), memoryKeyStore{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, connector.Close()) })
	require.NoError(t, connector.Migrate(context.Background()))

	facts := repository.NewFactRepoSQLite(connector)
	memories := repository.NewMemoryRepoSQLite(connector)
	knowledge := repository.NewKnowledgeRepoSQLite(connector)
	tokenizer := usecase.NewKnowledgeTokenizer()
	compliance, err := usecase.NewRuleComplianceChecker()
	require.NoError(t, err)
	intent := usecase.NewIntentResolver(usecase.NewQueryExpansionService())
	model := &scenarioModel{reply: "可以先注意休息。"}
	provider := &scenarioProvider{kind: models.ProviderOllama}
	orchestrator := usecase.NewChatOrchestrator(usecase.ChatOrchestratorDeps{
		LLMFactory: model, ProviderStore: provider, Compliance: compliance, MemoryRepo: memories, FactRepo: facts,
		DeidPipeline: pipeline.NewDefaultDeidentifyPipeline(pipeline.NewL1RuleStage(),
			pipeline.NewL2NERStage(noNames{}, noNames{}), pipeline.NewL1ExtendedRuleStage()),
		MemoryRetriever: usecase.NewMemoryRetriever(noEmbeddings{}, repository.NewEmbeddingRepoSQLite(connector), facts,
			memories, usecase.NewDecayScorer(), usecase.NewMigrationState(), intent, usecase.NewQueryExpansionService()),
		ConfidenceAggregator: usecase.NewConfidenceAggregator(),
		IntentResolver:       intent,
		LocalAnswer:          usecase.NewLocalAnswerService(usecase.NewLocalAnswerConfig()),
		KnowledgeSearch:      usecase.NewKnowledgeSearchService(knowledge, tokenizer, nil, nil, usecase.DefaultRetrievalWeights()),
		CitationBuilder:      usecase.NewCitationBuilder(knowledge),
	})
	s := &scenario{
		model: model, provider: provider, facts: facts,
		app: &WailsApp{
			// the background context makes the app skip UI events
			ctx: context.Background(), chatOrchestrator: orchestrator,
			disclaimerRepo: &stubDisclaimerRepository{acceptance: &entity.DisclaimerAcceptance{Version: "1.0"}}, factRepo: facts, factCurator: facts,
			msgRepo: repository.NewMessageRepoSQLite(connector), convRepo: repository.NewConversationRepoSQLite(connector),
			knowledgeImporter: usecase.NewKnowledgeImporter(knowledge, usecase.NewDefaultKnowledgeChunker(), tokenizer, nil),
			knowledgeRepo:     knowledge, config: &models.AppConfig{DesensitizationLevel: models.DesensitizationStandard},
		},
	}
	// registered last, so it runs before the database closes
	t.Cleanup(s.app.titleWork.Wait)
	return s
}

func (s *scenario) remember(t *testing.T, id, predicate, object string, kind entity.FactType, age time.Duration) {
	t.Helper()
	observed := time.Now().Add(-age)
	require.NoError(t, s.facts.Save(context.Background(), &entity.ExtractedFact{
		FactID: id, Subject: "用户", Predicate: predicate, Object: object, FactType: kind,
		Confidence: 0.95, Status: entity.FactStatusApproved, CreatedAt: observed, ObservedAt: &observed,
	}))
}

func (s *scenario) open(t *testing.T, id string) {
	t.Helper()
	if _, err := s.app.convRepo.GetByID(context.Background(), models.ConversationID(id)); err == nil {
		return
	}
	conversation := entity.NewConversation(models.ProviderOllama)
	conversation.ID = models.ConversationID(id)
	require.NoError(t, s.app.convRepo.Save(context.Background(), conversation))
}

func (s *scenario) ask(t *testing.T, conversation, question string) *SendMessageResponse {
	t.Helper()
	s.open(t, conversation)
	response, err := s.app.SendMessage(SendMessageRequest{
		ConversationID: conversation, ProviderID: "p", AIMessageID: conversation + "-" + question,
		Messages: []models.Message{{Role: models.RoleUser, Content: question}},
	})
	require.NoError(t, err)
	return response
}

func cited(t *testing.T, response *SendMessageResponse) []entity.KnowledgeCitation {
	t.Helper()
	citations, _ := response.ConfidenceResult["citations"].([]entity.KnowledgeCitation)
	return citations
}

// 1. 记忆召回 → 回答标注 → 落库 → 重新加载。
func TestScenario01_MemoryIsRecalledCitedAndReloaded(t *testing.T) {
	s := newScenario(t)
	s.remember(t, "f1", "对", "青霉素过敏", entity.FactTypeAllergy, time.Hour)
	s.model.reply = "用药前请告知医生过敏史[1]。"

	response := s.ask(t, "c1", "看病时要提醒医生什么")

	assert.Contains(t, s.model.sent, "[1] 用户 对 青霉素过敏")
	require.Len(t, cited(t, response), 1)
	assert.Equal(t, entity.CitationMemory, cited(t, response)[0].SourceType)
	history, err := s.app.GetConversationMessages("c1")
	require.NoError(t, err)
	require.Len(t, history, 2)
	stored, _ := history[1].Confidence["citations"].([]entity.KnowledgeCitation)
	require.Len(t, stored, 1)
	assert.Contains(t, stored[0].Snippet, "青霉素过敏")
}

// 2. 知识导入 → 检索 → 引用。
func TestScenario02_ImportedKnowledgeIsRetrievedAndCited(t *testing.T) {
	s := newScenario(t)
	importNote(t, s.app, "sleep", "睡前少看屏幕有助于改善入睡困难。")
	s.model.reply = "睡前少看屏幕[1]。"

	response := s.ask(t, "c2", "入睡困难怎么办")

	require.Len(t, cited(t, response), 1)
	assert.Equal(t, entity.CitationKnowledge, cited(t, response)[0].SourceType)
	assert.Equal(t, "sleep", cited(t, response)[0].Title)
}

// 3. 过期记录先核实，确认后才回答。
func TestScenario03_StaleRecordIsConfirmedBeforeTheAnswer(t *testing.T) {
	s := newScenario(t)
	s.remember(t, "f1", "体重是", "70公斤", entity.FactTypeMeasurement, 90*24*time.Hour)

	held := s.ask(t, "c3", "按我现在的体重运动要注意什么")

	assert.Contains(t, held.Warnings, "FACT_CONFIRM_REQUIRED")
	assert.Empty(t, s.model.sent, "nothing is sent before the user answers")
	require.NoError(t, s.app.ResolveFactConfirmation(ResolveFactRequest{ConversationID: "c3", FactID: "f1", Choice: string(usecase.FactConfirm)}))
	answered := s.ask(t, "c3", "按我现在的体重运动要注意什么")
	assert.NotEmpty(t, answered.Reply)
	assert.Contains(t, s.model.sent, "70公斤")
}

// 4. 云端模型：个人信息出网前脱敏，回复在本机换回。
func TestScenario04_PersonalDataIsMaskedForTheCloudAndRestored(t *testing.T) {
	s := newScenario(t)
	s.provider.kind = models.ProviderKimi
	s.model.reply = "已记录号码 <echo>。"

	response := s.ask(t, "c4", "我的电话是13800138000，血压要注意什么")

	assert.NotContains(t, s.model.sent, "13800138000")
	assert.Contains(t, response.Reply, "13800138000", "the placeholder is filled back on this device")
	assert.NotContains(t, response.Reply, "{{")
}

// 5. 紧急识别独立于模型；诊断性回答被拦截且不附引用。
func TestScenario05_EmergencyAndBlockedDiagnosis(t *testing.T) {
	s := newScenario(t)
	importNote(t, s.app, "chest", "胸痛时应尽快就医。")
	s.model.reply = "你患有心脏病[1]。"

	response := s.ask(t, "c5", "胸痛喘不上气怎么办")

	assert.NotEqual(t, application.LevelNone, application.EvaluateEmergency("胸痛喘不上气怎么办").Level)
	assert.NotContains(t, response.Reply, "你患有")
	assert.Empty(t, cited(t, response))
}

// 6. 边界：没有任何历史记忆和知识。
func TestScenario06_AnswersWithoutHistoryOrKnowledge(t *testing.T) {
	s := newScenario(t)

	response := s.ask(t, "c6", "平时怎么护眼")

	assert.Equal(t, "可以先注意休息。", response.Reply)
	assert.Empty(t, cited(t, response))
}

// 7. 边界：知识库有内容但与问题无关。
func TestScenario07_UnrelatedKnowledgeIsNotCited(t *testing.T) {
	s := newScenario(t)
	importNote(t, s.app, "sprain", "脚踝扭伤后早期可以冷敷。")

	response := s.ask(t, "c7", "平时怎么护眼")

	assert.NotContains(t, s.model.sent, "冷敷")
	assert.Empty(t, cited(t, response))
}

// 8. 边界：没有来源的回答置信度偏低，不催促就医。
func TestScenario08_LowConfidenceDoesNotUrgeCare(t *testing.T) {
	s := newScenario(t)

	response := s.ask(t, "c8", "最近有点累")

	level, _ := response.ConfidenceResult["level"].(string)
	suggestion, _ := response.ConfidenceResult["suggestion"].(string)
	assert.Contains(t, []string{"D", "E"}, level)
	assert.NotContains(t, suggestion, "必须就医")
}

// 9. 删除的记忆不再召回、不再可引用。
func TestScenario09_DeletedMemoryIsNeitherRecalledNorCited(t *testing.T) {
	s := newScenario(t)
	s.remember(t, "f1", "对", "青霉素过敏", entity.FactTypeAllergy, time.Hour)
	s.model.reply = "请告知过敏史[1]。"
	s.ask(t, "c9", "看病时要提醒医生什么")
	require.NoError(t, s.app.DeleteMemory("f1"))

	response := s.ask(t, "c9b", "看病时要提醒医生什么")

	assert.NotContains(t, s.model.sent, "青霉素")
	assert.Empty(t, cited(t, response))
	history, err := s.app.GetConversationMessages("c9")
	require.NoError(t, err)
	stored, _ := history[1].Confidence["citations"].([]entity.KnowledgeCitation)
	require.Len(t, stored, 1)
	assert.NotContains(t, stored[0].Snippet, "青霉素", "the old answer no longer shows the record")
}

// 10. 模型故障只影响这一条消息。
func TestScenario10_ModelFailureDoesNotBreakTheConversation(t *testing.T) {
	s := newScenario(t)
	s.model.err = errors.New("service unavailable")
	s.open(t, "c10")
	_, err := s.app.SendMessage(SendMessageRequest{
		ConversationID: "c10", ProviderID: "p", Messages: []models.Message{{Role: models.RoleUser, Content: "你好"}},
	})
	require.ErrorContains(t, err, "service unavailable")
	s.model.err = nil

	assert.Equal(t, "可以先注意休息。", s.ask(t, "c10", "现在好了吗").Reply)
}
