package hostbill

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/AzizJabri/oxahost-cli/internal/model"
	"github.com/AzizJabri/oxahost-cli/internal/session"
)

var ctx = context.Background()

// api answers "METHOD /path" with a body; several bodies are used in turn. A
// body may start with a status code: "401 {...}".
type api struct {
	t       *testing.T
	answers map[string][]string
	calls   []call
}

type call struct {
	route, auth string
	body        map[string]any
}

func (a *api) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c := call{route: r.Method + " " + r.URL.String(), auth: r.Header.Get("Authorization")}
	if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
		json.Unmarshal(raw, &c.body)
	}
	a.calls = append(a.calls, c)
	bodies := a.answers[c.route]
	if len(bodies) == 0 {
		a.t.Errorf("unexpected request %s", c.route)
		return
	}
	if len(bodies) > 1 {
		a.answers[c.route] = bodies[1:]
	}
	body := bodies[0]
	if rest, ok := strings.CutPrefix(body, "401 "); ok {
		w.WriteHeader(401)
		body = rest
	}
	io.WriteString(w, body)
}

func (a *api) last() call { return a.calls[len(a.calls)-1] }

func setup(t *testing.T, tokens *session.Tokens, answers map[string][]string) (*api, *Client) {
	t.Helper()
	a := &api{t: t, answers: answers}
	srv := httptest.NewServer(a)
	t.Cleanup(srv.Close)
	store := &session.Store{Path: filepath.Join(t.TempDir(), "session.json")}
	if tokens != nil {
		if err := store.SaveTokens(srv.URL, tokens); err != nil {
			t.Fatal(err)
		}
	}
	return a, New(srv.URL+"/", "test", store)
}

