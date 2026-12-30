package portal

import (
	"net/url"
	"strings"
	"testing"

	"github.com/AzizJabri/oxahost-cli/internal/model"
	"github.com/AzizJabri/oxahost-cli/internal/portal/portaltest"
)

func zone(t *testing.T) (*portaltest.Portal, *Records) {
	t.Helper()
	p, c := setup(t)
	rm, err := c.Records(ctx, "example.tn")
	ok(t, err)
	return p, rm
}

// fields builds model.Fields from name, type and content ("-" means not given).
func fields(name, rtype, content string, more ...func(*model.Fields)) model.Fields {
	opt := func(s string) *string {
		if s == "-" {
			return nil
		}
		return &s
	}
	f := model.Fields{Name: opt(name), Type: opt(rtype), Content: opt(content)}
	for _, m := range more {
		m(&f)
	}
	return f
}

func ttl(n int) func(*model.Fields)        { return func(f *model.Fields) { f.TTL = &n } }
func prio(n int) func(*model.Fields)       { return func(f *model.Fields) { f.Priority = &n } }
func comment(s string) func(*model.Fields) { return func(f *model.Fields) { f.Comment = &s } }

func change(content string, more ...func(*model.Fields)) model.Fields {
	return fields("-", "-", content, more...)
}

func rec(t *testing.T, v any, err error) model.Record {
	t.Helper()
	ok(t, err)
	return v.(model.Record)
}

func lastPost(t *testing.T, p *portaltest.Portal) url.Values {
	t.Helper()
	posts := p.Posts()
	if len(posts) == 0 {
		t.Fatal("nothing was posted")
	}
	return posts[len(posts)-1].Form
}

func noPosts(t *testing.T, p *portaltest.Portal) {
	t.Helper()
	if n := len(p.Posts()); n != 0 {
		t.Errorf("%d unexpected writes", n)
	}
}

func TestRecordsParsing(t *testing.T) {
	_, rm := zone(t)
	recs, err := rm.List(ctx, nil, nil)
	ok(t, err)
	by := map[string]model.Record{}
	for _, r := range recs {
		by[r.ID] = r
	}
	if r := by["10"]; r.Type != "SOA" || r.DeletePath != "" {
		t.Errorf("SOA: %+v", r)
	}
	if r := by["12"]; r.Name != "www" || *r.TTL != 14440 || r.Content != "192.0.2.10" || r.Priority != nil {
		t.Errorf("A: %+v", r)
	}
	if r := by["13"]; r.Name != "@" || *r.Priority != 10 || *r.Comment != "primary mx" {
		t.Errorf("MX: %+v", r)
	}
	if r := by["15"]; r.Content != "v=DMARC1; p=none & rua=x" {
		t.Errorf("TXT: %+v", r)
	}
	recs, err = rm.List(ctx, model.Ptr("txt"), model.Ptr("_dmarc.example.tn."))
	if ok(t, err); len(recs) != 1 || recs[0].ID != "15" {
		t.Errorf("filtered: %+v", recs)
	}
}

func TestAdd(t *testing.T) {
	p, rm := zone(t)
	v, err := rm.Add(ctx, fields("_test", "txt", "hello  world", comment("c  d")))
	if r := rec(t, v, err); r.Name != "_test" || r.Type != "TXT" || r.Content != "hello  world" || *r.TTL != 600 {
		t.Errorf("added %+v", r)
	}
	sent := lastPost(t, p)
	if sent.Get("name") != "_test" || sent.Get("content[0]") != "hello  world" || sent.Get("ttl") != "600" ||
		sent.Get("security_token") == "" || sent.Get("submit") == "" || sent.Has("priority") {
		t.Errorf("sent %v", sent)
	}
	v, err = rm.Add(ctx, fields("api.example.tn.", "A", "192.0.2.20", ttl(3600)))
	if r := rec(t, v, err); r.Name != "api" {
		t.Errorf("added %+v", r)
	}
	v, err = rm.Add(ctx, fields("@", "TXT", "apex"))
	if r := rec(t, v, err); r.Name != "@" || lastPost(t, p).Get("name") != "" {
		t.Errorf("added %+v", r)
	}
	v, err = rm.Add(ctx, fields("@", "MX", "mx2.example.tn", prio(20)))
	if r := rec(t, v, err); *r.Priority != 20 || lastPost(t, p).Get("priority") != "20" {
		t.Errorf("added %+v", r)
	}
	v, err = rm.Add(ctx, fields("_sip._tcp", "SRV", " 5 5060  sip.example.tn", prio(10)))
	sent = lastPost(t, p)
	if r := rec(t, v, err); r.Content != "5 5060 sip.example.tn" || sent.Get("content[0]") != "5" ||
		sent.Get("content[1]") != "5060" || sent.Get("content[2]") != "sip.example.tn" {
		t.Errorf("added %+v, sent %v", r, sent)
	}
}

