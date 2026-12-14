package usecase

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/hzhan516/medmemo/internal/application"
	"github.com/hzhan516/medmemo/pkg/models"
)

const (
	titleTimeout    = 15 * time.Second
	titleInputRunes = 200
	titleRunes      = 8
	titlePrompt     = "请将用户消息提炼为4-8个汉字的简短标题，不含敏感词和标点，只输出标题本身，不要解释。"
)

// ErrUnsafeTitle 表示生成结果不能用作标题，会话保留默认标题。
var ErrUnsafeTitle = errors.New("generated title rejected")

// AcceptedTurn 是一次已放行且模型成功应答的轮次，携带当时实际使用的服务商快照。
type AcceptedTurn struct {
	ConversationID models.ConversationID
	question       string
	target         *target
	level          models.DesensitizationLevel
}

// GenerateTitle 用处理该轮的同一模型生成标题。远程模型走与正文相同的出网校验，
// 输入输出任一无法验证都返回错误；标题中的占位符从不还原。
func (c *ChatOrchestrator) GenerateTitle(ctx context.Context, turn AcceptedTurn) (string, error) {
	if turn.target == nil {
		return "", ErrUnknownDestination
	}
	ctx, cancel := context.WithTimeout(ctx, titleTimeout)
	defer cancel()

	excerpt, err := c.titleExcerpt(ctx, turn)
	if err != nil {
		return "", err
	}
	client := &gatedClient{target: turn.target, providers: c.providerStore, deid: c.deidPipeline, level: turn.level}
	reply, err := client.Chat(ctx, []models.Message{
		{Role: models.RoleSystem, Content: titlePrompt},
		{Role: models.RoleUser, Content: excerpt},
	})
	if err != nil {
		return "", fmt.Errorf("title generation failed: %w", err)
	}
	return c.checkTitle(ctx, reply, turn.question)
}

// titleExcerpt 远程模型先对整段提问脱敏再截断：先截断会把跨界的号码切成规则认不出的半截。
func (c *ChatOrchestrator) titleExcerpt(ctx context.Context, turn AcceptedTurn) (string, error) {
	text := turn.question
	if !turn.target.local && turn.level != models.DesensitizationOff && c.deidPipeline != nil {
		checked, err := c.deidPipeline.Execute(ctx, text, turn.level)
		if err != nil {
			return "", fmt.Errorf("%w: %w", ErrRedactionBlocked, err)
		}
		text = checked.SafeText
		for placeholder := range checked.Placeholder {
			text = strings.ReplaceAll(text, placeholder, redactedMarker)
		}
	}
	runes := []rune(text)
	return string(runes[:min(len(runes), titleInputRunes)]), nil
}

var (
	nonAlnumRegex   = regexp.MustCompile(`[^\p{L}\p{N}]+`)
	longNumberRegex = regexp.MustCompile(`\d{5,}`)
)

// checkTitle 拒绝占位符、可识别信息和不合规内容。检测器对提问和标题各查一次：
// 短标题缺少上下文，单查标题认不出提问里的姓名。
func (c *ChatOrchestrator) checkTitle(ctx context.Context, reply, question string) (string, error) {
	if strings.Contains(reply, "{{") || strings.Contains(reply, "脱敏") {
		return "", ErrUnsafeTitle
	}
	title := nonAlnumRegex.ReplaceAllString(reply, "")
	title = string([]rune(title)[:min(len([]rune(title)), titleRunes)])
	if title == "" || longNumberRegex.MatchString(title) || c.deidPipeline == nil {
		return "", ErrUnsafeTitle
	}
	asked, err := c.deidPipeline.Execute(ctx, question, models.DesensitizationStrict)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrUnsafeTitle, err)
	}
	named := map[string]string{}
	collectOriginals(named, asked)
	for _, original := range named {
		if original != "" && strings.Contains(title, nonAlnumRegex.ReplaceAllString(original, "")) {
			return "", ErrUnsafeTitle
		}
	}
	checked, err := c.deidPipeline.Execute(ctx, title, models.DesensitizationStrict)
	if err != nil || checked.SafeText != title {
		return "", ErrUnsafeTitle
	}
	if c.compliance != nil {
		verdict, err := c.compliance.Check(ctx, title)
		if err != nil || rewritten(verdict) || verdict.Level != application.L4Normal.String() {
			return "", ErrUnsafeTitle
		}
	}
	return title, nil
}
