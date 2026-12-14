package usecase

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/pkg/models"
)

// FactChoice 是本人对一条待核实记录给出的处理方式。
type FactChoice string

const (
	// FactConfirm 表示"仍大致如此"，只是本人估计，不改变原测量时间。
	FactConfirm FactChoice = "confirm"
	// FactUpdate 表示另存一条新的测量。
	FactUpdate FactChoice = "update"
	// FactSkip 表示本次咨询的任何入口都不使用该值。
	FactSkip FactChoice = "skip"
	// FactRevoke 撤回此前的选择。
	FactRevoke FactChoice = "revoke"
)

const (
	approvedFactScanLimit = 1000
	skippedValueMarker    = "[本次不使用]"
	clockSkewAllowance    = 5 * time.Minute
	maxFactValueRunes     = 100
)

// ErrInvalidFactResolution 表示核实请求不合法。
var ErrInvalidFactResolution = errors.New("invalid fact resolution")

// FactResolution 是一次核实操作。Value 与 ObservedAt 仅用于 FactUpdate。
type FactResolution struct {
	ConversationID models.ConversationID
	FactID         string
	Choice         FactChoice
	Value          string
	ObservedAt     time.Time
}

type confirmation struct {
	choice  FactChoice
	value   string
	expires time.Time
}

// confirmationStore 只保存当前咨询的选择：换会话或重启后一律重新核实。
type confirmationStore struct {
	mu           sync.Mutex
	conversation models.ConversationID
	entries      map[string]confirmation
	now          func() time.Time
}

func newConfirmationStore() *confirmationStore {
	return &confirmationStore{entries: map[string]confirmation{}, now: time.Now}
}

func (s *confirmationStore) enter(conversation models.ConversationID) {
	if s.conversation != conversation {
		s.conversation = conversation
		s.entries = map[string]confirmation{}
	}
}

func (s *confirmationStore) put(conversation models.ConversationID, fact *entity.ExtractedFact, choice FactChoice) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.enter(conversation)
	s.entries[fact.FactID] = confirmation{choice: choice, value: fact.Object, expires: s.now().Add(fact.ConfirmationTTL())}
}

func (s *confirmationStore) revoke(conversation models.ConversationID, factID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.enter(conversation)
	delete(s.entries, factID)
}

func (s *confirmationStore) choice(conversation models.ConversationID, factID string) (FactChoice, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.enter(conversation)
	entry, ok := s.entries[factID]
	if !ok || !s.now().Before(entry.expires) {
		delete(s.entries, factID)
		return "", false
	}
	return entry.choice, true
}

// skippedValues 不受有效期限制：本次咨询内跳过的值不应再次出现。
func (s *confirmationStore) skippedValues(conversation models.ConversationID) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	// 只读：后台任务查询别的会话时不能清掉当前会话的选择
	if s.conversation != conversation {
		return nil
	}
	var values []string
	for _, entry := range s.entries {
		if entry.choice == FactSkip && utf8.RuneCountInString(entry.value) > 1 {
			values = append(values, entry.value)
		}
	}
	return values
}

// approvedFacts 按录入时间倒序返回本人的已审批事实，并标出已被同一指标新值取代的记录。
func (c *ChatOrchestrator) approvedFacts(ctx context.Context) ([]*entity.ExtractedFact, map[string]bool, error) {
	all, err := c.factRepo.ListByStatus(ctx, entity.FactStatusApproved, 0, approvedFactScanLimit)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list approved facts: %w", err)
	}
	var facts []*entity.ExtractedFact
	superseded := map[string]bool{}
	seen := map[string]bool{}
	for _, fact := range all {
		if fact.Subject != c.localAnswer.Subject() {
			continue
		}
		facts = append(facts, fact)
		// 清单类（如用药）可同时有多条，不存在取代关系。
		if !fact.ListsMultipleValues() {
			superseded[fact.FactID] = seen[fact.Predicate]
			seen[fact.Predicate] = true
		}
	}
	return facts, superseded, nil
}

