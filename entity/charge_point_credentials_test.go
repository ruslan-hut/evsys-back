package entity

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidateStationPassword(t *testing.T) {
	for name, tt := range map[string]struct {
		password string
		ok       bool
	}{
		"empty":          {"", false},
		"15":             {strings.Repeat("z", 15), false},
		"16":             {strings.Repeat("z", 16), true},
		"20":             {strings.Repeat("z", 20), true},
		"21":             {strings.Repeat("z", 21), false},
		"hex only":       {"0123456789abcdefABCD", false},
		"one non-hex":    {"0123456789abcdefABCg", true},
		"upper non-hex":  {"0123456789abcdefABCG", true},
		"space":          {"zzzzzzzz zzzzzzzz", false},
		"trailing break": {"zzzzzzzzzzzzzzzzz\n", false},
		"punctuation":    {"zzzzzzzzzzzzzzzz-", false},
		"cyrillic":       {"zzzzzzzzzzzzzzzzя", false},
	} {
		t.Run(name, func(t *testing.T) {
			err := ValidateStationPassword(tt.password)
			if tt.ok {
				assert.NoError(t, err)
				return
			}
			assert.ErrorIs(t, err, ErrStationPassword)
			if tt.password != "" {
				assert.NotContains(t, err.Error(), tt.password)
			}
		})
	}
}
