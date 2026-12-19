package mcpserver

import (
	"reflect"
	"testing"
)

func TestMessageLevels(t *testing.T) {
	tests := []struct {
		log, level string
		want       []string
	}{
		{"pay", "error", []string{"!", "error"}},
		{"back", " Warn ", []string{"?", "warn", "warning"}},
		{"pay", "info", []string{"i", "", "info"}},
		{"back", "!", []string{"!", "error"}},
		{"pay", "debug", nil},
		{"pay", "", nil},
		{"sys", "error", nil},
	}
	for _, tt := range tests {
		if got := messageLevels(tt.log, tt.level); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("messageLevels(%q, %q) = %q, want %q", tt.log, tt.level, got, tt.want)
		}
	}
}
