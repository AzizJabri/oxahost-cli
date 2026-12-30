package portal

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AzizJabri/oxahost-cli/internal/model"
	"github.com/AzizJabri/oxahost-cli/internal/portal/portaltest"
	"github.com/AzizJabri/oxahost-cli/internal/session"
)

var ctx = context.Background()

func setup(t *testing.T) (*portaltest.Portal, *Client) {
	t.Helper()
	p := portaltest.New(t)
	return p, client(t, p.URL, portaltest.Session(), nil)
}

func client(t *testing.T, url string, s *session.Cookie, store *session.Store) *Client {
	t.Helper()
	c, err := New(url, s, store)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func tempStore(t *testing.T) *session.Store {
	return &session.Store{Path: filepath.Join(t.TempDir(), "s.json")}
}

// check fails unless err is of the given kind (nil: any error) and mentions text.
func check(t *testing.T, err, kind error, text string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected an error about %q", text)
	}
	if kind != nil && !errors.Is(err, kind) {
		t.Errorf("%v: not a %q", err, kind)
	}
	if !strings.Contains(err.Error(), text) {
		t.Errorf("error %q does not mention %q", err, text)
	}
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestRequestsCarryCookieAndUserAgent(t *testing.T) {
	p, c := setup(t)
	_, err := c.page(ctx, dashboardPath)
	ok(t, err)
	h := p.Requests()[0].Header
	if h.Get("Cookie") != "SESSIDc499=goodcookie" || h.Get("User-Agent") != portaltest.UA {
		t.Errorf("headers: %v", h)
	}
}

func TestLoggedOut(t *testing.T) {
	p, _ := setup(t)
	c := client(t, p.URL, session.NewCookie(portaltest.Cookie, "curl/8"), nil)
	if in, err := c.Verify(ctx); in || err != nil {
		t.Errorf("wrong User-Agent: %v %v", in, err)
	}
	_, err := c.Domains(ctx)
	check(t, err, model.ErrSessionExpired, "expired")
	_, err = client(t, p.URL, nil, nil).Zones(ctx)
	check(t, err, model.ErrSessionExpired, "Not logged in")
}

func TestUseSessionVerifiesAndStores(t *testing.T) {
	p, _ := setup(t)
	store := tempStore(t)
	c := client(t, p.URL, nil, store)
	check(t, c.UseSession(ctx, session.NewCookie("bad", portaltest.UA), true), model.ErrSessionExpired, "not logged in")
	if store.Cookie(p.URL) != nil || c.Session() != nil {
		t.Error("a bad session was kept")
	}
	ok(t, c.UseSession(ctx, portaltest.Session(), true))
	if in, _ := client(t, p.URL, nil, store).Verify(ctx); !in {
		t.Error("a new client should pick the stored session up")
	}
}

func TestLogoutFollowsLogoutLinkAndClears(t *testing.T) {
	p, _ := setup(t)
	store := tempStore(t)
	ok(t, store.SaveCookie(p.URL, portaltest.Session()))
	c := client(t, p.URL, nil, store)
	ok(t, c.Logout(ctx))
	if !p.LoggedOut || store.Cookie(p.URL) != nil || c.Session() != nil {
		t.Error("not logged out everywhere")
	}
}

func TestAccountAndDomains(t *testing.T) {
	_, c := setup(t)
	who, err := c.Account(ctx)
	ok(t, err)
	if out, _ := json.Marshal(who); string(out) != `{"firstname":"Jane","lastname":"Doe","email":"jane@example.tn"}` {
		t.Errorf("account: %s", out)
	}
	ds, err := c.Domains(ctx)
	ok(t, err)
	want := `[{"id":7001,"name":"example.tn","status":"Actif","expires":"2027-05-05","autorenew":true,"nameservers":[]},` +
		`{"id":7002,"name":"example2.tn","status":"Actif","expires":"2027-04-30","autorenew":true,"nameservers":[]}]`
	if out, _ := json.Marshal(ds); string(out) != want {
		t.Errorf("domains: %s", out)
	}
	for _, ref := range []string{"EXAMPLE.tn.", "7001"} {
		d, err := c.Domain(ctx, ref)
		ok(t, err)
		if strings.Join(d.Nameservers, " ") != "ns1.example.net ns2.example.net" || d.Details.Get("nameservers") == nil {
			t.Errorf("%s: %+v", ref, d)
		}
	}
	_, err = c.Domain(ctx, "nope.tn")
	check(t, err, model.ErrNotFound, "nope.tn")
}

func TestZoneDiscovery(t *testing.T) {
	p, c := setup(t)
	zones, err := c.Zones(ctx)
	ok(t, err)
	if len(zones) != 1 || zones[0].Name != "example.tn" || zones[0].ZoneID != 2 || zones[0].ServiceID != 500 {
		t.Errorf("zones: %+v", zones)
	}
	n := len(p.Requests())
	_, err = c.findZone(ctx, "other.tn")
	check(t, err, model.ErrNotFound, "other.tn")
	if len(p.Requests()) != n {
		t.Error("zones should be remembered")
	}
}

func TestSessionSurvivesRedirects(t *testing.T) {
	p, c := setup(t)
	page, err := c.page(ctx, "?cmd=clientarea&action=services")
	ok(t, err)
	reqs := p.Requests()
	if !strings.Contains(page, "Tableau de bord") || reqs[1].URL != "clientarea/" || reqs[1].Header.Get("Referer") != "" {
		t.Errorf("requests: %+v", reqs)
	}
}

func TestCookieIsNeverSentToAnotherHost(t *testing.T) {
	var cookies []string
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookies = append(cookies, r.Header.Get("Cookie"))
	}))
	defer evil.Close()
	home := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookies = append(cookies, r.Header.Get("Cookie"))
		http.Redirect(w, r, strings.Replace(evil.URL, "127.0.0.1", "localhost", 1), http.StatusFound)
	}))
	defer home.Close()
	in, err := client(t, home.URL, portaltest.Session(), nil).Verify(ctx)
	if in || err != nil || len(cookies) != 2 || cookies[0] == "" || cookies[1] != "" {
		t.Errorf("in=%v err=%v cookies=%q", in, err, cookies)
	}
}

