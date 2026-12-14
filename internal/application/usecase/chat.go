// Package usecase 应用用例层，编排领域对象完成完整业务流程。
package usecase

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/wire"
	"github.com/hzhan516/medmemo/internal/application"
	"github.com/hzhan516/medmemo/internal/application/port"
	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/domain/repository"
	"github.com/hzhan516/medmemo/pkg/models"
	"github.com/hzhan516/medmemo/pkg/resourcepath"
)

// Deidentifier 脱敏流水线接口。
// level 决定分级执行策略（standard/strict/off 由上层预先判定后传入）。
type Deidentifier interface {
	Execute(ctx context.Context, raw string, level models.DesensitizationLevel) (models.DeidentifyResult, error)
}

// ChatOrchestratorDeps 聚合 ChatOrchestrator 所需的全部依赖。
type ChatOrchestratorDeps struct {
	LLMFactory           port.LLMClientFactory
	ProviderStore        port.ProviderStore
	MemoryRepo           port.MemoryRepository
	Detector             port.SensitiveDetector
	Compliance           ComplianceChecker
	DeidPipeline         Deidentifier
	MemoryRetriever      MemoryQuerier
	ConfidenceAggregator *ConfidenceAggregator
	FactRepo             repository.FactRepository
	IntentResolver       *IntentResolver
	LocalAnswer          *LocalAnswerService
	KnowledgeSearch      *KnowledgeSearchService
	CitationBuilder      *CitationBuilder
}

// ChatOrchestrator 对话流程编排器。
type ChatOrchestrator struct {
	llmFactory           port.LLMClientFactory
	providerStore        port.ProviderStore
	memoryRepo           port.MemoryRepository
	detector             port.SensitiveDetector
	compliance           ComplianceChecker
	deidPipeline         Deidentifier
	memoryRetriever      MemoryQuerier
	confidenceAggregator *ConfidenceAggregator
	factRepo             repository.FactRepository
	intentResolver       *IntentResolver
	localAnswer          *LocalAnswerService
	knowledgeSearch      *KnowledgeSearchService
	citationBuilder      *CitationBuilder
	confirmations        *confirmationStore
	approvals            *approvalStore
	// 全局事实提取限流器，跨调用共享速率限制
	factExtractMu       sync.Mutex
	factExtractLastCall time.Time
	factExtractMinGap   time.Duration // 最小 15 秒间隔，避免与主对话竞争
	// 云端事实提取因脱敏失败而放弃的次数（fail-closed 审计指标）
	factExtractDeidAborts atomic.Int64
}

// NewChatOrchestrator 构造函数，供 Wire 注入。
func NewChatOrchestrator(deps ChatOrchestratorDeps) *ChatOrchestrator {
	return &ChatOrchestrator{
		llmFactory:           deps.LLMFactory,
		providerStore:        deps.ProviderStore,
		memoryRepo:           deps.MemoryRepo,
		detector:             deps.Detector,
		compliance:           deps.Compliance,
		deidPipeline:         deps.DeidPipeline,
		memoryRetriever:      deps.MemoryRetriever,
		confidenceAggregator: deps.ConfidenceAggregator,
		factRepo:             deps.FactRepo,
		intentResolver:       deps.IntentResolver,
		localAnswer:          deps.LocalAnswer,
		knowledgeSearch:      deps.KnowledgeSearch,
		citationBuilder:      deps.CitationBuilder,
		factExtractMinGap:    15 * time.Second,
		confirmations:        newConfirmationStore(),
		approvals:            newApprovalStore(),
	}
}

// FactExtractDeidAbortCount 返回云端事实提取因脱敏失败而放弃的次数
func (c *ChatOrchestrator) FactExtractDeidAbortCount() int64 {
	if c == nil {
		return 0
	}
	return c.factExtractDeidAborts.Load()
}