// PendingFacts 返回回答 query 前需要本人核实的记录。
func (c *ChatOrchestrator) PendingFacts(ctx context.Context, conversation models.ConversationID, query string) ([]*entity.ExtractedFact, error) {
	if c.factRepo == nil || c.localAnswer == nil {
		return nil, nil
	}
	facts, superseded, err := c.approvedFacts(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	var pending []*entity.ExtractedFact
	for _, fact := range facts {
		if superseded[fact.FactID] {
			continue
		}
		if _, resolved := c.confirmations.choice(conversation, fact.FactID); !resolved && fact.NeedsConfirmation(query, now) {
			pending = append(pending, fact)
		}
	}
	return pending, nil
}

// ResolveFact 记录本人的选择。重复提交结果相同。
func (c *ChatOrchestrator) ResolveFact(ctx context.Context, r FactResolution) error {
	if c.factRepo == nil || r.ConversationID == "" {
		return fmt.Errorf("conversation is required: %w", ErrInvalidFactResolution)
	}
	fact, err := c.factRepo.GetByID(ctx, r.FactID)
	if err != nil {
		return fmt.Errorf("failed to load fact: %w", err)
	}
	switch r.Choice {
	case FactConfirm:
		c.confirmations.put(r.ConversationID, fact, r.Choice)
	case FactSkip:
		return c.skipItem(ctx, r.ConversationID, fact)
	case FactRevoke:
		c.confirmations.revoke(r.ConversationID, fact.FactID)
	case FactUpdate:
		return c.saveUpdatedFact(ctx, fact, r)
	default:
		return fmt.Errorf("unknown choice %q: %w", r.Choice, ErrInvalidFactResolution)
	}
	return nil
}

// skipItem 跳过一项数据；单值指标连同它的历史取值一起排除。
func (c *ChatOrchestrator) skipItem(ctx context.Context, conversation models.ConversationID, fact *entity.ExtractedFact) error {
	c.confirmations.put(conversation, fact, FactSkip)
	if fact.ListsMultipleValues() {
		return nil
	}
	facts, _, err := c.approvedFacts(ctx)
	if err != nil {
		return err
	}
	for _, other := range facts {
		if other.Predicate == fact.Predicate {
			c.confirmations.put(conversation, other, FactSkip)
		}
	}
	return nil
}

func (c *ChatOrchestrator) saveUpdatedFact(ctx context.Context, old *entity.ExtractedFact, r FactResolution) error {
	value := strings.TrimSpace(r.Value)
	if value == "" || utf8.RuneCountInString(value) > maxFactValueRunes || r.ObservedAt.IsZero() || r.ObservedAt.After(time.Now().Add(clockSkewAllowance)) {
		return fmt.Errorf("a short new value and a past measurement time are required: %w", ErrInvalidFactResolution)
	}
	updated := entity.NewExtractedFact(old.Subject, old.Predicate, value, 1, old.SourceMsgIDs)
	updated.Status = entity.FactStatusApproved
	updated.IsSensitive = old.IsSensitive
	reviewed := time.Now().UTC()
	observed := r.ObservedAt.UTC()
	updated.ReviewedAt, updated.ObservedAt = &reviewed, &observed
	if err := c.factRepo.Save(ctx, updated); err != nil {
		return fmt.Errorf("failed to save updated fact: %w", err)
	}
	c.confirmations.put(r.ConversationID, updated, FactUpdate)
	if old.ListsMultipleValues() {
		c.confirmations.put(r.ConversationID, old, FactSkip)
	}
	return nil
}

// usableMemories 去掉跳过的、以及过期且未经本人确认的事实记忆。查询失败时不注入任何记忆。
func (c *ChatOrchestrator) usableMemories(ctx context.Context, conversation models.ConversationID, query string, memories []*entity.HealthMemory) []*entity.HealthMemory {
	if c.factRepo == nil || len(memories) == 0 {
		return memories
	}
	ids := make([]string, len(memories))
	for i, m := range memories {
		ids[i] = string(m.ID)
	}
	facts, err := c.factRepo.FindByIDs(ctx, ids)
	if err != nil {
		fmt.Printf("[ChatOrchestrator] fact validity check failed, memories withheld: %v\n", err)
		return nil
	}
	_, superseded, err := c.approvedFacts(ctx)
	if err != nil {
		fmt.Printf("[ChatOrchestrator] fact validity check failed, memories withheld: %v\n", err)
		return nil
	}
	now := time.Now()
	history := entity.AsksHistory(query)
	var usable []*entity.HealthMemory
	for _, memory := range memories {
		fact, isFact := facts[string(memory.ID)]
		if !isFact {
			usable = append(usable, memory)
			continue
		}
		choice, _ := c.confirmations.choice(conversation, fact.FactID)
		current := choice != "" || (!superseded[fact.FactID] && !fact.StaleAt(now))
		if choice == FactSkip || (!current && !history) {
			continue
		}
		usable = append(usable, annotated(memory, fact, choice))
	}
	return usable
}

// ScrubSkipped 从出站消息中移除本次跳过的值，避免经历史、摘要或知识片段重新引入。
// 当前这条用户输入保持原样。
func (c *ChatOrchestrator) ScrubSkipped(conversation models.ConversationID, messages []models.Message) []models.Message {
	values := c.confirmations.skippedValues(conversation)
	if len(values) == 0 {
		return messages
	}
	current := findLastUserMessage(messages)
	out := make([]models.Message, len(messages))
	copy(out, messages)
	for i := range out {
		if i == current {
			continue
		}
		for _, value := range values {
			out[i].Content = maskSkipped(out[i].Content, value)
		}
	}
	return out
}

// ScrubSkippedText 处理单段历史或衍生文本，其中没有“当前输入”可豁免。
func (c *ChatOrchestrator) ScrubSkippedText(conversation models.ConversationID, text string) string {
	marked := c.ScrubSkipped(conversation, []models.Message{{Role: models.RoleSystem, Content: text}})
	return marked[0].Content
}

var weightValue = regexp.MustCompile(`(?i)^\s*(\d+(?:\.\d+)?)\s*(kg|公斤|千克)\s*$`)

// maskSkipped 清除跳过的值。体重另按等价写法匹配：单位换写、换算成斤、以及“体重”后的裸数字。
// ponytail: 只覆盖体重；中文数字和其他指标的改写仍按原文匹配。
func maskSkipped(text, value string) string {
	match := weightValue.FindStringSubmatch(value)
	if match == nil {
		return strings.ReplaceAll(text, value, skippedValueMarker)
	}
	kilograms, err := strconv.ParseFloat(match[1], 64)
	if err != nil {
		return strings.ReplaceAll(text, value, skippedValueMarker)
	}
	number := regexp.QuoteMeta(match[1])
	jin := regexp.QuoteMeta(strconv.FormatFloat(kilograms*2, 'f', -1, 64))
	// 前缀组排除更长数字的尾部，例如 165。
	text = regexp.MustCompile(`(?i)(^|[^\d.])(?:`+number+`\s*(?:kg|公斤|千克)|`+jin+`\s*斤)`).
		ReplaceAllString(text, "${1}"+skippedValueMarker)
	return regexp.MustCompile(`((?:体重|(?i:weight))[^\d。\n，,]{0,6})`+number+`($|[\s，,。；;、）)])`).
		ReplaceAllString(text, "${1}"+skippedValueMarker+"${2}")
}

// annotated 在记忆上标明测量日期与本次确认，避免模型把估计当作新测量。
func annotated(memory *entity.HealthMemory, fact *entity.ExtractedFact, choice FactChoice) *entity.HealthMemory {
	note := ""
	if fact.ObservedAt != nil {
		note = "（测量日期 " + fact.ObservedAt.Local().Format(time.DateOnly) + "）"
	}
	if choice == FactConfirm {
		note += "（本人本次确认仍大致如此）"
	}
	marked := *memory
	marked.Content += note
	return &marked
}
