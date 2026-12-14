package main

// 用真实的绑定、流水线、适配器和 SQLCipher 库对接本地捕获服务，只有 NER 模型是替身。
// 沙箱提供 192.0.2.10 时服务监听该地址以覆盖传输层闸门，否则退回回环地址（云端类型仍按远程处理）。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/adapters/ai"
	"github.com/hzhan516/medmemo/internal/adapters/repository"
	"github.com/hzhan516/medmemo/internal/application/pipeline"
	"github.com/hzhan516/medmemo/internal/application/usecase"
	"github.com/hzhan516/medmemo/internal/infrastructure/database"
	"github.com/hzhan516/medmemo/pkg/models"
)

const (
	phoneMarker = "13800138000"
	nameMarker  = "张三"
	// 含有该标记的文本会让替身检测器报错
	nerFailMarker = "无法识别段落"
)

type markerNames struct {
	mu   sync.Mutex
	down bool
}

func (n *markerNames) IsAvailable() bool { n.mu.Lock(); defer n.mu.Unlock(); return !n.down }

func (n *markerNames) Predict(_ context.Context, text string) ([]models.SensitiveEntity, error) {
	if strings.Contains(text, nerFailMarker) {
		return nil, errors.New("synthetic inference failure")
	}
	var found []models.SensitiveEntity
	for from := 0; ; {
		at := strings.Index(text[from:], nameMarker)
		if at < 0 {
			return found, nil
		}
		start := from + at
		found = append(found, models.SensitiveEntity{Text: nameMarker, Type: "姓名", Level: models.P3Confidential, StartPos: start, EndPos: start + len(nameMarker), Score: 0.99})
		from = start + len(nameMarker)
	}
}

type capture struct {
	server *httptest.Server
	mu     sync.Mutex
	bodies []string
	reply  func(body string) (int, string)
}

func newCapture(t *testing.T) *capture {
	t.Helper()
	c := &capture{reply: func(string) (int, string) { return http.StatusOK, "可以先注意休息。" }}
	handler := http.HandlerFunc(c.serve)
	listener, err := net.Listen("tcp", "192.0.2.10:0")
	if err != nil {
		c.server = httptest.NewServer(handler)
	} else {
		c.server = httptest.NewUnstartedServer(handler)
		require.NoError(t, c.server.Listener.Close())
		c.server.Listener = listener
		c.server.Start()
	}
	t.Cleanup(c.server.Close)
	return c
}

func (c *capture) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		_, _ = w.Write([]byte(`{}`))
		return
	}
	body, _ := io.ReadAll(r.Body)
	c.mu.Lock()
	c.bodies = append(c.bodies, string(body))
	reply := c.reply
	c.mu.Unlock()
	status, text := reply(string(body))
	if status != http.StatusOK {
		w.WriteHeader(status)
		return
	}
	encoded, _ := json.Marshal(text)
	if strings.Contains(string(body), `"stream":true`) {
		_, _ = w.Write([]byte(`data: {"choices":[{"delta":{"content":` + string(encoded) + `},"finish_reason":"stop"}]}` + "\n\ndata: [DONE]\n\n"))
		return
	}
	_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":` + string(encoded) + `}}]}`))
}

func (c *capture) sent() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.bodies...)
}

type capturedProvider struct {
	scenarioProvider
	mu     sync.Mutex
	config models.ProviderConfig
}

func (p *capturedProvider) Get(context.Context, string) (*models.ProviderConfig, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	config := p.config
	return &config, nil
}

type event struct {
	name string
	data map[string]any
}

type outbound struct {
	app      *WailsApp
	capture  *capture
	provider *capturedProvider
	names    *markerNames
	rules    *brokenRules
	mu       sync.Mutex
	events   []event
}

