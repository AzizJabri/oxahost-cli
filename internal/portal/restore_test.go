package portal

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/AzizJabri/oxahost-cli/internal/model"
	"github.com/AzizJabri/oxahost-cli/internal/portal/portaltest"
)

// r makes a record from "name type ttl content".
func r(s string) model.Record {
	f := strings.SplitN(s, " ", 4)
	ttl := 0
	fmt.Sscan(f[2], &ttl)
	return model.Record{Name: f[0], Type: f[1], TTL: &ttl, Content: f[3]}
}

func rs(lines ...string) []model.Record {
	out := []model.Record{}
	for _, l := range lines {
		out = append(out, r(l))
	}
	return out
}

func summary(p *Plan) string {
	var out []string
	for _, c := range p.Changes {
		s := c.Action
		if c.From != nil {
			s += fmt.Sprintf(" %s/%s/%s/%d", c.From.Name, c.From.Type, c.From.Content, *c.From.TTL)
		}
		if c.To != nil {
			s += fmt.Sprintf(" > %s/%s/%s/%d", c.To.Name, c.To.Type, c.To.Content, *c.To.TTL)
		}
		out = append(out, s)
	}
	for _, s := range p.Skipped {
		out = append(out, "skip "+s.Record.Name+"/"+s.Record.Type)
	}
	for _, k := range p.Kept {
		out = append(out, "keep "+k.Name+"/"+k.Type+"/"+k.ContentString())
	}
	return strings.Join(out, "; ")
}

func TestPlanRestore(t *testing.T) {
	const soa, ns = "@ SOA 86400 ns1 1", "@ NS 86400 ns1.example.net"
	for name, c := range map[string]struct {
		have, want []model.Record
		exact      bool
		plan       string
	}{
		"nothing":              {rs(soa, ns, "www A 600 192.0.2.1"), rs("@ SOA 86400 ns1 99", ns, "www A 600 192.0.2.1"), true, ""},
		"missing":              {rs(soa), rs(soa, "www A 600 192.0.2.1"), false, "add > www/A/192.0.2.1/600"},
		"value":                {rs("www A 600 192.0.2.9"), rs("www A 600 192.0.2.1"), false, "change www/A/192.0.2.9/600 > www/A/192.0.2.1/600"},
		"TTL":                  {rs("www A 3600 192.0.2.1"), rs("www A 600 192.0.2.1"), false, "change www/A/192.0.2.1/3600 > www/A/192.0.2.1/600"},
		"old TTL still there":  {rs("www A 14440 192.0.2.1"), rs("www A 14440 192.0.2.1"), false, ""},
		"old TTL was restored": {rs("www A 3600 192.0.2.1"), rs("www A 14440 192.0.2.1"), false, ""},
		"old TTL":              {rs(), rs("www A 14440 192.0.2.1", "x A 60 192.0.2.1"), false, "add > www/A/192.0.2.1/3600; add > x/A/192.0.2.1/600"},
		"extra kept":           {rs("www A 600 192.0.2.1", "new A 600 192.0.2.2"), rs("www A 600 192.0.2.1"), false, "keep new/A/192.0.2.2"},
		"extra deleted":        {rs(soa, ns, "www A 600 192.0.2.1", "new A 600 192.0.2.2"), rs(soa, ns, "www A 600 192.0.2.1"), true, "delete new/A/192.0.2.2/600"},
		"replaced TXT":         {rs("@ TXT 600 verify=1"), rs("@ TXT 600 v=spf1 -all"), false, "change @/TXT/verify=1/600 > @/TXT/v=spf1 -all/600"},
		"added TXT":            {rs("@ TXT 600 verify=1", "@ TXT 600 v=spf1 -all"), rs("@ TXT 600 v=spf1 -all"), false, "keep @/TXT/verify=1"},
		"one of several":       {rs("@ TXT 600 a", "@ TXT 600 X"), rs("@ TXT 600 a", "@ TXT 600 b"), false, "change @/TXT/X/600 > @/TXT/b/600"},
		"unclear which":        {rs("@ TXT 600 X"), rs("@ TXT 600 a", "@ TXT 600 b"), false, "add > @/TXT/a/600; add > @/TXT/b/600; keep @/TXT/X"},
		"twins":                {rs("@ TXT 600 a"), rs("@ TXT 600 a", "@ TXT 600 a"), true, "add > @/TXT/a/600"},
		"twins, other TTL":     {rs("@ TXT 600 a", "@ TXT 3600 a"), rs("@ TXT 3600 a", "@ TXT 3600 a"), true, "change @/TXT/a/600 > @/TXT/a/3600"},
		"CNAME in the way": {rs("www CNAME 600 x.tn"), rs("www A 600 192.0.2.1", "a A 600 192.0.2.1"), false,
			"add > a/A/192.0.2.1/600; skip www/A; keep www/CNAME/x.tn"},
		"CNAME in the way, exact": {rs("old A 600 192.0.2.3", "www CNAME 600 x.tn"), rs("www A 600 192.0.2.1"), true,
			"delete www/CNAME/x.tn/600; add > www/A/192.0.2.1/600; delete old/A/192.0.2.3/600"},
		"own NS":       {rs(soa, "@ NS 86400 other.example.net", "sub NS 600 z"), rs(soa, ns), true, "delete sub/NS/z/600; skip @/NS"},
		"same content": {rs("www CNAME 600 X.tn."), rs("www CNAME 600 x.tn"), true, ""},
	} {
		if got := summary(planRestore(c.have, c.want, c.exact)); got != c.plan {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.plan)
		}
	}
}

