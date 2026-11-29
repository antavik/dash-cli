package skills

import (
	"strings"
	"testing"
)

// TestSKILL checks dash-docs/SKILL.md is embedded; the drift test in
// src/main_test.go checks its examples (T3.6).
func TestSKILL(t *testing.T) {
	if strings.TrimSpace(SKILL) == "" {
		t.Error("SKILL is empty, want the embedded dash-docs/SKILL.md")
	}
}
