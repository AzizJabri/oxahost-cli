package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/AzizJabri/oxahost-cli/internal/browser"
	"github.com/AzizJabri/oxahost-cli/internal/portal/portaltest"
	"github.com/AzizJabri/oxahost-cli/internal/session"
)

type result struct {
	code        int
	out, stderr string
}

// isolate gives a test its own config directory and a clean environment.
func isolate(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, v := range []string{"COOKIE", "USER_AGENT", "BROWSER", "BASE_URL", "PORTAL_URL", "USERNAME", "PASSWORD"} {
		t.Setenv("OXAHOST_"+v, "")
	}
	t.Setenv("COLUMNS", "")
	fakeBrowserLogin(t, func(context.Context, browser.Options) (*session.Cookie, error) {
		t.Error("tests must never launch a real browser")
		return nil, io.EOF
	})
}

func fakeBrowserLogin(t *testing.T, fn func(context.Context, browser.Options) (*session.Cookie, error)) {
	old := browserLogin
	browserLogin = fn
	t.Cleanup(func() { browserLogin = old })
}

func runInput(input string, args ...string) result {
	var out, stderr bytes.Buffer
	code := Run(context.Background(), args, strings.NewReader(input), &out, &stderr)
	return result{code, out.String(), stderr.String()}
}

func run(args ...string) result { return runInput("", args...) }

// expect checks the exit code and that each text is somewhere in the output.
func (r result) expect(t *testing.T, code int, texts ...string) result {
	t.Helper()
	if r.code != code {
		t.Fatalf("exit code %d, want %d\nstdout: %s\nstderr: %s", r.code, code, r.out, r.stderr)
	}
	for _, s := range texts {
		if !strings.Contains(r.out+r.stderr, s) {
			t.Errorf("missing %q in\nstdout: %s\nstderr: %s", s, r.out, r.stderr)
		}
	}
	return r
}

func (r result) json(t *testing.T, into any) {
	t.Helper()
	if err := json.Unmarshal([]byte(r.out), into); err != nil {
		t.Fatalf("%v in %s", err, r.out)
	}
}

