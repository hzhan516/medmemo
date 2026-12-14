package desensitizer

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Rules that failed to load must not look like text with nothing sensitive in it.
func TestProcess_ReportsRulesThatDidNotLoad(t *testing.T) {
	engine := &RuleEngine{loadErr: errors.New("bad rule file")}

	_, err := engine.Process("13800138000")

	assert.Error(t, err)
}
