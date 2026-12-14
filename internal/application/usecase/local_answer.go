package usecase

import (
	"strings"
	"time"

	"github.com/hzhan516/medmemo/internal/domain/entity"
)

// LocalAnswerService 负责将已审批事实格式化为本地模板回答。
// 只复述已记录事实，不输出任何医疗建议。
type LocalAnswerService struct {
	cfg *LocalAnswerConfig
}

// NewLocalAnswerService 创建新的本地回答服务。
func NewLocalAnswerService(cfg *LocalAnswerConfig) *LocalAnswerService {
	if cfg == nil {
		cfg = DefaultLocalAnswerConfig()
	}
	return &LocalAnswerService{cfg: cfg}
}

// Subject 返回配置中用于事实查询的 subject。
func (s *LocalAnswerService) Subject() string {
	return s.cfg.Subject
}

// Format 根据意图和事实内容返回本地模板回答。
// 未配置的意图或事实对象为空时返回空字符串。
func (s *LocalAnswerService) Format(intent MemoryIntent, fact *entity.ExtractedFact, choice FactChoice) string {
	tmpl, ok := s.cfg.Templates[intent]
	if !ok {
		return ""
	}

	if fact == nil || fact.Object == "" {
		return ""
	}

	out := strings.ReplaceAll(tmpl, "{subject}", s.cfg.UserSubject)
	out = strings.ReplaceAll(out, "{object}", fact.Object)
	return out + "（" + provenance(fact, choice) + "）"
}

// provenance 说明记录的时间来源。本人确认只是估计，不改变原测量时间。
func provenance(fact *entity.ExtractedFact, choice FactChoice) string {
	when := recordedOn(fact.CreatedAt) + "；测量时间未知"
	if fact.ObservedAt != nil {
		when = "测量日期 " + fact.ObservedAt.Local().Format(time.DateOnly)
	}
	switch choice {
	case FactConfirm:
		return when + "；本人本次确认仍大致如此"
	case FactUpdate:
		return when
	}
	return when + "，现在是否仍如此尚未确认"
}

// recordedOn 描述录入时间。它不是测量时间，两者不能混用。
func recordedOn(createdAt time.Time) string {
	if createdAt.IsZero() {
		return "录入日期未知"
	}
	return "录入日期 " + createdAt.Format(time.DateOnly)
}
