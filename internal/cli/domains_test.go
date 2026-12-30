package cli

import (
	"strings"
	"testing"
)

func TestDomainsInTheClientArea(t *testing.T) {
	fakePortal(t, true)
	run("domains", "list").expect(t, 0, "7002  example2.tn  Actif   2027-04-30  yes")
	run("domains", "info", "example.tn").expect(t, 0, "id            7001\n", "autorenew     Activé\n",
		"nameservers   ns1.example.net, ns2.example.net\n")
	if r := run("domains", "ns", "7001").expect(t, 0); r.out != "ns1.example.net\nns2.example.net\n" {
		t.Errorf("got %q", r.out)
	}
	run("domains", "info", "nope.tn").expect(t, 1, "Error: Domain 'nope.tn' not found")
	r := run("--json", "domains", "info", "example.tn").expect(t, 0, `"autorenew": "Activ\u00e9"`)
	if !strings.HasPrefix(r.out, "{\n  \"id\": 7001,\n  \"name\": \"example.tn\",\n  \"status\"") {
		t.Errorf("keys out of order: %s", r.out)
	}
	run("domains", "sync", "example.tn").expect(t, 1, "Not supported")
	run("domains", "check", "example.tn").expect(t, 1, "Not supported")
	// Reported before asking for confirmation.
	if r := run("domains", "set-ns", "example.tn", "ns1.a.tn").expect(t, 1, "Not supported"); strings.Contains(r.stderr, "Set nameservers") {
		t.Error("asked for confirmation")
	}
}

func TestDomainsWithTheAPI(t *testing.T) {
	seen := fakeAPI(t, true, map[string]string{
		"GET /domain":         `{"domains": [{"id": "47", "name": "example.tn", "status": "Active", "expires": "2027-01-01", "autorenew": "1"}]}`,
		"GET /domain/47":      `{"details": {"name": "example.tn", "id": "47", "z": 1.50, "nameservers": ["a.tn"]}}`,
		"PUT /domain/47/ns":   `{"info": ["saved", "ok"]}`,
		"POST /domain/lookup": `{"available": false}`,
	})
	run("domains", "list").expect(t, 0, "47  example.tn  Active  2027-01-01  yes")
	r := run("--json", "domains", "info", "47").expect(t, 0)
	if want := "{\n  \"name\": \"example.tn\",\n  \"id\": \"47\",\n  \"z\": 1.50,\n  \"nameservers\": [\n    \"a.tn\"\n  ]\n}\n"; r.out != want {
		t.Errorf("got %s", r.out)
	}
	run("domains", "check", "x.tn").expect(t, 0, "x.tn: not available")

	before := len(*seen)
	runInput("n\n", "domains", "set-ns", "47", "ns1.a.tn", "ns2.a.tn").expect(t, 1, "Set nameservers of 47 to ns1.a.tn, ns2.a.tn? [y/N]:", "Aborted")
	if len(*seen) != before {
		t.Error("changed without confirmation")
	}
	runInput("maybe\ny\n", "domains", "set-ns", "47").expect(t, 0, "the provider defaults", "Please answer", "saved; ok")
	if last := (*seen)[len(*seen)-1]; last != `PUT /domain/47/ns {"id":47,"nameservers":[]}` {
		t.Errorf("sent %s", last)
	}
}