// contents is the zone without what restoring cannot or must not bring back.
func contents(p *portaltest.Portal) []string {
	var out []string
	for _, x := range p.Records {
		if x.Type != "SOA" {
			out = append(out, fmt.Sprintln(x.Name, x.Type, x.Content, storableTTL(x.TTL), x.Priority, x.Comment))
		}
	}
	slices.Sort(out)
	return out
}

// Whatever happens to a zone, an exact restore brings it back.
func TestRestoreRandomDamage(t *testing.T) {
	for seed := range uint64(25) {
		rnd := rand.New(rand.NewPCG(seed, 1))
		p, rm := zone(t)
		p.Append(&portaltest.Rec{Name: "a.example.tn.", Type: "A", Content: []string{"192.0.2.1"}, TTL: 600},
			&portaltest.Rec{Name: "a.example.tn.", Type: "A", Content: []string{"192.0.2.2"}, TTL: 600},
			&portaltest.Rec{Name: "a.example.tn.", Type: "A", Content: []string{"192.0.2.2"}, TTL: 600},
			&portaltest.Rec{Name: "c.example.tn.", Type: "CNAME", Content: []string{"www.example.tn"}, TTL: 3600, Comment: "é & <b>"},
			&portaltest.Rec{Name: "_sip._tcp.example.tn.", Type: "SRV", Content: []string{"5", "5060", "sip.example.tn"}, TTL: 600, Priority: 10})
		before := contents(p)
		saved, err := rm.List(ctx, nil, nil)
		ok(t, err)

		for range 1 + rnd.IntN(8) {
			i := 2 + rnd.IntN(len(p.Records)-2) // not the SOA and NS records
			x := p.Records[i]
			switch rnd.IntN(5) {
			case 0:
				if len(p.Records) > 4 {
					p.Records = slices.Delete(p.Records, i, i+1)
				}
			case 1:
				x.TTL = 172800
			case 2:
				x.Content[len(x.Content)-1] = fmt.Sprintf("192.0.2.%d", 100+rnd.IntN(3))
			case 3:
				x.Name = "moved.example.tn."
			case 4:
				p.Append(&portaltest.Rec{Name: "new.example.tn.", Type: "TXT", Content: []string{"n"}, TTL: 600, Comment: "c"})
			}
			p.Append()
		}

		plan, err := rm.PlanRestore(ctx, saved, true)
		ok(t, err)
		n, err := rm.Restore(ctx, plan, func(Change) {})
		if err != nil || n != len(plan.Changes) {
			t.Fatalf("seed %d: %d of %d changes: %v", seed, n, len(plan.Changes), err)
		}
		if after := contents(p); !slices.Equal(before, after) {
			t.Fatalf("seed %d: %s\n got %s\nwant %s", seed, summary(plan), after, before)
		}
		if again, err := rm.PlanRestore(ctx, saved, true); err != nil || len(again.Changes) != 0 {
			t.Fatalf("seed %d: a second restore would do %s (%v)", seed, summary(again), err)
		}
	}
}

func TestRestoreStops(t *testing.T) {
	p, rm := zone(t)
	saved, err := rm.List(ctx, nil, nil)
	ok(t, err)
	p.Find("_dmarc.example.tn.").Content[0] = "changed"
	p.Records = slices.DeleteFunc(p.Records, func(x *portaltest.Rec) bool { return x.Type == "A" })
	p.Append()
	plan, err := rm.PlanRestore(ctx, saved, false)
	ok(t, err)

	// Changed by someone else after the plan was shown.
	p.Find("_dmarc.example.tn.").Content[0] = "changed again"
	if n, err := rm.Restore(ctx, plan, func(Change) {}); err == nil || n != 0 || !strings.Contains(err.Error(), "changed in the meantime") {
		t.Errorf("%d, %v", n, err)
	}
	noPosts(t, p)

	plan, err = rm.PlanRestore(ctx, saved, false)
	ok(t, err)
	if len(plan.Changes) != 2 {
		t.Fatal(summary(plan))
	}
	// The panel fails after the first change.
	n, err := rm.Restore(ctx, plan, func(Change) { p.IgnoreWrites = true })
	if err == nil || n != 1 {
		t.Errorf("%d, %v", n, err)
	}
	p.IgnoreWrites = false
	plan, err = rm.PlanRestore(ctx, saved, false)
	ok(t, err)
	if len(plan.Changes) != 1 {
		t.Errorf("the rest is %s", summary(plan))
	}
}

func TestBeforeWrite(t *testing.T) {
	p, rm := zone(t)
	calls, size := 0, 0
	rm.BeforeWrite = func(recs []model.Record) {
		calls, size = calls+1, len(recs)
		noPosts(t, p)
	}
	_, err := rm.Set(ctx, fields("www", "A", "192.0.2.10"))
	ok(t, err)
	_, err = rm.Add(ctx, fields("x", "A", "bad"))
	if err == nil || calls != 1 || size != 6 {
		t.Errorf("%d calls, %d records, %v", calls, size, err)
	}
}
