package cli

import (
	"cmp"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/AzizJabri/oxahost-cli/internal/model"
)

const (
	nameMin  = 24 // names are shortened to no less than this on narrow terminals
	valueMin = 40 // room kept for values before names get shortened
)

var typeOrder = []string{"A", "AAAA", "CNAME", "ALIAS", "MX", "TXT", "SPF", "SRV", "CAA", "NS", "PTR"}

type listOptions struct{ wide, soa bool }

// printRecords prints records grouped by type, fitted to the terminal.
func (a *app) printRecords(recs []model.Record, o listOptions) {
	total := len(recs)
	if !o.soa {
		recs = slices.DeleteFunc(slices.Clone(recs), func(r model.Record) bool { return r.Type == "SOA" })
	}
	hiddenSOA := total > len(recs)
	if len(recs) == 0 {
		msg := "No records."
		if hiddenSOA {
			msg += "  (SOA hidden, use --all)"
		}
		a.out.println(msg)
		return
	}

	idW, nameW, ttlW := len("ID"), len("NAME"), len("TTL")
	for _, r := range recs {
		idW = max(idW, utf8.RuneCountInString(r.ID))
		nameW = max(nameW, utf8.RuneCountInString(r.Name))
		ttlW = max(ttlW, len(humanTTL(r.TTL)))
	}
	width := a.out.width()
	others := 2 + idW + 2 + 2 + ttlW + 2
	if !o.wide {
		nameW = min(nameW, max(nameMin, width-others-valueMin-1))
	}
	valueW := max(width-others-nameW-1, 20)

	a.out.println(a.out.dim(fmt.Sprintf("  %*s  %-*s  %*s  VALUE", idW, "ID", nameW, "NAME", ttlW, "TTL")))
	groups := map[string][]model.Record{}
	for _, r := range recs {
		groups[r.Type] = append(groups[r.Type], r)
	}
	types := make([]string, 0, len(groups))
	for t := range groups {
		types = append(types, t)
	}
	slices.SortFunc(types, compareTypes)
	shortened := false
	for _, t := range types {
		items := groups[t]
		slices.SortStableFunc(items, compareRecords)
		a.out.println("")
		a.out.println(a.out.bold(t) + a.out.dim(fmt.Sprintf("  %d", len(items))))
		for _, r := range items {
			name, value, comment := r.Name, zoneFileValue(r), ""
			if c := model.Deref(r.Comment); c != "" {
				comment = "  # " + c
			}
			if !o.wide {
				shortened = shortened || runes(value) > valueW || runes(name) > nameW
				name, value = cut(name, nameW), cut(value, valueW)
				if room := valueW - runes(value); room < 6 {
					comment = ""
				} else {
					comment = cut(comment, room)
				}
			}
			line := strings.TrimRight(fmt.Sprintf("  %-*s  %*s  %s", nameW, name, ttlW, humanTTL(r.TTL), value), " ")
			a.out.println(a.out.dim(fmt.Sprintf("  %*s", idW, r.ID)) + line + a.out.dim(comment))
		}
	}

	summary := fmt.Sprintf("%d records", len(recs))
	if len(recs) == 1 {
		summary = "1 record"
	}
	if hiddenSOA {
		summary += " · SOA hidden (--all to show)"
	}
	if shortened {
		summary += " · long values shortened (--wide for full)"
	}
	a.out.println("")
	a.out.println(a.out.dim(summary))
}

// width is the width of the terminal.
func (p *printer) width() int {
	if n, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && n > 0 {
		return n
	}
	if f, ok := p.w.(*os.File); ok {
		if w, _, err := term.GetSize(int(f.Fd())); err == nil && w > 0 {
			return w
		}
	}
	return 100
}

// humanTTL turns 600 into 10m, 3600 into 1h and 14440 into 4h40s.
func humanTTL(ttl *int) string {
	if ttl == nil {
		return "-"
	}
	if *ttl <= 0 {
		return strconv.Itoa(*ttl)
	}
	out, rest := "", *ttl
	for _, u := range []struct {
		name string
		size int
	}{{"d", 86400}, {"h", 3600}, {"m", 60}, {"s", 1}} {
		if rest >= u.size {
			out += strconv.Itoa(rest/u.size) + u.name
			rest %= u.size
		}
	}
	return out
}

func runes(s string) int { return utf8.RuneCountInString(s) }

func cut(s string, width int) string {
	if runes(s) <= width {
		return s
	}
	return string([]rune(s)[:max(width-1, 1)]) + "…"
}

// compareTypes sorts common types first, then the others by name, then SOA.
func compareTypes(a, b string) int {
	rank := func(t string) int {
		if t == "SOA" {
			return len(typeOrder) + 1
		}
		if i := slices.Index(typeOrder, t); i >= 0 {
			return i
		}
		return len(typeOrder)
	}
	return cmp.Or(cmp.Compare(rank(a), rank(b)), strings.Compare(a, b))
}

// compareRecords puts the apex first and subdomains under their parent.
func compareRecords(a, b model.Record) int {
	labels := func(name string) []string {
		if name == "@" {
			return nil
		}
		l := strings.Split(name, ".")
		slices.Reverse(l)
		return l
	}
	return cmp.Or(slices.Compare(labels(a.Name), labels(b.Name)),
		cmp.Compare(model.Deref(a.Priority), model.Deref(b.Priority)),
		strings.Compare(a.ContentString(), b.ContentString()))
}

// zoneFileValue prefixes MX and SRV values with their priority.
func zoneFileValue(r model.Record) string {
	if (r.Type == "MX" || r.Type == "SRV") && r.Priority != nil {
		return fmt.Sprintf("%d %s", *r.Priority, r.ContentString())
	}
	return r.ContentString()
}
