package skills

import (
	"strings"
	"testing"
)

// splitFrontmatter returns md's frontmatter lines and the body after them; ok
// is false when md has no frontmatter.
func splitFrontmatter(md string) (front []string, body string, ok bool) {
	rest, found := strings.CutPrefix(md, "---\n")
	if !found {
		return nil, "", false
	}
	fm, body, found := strings.Cut(rest, "\n---\n")
	if !found {
		return nil, "", false
	}
	return strings.Split(fm, "\n"), body, true
}

// TestSKILLFrontmatter checks for name dash-docs and a one-line description,
// which agents load before using the skill (design §14.5).
func TestSKILLFrontmatter(t *testing.T) {
	front, _, ok := splitFrontmatter(SKILL)
	if !ok {
		t.Fatalf("SKILL.md does not start with a ---/--- frontmatter block:\n%.200s", SKILL)
	}
	if front[0] != "name: dash-docs" {
		t.Errorf("first frontmatter line = %q, want %q", front[0], "name: dash-docs")
	}
	found := false
	for _, l := range front {
		desc, ok := strings.CutPrefix(l, "description: ")
		if !ok {
			continue
		}
		found = true
		desc = strings.TrimSpace(desc)
		if desc == "" || strings.HasPrefix(desc, "|") || strings.HasPrefix(desc, ">") {
			t.Errorf("description = %q, want the when-to-use text on its one line", desc)
		}
	}
	if !found {
		t.Error(`frontmatter has no "description: " line`)
	}
}

// bodyMaxBytes approximates 1,000 tokens: ids, URLs and table syntax run at
// three to four bytes a token.
const bodyMaxBytes = 4000

// TestSKILLBody checks the body stays short and covers design §14.5.
// TestSkillExamples in src/main_test.go checks the examples.
func TestSKILLBody(t *testing.T) {
	_, body, ok := splitFrontmatter(SKILL)
	if !ok {
		t.Fatal("SKILL.md has no frontmatter")
	}
	if len(body) > bodyMaxBytes {
		t.Errorf("SKILL.md body is %d bytes, want at most %d (about 1,000 tokens)", len(body), bodyMaxBytes)
	}
	for _, want := range []string{
		"-offset",
		"next_offset",
		"load_url",
		// Only read-only rules: install, uninstall and fts must keep asking
		// for approval (security audit A-102).
		"`Bash(dash-cli docsets:*)`",
		"`Bash(dash-cli search:*)`",
		"`Bash(dash-cli page:*)`",
		"mkdir -p ~/.claude/skills/dash-docs && dash-cli skill > ~/.claude/skills/dash-docs/SKILL.md",
		// Auto-setup changes another app's settings; an agent must not
		// turn it on by itself.
		"Never pass `-auto-setup` unless the user asks for it: it changes Dash's settings.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("SKILL.md body does not mention %q", want)
		}
	}
	if strings.Contains(body, "Bash(dash-cli:*)") {
		t.Error("SKILL.md recommends Bash(dash-cli:*), which also allows install, uninstall and fts")
	}
}
