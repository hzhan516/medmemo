// Package usecase 应用用例层，编排领域对象完成完整业务流程。
package usecase

import (
	"context"
	"errors"
	"fmt"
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
	"github.com/hzhan516/medmemo/pkg/desensitizer"
	"github.com/hzhan516/medmemo/pkg/models"
	"github.com/hzhan516/medmemo/pkg/resourcepath"
)

// deidFailureSentinel 是严格级脱敏完全失败后的兜底占位文本，
// 出现该文本表示无任何可还原映射，出网内容已被完全遮蔽。
const deidFailureSentinel = "[内容因严格级脱敏失败已被完全屏蔽]"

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
	AccuracyService      *AccuracyService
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
	accuracyService      *AccuracyService
	knowledgeSearch      *KnowledgeSearchService
	citationBuilder      *CitationBuilder
	confirmations        *confirmationStore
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
		accuracyService:      deps.AccuracyService,
		knowledgeSearch:      deps.KnowledgeSearch,
		citationBuilder:      deps.CitationBuilder,
		factExtractMinGap:    15 * time.Second,
		confirmations:        newConfirmationStore(),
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
	// Prepared 为可选的预组装结果。非 nil 时 prepareMessages 直接复用，
	// 跳过记忆/知识检索与脱敏，避免发送路径中重复组装（见 maybeAutoCompress）。
	Prepared *PreparedPrompt
}

// PreparedPrompt 是 prepareMessages 的完整产物，用于跨调用复用，
// 避免同一次发送中重复执行记忆/知识检索与脱敏。
type PreparedPrompt struct {
	Messages  []models.Message
	Deid      models.DeidentifyResult
	Citations []entity.KnowledgeCitation
	// DeidFailed 表示严格级下至少一条用户消息脱敏失败并已降级（fail-closed，见 #036）。
	// 为 true 时发送路径应先征得用户确认，且绝不发送原文。
	DeidFailed bool
	// DeidDegraded 为严格级脱敏降级后的用户消息（L1-only 或完全遮蔽），
	// 供确认预览与 ForceSend 发送使用，保证不外泄原文。
	DeidDegraded []models.Message
	// RedactionBlocked 表示标准级脱敏失败，本次不得发往云端。
	RedactionBlocked bool
}

// ErrRedactionBlocked 表示脱敏失败，发送已拦截。
var ErrRedactionBlocked = errors.New("脱敏失败，已拦截发送，内容未发往云端")

// ChatResponse 对话响应 DTO。
type ChatResponse struct {
	Reply            string
	ConfidenceResult *entity.ConfidenceResult
	Warnings         []string
}