// ChatRequest 对话请求 DTO。
type ChatRequest struct {
	ConversationID       models.ConversationID
	Messages             []models.Message
	Model                models.ProviderType
	ProviderID           string
	DesensitizationLevel models.DesensitizationLevel
	// Prepared 为本包组装并校验过的结果。非 nil 时直接复用，避免发送路径重复组装。
	Prepared *PreparedPrompt
	// TurnID 与 ApprovalToken 用于兑现严格级降级内容的一次性发送授权。
	TurnID        string
	ApprovalToken string
	// Submitted 是界面提交的原始消息。发送前的历史压缩会改写 Messages，授权按原始内容绑定。
	Submitted []models.Message
	// Admitted 在内容已获准处理、尚未调用模型前回调。
	Admitted func()
	// Succeeded 仅在实际模型成功应答后回调。
	Succeeded func(AcceptedTurn)
}

// PreparedPrompt 是 prepareMessages 的完整产物。远程目标的 Messages 已通过出网校验。
type PreparedPrompt struct {
	Messages  []models.Message
	Citations []entity.KnowledgeCitation
	// Originals 是占位符到原文的映射，只用于在本机还原模型回复。
	Originals map[string]string
	// Removed 非空表示严格级下删除了无法校验的内容，须经用户确认才能发送。
	Removed []string
	// Err 非 nil 表示本次内容不得发送。
	Err      error
	target   *target
	approved bool
	// question 是已清除跳过值的本轮提问，组装时取定：之后切换会话会清空跳过记录
	question string
}

// ChatResponse 对话响应 DTO。
type ChatResponse struct {
	Reply            string
	ConfidenceResult *entity.ConfidenceResult
	Warnings         []string
}

// findLastUserMessage 定位最后一条用户消息，无则返回 -1。
func findLastUserMessage(msgs []models.Message) int {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == models.RoleUser {
			return i
		}
	}
	return -1
}

// injectSystemPrefix 将一段系统级上下文前缀注入到消息列表中。
func injectSystemPrefix(msgs []models.Message, prefix string) []models.Message {
	if prefix == "" {
		return msgs
	}
	result := make([]models.Message, 0, len(msgs)+1)
	if len(msgs) > 0 && msgs[0].Role == models.RoleSystem {
		result = append(result, models.Message{
			Role:    models.RoleSystem,
			Content: prefix + "\n\n" + msgs[0].Content,
		})
		result = append(result, msgs[1:]...)
	} else {
		result = append(result, models.Message{Role: models.RoleSystem, Content: prefix})
		result = append(result, msgs...)
	}
	return result
}

// injectMemories 以权威档案事实注入，避免模型反复追问已确认信息。
// 敏感事实会被跳过（纵深防御，与检索阶段的过滤形成双重保障）。
// local 提供脱敏前的原文：引用面板只在本机展示，应显示用户自己的记录。
func injectMemories(msgs []models.Message, memories []*entity.HealthMemory, local map[models.MemoryID]string) ([]models.Message, []entity.KnowledgeCitation) {
	var parts []string
	var offered []entity.KnowledgeCitation
	for _, m := range memories {
		if m.IsSensitive {
			continue
		}
		content := strings.TrimSpace(m.Content)
		if content != "" {
			source := memoryCitation(len(offered)+1, m, local[m.ID])
			offered = append(offered, source)
			parts = append(parts, fmt.Sprintf("[%d] %s（%s）", source.Marker, content, recordedOn(m.CreatedAt)))
		}
	}
	if len(parts) == 0 {
		return msgs, nil
	}
	memCtx := "【该用户已确认的个人健康档案（内部参考，请勿原样展示给用户）】\n" +
		"以下为该用户此前确认过的记录，附录入日期，未标测量日期的记录测量时间未知；" +
		"回答依赖某项记录的现状时，说明记录日期并请用户确认是否仍如此，其余情况不要重复询问。" +
		"（这些仅为个人事实记录，不构成诊断依据，回答仍须遵守健康信息合规要求）\n" + citeInstruction + "\n" +
		strings.Join(parts, "\n")
	return injectSystemPrefix(msgs, memCtx), offered
}

// AssemblePromptForEstimate 复用 prepareMessages 的只读组装逻辑，用于估算真实 prompt。
// 内部仅做检索/脱敏，不写库、不调用 LLM，可安全用于用量估算。
func (c *ChatOrchestrator) AssemblePromptForEstimate(ctx context.Context, req ChatRequest) []models.Message {
	return c.PreparePrompt(ctx, req).Messages
}