func newOutbound(t *testing.T) *outbound {
	t.Helper()
	s := newScenario(t)
	o := &outbound{app: s.app, capture: newCapture(t), names: &markerNames{}, rules: &brokenRules{}}
	o.provider = &capturedProvider{config: models.ProviderConfig{ID: "p", Type: models.ProviderKimi, APIHost: o.capture.server.URL, APIKey: "synthetic-test-key", ModelID: "m"}}

	connector, err := database.NewSQLCipherConnector(t.TempDir(), memoryKeyStore{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, connector.Close()) })
	require.NoError(t, connector.Migrate(context.Background()))
	messages := repository.NewMessageRepoSQLite(connector)
	deid := pipeline.NewDefaultDeidentifyPipeline(pipeline.NewL1RuleStage(),
		pipeline.NewL2NERStage(o.names, o.names), pipeline.NewL1ExtendedRuleStage())
	compliance, err := usecase.NewRuleComplianceChecker()
	require.NoError(t, err)
	o.rules.Deidentifier = deid
	intent := usecase.NewIntentResolver(usecase.NewQueryExpansionService())
	factory := ai.NewLLMClientFactory()
	o.app.chatOrchestrator = usecase.NewChatOrchestrator(usecase.ChatOrchestratorDeps{
		LLMFactory: factory, ProviderStore: o.provider, Compliance: compliance, DeidPipeline: o.rules,
		FactRepo: s.facts, ConfidenceAggregator: usecase.NewConfidenceAggregator(),
		IntentResolver: intent, LocalAnswer: usecase.NewLocalAnswerService(usecase.NewLocalAnswerConfig()),
	})
	estimator := usecase.NewContextEstimator(ai.NewHFTokenCounter(), usecase.NewContextLengthResolver(o.provider))
	o.app.compressionService = usecase.NewCompressionService(estimator, factory, o.provider, messages, deid)
	o.app.msgRepo = messages
	o.app.convRepo = repository.NewConversationRepoSQLite(connector)
	o.app.providerStore = o.provider
	o.app.eventSink = func(name string, data ...any) {
		o.mu.Lock()
		defer o.mu.Unlock()
		payload, _ := data[0].(map[string]any)
		if payload == nil {
			if text, ok := data[0].(map[string]string); ok {
				payload = map[string]any{"title": text["title"], "conv_id": text["conv_id"]}
			}
		}
		o.events = append(o.events, event{name, payload})
	}
	t.Cleanup(o.app.titleWork.Wait)
	return o
}

func (o *outbound) conversation(t *testing.T) string {
	t.Helper()
	o.app.config.DefaultModel = "m"
	id, err := o.app.CreateConversation()
	require.NoError(t, err)
	return id
}

func (o *outbound) last(name string) map[string]any {
	o.mu.Lock()
	defer o.mu.Unlock()
	for i := len(o.events) - 1; i >= 0; i-- {
		if o.events[i].name == name {
			return o.events[i].data
		}
	}
	return nil
}

func (o *outbound) title(t *testing.T, id string) string {
	t.Helper()
	o.app.titleWork.Wait()
	conv, err := o.app.convRepo.GetByID(context.Background(), models.ConversationID(id))
	require.NoError(t, err)
	return conv.Title
}

func request(conv, turn string, contents ...string) SendMessageRequest {
	req := SendMessageRequest{ConversationID: conv, ProviderID: "p", AIMessageID: turn}
	roles := []models.Role{models.RoleUser, models.RoleAssistant}
	for i, content := range contents {
		req.Messages = append(req.Messages, models.Message{Role: roles[i%2], Content: content})
	}
	return req
}

// brokenRules 在 broken 置位后模拟规则无法执行
type brokenRules struct {
	usecase.Deidentifier
	broken bool
}

func (r *brokenRules) Execute(ctx context.Context, raw string, level models.DesensitizationLevel) (models.DeidentifyResult, error) {
	if r.broken {
		return models.DeidentifyResult{}, errors.New("synthetic rule load failure")
	}
	return r.Deidentifier.Execute(ctx, raw, level)
}