// isLocalProvider 判断 provider 是否为本地/回环端点。
// 本地模型数据不出设备，可跳过脱敏；provider 查询失败时保守返回 false（视为云端）。
func isLocalProvider(provider *models.ProviderConfig) bool {
	if provider == nil {
		return false
	}
	if provider.Type == models.ProviderOllama || provider.Type == models.ProviderLocal {
		return true
	}
	return isLoopbackProvider(provider)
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
func injectMemories(msgs []models.Message, memories []*entity.HealthMemory) []models.Message {
	if len(memories) == 0 {
		return msgs
	}
	var parts []string
	for _, m := range memories {
		if m.IsSensitive {
			continue
		}
		content := strings.TrimSpace(m.Content)
		if content != "" {
			parts = append(parts, "- "+content+"（"+recordedOn(m.CreatedAt)+"）")
		}
	}
	if len(parts) == 0 {
		return msgs
	}
	memCtx := "【该用户已确认的个人健康档案（内部参考，请勿原样展示给用户）】\n" +
		"以下为该用户此前确认过的记录，附录入日期，未标测量日期的记录测量时间未知；" +
		"回答依赖某项记录的现状时，说明记录日期并请用户确认是否仍如此，其余情况不要重复询问。" +
		"（这些仅为个人事实记录，不构成诊断依据，回答仍须遵守健康信息合规要求）\n" +
		strings.Join(parts, "\n")
	return injectSystemPrefix(msgs, memCtx)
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

// deidentifyAllUserMessages 在严格级下对所有用户消息逐条脱敏，合并占位符映射。
// fail-closed（#036）：任一条脱敏失败时不保留原文，改为降级处理：
// 先尝试 L1-only 规则脱敏，若 L1 也失败则完全遮蔽该条内容；并置 failed=true。
// 返回脱敏后的消息副本、聚合脱敏结果、降级后的用户消息（供确认预览/ForceSend）与失败标记。
func (c *ChatOrchestrator) deidentifyAllUserMessages(ctx context.Context, msgs []models.Message, level models.DesensitizationLevel) (out []models.Message, deid models.DeidentifyResult, degraded []models.Message, failed bool) {
	out = make([]models.Message, len(msgs))
	copy(out, msgs)
	merged := make(map[string]string)
	var entities []models.SensitiveEntity
	for i := range out {
		if out[i].Role != models.RoleUser {
			continue
		}
		r, err := c.deidPipeline.Execute(ctx, out[i].Content, level)
		if err != nil {
			// fail-closed 降级：绝不外泄原文。
			out[i].Content = degradeUserContent(out[i].Content)
			failed = true
			continue
		}
		out[i].Content = r.SafeText
		for k, v := range r.Placeholder {
			merged[k] = v
		}
		entities = append(entities, r.Entities...)
	}
	// 收集降级后的用户消息，供前端确认预览与 ForceSend 使用。
	for _, m := range out {
		if m.Role == models.RoleUser {
			degraded = append(degraded, m)
		}
	}
	return out, models.DeidentifyResult{Placeholder: merged, Entities: entities}, degraded, failed
}

// degradeUserContent 对脱敏失败的严格级内容做兜底降级：优先 L1-only 规则脱敏，
// L1 仍失败则完全遮蔽。保证返回内容不含原文级 PII。
func degradeUserContent(content string) string {
	engine := desensitizer.NewRuleEngine()
	if res, err := engine.Process(content); err == nil {
		return res.SafeText
	}
	// L1 也失败：完全遮蔽，避免任何原文出网。
	return deidFailureSentinel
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

// prepareMessages 执行输入脱敏、记忆检索与知识库检索，返回完整预组装结果。
func (c *ChatOrchestrator) prepareMessages(ctx context.Context, req ChatRequest) PreparedPrompt {
	// 若已有预组装结果（发送路径中 maybeAutoCompress 已组装过），直接复用，避免重复检索/脱敏。
	if req.Prepared != nil {
		return *req.Prepared
	}

	messages := req.Messages
	var deidResult models.DeidentifyResult
	var deidFailed, blocked bool
	var deidDegraded []models.Message

	// 基于 provider 判断是否为本地模型；查询失败时保守视为云端（fail-closed）。
	provider, _ := c.providerStore.Get(ctx, req.ProviderID)
	local := isLocalProvider(provider)

	// 输入脱敏（仅云端模型且级别非 off）
	if !local && c.deidPipeline != nil && req.DesensitizationLevel != models.DesensitizationOff {
		if req.DesensitizationLevel == models.DesensitizationStrict {
			// 严格级：对所有用户消息脱敏，最大化降低出网 PII；失败时 fail-closed 降级。
			messages, deidResult, deidDegraded, deidFailed = c.deidentifyAllUserMessages(ctx, req.Messages, req.DesensitizationLevel)
		} else {
			// 标准级：仅脱敏最后一条用户消息（当前发送的问题）。
			lastIdx := findLastUserMessage(req.Messages)
			if lastIdx >= 0 {
				r, err := c.deidPipeline.Execute(ctx, req.Messages[lastIdx].Content, req.DesensitizationLevel)
				if err == nil {
					deidResult = r
					messages = make([]models.Message, len(req.Messages))
					copy(messages, req.Messages)
					messages[lastIdx].Content = r.SafeText
				} else {
					blocked = true
				}
			}
		}
	}

	// 脱敏只覆盖了部分消息；历史轮次和后续注入的上下文在出网前同样必须处理。
	redact := func(string) (string, bool) { return "", false }
	outbound := !local && c.deidPipeline != nil && req.DesensitizationLevel != models.DesensitizationOff
	if outbound {
		redact = func(text string) (string, bool) { return c.redactForCloud(ctx, text, req.DesensitizationLevel) }
		messages = redactEarlierTurns(messages, req.DesensitizationLevel, redact)
	}

	// 记忆与知识库检索（对脱敏后的内容检索，避免敏感信息进入 query）
	var citations []entity.KnowledgeCitation
	if lastIdx := findLastUserMessage(messages); lastIdx >= 0 {
		query := messages[lastIdx].Content
		memories, found := c.recall(ctx, req.ConversationID, query)
		if outbound {
			memories = redactMemories(memories, redact)
		}
		if len(memories) > 0 {
			messages = injectMemories(messages, memories)
		}
		citations = found.citations
		if len(found.snippets) > 0 {
			snippets := found.snippets
			if outbound {
				snippets = redactAll(snippets, redact)
			}
			if len(snippets) > 0 {
				knowledgeCtx := "以下是用户本地导入、未经医学核验的资料片段，仅供参考（不对外展示）：\n" + strings.Join(snippets, "\n")
				messages = injectSystemPrefix(messages, knowledgeCtx)
			}
		}
	}

	return PreparedPrompt{
		RedactionBlocked: blocked,
		Messages:         c.ScrubSkipped(req.ConversationID, messages),
		Deid:             deidResult,
		Citations:        citations,
		DeidFailed:       deidFailed,
		DeidDegraded:     deidDegraded,
	}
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
			return &ChatResponse{
				Reply: answer,
			}, nil
		}
	}

	prepared := c.prepareMessages(ctx, req)
	if prepared.RedactionBlocked {
		return nil, ErrRedactionBlocked
	}
	messages, deidResult, citations := prepared.Messages, prepared.Deid, prepared.Citations

	// 根据 ProviderID 动态创建 LLMClient
	llmClient, _, err := c.resolveLLMClient(ctx, req.ProviderID)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve llm client: %w", err)
	}

	// LLM 调用
	reply, err := llmClient.Chat(ctx, messages)
	if err != nil {
		return nil, fmt.Errorf("chat execution failed: %w", err)
	}

	// 输出还原（仅当存在 P2 占位符时）。
	// 占位符只在云端脱敏路径产生：本地/回环 provider 与 off 级别均跳过脱敏，deidResult.Placeholder 为空，
	// 因此"是否存在占位符"已足以判定，无需再次查询 provider 判断本地/云端（消除冗余 Get 与不一致风险）。
	if len(deidResult.Placeholder) > 0 {
		reply = desensitizer.Restore(models.DeidentifyResult{
			SafeText:    reply,
			Placeholder: deidResult.Placeholder,
		})
	}

	// 合规检测
	compResult, err := c.compliance.Check(ctx, reply)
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

	if compResult.Blocked {
		reply = compResult.SafeText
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
			onChunk(answer)
			return nil, nil, answer, nil
		}
	}

	// 预处理使用独立 context，避免 ONNX 推理消耗 stream budget
	// L1 规则引擎 <1ms，L2 NER 正常 <100ms，30s 足够覆盖异常场景
	prepCtx, prepCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer prepCancel()
	prepared := c.prepareMessages(prepCtx, req)
	if prepared.RedactionBlocked {
		return nil, nil, "", ErrRedactionBlocked
	}
	messages, deidResult, citations := prepared.Messages, prepared.Deid, prepared.Citations

	// provider 查询使用独立 context，确保不受预处理耗时影响
	resolveCtx, resolveCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer resolveCancel()
	llmClient, _, err := c.resolveLLMClient(resolveCtx, req.ProviderID)
	if err != nil {
		return nil, nil, "", fmt.Errorf("failed to resolve llm client: %w", err)
	}

	// 逐 chunk 透传，保持打字机流式效果
	var fullReply strings.Builder
	usage, err := llmClient.StreamChat(ctx, messages, func(chunk string) {
		fullReply.WriteString(chunk)
		onChunk(chunk)
	})
	if err != nil {
		return nil, nil, "", fmt.Errorf("stream execution failed: %w", err)
	}

	// 输出还原（仅当存在 P2 占位符时）。
	// 占位符只在云端脱敏路径产生，本地/回环与 off 级别不会有占位符，
	// 故无需再次查询 provider 判断本地/云端。
	reply := fullReply.String()
	if len(deidResult.Placeholder) > 0 {
		reply = desensitizer.Restore(models.DeidentifyResult{
			SafeText:    reply,
			Placeholder: deidResult.Placeholder,
		})
	}

	// 合规检测（保留原始回复，不替换 SafeText；合规提示由外层通过 chat:stream:compliance 事件追加）
	compResult, compErr := c.compliance.Check(ctx, reply)
	if compErr != nil {
		// fail-closed: 合规检测异常时记录审计日志，返回安全替代文案，不阻断流
		fmt.Printf("[ChatOrchestrator] compliance check error, fail-closed: %v\n", compErr)
		reply = "内容审核服务暂时不可用，请稍后重试或咨询专业医生。"
	} else if compResult != nil && compResult.Blocked {
		// L1 阻断时替换为安全文案（流式结束后通过 replace 事件通知前端）
		reply = compResult.SafeText
	}

	// 计算回答置信度，并附加知识库引用
	confidence := c.calculateConfidence(ctx, reply, messages, citations)

	return usage, confidence, reply, nil
}