// PreparePrompt 返回完整预组装结果（消息 + 脱敏映射 + 知识引用），供估算与发送路径复用。
// 内部仅做检索/脱敏，不写库、不调用 LLM。
func (c *ChatOrchestrator) PreparePrompt(ctx context.Context, req ChatRequest) PreparedPrompt {
	return c.prepareMessages(ctx, req)
}

// knowledgeRecall 是知识库检索并构建引用后的结果。
type knowledgeRecall struct {
	citations []entity.KnowledgeCitation
	snippets  []string
}

// recall 同时执行记忆检索和知识库检索，两者用同一查询且互不依赖。
func (c *ChatOrchestrator) recall(ctx context.Context, conversationID models.ConversationID, query string) ([]*entity.HealthMemory, knowledgeRecall) {
	var memories []*entity.HealthMemory
	var memoryDone sync.WaitGroup
	if c.memoryRetriever != nil {
		memoryDone.Go(func() {
			defer recoverModule("memory recall")
			found, err := c.memoryRetriever.RetrieveForContext(ctx, query, string(conversationID), 3)
			if err != nil {
				fmt.Printf("[recall] memory retrieval failed: %v\n", err)
				return
			}
			memories = found
		})
	}
	knowledge := c.recallKnowledge(ctx, query)
	memoryDone.Wait()
	return c.usableMemories(ctx, conversationID, query, memories), knowledge
}

func (c *ChatOrchestrator) recallKnowledge(ctx context.Context, query string) knowledgeRecall {
	if c.knowledgeSearch == nil || c.citationBuilder == nil {
		return knowledgeRecall{}
	}
	results, err := c.knowledgeSearch.Search(ctx, query, 10)
	if err != nil {
		fmt.Printf("[recall] knowledge search failed: %v\n", err)
		return knowledgeRecall{}
	}
	if len(results) == 0 {
		return knowledgeRecall{}
	}
	citations, snippets, err := c.citationBuilder.Build(ctx, results, 3)
	if err != nil {
		fmt.Printf("[recall] citation build failed: %v\n", err)
	}
	return knowledgeRecall{citations: citations, snippets: snippets}
}

// prepareMessages 组装完整提示词，远程目标再整体过一次出网校验。
func (c *ChatOrchestrator) prepareMessages(ctx context.Context, req ChatRequest) PreparedPrompt {
	if req.ApprovalToken != "" {
		approved, err := c.approvals.take(req)
		if err != nil {
			return PreparedPrompt{Err: err}
		}
		return approved
	}
	// 只复用本包生成的结果；外部拼装的 Prepared 没有目标，按未校验处理。
	if req.Prepared != nil && (req.Prepared.target != nil || req.Prepared.Err != nil) {
		return *req.Prepared
	}
	destination, err := resolveTarget(ctx, c.providerStore, c.llmFactory, req.ProviderID)
	if err != nil {
		return PreparedPrompt{Err: err}
	}
	messages, citations := c.assemble(ctx, req)
	prepared := PreparedPrompt{Messages: messages, Citations: citations, target: destination}
	if lastIdx := findLastUserMessage(req.Messages); lastIdx >= 0 {
		prepared.question = c.ScrubSkippedText(req.ConversationID, req.Messages[lastIdx].Content)
	}
	if destination.local {
		return prepared
	}
	checked, err := screenOutbound(ctx, c.deidPipeline, req.DesensitizationLevel, messages)
	if err != nil {
		return PreparedPrompt{Err: err, target: destination}
	}
	prepared.Messages, prepared.Originals, prepared.Removed = checked.messages, checked.originals, checked.removed
	if slices.Contains(checked.removed, removedContext) {
		prepared.Citations = nil
	}
	return prepared
}

