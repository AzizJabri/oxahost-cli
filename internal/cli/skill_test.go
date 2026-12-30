package cli

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The commands in the skill for AI agents must be valid: without a login they
// get as far as asking for one, or need none.
func TestSkillCommands(t *testing.T) {
	isolate(t)
	skill, err := os.ReadFile("../../skills/oxahost/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	lines := regexp.MustCompile(`(?m)^\s*oxahost (--json .*)$`).FindAllStringSubmatch(string(skill), -1)
	if len(lines) < 10 {
		t.Fatalf("only %d commands found", len(lines))
	}
	for _, line := range lines {
		command, _, _ := strings.Cut(line[1], " #")
		if r := run(strings.Fields(strings.ReplaceAll(command, "'", ""))...); r.code == exitError {
			t.Errorf("oxahost %s: exit code %d: %s", command, r.code, r.stderr)
		}
	}
}
