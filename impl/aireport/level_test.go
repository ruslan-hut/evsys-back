package aireport

import "testing"

func TestLevelName(t *testing.T) {
	tests := []struct{ in, want string }{
		{"!", "error"},
		{"?", "warn"},
		{"i", "info"},
		{"", "info"},
		{"error", "error"},
		{" Info ", "info"},
	}
	for _, tt := range tests {
		if got := levelName(tt.in); got != tt.want {
			t.Errorf("levelName(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