// assemble 在本机拼装历史、记忆与知识片段。检索只用本地模型，原文不出设备。
func (c *ChatOrchestrator) assemble(ctx context.Context, req ChatRequest) ([]models.Message, []entity.KnowledgeCitation) {
	messages := withoutOldMarkers(req.Messages)
	var citations []entity.KnowledgeCitation
	if lastIdx := findLastUserMessage(messages); lastIdx >= 0 {
		memories, found := c.recall(ctx, req.ConversationID, messages[lastIdx].Content)
		messages, citations = injectMemories(messages, memories, memoryContents(memories))
		messages, citations = injectKnowledge(messages, found, citations)
	}
	return c.ScrubSkipped(req.ConversationID, messages), citations
}

// admit 决定组装结果能否现在发送；降级内容先登记一次性授权。
func (c *ChatOrchestrator) admit(req ChatRequest, prepared PreparedPrompt) error {
	if prepared.Err != nil {
		return prepared.Err
	}
	if len(prepared.Removed) == 0 || prepared.approved {
		return nil
	}
	token, err := c.approvals.hold(req, prepared)
	if err != nil {
		return err
	}
	return &ApprovalRequiredError{Token: token, Destination: prepared.target.destination(), Removed: prepared.Removed, Preview: prepared.Messages}
}

// call 为本次调用附上放行凭证；经授权的降级内容只允许一次请求。
func (c *ChatOrchestrator) call(ctx context.Context, prepared PreparedPrompt) context.Context {
	return prepared.target.clearFor(ctx, c.providerStore, prepared.Messages, prepared.approved)
}

func (req ChatRequest) admitted() {
	if req.Admitted != nil {
		req.Admitted()
	}
}

func (c *ChatOrchestrator) succeeded(req ChatRequest, prepared PreparedPrompt) {
	if req.Succeeded == nil || findLastUserMessage(req.Messages) < 0 {
		return
	}
	req.Succeeded(AcceptedTurn{req.ConversationID, prepared.question, prepared.target, req.DesensitizationLevel})
}

// calculateConfidenceWithRawScore 包装 ConfidenceAggregator.CalculateWithRawScore，带 nil 防护。
func (c *ChatOrchestrator) calculateConfidenceWithRawScore(score float64, sources []string) *entity.ConfidenceResult {
	if c.confidenceAggregator == nil {
		return &entity.ConfidenceResult{
			OverallScore: score,
			Level:        entity.ConfidenceLevelE,
			Breakdown:    map[string]float64{},
			Explanation:  "置信度引擎未初始化",
			Suggestion:   entity.ConfidenceLevelE.Suggestion(),
			MissingInfo:  []string{},
		}
	}
	return c.confidenceAggregator.CalculateWithRawScore(score, sources)
}

// tryLocalAnswer 尝试对高置信个人事实查询进行本地短路回答。
// 命中 approved fact 时返回 (answer, true, nil)；未命中时返回 ("", false, nil)；
// 数据库异常时返回错误（调用方应降级到 LLM 链路）。
func (c *ChatOrchestrator) tryLocalAnswer(ctx context.Context, conversation models.ConversationID, query string) (string, bool, error) {
	result := c.intentResolver.Resolve(query)
	if result == nil || result.Confidence != ConfidenceHigh {
		return "", false, nil
	}
	fact, err := c.factRepo.FindLatestApprovedByPredicates(ctx, c.localAnswer.Subject(), result.Predicates)
	if err != nil {
		if errors.Is(err, entity.ErrFactNotFound) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("本地事实查询失败: %w", err)
	}
	choice, _ := c.confirmations.choice(conversation, fact.FactID)
	if choice == FactSkip {
		return "按您的选择，本次不使用这项记录。", true, nil
	}
	return c.localAnswer.Format(result.Intent, fact, choice), true, nil
}

