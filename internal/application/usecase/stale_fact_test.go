package usecase

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/pkg/models"
)

// S01: a weight recorded 90 days ago is history until the user says otherwise.
func TestLocalAnswer_StatesWhenTheFactWasRecorded(t *testing.T) {
	recorded := time.Now().AddDate(0, 0, -90)
	answer := NewLocalAnswerService(nil).Format(IntentPersonalWeight,
		&entity.ExtractedFact{Object: "60公斤", CreatedAt: recorded}, "")

	assert.Contains(t, answer, "录入日期 "+recorded.Format(time.DateOnly))
	assert.Contains(t, answer, "测量时间未知")
	assert.NotContains(t, answer, "当前体重为")
}

func TestInjectMemories_DoesNotPresentOldRecordsAsCurrent(t *testing.T) {
	recorded := time.Now().AddDate(0, 0, -90)
	messages, _ := injectMemories([]models.Message{{Role: models.RoleUser, Content: "hi"}},
		[]*entity.HealthMemory{{Content: "用户 体重 60公斤", CreatedAt: recorded}}, nil)
	system := messages[0].Content

	assert.Contains(t, system, "[1] 用户 体重 60公斤（录入日期 "+recorded.Format(time.DateOnly)+"）")
	assert.NotContains(t, system, "当前有效")
}