func loggedIn() *session.Tokens {
	return &session.Tokens{Token: "tok", Refresh: "ref", ExpiresAt: time.Now().Add(time.Hour).Unix()}
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func equal(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestLoginStoresSessionWithoutPassword(t *testing.T) {
	a, c := setup(t, &session.Tokens{Token: "old", Refresh: "old-refresh"}, map[string][]string{
		"POST /login": {`{"token": "T1", "expires_at": 9999999999, "mfa": null}`}})
	ok(t, c.Login(ctx, "me@example.com", "secret"))
	equal(t, a.last().body, map[string]any{"username": "me@example.com", "password": "secret"})
	raw, _ := os.ReadFile(c.store.Path)
	if s := string(raw); !strings.Contains(s, "T1") || strings.Contains(s, "secret") {
		t.Errorf("stored %s", s)
	}
	equal(t, c.tokens.Refresh, "") // not the one of the previous login
}

func TestLoginWithMFA(t *testing.T) {
	a, c := setup(t, nil, map[string][]string{
		"POST /login":         {`{"mfa": {"token": "MFA", "methods": ["email_mfa"]}}`},
		"POST /mfa/challenge": {`{"expected_payload": {}}`},
		"POST /mfa/verify":    {`{"token": "T2", "refresh": "R2"}`}})
	var mfa *model.MFARequiredError
	if err := c.Login(ctx, "me@example.com", "pw"); !errors.As(err, &mfa) {
		t.Fatal(err)
	}
	equal(t, object(mfa.MFA).Get("token"), any("MFA"))
	ok(t, c.MFAChallenge(ctx, "MFA", "email_mfa"))
	ok(t, c.MFAVerify(ctx, "MFA", "email_mfa", "123456"))
	equal(t, a.last(), call{"POST /mfa/verify", "Bearer MFA",
		map[string]any{"method": "email_mfa", "payload": map[string]any{"code": "123456"}}})
	equal(t, c.tokens.Token, "T2")
}

func TestRefresh(t *testing.T) {
	a, c := setup(t, loggedIn(), map[string][]string{
		"GET /domain": {`401 {"error": ["expired"]}`, `{"domains": []}`},
		"POST /token": {`{"token": "NEW", "refresh": "R9"}`}})
	ds, err := c.Domains(ctx)
	ok(t, err)
	equal(t, ds, []model.Domain{})
	equal(t, a.calls[1].body, map[string]any{"refresh_token": "ref"})
	equal(t, a.last().auth, "Bearer NEW")

	old := loggedIn()
	old.ExpiresAt = time.Now().Unix() + 5
	a, c = setup(t, old, map[string][]string{
		"POST /token": {`{"token": "fresh"}`}, "GET /details": {`{"client": {"email": "a@b.c"}}`}})
	_, err = c.Account(ctx)
	ok(t, err)
	equal(t, a.last().auth, "Bearer fresh") // refreshed before it expired
	equal(t, c.tokens.Refresh, "ref")       // kept when the server sends no new one
}

func TestErrors(t *testing.T) {
	_, c := setup(t, loggedIn(), map[string][]string{
		"GET /domain/5": {`{"error": ["invalid domain", "x"]}`},
		"GET /domain/6": {`<html>`},
		"GET /domain/7": {`{}`},
		"GET /domain":   {`401 {"error": ["expired"]}`},
		"POST /token":   {`401 {"error": ["bad refresh"]}`}})
	for ref, want := range map[string]struct {
		kind error
		text string
	}{"5": {model.ErrAPI, "invalid domain; x"}, "6": {model.ErrAPI, "not JSON"}, "7": {model.ErrNotFound, "Domain 7"}} {
		if _, err := c.Domain(ctx, ref); !errors.Is(err, want.kind) || !strings.Contains(err.Error(), want.text) {
			t.Errorf("%s: %v", ref, err)
		}
	}
	if _, err := c.Domains(ctx); !errors.Is(err, model.ErrAuth) || !strings.Contains(err.Error(), "bad refresh") {
		t.Errorf("failed refresh: %v", err)
	}
	_, c = setup(t, nil, nil)
	if _, err := c.Domains(ctx); !errors.Is(err, model.ErrAuth) {
		t.Errorf("not logged in: %v", err)
	}
}

func TestDomains(t *testing.T) {
	a, c := setup(t, loggedIn(), map[string][]string{
		"GET /domain/name/example.tn": {`{"details": {"id": "47", "name": "example.tn"}}`},
		"GET /domain/name/other.tn":   {`{"error": ["invalid method"]}`},
		"GET /domain":                 {`{"domains": [{"id": "9", "name": "Other.tn", "autorenew": "1", "nameservers": ["a.tn", ""]}]}`},
		"PUT /domain/47/ns":           {`{"info": ["success_changes_save"]}`},
		"GET /domain/9/ns":            {`{"nameservers": {"ns1": "x.tn", "ns2": ""}}`},
		"POST /domain/lookup":         {`{"status": "ok"}`}})
	_, err := c.SetNameservers(ctx, "example.tn", []string{"ns1.a.tn", "ns2.a.tn"})
	ok(t, err)
	equal(t, a.last().body, map[string]any{"id": 47.0, "nameservers": []any{"ns1.a.tn", "ns2.a.tn"}})
	ns, err := c.Nameservers(ctx, "OTHER.tn.")
	ok(t, err)
	equal(t, ns, []string{"x.tn"})
	ds, err := c.Domains(ctx)
	ok(t, err)
	if d := ds[0]; !*d.AutoRenew || d.ID != 9 || len(d.Nameservers) != 1 || d.Status != nil {
		t.Errorf("got %+v", d)
	}
	_, free, err := c.Availability(ctx, "new.tn")
	ok(t, err)
	equal(t, free, true)
}

func zoneAnswers() map[string][]string {
	return map[string][]string{
		"GET /dns": {`{"zones": [{"domain_id": "60", "name": "zone.tn", "service_id": "10"}]}`},
		"GET /service/10/dns/60": {`{"records": [
			{"id": "10", "name": "www", "ttl": 1800, "priority": 0, "content": "1.1.1.1", "type": "A"},
			{"id": "11", "name": "@", "ttl": 1800, "priority": 10, "content": ["5", 5060, "x"], "type": "srv"}]}`},
		"PUT /service/10/dns/60/records/10":    {`{"info": ["ok"]}`},
		"POST /service/10/dns/60/records":      {`{"info": ["added"]}`},
		"DELETE /service/10/dns/60/records/10": {``},
	}
}

func TestZoneBackend(t *testing.T) {
	a, c := setup(t, loggedIn(), zoneAnswers())
	rm, err := c.Records(ctx, "Zone.tn.", "auto")
	ok(t, err)
	equal(t, rm.Backend(), "zone API")
	recs, err := rm.List(ctx, model.Ptr("srv"), nil)
	ok(t, err)
	if len(recs) != 1 || recs[0].ID != "11" || recs[0].ContentString() != "5 5060 x" {
		t.Errorf("got %+v", recs)
	}
	_, err = rm.Update(ctx, "10", nil, model.Fields{Content: model.Ptr("2.2.2.2")})
	ok(t, err)
	want := map[string]any{"service_id": 10.0, "zone_id": 60.0, "record_id": "10", "name": "www", "type": "A",
		"content": "2.2.2.2", "ttl": 1800.0, "priority": 0.0}
	equal(t, a.last().body, want)

	f := model.Fields{Name: model.Ptr("www"), Type: model.Ptr("a"), Content: model.Ptr("3.3.3.3"), TTL: model.Ptr(300)}
	_, err = rm.Set(ctx, f)
	ok(t, err)
	want["content"], want["ttl"] = "3.3.3.3", 300.0
	equal(t, a.last().body, want)
	f.Name = model.Ptr("api")
	_, err = rm.Set(ctx, f)
	ok(t, err)
	equal(t, a.last().body, map[string]any{"service_id": 10.0, "zone_id": 60.0, "name": "api", "type": "A",
		"content": "3.3.3.3", "ttl": 300.0})
	_, err = rm.Delete(ctx, "10", nil)
	ok(t, err)
}

func TestRegistrarBackend(t *testing.T) {
	a, c := setup(t, loggedIn(), map[string][]string{
		"GET /dns":                            {`{"error": ["invalid method"]}`},
		"GET /domain/name/reg.tn":             {`{"details": [{"id": "1", "name": "x.tn"}, {"id": "47", "name": "reg.tn"}]}`},
		"GET /domain/47/dns":                  {`{"records": [{"id": 1, "name": "t", "ttl": 0, "type": "A", "content": "192.0.2.1"}]}`},
		"DELETE /domain/47/dns/1?record_id=1": {`{}`}})
	rm, err := c.Records(ctx, "reg.tn", "auto")
	ok(t, err)
	equal(t, rm.Backend(), "domain API")
	if _, err := rm.Add(ctx, model.Fields{TTL: model.Ptr(600)}); !errors.Is(err, model.ErrNotSupported) {
		t.Errorf("TTL: %v", err)
	}
	seen, err := rm.Get(ctx, "1")
	ok(t, err)
	seen.Content = "192.0.2.9"
	if _, err := rm.Delete(ctx, "1", &seen); err == nil || !strings.Contains(err.Error(), "changed since") {
		t.Errorf("stale record: %v", err)
	}
	_, err = rm.Delete(ctx, "1", nil)
	ok(t, err)
	if !strings.HasPrefix(a.last().route, "DELETE") {
		t.Error("not deleted")
	}
	if _, err := c.Records(ctx, "reg.tn", "zone"); !errors.Is(err, model.ErrAPI) {
		t.Errorf("forced zone back end: %v", err)
	}
	if _, err := c.Records(ctx, "reg.tn", "x"); err == nil {
		t.Error("unknown back end accepted")
	}
}
