package cli

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/AzizJabri/oxahost-cli/internal/model"
	"github.com/AzizJabri/oxahost-cli/internal/portal/portaltest"
)

func TestDNSList(t *testing.T) {
	fakePortal(t, true)
	run("dns", "zones").expect(t, 0, "2        500         example.tn")
	r := run("dns", "list", "example.tn", "-t", "mx").expect(t, 0, "10 mail.example.tn  # primary mx", "1 record\n")
	if r.stderr != "example.tn  via client area\n" {
		t.Errorf("header %q", r.stderr)
	}
	r = run("--json", "dns", "list", "example.tn", "-n", "www").expect(t, 0)
	want := "[\n  {\n    \"id\": \"12\",\n    \"name\": \"www\",\n    \"type\": \"A\",\n    \"content\": \"192.0.2.10\",\n" +
		"    \"ttl\": 14440,\n    \"priority\": null,\n    \"comment\": null\n  }\n]\n"
	if r.out != want || r.stderr != "" {
		t.Errorf("got %s", r.out)
	}
	if r := run("dns", "list", "example.tn", "-n", "nothing", "--json").expect(t, 0); r.out != "[]\n" {
		t.Errorf("got %q", r.out)
	}
	run("dns", "list", "example.tn", "-n", "nothing").expect(t, 0, "No records.")
	run("dns", "list", "other.tn").expect(t, 1, "No DNS zone named 'other.tn'")
	run("dns", "list", "example.tn", "--backend", "zone").expect(t, 1, "--backend only applies")
	run("dns", "types", "example.tn").expect(t, 1, "Not supported")
}

func TestDNSListLayout(t *testing.T) {
	p := fakePortal(t, true)
	p.Append(&portaltest.Rec{Name: "api.www.example.tn.", Type: "A", Content: []string{"192.0.2.11"}, TTL: 600},
		&portaltest.Rec{Name: "_k.example.tn.", Type: "TXT", Content: []string{"p=" + strings.Repeat("é", 200)}, TTL: 3600})
	t.Setenv("COLUMNS", "80")
	r := run("dns", "list", "example.tn").expect(t, 0, "SOA hidden", "--wide", "…")
	var types, hosts []string
	for _, l := range strings.Split(strings.TrimSuffix(r.out, "\n"), "\n") {
		if utf8.RuneCountInString(l) > 80 || strings.TrimRight(l, " ") != l {
			t.Errorf("bad line %q", l)
		}
		if f := strings.Fields(l); len(f) == 2 && !strings.HasPrefix(l, " ") {
			types = append(types, f[0])
		} else if len(f) > 3 && strings.HasPrefix(f[3], "192.0.2.1") {
			hosts = append(hosts, f[1])
		}
	}
	if !reflect.DeepEqual(types, []string{"A", "MX", "TXT", "NS"}) || !reflect.DeepEqual(hosts, []string{"www", "api.www"}) {
		t.Errorf("types %v hosts %v in\n%s", types, hosts, r.out)
	}
	r = run("dns", "list", "example.tn", "--wide", "--all").expect(t, 0, strings.Repeat("é", 200), "SOA  1")
	if strings.Contains(r.out, "SOA hidden") {
		t.Error("SOA is not hidden here")
	}
}

func TestDNSWrites(t *testing.T) {
	p := fakePortal(t, true)
	run("dns", "add", "example.tn", "-t", "TXT", "-n", "_t", "-c", "v1", "--ttl", "3600").
		expect(t, 0, "Record added. TXT _t -> v1 (id 16, ttl 3600)")
	for range 2 {
		run("dns", "set", "example.tn", "-t", "TXT", "-n", "_t", "-c", "v2").expect(t, 0, "Record set.", "-> v2")
	}
	if n := len(p.Posts()); n != 2 {
		t.Errorf("%d writes: a repeated set must do nothing", n)
	}
	id := strconv.Itoa(p.Find("_t.example.tn.").ID)
	runInput("n\n", "dns", "delete", "example.tn", id).expect(t, 1, "Delete TXT _t -> v2 from example.tn? [y/N]:", "Aborted")
	run("dns", "delete", "example.tn", id).expect(t, 1, "Nothing was changed", "--yes")
	if p.Find("_t.example.tn.") == nil {
		t.Fatal("deleted without confirmation")
	}
	var rec model.Record
	run("dns", "delete", "example.tn", id, "-y", "--json").expect(t, 0).json(t, &rec)
	if rec.Name != "_t" || p.Find("_t.example.tn.") != nil {
		t.Errorf("deleted %+v", rec)
	}
	run("dns", "add", "example.tn", "-t", "TXT", "-n", "x", "-c", "y", "--ttl", "300").expect(t, 1, "TTL must be one of")
	run("dns", "add", "example.tn", "-t", "TXT").expect(t, 1, `required flag(s) "name", "content" not set`)
}

func TestDNSUpdate(t *testing.T) {
	p := fakePortal(t, true)
	update := []string{"dns", "update", "example.tn", "12", "-c", "192.0.2.5"}
	runInput("n\n", update...).expect(t, 1, "Update A www -> 192.0.2.10 (ttl 14440) in example.tn?")
	run(append(update, "-y")...).expect(t, 1, "Pass a TTL explicitly")
	if len(p.Posts()) != 0 {
		t.Error("something was written")
	}
	run(append(update, "--ttl", "3600", "-y")...).expect(t, 0, "Record updated. A www -> 192.0.2.5 (id 12, ttl 3600)")
	runInput("y\n", "dns", "update", "example.tn", "12", "-c", "192.0.2.6").expect(t, 0, "-> 192.0.2.6")
}

func TestDNSWithTheAPI(t *testing.T) {
	seen := fakeAPI(t, true, map[string]string{
		"GET /dns":                             `{"zones": [{"domain_id": "60", "name": "zone.tn", "service_id": "10"}]}`,
		"GET /service/10/dns/60":               `{"records": [{"id": "10", "name": "www", "ttl": 1800, "priority": 0, "content": "192.0.2.1", "type": "A"}]}`,
		"POST /service/10/dns/60/records":      `{"info": ["dnsnewrecordadded", "A"]}`,
		"DELETE /service/10/dns/60/records/10": `{}`,
	})
	run("dns", "list", "zone.tn").expect(t, 0, "via zone API", "192.0.2.1")
	run("dns", "add", "zone.tn", "-t", "A", "-n", "api", "-c", "192.0.2.2", "--ttl", "300").expect(t, 0, "dnsnewrecordadded; A")
	if last := (*seen)[len(*seen)-1]; !strings.Contains(last, `"ttl":300`) || strings.Contains(last, "priority") {
		t.Errorf("sent %s", last)
	}
	run("dns", "delete", "zone.tn", "10", "-y").expect(t, 0, "Record deleted.")
}

func TestHumanTTL(t *testing.T) {
	for ttl, want := range map[int]string{600: "10m", 3600: "1h", 86400: "1d", 14440: "4h40s", 90: "1m30s", 0: "0"} {
		if got := humanTTL(&ttl); got != want {
			t.Errorf("%d: got %s, want %s", ttl, got, want)
		}
	}
	if humanTTL(nil) != "-" {
		t.Error("nil")
	}
}