// entrances 覆盖两个对话入口
func entrances(o *outbound) map[string]func(SendMessageRequest) error {
	return map[string]func(SendMessageRequest) error{
		"SendMessage": func(r SendMessageRequest) error {
			_, err := o.app.SendMessage(r)
			return err
		},
		"SendMessageStream": o.app.SendMessageStream,
	}
}

func assertNoIdentifiers(t *testing.T, bodies []string, extra ...string) {
	t.Helper()
	for i, body := range bodies {
		for _, marker := range append([]string{phoneMarker, nameMarker}, extra...) {
			assert.False(t, strings.Contains(body, marker), "request %d carries marker %d", i, len(marker))
		}
	}
}

func TestOutbound_CheckedContentReachesTheModel(t *testing.T) {
	for _, level := range []models.DesensitizationLevel{models.DesensitizationStandard, models.DesensitizationStrict} {
		o := newOutbound(t)
		o.app.config.DesensitizationLevel = level
		for name, send := range entrances(o) {
			conv := o.conversation(t)
			before := len(o.capture.sent())

			require.NoError(t, send(request(conv, "a1", "我叫"+nameMarker+" 电话 "+phoneMarker, "好的"+nameMarker, "再说一次")), name)
			o.app.titleWork.Wait()

			sent := o.capture.sent()[before:]
			require.NotEmpty(t, sent, name)
			assertNoIdentifiers(t, sent)
			assert.Contains(t, sent[0], "再说一次", "%s %s: the safe question arrives", name, level)
		}
	}
}

func TestOutbound_NothingIsSentWhenTheSendIsRefused(t *testing.T) {
	cases := map[string]func(*outbound, *SendMessageRequest){
		"standard, detector unavailable": func(o *outbound, _ *SendMessageRequest) { o.names.down = true },
		"standard, rules fail to run":    func(o *outbound, _ *SendMessageRequest) { o.rules.broken = true },
		"standard, detector fails": func(_ *outbound, r *SendMessageRequest) {
			r.Messages[0].Content = nerFailMarker + phoneMarker
		},
		"standard, history unverifiable": func(_ *outbound, r *SendMessageRequest) {
			*r = request(r.ConversationID, "a1", nerFailMarker, "好", "现在呢")
		},
		"strict, detector unavailable": func(o *outbound, _ *SendMessageRequest) {
			o.app.config.DesensitizationLevel = models.DesensitizationStrict
			o.names.down = true
		},
		"forged approval":     func(_ *outbound, r *SendMessageRequest) { r.ApprovalToken = "00000000000000000000000000000000" },
		"unknown destination": func(o *outbound, _ *SendMessageRequest) { o.provider.config.APIHost = "not a url" },
	}
	for name, arrange := range cases {
		o := newOutbound(t)
		for entrance, send := range entrances(o) {
			conv := o.conversation(t)
			req := request(conv, "a1", "电话 "+phoneMarker)
			arrange(o, &req)

			assert.Error(t, send(req), "%s via %s", name, entrance)

			assert.Empty(t, o.capture.sent(), "%s via %s", name, entrance)
			assert.Empty(t, o.title(t, conv), name)
		}
	}
}

func TestOutbound_TextWithoutIdentifiersArrivesUnchanged(t *testing.T) {
	o := newOutbound(t)

	_, err := o.app.SendMessage(request(o.conversation(t), "a1", "睡前可以喝牛奶吗"))
	o.app.titleWork.Wait()

	require.NoError(t, err)
	require.NotEmpty(t, o.capture.sent())
	assert.Contains(t, o.capture.sent()[0], "睡前可以喝牛奶吗")
}

func TestOutbound_RetryStopsWhenTheDestinationChanges(t *testing.T) {
	o := newOutbound(t)
	o.capture.reply = func(string) (int, string) {
		o.provider.mu.Lock()
		defer o.provider.mu.Unlock()
		o.provider.config.ModelID = "another-model"
		return http.StatusBadGateway, ""
	}

	_, err := o.app.SendMessage(request(o.conversation(t), "a1", "现在怎么办"))

	assert.Error(t, err)
	assert.Len(t, o.capture.sent(), 1)
}

