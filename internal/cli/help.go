package cli

import (
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// On a terminal, help and usage errors are drawn in coloured boxes. Anywhere else
// (pipes, scripts, AI tools) they are cobra's plain text.

const banner = `                    __               __
  ____  _  ______ _/ /_  ____  _____/ /_
 / __ \| |/_/ __ ` + "`" + `/ __ \/ __ \/ ___/ __/
/ /_/ />  </ /_/ / / / / /_/ (__  ) /_
\____/_/|_|\__,_/_/ /_/\____/____/\__/`

// ANSI styles.
const (
	styleDim      = "2"
	styleRed      = "31"
	styleYellow   = "33"
	styleName     = "1;36" // options, arguments and commands
	styleShort    = "1;32"
	styleType     = "1;33"
	styleEnv      = "2;33"
	styleRequired = "2;31"
)

const (
	minBoxWidth = 60 // plain text is easier to read on narrower terminals
	maxBoxWidth = 100
)

var argumentHelp = map[string]string{
	"DOMAIN":     "domain name, e.g. example.com",
	"RECORD_ID":  "id shown by `oxahost dns list`",
	"FILE":       "a backup file, or the name of an automatic backup",
	"NAME":       "domain name to look up, e.g. example.com",
	"NAMESERVER": "nameservers, e.g. ns1.example.com ns2.example.com",
}

// boxWidth is the width to draw boxes with, or 0 for plain text.
func (p *printer) boxWidth() int {
	// One column is left free: some consoles wrap a line that fills the last one.
	if w := p.width() - 1; p.terminal && w >= minBoxWidth {
		return min(w, maxBoxWidth)
	}
	return 0
}

// setHelp draws the help of root and its subcommands.
func (a *app) setHelp(root *cobra.Command) {
	plain := root.HelpFunc()
	root.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		if width := a.out.boxWidth(); width > 0 {
			a.out.help(cmd, width)
		} else {
			plain(cmd, args)
		}
	})
}

func (p *printer) help(cmd *cobra.Command, width int) {
	p.println("")
	if !cmd.HasParent() {
		for line := range strings.SplitSeq(banner, "\n") {
			p.println(" " + p.style(styleName, line))
		}
		p.println("")
		p.println(" " + p.dim("version "+cmd.Version))
		p.println("")
	}
	p.usage(cmd)
	p.println("")
	text := cmd.Long
	if text == "" {
		text = cmd.Short
	}
	first, rest, _ := strings.Cut(strings.TrimSpace(text), "\n")
	for _, line := range wrap(first, width-2) {
		p.println(" " + line)
	}
	if rest != "" {
		for _, line := range wrap(rest, width-2) {
			p.println(strings.TrimRight(" "+p.dim(line), " "))
		}
	}
	p.println("")

	p.box("Arguments", styleDim, width, argumentRows(cmd))
	var commands [][]cell
	for _, sub := range cmd.Commands() {
		if sub.IsAvailableCommand() {
			commands = append(commands, []cell{{sub.Name(), styleName}, {sub.Short, ""}})
		}
	}
	p.box("Commands", styleDim, width, commands)
	p.box("Options", styleDim, width, flagRows(cmd.LocalFlags()))
	p.box("Global options", styleDim, width, flagRows(cmd.InheritedFlags()))
	if len(commands) > 0 {
		p.println(p.dim(" Run `" + cmd.CommandPath() + " COMMAND --help` for more about a command."))
	}
}

func (p *printer) usage(cmd *cobra.Command) {
	line := cmd.UseLine()
	if cmd.HasAvailableSubCommands() {
		line = cmd.CommandPath() + " COMMAND [flags]"
	}
	p.println(" " + p.yellow("Usage:") + " " + p.bold(line))
}

// usageError draws an error in the way a command was written.
func (p *printer) usageError(cmd *cobra.Command, err error, width int) {
	p.usage(cmd)
	p.println(p.dim(" Try `" + cmd.CommandPath() + " --help` for help."))
	p.box("Error", styleRed, width, [][]cell{{{err.Error(), ""}}})
}