// Execute 执行单次对话用例（非流式）。
func (c *ChatOrchestrator) Execute(ctx context.Context, req ChatRequest) (*ChatResponse, error) {
	// 前置本地短路（复述本人记录不是医学判断，不附置信度）：高置信个人事实查询直接返回，不走 LLM
	lastIdx := findLastUserMessage(req.Messages)
	if lastIdx >= 0 {
		answer, ok, err := c.tryLocalAnswer(ctx, req.ConversationID, req.Messages[lastIdx].Content)
		if err != nil {
			fmt.Printf("[ChatOrchestrator] tryLocalAnswer error, fallback to LLM: %v\n", err)
		} else if ok {
			req.admitted()
			return &ChatResponse{
				Reply: answer,
			}, nil
		}
	}

	prepared := c.prepareMessages(ctx, req)
	if err := c.admit(req, prepared); err != nil {
		return nil, err
	}
	req.admitted()
	messages, citations := prepared.Messages, prepared.Citations

	reply, err := prepared.target.client.Chat(c.call(ctx, prepared), messages)
	if err != nil {
		return nil, fmt.Errorf("chat execution failed: %w", err)
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("chat execution cancelled: %w", ctx.Err())
	}
	c.succeeded(req, prepared)

	reply, citations = resolveCitations(restoreLocally(reply, prepared.Originals), citations)

	// 合规检测（去掉引用标记，避免标记拆开受限词语）
	compResult, err := c.compliance.Check(ctx, stripMarkers(reply))
	if err != nil {
		// fail-closed: 合规检测异常时记录审计日志，返回安全替代文案
		fmt.Printf("[ChatOrchestrator] compliance check error, fail-closed: %v\n", err)
		reply = "内容审核服务暂时不可用，请稍后重试或咨询专业医生。"
		confidence := c.calculateConfidenceWithRawScore(0.0, []string{"合规检测异常"})
		return &ChatResponse{
			Reply:            reply,
			ConfidenceResult: confidence,
			Warnings:         []string{"COMPLIANCE_CHECK_ERROR"},
		}, nil
	}

	if rewritten(compResult) {
		reply, citations = compResult.SafeText, nil
	}

	warnings := make([]string, 0)
	if compResult.Level != application.L4Normal.String() {
		warnings = append(warnings, compResult.Level)
	}
	if compResult.Warning != "" {
		warnings = append(warnings, "WARNING:"+compResult.Warning)
	}
	if compResult.Notice != "" {
		warnings = append(warnings, "NOTICE:"+compResult.Notice)
	}
	if compResult.MatchedRule != "" {
		warnings = append(warnings, "RULE:"+compResult.MatchedRule)
	}

	// 计算回答置信度，并附加知识库引用
	confidence := c.calculateConfidence(ctx, reply, messages, citations)

	return &ChatResponse{
		Reply:            reply,
		ConfidenceResult: confidence,
		Warnings:         warnings,
	}, nil
}