func TestAddValidatesBeforePosting(t *testing.T) {
	p, rm := zone(t)
	for _, c := range []struct {
		f    model.Fields
		kind error
		text string
	}{
		{fields("x", "TXT", "y", ttl(300)), nil, "TTL must be one of 600, 3600"},
		{fields("x", "TXT", "y", prio(5)), nil, "no priority"},
		{fields("x", "TXT", " "), nil, "cannot be empty"},
		{fields("x", "SOA", "y"), model.ErrNotSupported, "SOA"},
		{fields("x", "A&x=1", "y"), nil, "Invalid record type"},
		{fields("_x._tcp", "SRV", "only two"), nil, "needs 3 content values, got 2"},
		{fields("x", "CAA", `0 issue "ca"`), model.ErrAPI, "unsupported record type"},
		{fields("www.other.tn.", "A", "192.0.2.9"), nil, "not inside the zone"},
		{fields("wwwexample.tn.", "A", "192.0.2.9"), nil, "not inside the zone"},
	} {
		_, err := rm.Add(ctx, c.f)
		check(t, err, c.kind, c.text)
	}
	noPosts(t, p)
}

func TestAddReportsFailure(t *testing.T) {
	p, rm := zone(t)
	_, err := rm.Add(ctx, fields("bad", "A", "not-an-ip"))
	check(t, err, model.ErrAPI, "pas une adresse IPv4 valide")
	p.IgnoreWrites = true
	_, err = rm.Add(ctx, fields("x", "TXT", "y"))
	check(t, err, model.ErrAPI, "not created")
}

func TestAddDetectsNewRecordNextToIdenticalOne(t *testing.T) {
	p, rm := zone(t)
	for range 2 {
		v, err := rm.Add(ctx, fields("_twin", "TXT", "same"))
		rec(t, v, err)
	}
	p.IgnoreWrites = true
	_, err := rm.Add(ctx, fields("_twin", "TXT", "same"))
	check(t, err, model.ErrAPI, "not created")
}

func TestUpdateKeepsOtherFields(t *testing.T) {
	p, rm := zone(t)
	v, err := rm.Update(ctx, "13", nil, change("mx9.example.tn"))
	sent := lastPost(t, p)
	if r := rec(t, v, err); r.ID != "13" || r.Content != "mx9.example.tn" || *r.Priority != 10 {
		t.Errorf("updated %+v", r)
	}
	if sent.Get("name") != "example.tn." || sent.Get("priority") != "10" || sent.Get("comment") != "primary mx" ||
		sent.Get("ttl") != "3600" || sent.Get("content[0]") != "mx9.example.tn" {
		t.Errorf("sent %v", sent)
	}
	v, err = rm.Update(ctx, "12", nil, fields("web", "a", "-", ttl(3600)))
	if r := rec(t, v, err); r.Name != "web" || lastPost(t, p).Get("name") != "web.example.tn." {
		t.Errorf("renamed %+v", r)
	}
}