func degradedSend(t *testing.T, o *outbound) (SendMessageRequest, map[string]any) {
	t.Helper()
	o.app.config.DesensitizationLevel = models.DesensitizationStrict
	req := request(o.conversation(t), "a1", nerFailMarker+phoneMarker, "好", "电话 "+phoneMarker+" 现在怎么办")
	require.NoError(t, o.app.SendMessageStream(req))
	require.Empty(t, o.capture.sent(), "nothing before confirmation")
	confirm := o.last("chat:deid:confirm")
	require.NotNil(t, confirm)
	return req, confirm
}

func TestOutbound_StrictDegradedSendsOnceAndMatchesThePreview(t *testing.T) {
	o := newOutbound(t)
	req, confirm := degradedSend(t, o)
	destination, _ := confirm["destination"].(usecase.Destination)
	assert.Equal(t, o.capture.server.URL, destination.Endpoint)
	assert.Equal(t, []string{"history"}, confirm["removed"])
	assert.Empty(t, o.title(t, req.ConversationID), "no title before the send is accepted")

	req.ApprovalToken, _ = confirm["token"].(string)
	results := make(chan error, 2)
	for range 2 { // 双击
		go func() { results <- o.app.SendMessageStream(req) }()
	}
	first, second := <-results, <-results
	o.app.titleWork.Wait()

	assert.True(t, (first == nil) != (second == nil), "exactly one click sends: %v / %v", first, second)
	var chats []string
	for _, body := range o.capture.sent() {
		if strings.Contains(body, `"stream":true`) {
			chats = append(chats, body)
		}
	}
	require.Len(t, chats, 1)
	var wire struct {
		Messages []models.Message `json:"messages"`
	}
	require.NoError(t, json.Unmarshal([]byte(chats[0]), &wire))
	assert.Equal(t, confirm["preview"], wire.Messages)
	assertNoIdentifiers(t, o.capture.sent(), nerFailMarker)
	history, err := o.app.GetConversationMessages(req.ConversationID)
	require.NoError(t, err)
	assert.Len(t, history, 2, "the confirmed question is stored once")
}

func TestOutbound_WithdrawnApprovalSendsNothing(t *testing.T) {
	withdraw := map[string]func(*outbound, *SendMessageRequest){
		"cancel": func(o *outbound, r *SendMessageRequest) { o.app.CancelSendApproval(r.ConversationID) },
		"stop": func(o *outbound, r *SendMessageRequest) {
			o.app.CancelSendApproval(r.ConversationID)
			o.app.StopGeneration()
		},
		"edited after ok": func(_ *outbound, r *SendMessageRequest) { r.Messages[2].Content += " 改" },
		"delete":          func(o *outbound, r *SendMessageRequest) { _ = o.app.DeleteConversation(r.ConversationID) },
		"model changed":   func(o *outbound, r *SendMessageRequest) { r.ProviderID = "q" },
		"level changed": func(o *outbound, _ *SendMessageRequest) {
			o.app.config.DesensitizationLevel = models.DesensitizationStandard
		},
		// 这里缺少存储，绑定本身会失败；授权同样必须作废
		"memory changed":    func(o *outbound, _ *SendMessageRequest) { _ = o.app.DeleteMemory("f1") },
		"knowledge changed": func(o *outbound, _ *SendMessageRequest) { _ = o.app.DeleteKnowledgeDocument("k1") },
	}
	for name, change := range withdraw {
		o := newOutbound(t)
		req, confirm := degradedSend(t, o)
		req.ApprovalToken, _ = confirm["token"].(string)

		change(o, &req)

		assert.Error(t, o.app.SendMessageStream(req), name)
		assert.Empty(t, o.capture.sent(), name)
	}
}

