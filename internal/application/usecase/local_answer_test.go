package usecase

import (
	"testing"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/stretchr/testify/assert"
)

func TestLocalAnswerService_Format(t *testing.T) {
	t.Parallel()
	svc := NewLocalAnswerService(NewLocalAnswerConfig())

	tests := []struct {
		intent   MemoryIntent
		fact     *entity.ExtractedFact
		expected string
	}{
		{
			intent:   IntentPersonalWeight,
			fact:     &entity.ExtractedFact{Object: "110公斤"},
			expected: "记录中显示，你的体重为 110公斤。（录入日期未知；测量时间未知，现在是否仍如此尚未确认）",
		},
		{
			intent:   IntentPersonalHeight,
			fact:     &entity.ExtractedFact{Object: "175厘米"},
			expected: "记录中显示，你的身高为 175厘米。（录入日期未知；测量时间未知，现在是否仍如此尚未确认）",
		},
		{
			intent:   IntentPersonalAge,
			fact:     &entity.ExtractedFact{Object: "35岁"},
			expected: "记录中显示，你的年龄为 35岁。（录入日期未知；测量时间未知，现在是否仍如此尚未确认）",
		},
		{
			intent:   IntentAllergyHistory,
			fact:     &entity.ExtractedFact{Object: "对青霉素过敏"},
			expected: "记录中显示，你的过敏相关信息为：对青霉素过敏。（录入日期未知；测量时间未知，现在是否仍如此尚未确认）",
		},
		{
			intent:   IntentMedicationHistory,
			fact:     &entity.ExtractedFact{Object: "阿司匹林"},
			expected: "记录中显示，你的用药相关信息为：阿司匹林。（录入日期未知；测量时间未知，现在是否仍如此尚未确认）",
		},
		{
			intent:   MemoryIntent("unknown"),
			fact:     &entity.ExtractedFact{Object: "未知"},
			expected: "",
		},
		{
			intent:   IntentPersonalWeight,
			fact:     nil,
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(string(tt.intent), func(t *testing.T) {
			got := svc.Format(tt.intent, tt.fact, false)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestLocalAnswerService_Format_ConfigurableSubject(t *testing.T) {
	t.Parallel()
	cfg := DefaultLocalAnswerConfig()
	cfg.UserSubject = "用户"
	svc := NewLocalAnswerService(cfg)

	got := svc.Format(IntentPersonalWeight, &entity.ExtractedFact{Object: "110公斤"}, false)
	assert.Equal(t, "记录中显示，用户的体重为 110公斤。（录入日期未知；测量时间未知，现在是否仍如此尚未确认）", got)
}

func TestLocalAnswerService_Format_CustomTemplate(t *testing.T) {
	t.Parallel()
	cfg := DefaultLocalAnswerConfig()
	cfg.Templates[IntentPersonalWeight] = "{subject}的体重是{object}"
	svc := NewLocalAnswerService(cfg)

	got := svc.Format(IntentPersonalWeight, &entity.ExtractedFact{Object: "110公斤"}, false)
	assert.Equal(t, "你的体重是110公斤（录入日期未知；测量时间未知，现在是否仍如此尚未确认）", got)
}

func TestDefaultLocalAnswerConfig(t *testing.T) {
	t.Parallel()
	cfg := DefaultLocalAnswerConfig()

	assert.Equal(t, "用户", cfg.Subject)
	assert.Equal(t, "你", cfg.UserSubject)
	assert.Len(t, cfg.Templates, 5)
	for _, intent := range []MemoryIntent{
		IntentPersonalWeight,
		IntentPersonalHeight,
		IntentPersonalAge,
		IntentAllergyHistory,
		IntentMedicationHistory,
	} {
		assert.Contains(t, cfg.Templates, intent)
	}
}