// StreamExecute 执行流式对话用例。
// 采用逐 chunk 透传策略：LLM 每生成一个 token 立即通过 onChunk 推送到前端，
// 保持打字机效果；流结束后在后台执行输出还原与合规检测。
// 若还原或合规替换导致内容变化，返回的 finalContent 与流式过程中推送的内容不同，
// 由外层通过 chat:stream:replace 事件通知前端替换。
// 仅 L1（阻断级）返回 SafeText；L2/L3 保留原文，由外层通过
// chat:stream:compliance 事件追加标签。流式正常结束时返回 TokenUsage、置信度与最终内容。
func (c *ChatOrchestrator) StreamExecute(ctx context.Context, req ChatRequest, onChunk func(string)) (*models.TokenUsage, *entity.ConfidenceResult, string, error) {

	// 前置本地短路（复述本人记录不是医学判断，不附置信度）：高置信个人事实查询直接返回，不走 LLM Stream
	lastIdx := findLastUserMessage(req.Messages)
	if lastIdx >= 0 {
		answer, ok, err := c.tryLocalAnswer(ctx, req.ConversationID, req.Messages[lastIdx].Content)
		if err != nil {
			fmt.Printf("[ChatOrchestrator] tryLocalAnswer error, fallback to LLM: %v\n", err)
		} else if ok {
			req.admitted()
			onChunk(answer)
			return nil, nil, answer, nil
		}
	}

	// 预处理单独限时，避免 ONNX 推理耗尽流式预算；仍随停止生成一起取消。
	prepCtx, prepCancel := context.WithTimeout(ctx, 30*time.Second)
	defer prepCancel()
	prepared := c.prepareMessages(prepCtx, req)
	if err := c.admit(req, prepared); err != nil {
		return nil, nil, "", err
	}
	req.admitted()
	messages, citations := prepared.Messages, prepared.Citations

	// 逐 chunk 透传，保持打字机流式效果；占位符在本机即时换回原文。
	var fullReply strings.Builder
	shown := &placeholderStream{originals: prepared.Originals, emit: onChunk}
	usage, err := prepared.target.client.StreamChat(c.call(ctx, prepared), messages, func(chunk string) {
		// 停止后到达的内容一律丢弃。
		if ctx.Err() != nil {
			return
		}
		fullReply.WriteString(chunk)
		shown.push(chunk)
	})
	// 中断时已生成的部分也要完整交给调用方保存。
	shown.flush()
	if err != nil {
		return nil, nil, "", fmt.Errorf("stream execution failed: %w", err)
	}
	if ctx.Err() != nil {
		return nil, nil, "", fmt.Errorf("stream execution cancelled: %w", ctx.Err())
	}
	c.succeeded(req, prepared)
	reply, citations := resolveCitations(restoreLocally(fullReply.String(), prepared.Originals), citations)

	// 合规检测（保留原始回复，不替换 SafeText；合规提示由外层通过 chat:stream:compliance 事件追加）
	compResult, compErr := c.compliance.Check(ctx, stripMarkers(reply))
	if compErr != nil {
		// fail-closed: 合规检测异常时记录审计日志，返回安全替代文案，不阻断流
		fmt.Printf("[ChatOrchestrator] compliance check error, fail-closed: %v\n", compErr)
		reply = "内容审核服务暂时不可用，请稍后重试或咨询专业医生。"
	} else if compResult != nil && rewritten(compResult) {
		// 拦截或行内改写后替换正文（流式结束后通过 replace 事件通知前端）
		reply, citations = compResult.SafeText, nil
	}

	// 计算回答置信度，并附加知识库引用
	confidence := c.calculateConfidence(ctx, reply, messages, citations)

	return usage, confidence, reply, nil
}

// rewritten 表示规则改过正文：整段拦截，或行内替换了违规用词。
func rewritten(result *ComplianceResult) bool {
	return result.Blocked || len(result.ReplacedTerms) > 0
}

// calculateConfidence 为 AI 回复计算置信度结果。
// 若存在知识库引用则将其作为来源，否则降级为 llm_internal；从回复内容提取推理链，
// 上下文分数基于用户消息长度。
func (c *ChatOrchestrator) calculateConfidence(ctx context.Context, reply string, messages []models.Message, citations []entity.KnowledgeCitation) *entity.ConfidenceResult {
	if c.confidenceAggregator == nil {
		// 置信度引擎未注入时返回零值结果，避免 panic
		return &entity.ConfidenceResult{
			OverallScore: 0.0,
			Level:        entity.ConfidenceLevelE,
			Breakdown:    map[string]float64{},
			Explanation:  "置信度引擎未初始化",
			Suggestion:   entity.ConfidenceLevelE.Suggestion(),
			MissingInfo:  []string{},
		}
	}

	// 知识来源：优先使用检索到的知识库文档，否则降级为 LLM 内部推理
	var sources []entity.KnowledgeSource
	if documents := knowledgeOnly(citations); len(documents) > 0 {
		for _, ci := range documents {
			// 导入内容没有经过核验的出处；标题和格式不能抬高其来源等级。
			sources = append(sources, c.confidenceAggregator.tagger.Tag(entity.SourceUserDocument, ci.Title))
		}
	} else {
		sources = []entity.KnowledgeSource{
			c.confidenceAggregator.tagger.Tag(entity.SourceLLMInternal, "LLM 内部推理"),
		}
	}

	// 从回复内容提取推理链
	reasoning := c.confidenceAggregator.evaluator.ExtractReasoningChain(reply)

	// 上下文分数：基于用户消息长度简单评估（0-100）
	contextScore := 50.0
	for _, m := range messages {
		if m.Role == models.RoleUser {
			length := len(m.Content)
			if length > 100 {
				contextScore = 80.0
			} else if length > 30 {
				contextScore = 60.0
			}
		}
	}

	// 不确定性分数：检测回复中是否包含不确定性表达
	uncertaintyScore := 50.0
	lowerReply := strings.ToLower(reply)
	if strings.Contains(lowerReply, "不确定") || strings.Contains(lowerReply, "可能") ||
		strings.Contains(lowerReply, "建议") || strings.Contains(lowerReply, "也许") ||
		strings.Contains(lowerReply, "仅供参考") {
		uncertaintyScore = 85.0
	}

	result := c.confidenceAggregator.Calculate(
		sources,
		reasoning,
		contextScore,
		uncertaintyScore,
	)
	result.Citations = citations
	return result
}