func TestOutbound_ApprovedContentIsNeverRetried(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusBadGateway} {
		o := newOutbound(t)
		o.capture.reply = func(string) (int, string) { return status, "" }
		req, confirm := degradedSend(t, o)
		req.ApprovalToken, _ = confirm["token"].(string)

		assert.Error(t, o.app.SendMessageStream(req))

		assert.Len(t, o.capture.sent(), 1, "status %d", status)
	}
}

func TestOutbound_RedirectIsNotFollowed(t *testing.T) {
	o := newOutbound(t)
	elsewhere := newCapture(t)
	redirect := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.server.URL, http.StatusPermanentRedirect)
	}))
	redirect.Start()
	t.Cleanup(redirect.Close)
	o.provider.config.APIHost = redirect.URL

	_, err := o.app.SendMessage(request(o.conversation(t), "a1", "现在怎么办"))

	assert.Error(t, err)
	assert.Empty(t, elsewhere.sent())
}

func TestOutbound_StopCancelsTheRequestInFlight(t *testing.T) {
	o := newOutbound(t)
	arrived, release := make(chan struct{}), make(chan struct{})
	o.capture.reply = func(string) (int, string) {
		close(arrived)
		<-release
		return http.StatusOK, "迟到的回答"
	}
	conv := o.conversation(t)
	done := make(chan error, 1)
	go func() { done <- o.app.SendMessageStream(request(conv, "a1", "现在怎么办")) }()
	<-arrived

	o.app.StopGeneration()
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("stop did not cancel the request")
	}
	close(release)

	assert.Len(t, o.capture.sent(), 1, "the request already sent is the only one")
	assert.Empty(t, o.title(t, conv))
	history, err := o.app.GetConversationMessages(conv)
	require.NoError(t, err)
	for _, message := range history {
		assert.NotContains(t, message.Content, "迟到")
	}
}

// The user chose to send text as typed; nothing may be altered or withheld.
func TestOutbound_OffSendsTheTextAsTyped(t *testing.T) {
	o := newOutbound(t)
	o.app.config.DesensitizationLevel = models.DesensitizationOff
	o.names.down = true
	for entrance, send := range entrances(o) {
		before := len(o.capture.sent())

		require.NoError(t, send(request(o.conversation(t), "a1", "电话 "+phoneMarker)), entrance)

		require.Greater(t, len(o.capture.sent()), before, entrance)
		assert.Contains(t, fmt.Sprint(o.capture.sent()[before]), phoneMarker, entrance)
	}
}

func TestOutbound_CompressionAndExtractionCheckForThemselves(t *testing.T) {
	blocked := map[string]func(*outbound){
		"detector unavailable": func(o *outbound) { o.names.down = true },
	}
	for name, arrange := range blocked {
		o := newOutbound(t)
		arrange(o)
		conv := o.conversation(t)
		for _, content := range []string{"开头", "电话 " + phoneMarker, "中间", "结尾1", "结尾2"} {
			o.app.saveUserMessage(context.Background(), conv, models.Message{Role: models.RoleUser, Content: content})
		}

		require.NoError(t, o.app.CompressSession(CompressSessionRequest{ConversationID: conv, ProviderID: "p", ModelID: "m", Strategy: string(usecase.StrategyLLMSelfSummarize), AnchorCount: 1, RecentCount: 1}), name)
		facts, err := o.app.chatOrchestrator.ExtractFactsFromReply(context.Background(), "电话 "+phoneMarker, "", "p", o.app.config.DesensitizationLevel)

		require.NoError(t, err, name)
		assert.Empty(t, facts, name)
		assert.Empty(t, o.capture.sent(), name)
	}

	o := newOutbound(t)
	conv := o.conversation(t)
	for _, content := range []string{"开头", "我是" + nameMarker + " 电话 " + phoneMarker, "结尾"} {
		o.app.saveUserMessage(context.Background(), conv, models.Message{Role: models.RoleUser, Content: content})
	}
	require.NoError(t, o.app.CompressSession(CompressSessionRequest{ConversationID: conv, ProviderID: "p", ModelID: "m", Strategy: string(usecase.StrategyLLMSelfSummarize), AnchorCount: 1, RecentCount: 1}))
	require.Len(t, o.capture.sent(), 1, "positive control: the summary request is made")
	assertNoIdentifiers(t, o.capture.sent())
}