func TestUpdateRefusesToResetUnsupportedTTL(t *testing.T) {
	p, rm := zone(t)
	_, err := rm.Update(ctx, "12", nil, change("192.0.2.99")) // its TTL is 14440
	check(t, err, nil, "TTL (14440) is not one the panel accepts; saving it would reset it to 600")
	noPosts(t, p)
	v, err := rm.Update(ctx, "12", nil, change("192.0.2.99", ttl(3600)))
	if r := rec(t, v, err); *r.TTL != 3600 || r.Content != "192.0.2.99" {
		t.Errorf("updated %+v", r)
	}
}

func TestUpdateRejectsMeaninglessRequests(t *testing.T) {
	p, rm := zone(t)
	_, err := rm.Update(ctx, "12", nil, change("-", prio(5), ttl(3600)))
	check(t, err, nil, "no priority")
	_, err = rm.Update(ctx, "12", nil, model.Fields{})
	check(t, err, nil, "Nothing to update")
	_, err = rm.Update(ctx, "12", nil, fields("-", "AAAA", "-"))
	check(t, err, model.ErrNotSupported, "type")
	_, err = rm.Update(ctx, "10", nil, change("x"))
	check(t, err, model.ErrNotSupported, "SOA")
	_, err = rm.Update(ctx, "99", nil, change("x"))
	check(t, err, model.ErrNotFound, "Record 99")
	noPosts(t, p)
}

func TestUpdateDetectsWhatThePanelDidNotStore(t *testing.T) {
	p, rm := zone(t)
	p.ForceTTL = 86400
	_, err := rm.Update(ctx, "13", nil, change("-", comment("note")))
	check(t, err, model.ErrAPI, "TTL 86400 (sent 3600)")
	p.ForceTTL, p.IgnoreWrites = 0, true
	_, err = rm.Update(ctx, "13", nil, change("-", comment("changed")))
	check(t, err, model.ErrAPI, "comment")
	_, err = rm.Update(ctx, "14", nil, change("V=SPF1 include:_spf.example.net ~all")) // only the case differs
	check(t, err, model.ErrAPI, "content")
	_, err = rm.Update(ctx, "13", nil, change("-", prio(20)))
	check(t, err, model.ErrAPI, "priority 10 (sent 20)")
	p.EditBanner = "Adresse invalide"
	_, err = rm.Update(ctx, "12", nil, change("nope", ttl(3600)))
	check(t, err, model.ErrAPI, "Adresse invalide")
}

func TestUpdateIsNotFooledByATwinRecord(t *testing.T) {
	p, rm := zone(t)
	v, err := rm.Add(ctx, fields("rr", "A", "192.0.2.1"))
	first := rec(t, v, err)
	v, err = rm.Add(ctx, fields("rr", "A", "192.0.2.2"))
	rec(t, v, err)
	p.IgnoreWrites = true
	_, err = rm.Update(ctx, first.ID, &first, change("192.0.2.2")) // another record already looks like the result
	check(t, err, model.ErrAPI, "content")
}

func TestStaleRecordsAreRefused(t *testing.T) {
	p, rm := zone(t)
	seen, err := rm.Get(ctx, "12")
	ok(t, err)
	p.Find("www.example.tn.").Content = []string{"192.0.2.77"} // edited in the panel meanwhile
	_, err = rm.Update(ctx, "12", &seen, change("192.0.2.1", ttl(3600)))
	check(t, err, nil, "changed since it was read")
	_, err = rm.Delete(ctx, "12", &seen)
	check(t, err, nil, "changed since it was read")
	noPosts(t, p)
	if p.Find("www.example.tn.") == nil {
		t.Error("a changed record was deleted")
	}
}

func TestDelete(t *testing.T) {
	p, rm := zone(t)
	dmarc, err := rm.Get(ctx, "15")
	ok(t, err)
	v, err := rm.Delete(ctx, "14", nil) // the SPF record; renumbers DMARC from 15 to 14
	if r := rec(t, v, err); r.ID != "14" || !strings.Contains(r.ContentString(), "spf1") {
		t.Errorf("deleted %+v", r)
	}
	_, err = rm.Delete(ctx, "15", &dmarc)
	check(t, err, model.ErrNotFound, "15")
	_, err = rm.Delete(ctx, "10", nil)
	check(t, err, model.ErrNotSupported, "SOA")
	p.IgnoreWrites = true
	_, err = rm.Delete(ctx, "14", nil)
	check(t, err, model.ErrAPI, "not deleted")
	if len(p.Records) != 5 || p.Find("_dmarc.example.tn.") == nil {
		t.Error("the wrong record was deleted")
	}
}