// fakePortal starts a portal and points the CLI at it, logged in or not.
func fakePortal(t *testing.T, loggedIn bool) *portaltest.Portal {
	t.Helper()
	isolate(t)
	p := portaltest.New(t)
	t.Setenv("OXAHOST_PORTAL_URL", p.URL)
	if loggedIn {
		if err := session.DefaultStore().SaveCookie(p.URL, portaltest.Session()); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

// fakeAPI serves fixed answers for "METHOD /path" and points the CLI at it.
func fakeAPI(t *testing.T, loggedIn bool, answers map[string]string) *[]string {
	t.Helper()
	isolate(t)
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		route := r.Method + " " + r.URL.String()
		seen = append(seen, route+" "+string(body))
		answer, ok := answers[route]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
		}
		io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("OXAHOST_BASE_URL", srv.URL)
	if loggedIn {
		if err := session.DefaultStore().SaveTokens(srv.URL, &session.Tokens{Token: "tok", Refresh: "ref"}); err != nil {
			t.Fatal(err)
		}
	}
	return &seen
}

func TestVersionAndHelp(t *testing.T) {
	isolate(t)
	run("--version").expect(t, 0, "oxahost "+Version)
	run().expect(t, 0, "Available Commands", "whoami")
	run("nope").expect(t, 1, `unknown command "nope"`)
	run("--nope").expect(t, 1, "unknown flag", "--help")
	t.Setenv("OXAHOST_PASSWORD", "hunter2")
	if r := run("login", "--help").expect(t, 0, "OXAHOST_PASSWORD"); strings.Contains(r.out, "hunter2") {
		t.Error("the help shows the password")
	}
}

func TestRequiresLogin(t *testing.T) {
	isolate(t)
	run("whoami").expect(t, 2, "Not logged in", "oxahost login")
}

func TestLoginWithCookie(t *testing.T) {
	p := fakePortal(t, false)
	run("login", "--cookie", "abc").expect(t, 1, "--user-agent is required")
	run("login", "--cookie", "nope", "--user-agent", portaltest.UA).expect(t, 2, "not logged in to the client area", "oxahost login")
	if session.DefaultStore().Cookie(p.URL) != nil {
		t.Error("a bad session was stored")
	}
	run("login", "--cookie", portaltest.Cookie, "--user-agent", portaltest.UA).expect(t, 0, "Logged in as Jane Doe <jane@example.tn>")
	if s := session.DefaultStore().Cookie(p.URL); s == nil || s.Value != portaltest.Cookie || s.UserAgent != portaltest.UA {
		t.Error("the session was not stored")
	}
	var who map[string]string
	run("--json", "login", "--cookie", portaltest.Cookie, "--user-agent", portaltest.UA).json(t, &who)
	if who["email"] != "jane@example.tn" {
		t.Errorf("got %v", who)
	}
}

func TestLoginWithBrowser(t *testing.T) {
	p := fakePortal(t, false)
	fakeBrowserLogin(t, func(ctx context.Context, o browser.Options) (*session.Cookie, error) {
		o.OnEvent(browser.Waiting)
		if o.PortalURL != p.URL || o.Browser != "/my/chrome" || o.Timeout.Seconds() != 5 {
			t.Errorf("options %+v", o)
		}
		if o.IsLoggedIn(ctx, session.NewCookie("bad", portaltest.UA)) || !o.IsLoggedIn(ctx, portaltest.Session()) {
			t.Error("IsLoggedIn is wrong")
		}
		return portaltest.Session(), nil
	})
	t.Setenv("OXAHOST_BROWSER", "/my/chrome")
	run("login", "--timeout", "5").expect(t, 0, "browser window", "Logged in as Jane Doe")

	// The session of the environment must not be stored in its place.
	t.Setenv("OXAHOST_COOKIE", "from-env")
	t.Setenv("OXAHOST_USER_AGENT", portaltest.UA)
	run("login", "--timeout", "5").expect(t, 0, "OXAHOST_COOKIE is set")
	if s := session.DefaultStore().Cookie(p.URL); s == nil || s.Value != portaltest.Cookie {
		t.Error("the captured session was not stored")
	}
}

func TestSessionFromEnvironment(t *testing.T) {
	p := fakePortal(t, false)
	t.Setenv("OXAHOST_COOKIE", portaltest.Cookie)
	run("whoami").expect(t, 2, "OXAHOST_USER_AGENT")
	t.Setenv("OXAHOST_USER_AGENT", portaltest.UA)
	run("whoami").expect(t, 0, "Jane Doe <jane@example.tn> [browser session]")
	if entries, _ := os.ReadDir(session.ConfigDir()); len(entries) != 0 {
		t.Errorf("written to disk: %v", entries)
	}
	p.LoggedOut = true
	run("whoami").expect(t, 2, "comes from OXAHOST_COOKIE")
}

func TestExpiredSessionAndLogout(t *testing.T) {
	p := fakePortal(t, true)
	run("logout").expect(t, 0, "Logged out.")
	if !p.LoggedOut || session.DefaultStore().Cookie(p.URL) != nil {
		t.Error("still logged in")
	}
	p = fakePortal(t, true)
	p.LoggedOut = true
	run("whoami").expect(t, 2, "expired", "public IP address", "oxahost login")
}

func TestNetworkProblems(t *testing.T) {
	isolate(t)
	t.Setenv("OXAHOST_COOKIE", "c")
	t.Setenv("OXAHOST_USER_AGENT", "UA")
	run("--portal-url", "http://[bad", "whoami").expect(t, 1, "invalid portal URL")
	srv := httptest.NewServer(nil)
	srv.Close()
	run("whoami", "--portal-url", srv.URL).expect(t, 1, "Network error: ")
}

func TestInterrupted(t *testing.T) {
	fakePortal(t, true)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out, stderr bytes.Buffer
	if code := Run(ctx, []string{"whoami"}, strings.NewReader(""), &out, &stderr); code != 130 {
		t.Errorf("exit code %d: %s", code, stderr.String())
	}
}

func TestAPILogin(t *testing.T) {
	seen := fakeAPI(t, false, map[string]string{
		"POST /login": `{"token": "T", "refresh": "R"}`, "GET /details": `{"client": {"id": "5", "firstname": "Me", "lastname": "X", "email": "me@example.com"}}`})
	run("login", "--api", "-u", "me@example.com", "--password", "pw").expect(t, 0, "Logged in as me@example.com")
	run("whoami").expect(t, 0, "Me X <me@example.com> (id 5) [API]")
	runInput("me@example.com\npw2\n", "login", "--api").expect(t, 0, "Email: ", "Password: ")
	if !strings.Contains(strings.Join(*seen, "\n"), `"password":"pw2"`) {
		t.Errorf("requests %v", *seen)
	}
	run("login", "--api").expect(t, 1, "Email is required")
}

func TestAPILoginWithMFA(t *testing.T) {
	seen := fakeAPI(t, false, map[string]string{
		"POST /login":         `{"mfa": {"token": "M", "methods": [{"id": "sms"}, "email_mfa"]}}`,
		"POST /mfa/challenge": `{"error": ["no challenge needed"]}`,
		"POST /mfa/verify":    `{"token": "T"}`,
		"GET /details":        `{"client": {"email": "me@example.com"}}`})
	t.Setenv("OXAHOST_USERNAME", "me@example.com")
	t.Setenv("OXAHOST_PASSWORD", "pw")
	runInput("123\n", "login", "--api").expect(t, 0, "challenge skipped: no challenge needed", "MFA code: ", "Logged in as")
	if !strings.Contains((*seen)[2], `"code":"123"`) || !strings.Contains((*seen)[2], `"method":"sms"`) {
		t.Errorf("requests %v", *seen)
	}
}

func TestToASCII(t *testing.T) {
	if got := toASCII("aé€😀\x7f"); got != `a\u00e9\u20ac\ud83d\ude00`+"\x7f" {
		t.Errorf("got %q", got)
	}
}