func argumentRows(cmd *cobra.Command) [][]cell {
	var rows [][]cell
	for _, arg := range strings.Fields(cmd.Use)[1:] {
		name := strings.Trim(arg, "[].")
		if name == "flags" {
			continue
		}
		required, help := "*", argumentHelp[name]+" [required]"
		if strings.HasPrefix(arg, "[") {
			required, help = "", argumentHelp[name]
		}
		rows = append(rows, []cell{{required, styleRed}, {name, styleName}, {strings.TrimSpace(help), ""}})
	}
	return rows
}

func flagRows(flags *pflag.FlagSet) [][]cell {
	var rows [][]cell
	flags.VisitAll(func(f *pflag.Flag) {
		if f.Hidden {
			return
		}
		value, help := pflag.UnquoteUsage(f)
		switch f.Name { // cobra's own say "help for <command>"
		case "help":
			help = "show this help"
		case "version":
			help = "show the version"
		}
		required, short := "", ""
		if f.Shorthand != "" {
			short = "-" + f.Shorthand
		}
		if value != "" {
			value = "<" + value + ">"
		}
		if !slices.Contains([]string{"", "false", "0"}, f.DefValue) {
			help += " [default: " + f.DefValue + "]"
		}
		if f.Annotations[cobra.BashCompOneRequiredFlag] != nil {
			required = "*"
			help += " [required]"
		}
		rows = append(rows, []cell{{required, styleRed}, {"--" + f.Name, styleName}, {short, styleShort}, {value, styleType}, {help, ""}})
	})
	return rows
}

type cell struct{ text, style string }

// box draws rows of cells in a titled box. The last column is wrapped to fit.
func (p *printer) box(title, border string, width int, rows [][]cell) {
	if len(rows) == 0 {
		return
	}
	last := len(rows[0]) - 1
	widths := make([]int, last)
	room := width - 4 // the border and a space on both sides
	for i := range widths {
		for _, row := range rows {
			widths[i] = max(widths[i], runes(row[i].text))
		}
		if widths[i] > 0 {
			room -= widths[i] + 2
		}
	}

	side := p.style(border, "│")
	p.println(p.style(border, "╭─ "+title+" "+strings.Repeat("─", width-5-runes(title))+"╮"))
	for _, row := range rows {
		for n, text := range wrap(row[last].text, room) {
			line := side + " "
			for i, w := range widths {
				if w == 0 {
					continue
				}
				s := ""
				if n == 0 {
					s = row[i].text
				}
				line += p.style(row[i].style, s) + strings.Repeat(" ", w-runes(s)+2)
			}
			p.println(line + p.notes(text) + strings.Repeat(" ", room-runes(text)) + " " + side)
		}
	}
	p.println(p.style(border, "╰"+strings.Repeat("─", width-2)+"╯"))
}

var noteStyles = []struct {
	pattern *regexp.Regexp
	style   string
}{
	{regexp.MustCompile(`\[default: [^\]]*\]`), styleDim},
	{regexp.MustCompile(`\(env \w+\)`), styleEnv},
	{regexp.MustCompile(`\[required\]`), styleRequired},
}

// notes colours the remarks at the end of an option's description.
func (p *printer) notes(s string) string {
	for _, n := range noteStyles {
		s = n.pattern.ReplaceAllStringFunc(s, func(m string) string { return p.style(n.style, m) })
	}
	return s
}

// words matches what wrap keeps on one line: a word, or a whole remark.
var words = regexp.MustCompile(`\[default: [^\]]*\]|\(env \w+\)\S*|\S+`)

// wrap breaks text into lines of at most width characters. Indented lines, which
// are examples, keep their indentation.
func wrap(text string, width int) []string {
	var lines []string
	for paragraph := range strings.SplitSeq(text, "\n") {
		paragraph = strings.ReplaceAll(paragraph, "\t", "  ")
		line := paragraph[:len(paragraph)-len(strings.TrimLeft(paragraph, " "))]
		empty := true
		for _, word := range words.FindAllString(paragraph, -1) {
			if !empty && runes(line)+1+runes(word) > width {
				lines = append(lines, line)
				line, empty = "", true
			}
			if !empty {
				line += " "
			}
			line += word
			empty = false
			for runes(line) > width {
				r := []rune(line)
				lines = append(lines, string(r[:width]))
				line = string(r[width:])
			}
		}
		lines = append(lines, strings.TrimRight(line, " "))
	}
	return lines
}