// classifyAnswerType 根据用户问题和回复内容推断回答类型，用于历史准确率分类统计。
func classifyAnswerType(reply string, _ []models.Message) entity.AnswerType {
	lower := strings.ToLower(reply)
	// 优先判断紧急症状
	if strings.Contains(lower, "120") || strings.Contains(lower, "急诊") ||
		strings.Contains(lower, "立即就医") || strings.Contains(lower, "必须就医") {
		return entity.AnswerTypeEmergency
	}
	// 判断是否为症状分析类
	hasSymptom := strings.Contains(lower, "症状") || strings.Contains(lower, "可能") ||
		strings.Contains(lower, "考虑") || strings.Contains(lower, "鉴别")
	// 判断建议/推荐类
	hasRecommendation := strings.Contains(lower, "建议") || strings.Contains(lower, "推荐") ||
		strings.Contains(lower, "科室") || strings.Contains(lower, "就医")
	if hasRecommendation {
		return entity.AnswerTypeRecommendation
	}
	if hasSymptom {
		return entity.AnswerTypeSymptomAnalysis
	}
	return entity.AnswerTypeHealthInfo
}

// calculateConfidence 为 AI 回复计算置信度结果。
// 若存在知识库引用则将其作为来源，否则降级为 llm_internal；从回复内容提取推理链，
// 上下文分数基于用户消息长度，历史准确率从 AccuracyService 读取（冷启动默认 0.75）。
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
	if len(citations) > 0 {
		for _, ci := range citations {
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

	// 历史准确率：从 AccuracyService 读取，无数据时返回冷启动默认值 0.75
	answerType := classifyAnswerType(reply, messages)
	historyAccuracy := 0.75
	if c.accuracyService != nil {
		acc, err := c.accuracyService.GetAccuracy(ctx, string(answerType))
		if err == nil {
			historyAccuracy = acc
		} else {
			fmt.Printf("[ChatOrchestrator] failed to get history accuracy: %v\n", err)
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
		historyAccuracy,
		uncertaintyScore,
	)
	result.Citations = citations
	return result
}

// resolveLLMClient 根据 ProviderID 从 store 查找配置并动态创建 LLMClient。
func (c *ChatOrchestrator) resolveLLMClient(ctx context.Context, providerID string) (port.LLMClient, *models.ProviderConfig, error) {
	if providerID == "" {
		return nil, nil, fmt.Errorf("provider_id is required")
	}

	// 诊断日志：检查传入 context 的剩余时间
	if deadline, ok := ctx.Deadline(); ok {
		fmt.Printf("[resolveLLMClient] context deadline in %v, providerID=%s\n",
			time.Until(deadline), providerID)
	} else {
		fmt.Printf("[resolveLLMClient] context has no deadline, providerID=%s\n", providerID)
	}

	provider, err := c.providerStore.Get(ctx, providerID)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get provider %s: %w", providerID, err)
	}

	client, err := c.llmFactory.CreateClient(provider)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create llm client for provider %s: %w", providerID, err)
	}

	return client, provider, nil
}

