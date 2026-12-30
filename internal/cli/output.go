package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/AzizJabri/oxahost-cli/internal/model"
)

// printer writes to a stream, with colours only on a terminal.
type printer struct {
	w        io.Writer
	terminal bool
	colour   bool
}

func newPrinter(w io.Writer) *printer {
	p := &printer{w: w}
	if f, ok := w.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		p.terminal = true
		p.colour = os.Getenv("NO_COLOR") == "" && enableColours(f)
	}
	return p
}

func (p *printer) print(s string)   { io.WriteString(p.w, s) }
func (p *printer) println(s string) { io.WriteString(p.w, s+"\n") }

func (p *printer) style(code, s string) string {
	if !p.colour || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func (p *printer) bold(s string) string   { return p.style("1", s) }
func (p *printer) dim(s string) string    { return p.style(styleDim, s) }
func (p *printer) red(s string) string    { return p.style(styleRed, s) }
func (p *printer) green(s string) string  { return p.style("32", s) }
func (p *printer) yellow(s string) string { return p.style(styleYellow, s) }

// printJSON writes indented JSON. When piped it is plain ASCII (\uXXXX escapes),
// so it is valid whatever the reader's encoding.
func (a *app) printJSON(v any) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	if a.out.terminal {
		a.out.print(b.String())
	} else {
		a.out.print(toASCII(b.String()))
	}
	return nil
}

func toASCII(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r < utf8.RuneSelf:
			b.WriteRune(r)
		case r > 0xffff:
			hi, lo := utf16.EncodeRune(r)
			fmt.Fprintf(&b, `\u%04x\u%04x`, hi, lo)
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
	}
	return b.String()
}

// table prints rows in columns as wide as their longest cell.
func (a *app) table(headers []string, rows [][]string) {
	widths := make([]int, len(headers))
	for _, row := range append([][]string{headers}, rows...) {
		for i, cell := range row {
			widths[i] = max(widths[i], utf8.RuneCountInString(cell))
		}
	}
	line := func(row []string) string {
		cells := make([]string, len(row))
		for i, cell := range row {
			cells[i] = fmt.Sprintf("%-*s", widths[i], cell)
		}
		return strings.TrimRight(strings.Join(cells, "  "), " ")
	}
	a.out.println(a.out.bold(line(headers)))
	for _, row := range rows {
		a.out.println(line(row))
	}
}

// printResult reports a successful write.
func (a *app) printResult(res any, done string) error {
	if a.json {
		return a.printJSON(res)
	}
	switch res := res.(type) {
	case model.Record:
		done = fmt.Sprintf("%s %s %s -> %s (id %s, ttl %s)", done, res.Type, res.Name, res.ContentString(), res.ID, seconds(res.TTL))
	case model.Object: // the server's own messages
		if info, ok := res.Get("info").([]any); ok && len(info) > 0 {
			parts := make([]string, len(info))
			for i, v := range info {
				parts[i] = fmt.Sprint(v)
			}
			done = strings.Join(parts, "; ")
		}
	}
	a.out.println(a.out.green(done))
	return nil
}

func seconds(ttl *int) string {
	if ttl == nil {
		return "-"
	}
	return fmt.Sprint(*ttl)
}

// show formats a loose value for people.
func show(v any) string {
	switch v := v.(type) {
	case nil:
		return "-"
	case *string:
		if v == nil {
			return "-"
		}
		return *v
	}
	return fmt.Sprint(v)
}
