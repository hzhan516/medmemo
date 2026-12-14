package entity

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Turning de-identification off changes what users agreed to, so v1.0 acceptance no longer counts.
func TestDisclaimer_StatesTheDeidentificationException(t *testing.T) {
	assert.Contains(t, DisclaimerText, "脱敏级别设为“关闭”时除外")
	assert.NotEqual(t, "v1.0", CurrentDisclaimerVersion)
}