// llmClientAdapter 将 port.LLMClient 适配为 FactLLMClient。
// 用于复用已配置的 Provider 进行事实提取，避免单独维护 LLM 配置。
type llmClientAdapter struct {
	client port.LLMClient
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

	client, provider, err := c.resolveLLMClient(ctx, providerID)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve llm client for fact extraction: %w", err)
	}

	// 云端事实提取脱敏失败时直接放弃：防止 NER PII 通过降级文本出网，并记录 abort 指标
	content := userContent
	var localRestore map[string]string
	if !isLocalProvider(provider) && c.deidPipeline != nil && level != models.DesensitizationOff {
		r, err := c.deidPipeline.Execute(ctx, userContent, level)
		if err != nil {
			c.factExtractDeidAborts.Add(1)
			return nil, fmt.Errorf("fact extraction aborted due to deidentification failure: %w", err)
		}
		content = r.SafeText
		localRestore = r.LocalRestore
		// 完全遮蔽哨兵：无映射可还原，直接放弃本次抽取
		if content == deidFailureSentinel {
			return nil, nil
		}
	}

	adapter := &llmClientAdapter{client: client}
	extractor := NewFactExtractor(adapter)
	facts, err := extractor.ParseFacts(ctx, content)
	if err != nil {
		return nil, fmt.Errorf("failed to parse facts: %w", err)
	}
	facts = ApplyFactQualityGate(facts)

	// 本地还原：发生过还原的事实直接标记敏感，再与 PII 检测结果取 OR
	sd := NewSensitiveDetector()
	for _, f := range facts {
		restored := restoreFactFields(f, localRestore)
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
	return c.compliance.Check(ctx, text)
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
	NewTitleGenerator,
	NewConfidenceAggregator,
	NewQueryExpansionService,
	NewIntentResolver,
	NewLocalAnswerService,
	NewLocalAnswerConfig,
	NewAccuracyService,
	NewKnowledgeTokenizer,
	NewDefaultKnowledgeChunker,
	NewKnowledgeImporter,
	NewKnowledgeSearchService,
	NewKnowledgeReranker,
	NewCitationBuilder,
	NewContextLengthResolver,
	NewContextEstimator,
	NewCompressionService,
)