func TestTitle_GeneratedOnceForTheFirstAcceptedTurn(t *testing.T) {
	o := newOutbound(t)
	o.capture.reply = func(body string) (int, string) {
		if strings.Contains(body, "简短标题") {
			return http.StatusOK, "睡眠问题"
		}
		return http.StatusOK, "可以先注意休息。"
	}
	conv := o.conversation(t)

	require.NoError(t, o.app.SendMessageStream(request(conv, "a1", "我叫"+nameMarker+" 电话"+phoneMarker+" 睡不着")))
	assert.Equal(t, "睡眠问题", o.title(t, conv))
	require.NoError(t, o.app.SendMessageStream(request(conv, "a2", "睡不着", "好", "还是睡不着")))
	o.app.titleWork.Wait()

	assert.Len(t, o.capture.sent(), 3, "two answers and one title")
	assertNoIdentifiers(t, o.capture.sent())
	assert.Equal(t, "睡眠问题", o.last("chat:title:generated")["title"])
}

func TestTitle_UnsafeOrFailedResultKeepsTheDefault(t *testing.T) {
	replies := map[string]struct {
		status int
		text   string
	}{
		"phone":       {http.StatusOK, phoneMarker},
		"name":        {http.StatusOK, nameMarker + "失眠"},
		"placeholder": {http.StatusOK, "{{PHONE_1}}"},
		"empty":       {http.StatusOK, "。。。"},
		"diagnosis":   {http.StatusOK, "你患有高血压"},
		"failure":     {http.StatusBadRequest, ""},
	}
	for name, r := range replies {
		o := newOutbound(t)
		o.capture.reply = func(body string) (int, string) {
			if strings.Contains(body, "简短标题") {
				return r.status, r.text
			}
			return http.StatusOK, "可以先注意休息。"
		}
		conv := o.conversation(t)

		require.NoError(t, o.app.SendMessageStream(request(conv, "a1", "我是"+nameMarker+" 睡不着")), name)

		assert.Empty(t, o.title(t, conv), name)
		assert.Nil(t, o.last("chat:title:generated"), name)
		assert.Len(t, o.capture.sent(), 2, "%s: no second attempt with the original text", name)
	}
}

func TestTitle_LateResultCannotOverwriteTheUser(t *testing.T) {
	interrupt := map[string]func(*outbound, string){
		"rename":          func(o *outbound, id string) { require.NoError(t, o.app.RenameConversation(id, "我的标题")) },
		"rename to empty": func(o *outbound, id string) { require.NoError(t, o.app.RenameConversation(id, "新对话")) },
		"delete":          func(o *outbound, id string) { require.NoError(t, o.app.DeleteConversation(id)) },
		"delete, restore": func(o *outbound, id string) {
			require.NoError(t, o.app.DeleteConversation(id))
			require.NoError(t, o.app.RestoreConversation(id))
		},
		"stop": func(o *outbound, _ string) { o.app.StopGeneration() },
	}
	for name, act := range interrupt {
		o := newOutbound(t)
		arrived, release := make(chan struct{}), make(chan struct{})
		o.capture.reply = func(body string) (int, string) {
			if !strings.Contains(body, "简短标题") {
				return http.StatusOK, "可以先注意休息。"
			}
			close(arrived)
			<-release
			return http.StatusOK, "迟到标题"
		}
		conv := o.conversation(t)
		require.NoError(t, o.app.SendMessageStream(request(conv, "a1", "睡不着")), name)
		<-arrived

		act(o, conv)
		close(release)
		o.app.titleWork.Wait()

		require.NoError(t, o.app.RestoreConversation(conv))
		assert.NotEqual(t, "迟到标题", o.title(t, conv), name)
		assert.Nil(t, o.last("chat:title:generated"), name)
	}
}