// llmClientAdapter 将 port.LLMClient 适配为 FactLLMClient。
// 用于复用已配置的 Provider 进行事实提取，避免单独维护 LLM 配置。
type llmClientAdapter struct {
	client *gatedClient
}

func (a *llmClientAdapter) Chat(ctx context.Context, messages []string) (string, error) {
	msgs := make([]models.Message, len(messages))
	for i, m := range messages {
		msgs[i] = models.Message{Role: models.RoleUser, Content: m}
	}
	return a.client.Chat(ctx, msgs)
}

// ExtractFactsFromReply 从完整对话轮次（用户消息 + AI 回复）中提取结构化事实三元组。
// 使用当前会话的 Provider 创建 LLM client，异步调用时不阻塞主流程。
// 全局限流：确保事实提取与主对话、其他事实提取之间有足够间隔，避免触发 429。
func (c *ChatOrchestrator) ExtractFactsFromReply(ctx context.Context, userContent, aiReply, providerID string, level models.DesensitizationLevel) ([]*entity.ExtractedFact, error) {
	// 只从用户消息中提取事实，避免把 AI 回复中的建议、能力限制等抽成记忆。
	_ = aiReply

	if providerID == "" {
		return nil, nil
	}

	// 全局限流：确保事实提取与主对话、其他事实提取之间有足够间隔
	c.factExtractMu.Lock()
	elapsed := time.Since(c.factExtractLastCall)
	if elapsed < c.factExtractMinGap {
		wait := c.factExtractMinGap - elapsed
		c.factExtractMu.Unlock()
		fmt.Printf("[ExtractFacts] rate limited, waiting %v\n", wait)
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		c.factExtractMu.Lock()
	}
	c.factExtractLastCall = time.Now()
	c.factExtractMu.Unlock()

	// 只从用户消息中提取事实，避免把 AI 回复中的建议、能力限制等抽成记忆。
	if userContent == "" {
		return nil, nil
	}

	destination, err := resolveTarget(ctx, c.providerStore, c.llmFactory, providerID)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve llm client for fact extraction: %w", err)
	}

	client := &gatedClient{target: destination, providers: c.providerStore, deid: c.deidPipeline, level: level}
	facts, err := NewFactExtractor(&llmClientAdapter{client: client}).ParseFacts(ctx, userContent)
	if isPolicyRefusal(err) {
		// 按规则不能出网的任务直接结束，不进入重试队列。
		c.factExtractDeidAborts.Add(1)
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to parse facts: %w", err)
	}
	facts = ApplyFactQualityGate(facts)

	// 本地还原：发生过还原的事实直接标记敏感，再与 PII 检测结果取 OR
	sd := NewSensitiveDetector()
	for _, f := range facts {
		restored := restoreFactFields(f, client.originals)
		if restored || sd.Detect(f) { // 医学关键词不驱动 IsSensitive（见 #280）
			f.IsSensitive = true
		}
	}

	return facts, nil
}