func TestSet(t *testing.T) {
	p, rm := zone(t)
	v, err := rm.Set(ctx, fields("www", "a", "192.0.2.10")) // already so, and its TTL could not be saved again
	rec(t, v, err)
	v, err = rm.Set(ctx, fields("@", "MX", "MAIL.example.tn.", prio(10), ttl(3600), comment("primary mx")))
	rec(t, v, err)
	noPosts(t, p)

	v, err = rm.Set(ctx, fields("@", "MX", "mail.example.tn", prio(20)))
	if r := rec(t, v, err); *r.Priority != 20 || len(p.Posts()) != 1 {
		t.Errorf("set %+v", r)
	}
	v, err = rm.Set(ctx, fields("new", "A", "192.0.2.51", ttl(600)))
	if r := rec(t, v, err); r.Name != "new" {
		t.Errorf("set %+v", r)
	}
	p.Append(&portaltest.Rec{Name: "new.example.tn.", Type: "A", Content: []string{"192.0.2.52"}, TTL: 600})
	_, err = rm.Set(ctx, fields("new", "A", "192.0.2.53"))
	check(t, err, nil, "2 A records named 'new'")
}

func TestWritesReadThePanelNoMoreThanNeeded(t *testing.T) {
	p, rm := zone(t)
	for _, c := range []struct {
		what string
		want int
		do   func() (any, error)
	}{
		{"set, unchanged", 1, func() (any, error) { return rm.Set(ctx, fields("@", "MX", "mail.example.tn")) }},
		{"set, new", 4, func() (any, error) { return rm.Set(ctx, fields("n", "TXT", "1")) }},     // list, form, post, list
		{"set, changed", 4, func() (any, error) { return rm.Set(ctx, fields("n", "TXT", "2")) }}, // list, form, post, list
		{"add", 4, func() (any, error) { return rm.Add(ctx, fields("n", "TXT", "3")) }},          // form, list, post, list
		{"delete", 3, func() (any, error) { return rm.Delete(ctx, "16", nil) }},                  // list, delete, list
	} {
		p.Reset()
		if _, err := c.do(); err != nil {
			t.Fatalf("%s: %v", c.what, err)
		}
		if n := len(p.Requests()); n > c.want {
			t.Errorf("%s: %d requests, want at most %d", c.what, n, c.want)
		}
	}
}

func TestLostConnectionAfterAWriteIsExplained(t *testing.T) {
	p, rm := zone(t)
	form, err := rm.form(ctx, "clientarea/services/dns-management/500/&act=edit_record&domain_id=2&record=13")
	ok(t, err)
	if form.rtype != "MX" || form.name != "example.tn." || *form.ttl != 3600 || form.priority != "10" ||
		len(form.ttlOptions) != 5 || form.content[0] != "mail.example.tn" || form.fieldCount != 1 {
		t.Errorf("form: %+v", form)
	}
	p.LoggedOut = true
	_, err = rm.confirm(ctx, model.Record{Type: "SRV", Content: "Port: 1"}, submission{content: []string{"1", "2"}}, "created", "")
	check(t, err, model.ErrSessionExpired, "check the zone before retrying")
}

func TestCanonical(t *testing.T) {
	for _, c := range [][3]string{
		{"MX", "Mail.Example.tn.", "mail.example.tn"},
		{"AAAA", "2001:DB8:0::1", "2001:db8::1"},
		{"TXT", `"Quoted  Text"`, "Quoted  Text"},
		{"TXT", "a \n b", "a b"},
		{"A", "junk", "junk"},
	} {
		if got := canonical(c[0], c[1]); got != c[2] {
			t.Errorf("%v: got %q", c, got)
		}
	}
}
