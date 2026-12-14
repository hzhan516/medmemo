package usecase

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/hzhan516/medmemo/internal/application/port"
	"github.com/hzhan516/medmemo/pkg/models"
)

// 本文件是出网内容的唯一决定点：所有模型调用都经由这里取得放行凭证，
// 传输层（适配器）只向本机以外的地址发送持有凭证的内容。

var (
	// ErrRedactionBlocked 表示脱敏失败，发送已拦截。
	ErrRedactionBlocked = errors.New("脱敏失败，已拦截发送，内容未发往云端")
	// ErrDesensitizationOff 表示脱敏关闭时不允许发往远程模型。
	ErrDesensitizationOff = errors.New("脱敏已关闭，云端发送已拦截。请在设置中选择标准或严格级别后重新发送")
	// ErrUnknownDestination 表示无法确定实际发送目标。
	ErrUnknownDestination = errors.New("无法确认模型服务地址，已拦截发送")
	// ErrApprovalInvalid 表示一次性授权不存在、已使用、过期或内容已变化。
	ErrApprovalInvalid = errors.New("本次发送授权已失效，请重新发送")
	errNotVerifiable   = errors.New("后台内容无法完整校验，已跳过发送")
)

const (
	approvalTTL = 5 * time.Minute
	// redactedMarker 不可还原：上下文里的占位符若复用同名编号，会把用户本轮的值填错位置。
	redactedMarker = "[已脱敏]"

	removedHistory = "history"
	removedContext = "context"
)

// Destination 是后端解析出的实际发送目标。
type Destination struct {
	ProviderID string `json:"provider_id"`
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	Endpoint   string `json:"endpoint"`
}

type target struct {
	provider models.ProviderConfig
	client   port.LLMClient
	endpoint string
	local    bool
}

func resolveTarget(ctx context.Context, providers port.ProviderStore, factory port.LLMClientFactory, providerID string) (*target, error) {
	if providerID == "" {
		return nil, fmt.Errorf("provider_id is required")
	}
	provider, err := providers.Get(ctx, providerID)
	if err != nil {
		return nil, fmt.Errorf("failed to get provider %s: %w", providerID, err)
	}
	if provider == nil {
		return nil, ErrUnknownDestination
	}
	snapshot := *provider
	client, err := factory.CreateClient(&snapshot)
	if err != nil {
		return nil, fmt.Errorf("failed to create llm client for provider %s: %w", providerID, err)
	}
	endpoint := snapshot.APIHost
	if actual, ok := client.(interface{ Endpoint() string }); ok {
		endpoint = actual.Endpoint()
	}
	local := isLocalTarget(&snapshot, endpoint) && runsHere(ctx, &snapshot, client)
	if u, err := url.Parse(endpoint); !local && (err != nil || u.Hostname() == "") {
		return nil, ErrUnknownDestination
	}
	return &target{provider: snapshot, client: client, endpoint: endpoint, local: local}, nil
}

// isLocalTarget 要求声明类型和实际地址同时指向本机：回环上的云端类型可能是转发代理，
// Ollama 的 cloud 模型虽走本机端口，推理在远端。
func isLocalTarget(provider *models.ProviderConfig, endpoint string) bool {
	if provider.Type != models.ProviderOllama && provider.Type != models.ProviderLocal {
		return false
	}
	model := modelOf(provider)
	if strings.HasSuffix(model, "-cloud") || strings.HasSuffix(model, ":cloud") {
		return false
	}
	return port.IsLoopbackEndpoint(endpoint)
}

const localityTimeout = 5 * time.Second

// runsHere 对 Ollama 追问一次推理位置；其他本机类型没有可问的接口。
func runsHere(ctx context.Context, provider *models.ProviderConfig, client port.LLMClient) bool {
	probe, ok := client.(interface {
		ModelIsRemote(context.Context) (bool, error)
	})
	if provider.Type != models.ProviderOllama || !ok {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, localityTimeout)
	defer cancel()
	remote, err := probe.ModelIsRemote(ctx)
	return err == nil && !remote
}

func modelOf(provider *models.ProviderConfig) string {
	if provider.ModelID == "" && len(provider.Models) > 0 {
		return provider.Models[0].ID
	}
	return provider.ModelID
}

func (t *target) destination() Destination {
	return Destination{ProviderID: t.provider.ID, Provider: t.provider.Name, Model: modelOf(&t.provider), Endpoint: t.endpoint}
}

// clearFor 为已校验内容附上凭证；发送前复核服务商配置，目标变化即作废。
func (t *target) clearFor(ctx context.Context, providers port.ProviderStore, messages []models.Message, once bool) context.Context {
	recheck := func(ctx context.Context) error {
		current, err := providers.Get(ctx, t.provider.ID)
		if err != nil {
			return fmt.Errorf("failed to recheck provider: %w", err)
		}
		if current == nil || current.APIHost != t.provider.APIHost || current.Type != t.provider.Type || modelOf(current) != modelOf(&t.provider) {
			return fmt.Errorf("模型服务配置已变化: %w", port.ErrNotCleared)
		}
		return nil
	}
	return port.WithClearance(ctx, port.NewClearance(t.endpoint, messages, once, recheck))
}

type screened struct {
	messages  []models.Message
	originals map[string]string
	removed   []string // 严格级下因无法校验而整段删除的内容类别
}

