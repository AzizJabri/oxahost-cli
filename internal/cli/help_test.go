package cli

import (
	"bufio"
	"bytes"
	"regexp"
	"strings"
	"testing"
)

// runTerminal runs a command as on a terminal that is width columns wide.
func runTerminal(t *testing.T, width string, colour bool, args ...string) result {
	t.Helper()
	t.Setenv("COLUMNS", width)
	var out, stderr bytes.Buffer
	in := strings.NewReader("")
	a := &app{in: bufio.NewReader(in), stdin: in,
		out: &printer{w: &out, terminal: true, colour: colour}, err: &printer{w: &stderr, terminal: true, colour: colour}}
	code := a.run(t.Context(), args)
	return result{code, out.String(), stderr.String()}
}

const bannerLine = `/ /_/ />  </ /_/ /`

func TestBannerOnlyOnTheMainPage(t *testing.T) {
	isolate(t)
	for args, want := range map[string]bool{
		"": true, "--help": true, "-h": true, "help": true,
		"dns": false, "dns --help": false, "help dns": false, "dns set --help": false, "--version": false, "nope": false, "whoami": false,
	} {
		r := runTerminal(t, "80", false, strings.Fields(args)...)
		if got := strings.Contains(r.out+r.stderr, bannerLine); got != want {
			t.Errorf("oxahost %s: banner = %v, want %v", args, got, want)
		}
		if r := run(strings.Fields(args)...); strings.Contains(r.out+r.stderr, bannerLine) || strings.ContainsAny(r.out+r.stderr, "╭\x1b") {
			t.Errorf("oxahost %s: not plain when piped:\n%s%s", args, r.out, r.stderr)
		}
	}
}

func TestHelpBoxes(t *testing.T) {
	isolate(t)
	r := runTerminal(t, "80", false, "dns", "set", "--help").expect(t, 0,
		"Usage: oxahost dns set DOMAIN [flags]", "╭─ Arguments ─", "│ *  DOMAIN ", "╭─ Options ─", "│ *  --type ", "-t", "<string>",
		"[required]", "[default: auto]", "╭─ Global options ─", "(env OXAHOST_BASE_URL)")
	if strings.Contains(r.out, "\x1b") {
		t.Error("colours although they are off")
	}
	if strings.Index(r.out, "--type") > strings.Index(r.out, "--comment") {
		t.Error("options are not in the order they were defined")
	}
	runTerminal(t, "80", true, "dns", "--help").expect(t, 0, "\x1b[1;36mdelete\x1b[0m", "\x1b[33mUsage:\x1b[0m")
	runTerminal(t, "50", false, "dns", "--help").expect(t, 0, "Available Commands")
}

var ansi = regexp.MustCompile("\x1b\\[[0-9;]*m")

func TestBoxesFit(t *testing.T) {
	isolate(t)
	for _, width := range []int{61, 80, 101, 200} {
		for _, args := range []string{"", "login --help", "dns --help", "dns update --help", "domains set-ns --help", "completion bash --help", "dns set x.tn", "--nope" + strings.Repeat("x", 150)} {
			r := runTerminal(t, map[int]string{61: "61", 80: "80", 101: "101", 200: "200"}[width], true, strings.Fields(args)...)
			boxed := false
			for line := range strings.SplitSeq(ansi.ReplaceAllString(r.out+r.stderr, ""), "\n") {
				if strings.ContainsAny(line, "╭│╰") {
					boxed = true
					if want := min(width-1, maxBoxWidth); runes(line) != want {
						t.Errorf("oxahost %s, width %d: line of %d characters, want %d: %s", args, width, runes(line), want, line)
					}
				}
			}
			if !boxed {
				t.Errorf("oxahost %s, width %d: no box", args, width)
			}
		}
	}
}

func TestUsageErrors(t *testing.T) {
	isolate(t)
	for args, want := range map[string]string{
		"nope": `unknown command "nope"`, "dns nope": `unknown command "nope"`, "dns --nope": "unknown flag: --nope",
		"dns list": "accepts 1 arg(s)", "dns set x.tn": `required flag(s) "type"`,
	} {
		runTerminal(t, "80", false, strings.Fields(args)...).expect(t, 1, "Usage: oxahost", "--help` for help", "╭─ Error ─", want)
		run(strings.Fields(args)...).expect(t, 1, "Error: "+want, "\nSee `oxahost")
	}
	// Errors of a command that ran are not about usage.
	if r := runTerminal(t, "80", false, "whoami").expect(t, 2, "Not logged in"); strings.Contains(r.stderr, "╭") {
		t.Errorf("boxed:\n%s", r.stderr)
	}
}