func TestRotatedCookieIsKept(t *testing.T) {
	p, _ := setup(t)
	store := tempStore(t)
	ok(t, store.SaveCookie(p.URL, portaltest.Session()))
	c := client(t, p.URL, nil, store)
	p.RotateTo = "newcookie"
	for range 2 {
		if in, err := c.Verify(ctx); !in || err != nil {
			t.Fatal(in, err)
		}
	}
	if c.Session().Value != "newcookie" || store.Cookie(p.URL).Value != "newcookie" {
		t.Error("the new cookie was not kept")
	}
}

func TestErrorsHideTokens(t *testing.T) {
	_, c := setup(t)
	_, err := c.page(ctx, "nowhere?security_token=abc123")
	check(t, err, model.ErrAPI, "HTTP 404")
	if strings.Contains(err.Error(), "abc123") {
		t.Errorf("leaks a token: %v", err)
	}
	down := httptest.NewServer(nil)
	down.Close()
	_, err = client(t, down.URL, portaltest.Session(), nil).page(ctx, "x?security_token=abc123")
	check(t, err, model.ErrNetwork, "")
	if strings.Contains(err.Error(), "abc123") {
		t.Errorf("leaks a token: %v", err)
	}
}

func TestCancelledRequest(t *testing.T) {
	_, c := setup(t)
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	_, err := c.page(stopped, dashboardPath)
	check(t, err, context.Canceled, "")
}

func TestInvalidURL(t *testing.T) {
	for _, u := range []string{"http://[bad", "my.oxahost.tn", "ftp://x"} {
		_, err := New(u, nil, nil)
		check(t, err, model.ErrNetwork, "invalid portal URL")
	}
}