// screenOutbound 对组装完成的全部消息做最后一次脱敏检查。当前问题必须通过检查；
// 严格级下其余无法检查的消息整段删除，绝不以部分处理过的文本代替。
func screenOutbound(ctx context.Context, deid Deidentifier, level models.DesensitizationLevel, messages []models.Message) (screened, error) {
	if level == models.DesensitizationOff {
		return screened{}, ErrDesensitizationOff
	}
	if deid == nil {
		return screened{}, ErrRedactionBlocked
	}
	result := screened{originals: map[string]string{}}
	current := findLastUserMessage(messages)
	for i, message := range messages {
		checked, err := deid.Execute(ctx, message.Content, level)
		if ctx.Err() != nil {
			return screened{}, fmt.Errorf("outbound screening cancelled: %w", ctx.Err())
		}
		if err != nil {
			if level != models.DesensitizationStrict || i == current {
				return screened{}, fmt.Errorf("%w: %w", ErrRedactionBlocked, err)
			}
			result.removed = appendOnce(result.removed, categoryOf(message.Role))
			continue
		}
		collectOriginals(result.originals, checked)
		safe := checked.SafeText
		if i != current {
			for placeholder := range checked.Placeholder {
				safe = strings.ReplaceAll(safe, placeholder, redactedMarker)
			}
		}
		result.messages = append(result.messages, models.Message{Role: message.Role, Content: safe})
	}
	result.messages = maskKnownOriginals(result.messages, result.originals)
	return result, nil
}

func categoryOf(role models.Role) string {
	if role == models.RoleSystem {
		return removedContext
	}
	return removedHistory
}

func appendOnce(list []string, value string) []string {
	for _, item := range list {
		if item == value {
			return list
		}
	}
	return append(list, value)
}

// gatedClient 供后台任务使用：没有用户在场，只发送完整通过校验的内容，不降级、不复用授权。
type gatedClient struct {
	target    *target
	providers port.ProviderStore
	deid      Deidentifier
	level     models.DesensitizationLevel
	originals map[string]string // 最近一次发送的占位符映射，仅用于本机还原
}

func (g *gatedClient) Chat(ctx context.Context, messages []models.Message) (string, error) {
	g.originals = nil
	if !g.target.local {
		checked, err := screenOutbound(ctx, g.deid, g.level, messages)
		if err != nil {
			return "", err
		}
		if len(checked.removed) > 0 {
			return "", errNotVerifiable
		}
		messages, g.originals = checked.messages, checked.originals
	}
	reply, err := g.target.client.Chat(g.target.clearFor(ctx, g.providers, messages, false), messages)
	if err != nil {
		return "", fmt.Errorf("background model call failed: %w", err)
	}
	return reply, nil
}

// isPolicyRefusal 区分“按规则不发送”和可重试的故障，前者重试也不会改变结果。
func isPolicyRefusal(err error) bool {
	return errors.Is(err, ErrRedactionBlocked) || errors.Is(err, ErrDesensitizationOff) ||
		errors.Is(err, ErrUnknownDestination) || errors.Is(err, errNotVerifiable)
}

// ApprovalRequiredError 表示严格级降级内容需要用户确认后才能发送一次。
type ApprovalRequiredError struct {
	Token       string
	Destination Destination
	Removed     []string
	Preview     []models.Message
}

func (e *ApprovalRequiredError) Error() string { return "发送降级内容需要用户确认" }

// approvalKey 绑定授权对应的用户请求；任何一项变化都使授权失效。
type approvalKey struct {
	request    [32]byte
	providerID string
	turnID     string
	level      models.DesensitizationLevel
}

func approvalKeyOf(req ChatRequest) approvalKey {
	messages := req.Submitted
	if messages == nil {
		messages = req.Messages
	}
	return approvalKey{port.ContentDigest(messages), req.ProviderID, req.TurnID, req.DesensitizationLevel}
}

type approval struct {
	token    string
	key      approvalKey
	prepared PreparedPrompt
	expires  time.Time
}

// approvalStore 每个会话最多保留一个待确认发送，只存于内存。
type approvalStore struct {
	mu      sync.Mutex
	pending map[models.ConversationID]approval
	now     func() time.Time
}

func newApprovalStore() *approvalStore {
	return &approvalStore{pending: map[models.ConversationID]approval{}, now: time.Now}
}

func (s *approvalStore) hold(req ChatRequest, prepared PreparedPrompt) (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("failed to create approval token: %w", err)
	}
	token := hex.EncodeToString(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending[req.ConversationID] = approval{token, approvalKeyOf(req), prepared, s.now().Add(approvalTTL)}
	return token, nil
}

// take 原子消费授权：令牌匹配即删除，重复点击只有第一次生效。
func (s *approvalStore) take(req ChatRequest) (PreparedPrompt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	held, ok := s.pending[req.ConversationID]
	if !ok || held.token != req.ApprovalToken {
		return PreparedPrompt{}, ErrApprovalInvalid
	}
	delete(s.pending, req.ConversationID)
	if held.key != approvalKeyOf(req) || !s.now().Before(held.expires) {
		return PreparedPrompt{}, ErrApprovalInvalid
	}
	held.prepared.approved = true
	return held.prepared, nil
}

func (s *approvalStore) drop(conversation models.ConversationID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pending, conversation)
}

// CancelAllApprovals 撤销全部待确认发送。
func (c *ChatOrchestrator) CancelAllApprovals() {
	c.approvals.mu.Lock()
	defer c.approvals.mu.Unlock()
	clear(c.approvals.pending)
}

// CancelApproval 撤销会话的待确认发送（取消、关闭弹窗、停止生成）。
func (c *ChatOrchestrator) CancelApproval(conversation models.ConversationID) {
	c.approvals.drop(conversation)
}
