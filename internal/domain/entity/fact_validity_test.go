package entity

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func observedFact(predicate string, observed *time.Time) *ExtractedFact {
	f := NewExtractedFact("用户", predicate, "110公斤", 0.9, nil)
	f.ObservedAt = observed
	return f
}

func TestWeightExpiresAtExactly168Hours(t *testing.T) {
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	for offset, want := range map[time.Duration]bool{-time.Second: false, 0: true, time.Second: true} {
		observed := now.Add(-(168*time.Hour + offset))
		f := observedFact("体重是", &observed)
		assert.Equal(t, want, f.StaleAt(now), "offset %v", offset)
		assert.Equal(t, want, f.NeedsConfirmation("帮我看看体重", now), "offset %v", offset)
	}
}

func TestConfirmationDependsOnTheQuestion(t *testing.T) {
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	fresh := now.Add(-time.Hour)
	f := observedFact("体重是", &fresh)

	assert.True(t, f.NeedsConfirmation("我现在多重", now), "asking for the current value")
	assert.False(t, f.NeedsConfirmation("我的体重是多少", now))
	assert.False(t, f.NeedsConfirmation("今天天气怎么样", now), "unrelated question")

	unknown := observedFact("体重是", nil)
	assert.True(t, unknown.NeedsConfirmation("帮我算 BMI", now), "unknown measurement time")
	assert.False(t, unknown.NeedsConfirmation("我上次体重多少", now), "history keeps its original date")
}

func TestPoliciesByDataType(t *testing.T) {
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	fresh := now.Add(-time.Minute)

	assert.True(t, observedFact("正在服用", &fresh).StaleAt(now), "medication is checked every consultation")
	assert.True(t, observedFact("血压是", &fresh).StaleAt(now), "readings are never carried over")
	assert.False(t, observedFact("过敏史为", nil).StaleAt(now), "allergies do not expire")
	assert.False(t, observedFact("喜欢", nil).StaleAt(now), "unknown types are history only")

	month := now.Add(-30 * 24 * time.Hour)
	assert.False(t, observedFact("身高是", &month).StaleAt(now))
}

func TestConfirmationTTL(t *testing.T) {
	assert.Equal(t, 24*time.Hour, observedFact("体重是", nil).ConfirmationTTL())
	assert.Equal(t, 2*time.Hour, observedFact("症状是", nil).ConfirmationTTL())
}

func TestExtractedFact_ListsSeveralAllergiesAndConditions(t *testing.T) {
	for _, predicate := range []string{"过敏", "患有", "病史", "手术", "接种", "停用", "曾服用"} {
		fact := &ExtractedFact{Predicate: predicate}
		assert.True(t, fact.ListsMultipleValues(), "a second %q record must not replace the first", predicate)
	}
	assert.False(t, (&ExtractedFact{Predicate: "出生"}).ListsMultipleValues())
}
