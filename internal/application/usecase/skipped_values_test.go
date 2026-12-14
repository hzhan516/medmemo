package usecase

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMaskSkipped_CoversEquivalentWeightWordings(t *testing.T) {
	for _, value := range []string{"65 kg", "65公斤"} {
		for _, text := range []string{"上次 65kg", "65 KG", "65公斤左右", "65 千克", "大约130斤", "体重是65，偏瘦", "体重：65"} {
			masked := maskSkipped(text, value)
			assert.NotContains(t, masked, "65", "%s / %s", value, text)
			assert.NotContains(t, masked, "130", "%s / %s", value, text)
		}
		for _, unrelated := range []string{"运动 65 分钟", "体重不变，跑了65分钟", "165公斤的器械", "65.5kg 的哑铃组", "心率65"} {
			assert.Equal(t, unrelated, maskSkipped(unrelated, value), value)
		}
	}
	assert.Equal(t, "对"+skippedValueMarker+"过敏", maskSkipped("对青霉素过敏", "青霉素"), "other values match literally")
}