// restoreFactFields 将事实三元组中的占位符还原为原始文本，返回是否发生还原
// 按占位符长度降序替换，避免短占位符先替换破坏长占位符
func restoreFactFields(f *entity.ExtractedFact, mapping map[string]string) bool {
	if f == nil || len(mapping) == 0 {
		return false
	}
	keys := make([]string, 0, len(mapping))
	for k := range mapping {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		return len(keys[i]) > len(keys[j])
	})

	restored := false
	replace := func(text string) string {
		original := text
		for _, placeholder := range keys {
			text = strings.ReplaceAll(text, placeholder, mapping[placeholder])
		}
		if text != original {
			restored = true
		}
		return text
	}

	f.Subject = replace(f.Subject)
	f.Predicate = replace(f.Predicate)
	f.Object = replace(f.Object)
	return restored
}

// CheckCompliance 对文本执行合规检测。
func (c *ChatOrchestrator) CheckCompliance(ctx context.Context, text string) (*ComplianceResult, error) {
	return c.compliance.Check(ctx, stripMarkers(text))
}

// ComplianceChecker 合规检查接口。
type ComplianceChecker interface {
	Check(ctx context.Context, text string) (*ComplianceResult, error)
}

// ComplianceResult 合规检查结果。
type ComplianceResult struct {
	Blocked       bool
	Level         string
	Reason        string
	SafeText      string
	Warning       string   // L2 警告文案
	Notice        string   // L3 提示文案
	MatchedRule   string   // 命中的规则 ID
	ReplacedTerms []string // inline 替换中被替换的用词规则 ID 列表
}

// RuleComplianceChecker 基于规则库的合规检查器实现。
type RuleComplianceChecker struct {
	interceptor *application.ComplianceInterceptor
	logger      *application.ComplianceLogger
}

// NewRuleComplianceChecker 从默认规则库路径创建合规检查器。
func NewRuleComplianceChecker() (*RuleComplianceChecker, error) {
	ci, err := application.NewComplianceInterceptor(resourcepath.Path("rules", "compliance_rules_v1.json"))
	if err != nil {
		return nil, fmt.Errorf("failed to create compliance interceptor: %w", err)
	}
	logger := application.NewComplianceLogger("data")
	return &RuleComplianceChecker{interceptor: ci, logger: logger}, nil
}

// Check 执行合规检查，先 inline 替换再评估风险等级。
func (c *RuleComplianceChecker) Check(ctx context.Context, text string) (*ComplianceResult, error) {
	res, err := c.interceptor.EvaluateWithInlineReplace(ctx, text)
	if err != nil {
		// 检测异常时记录审计日志，避免静默吞掉错误
		if c.logger != nil {
			_ = c.logger.Log(ctx, "EVALUATE_ERROR", text, "", "ERROR")
		}
		return nil, fmt.Errorf("compliance evaluation failed: %w", err)
	}

	// 超时降级记录审计日志
	if res.TimeoutDowngrade && c.logger != nil {
		_ = c.logger.Log(ctx, "TIMEOUT_DOWNGRADE", text, res.SafeText, application.L4Normal.String())
	}

	// 命中规则时记录拦截日志
	if res.Level != application.L4Normal.String() && c.logger != nil {
		_ = c.logger.Log(ctx, res.MatchedRule, text, res.SafeText, res.Level)
	}

	return &ComplianceResult{
		Blocked:       res.Blocked,
		Level:         res.Level,
		SafeText:      res.SafeText,
		Warning:       res.Warning,
		Notice:        res.Notice,
		MatchedRule:   res.MatchedRule,
		ReplacedTerms: res.ReplacedTerms,
	}, nil
}

// ApplicationSet 供 Wire 使用的 ProviderSet。
var ApplicationSet = wire.NewSet(
	NewChatOrchestrator,
	wire.Struct(new(ChatOrchestratorDeps), "*"),
	NewRuleComplianceChecker,
	NewConfidenceAggregator,
	NewQueryExpansionService,
	NewIntentResolver,
	NewLocalAnswerService,
	NewLocalAnswerConfig,
	NewAccuracyService,
	NewKnowledgeTokenizer,
	NewDefaultKnowledgeChunker,
	NewKnowledgeImporter,
	NewKnowledgeMaintenance,
	NewKnowledgeSearchService,
	NewKnowledgeReranker,
	NewCitationBuilder,
	NewContextLengthResolver,
	NewContextEstimator,
	NewCompressionService,
)
