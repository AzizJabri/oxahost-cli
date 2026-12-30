package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/AzizJabri/oxahost-cli/internal/session"
)

const portal = "https://my.oxahost.tn"

// fakeBrowser is a DevTools endpoint; nothing is launched.
type fakeBrowser struct {
	cookies [][]cookie // one list per poll; the last one repeats
	url     string     // of the only tab
	handoff []string   // results of the page script, one per run
	gone    bool       // the user closed the window

	calls  []string
	args   []string
	exited chan struct{}
}

func (f *fakeBrowser) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/json/version" {
		fmt.Fprintf(w, `{"User-Agent": "UA/1", "webSocketDebuggerUrl": "ws://%s/devtools/browser/x"}`, r.Host)
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	for {
		_, data, err := ws.Read(r.Context())
		if err != nil || f.gone {
			return
		}
		var msg struct {
			ID                int
			Method, SessionID string
		}
		json.Unmarshal(data, &msg)
		f.calls = append(f.calls, msg.Method)
		var result any = struct{}{}
		switch msg.Method {
		case "Storage.getCookies":
			result = map[string]any{"cookies": f.cookies[0], "padding": strings.Repeat("x", 100_000)}
			if len(f.cookies) > 1 {
				f.cookies = f.cookies[1:]
			}
		case "Target.getTargets":
			result = map[string]any{"targetInfos": []any{map[string]any{"type": "page", "targetId": "t", "url": f.url}}}
		case "Target.attachToTarget":
			result = map[string]any{"sessionId": "s"}
		case "Runtime.evaluate":
			value := "wrong tab"
			if msg.SessionID == "s" {
				value, f.handoff = f.handoff[0], f.handoff[1:]
			}
			result = map[string]any{"result": map[string]any{"value": value}}
		}
		event, _ := json.Marshal(map[string]any{"method": "Some.event"})
		reply, _ := json.Marshal(map[string]any{"id": msg.ID, "result": result})
		ws.Write(r.Context(), websocket.MessageText, event)
		ws.Write(r.Context(), websocket.MessageText, reply)
		if msg.Method == "Browser.close" {
			close(f.exited)
			return
		}
	}
}

func (f *fakeBrowser) login(t *testing.T, timeout time.Duration, check func(string) bool) (*session.Cookie, []Event, error) {
	t.Helper()
	srv := httptest.NewServer(f)
	defer srv.Close()
	f.exited = make(chan struct{})
	if f.url == "" {
		f.url = portal + "/clientarea/"
	}
	profile := t.TempDir()
	swap(t, &pollInterval, time.Millisecond)
	swap(t, &start, func(exe string, args ...string) (*process, error) {
		f.args = args
		port := srv.URL[strings.LastIndex(srv.URL, ":")+1:]
		os.WriteFile(filepath.Join(profile, "DevToolsActivePort"), []byte(port+"\n/devtools/browser/x\n"), 0o600)
		return &process{f.exited, func() {}}, nil
	})
	var events []Event
	s, err := Login(context.Background(), Options{
		PortalURL: portal, Browser: "chrome", Profile: profile, Timeout: timeout,
		IsLoggedIn: func(_ context.Context, s *session.Cookie) bool { return check(s.Value) },
		OnEvent:    func(e Event) { events = append(events, e) },
	})
	return s, events, err
}

func swap[T any](t *testing.T, p *T, v T) {
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}

func sess(value string) cookie { return cookie{"SESSIDc499", value, "my.oxahost.tn"} }

func TestLoginCapturesSessionAndClosesWindow(t *testing.T) {
	others := []cookie{{"SESSIDc499", "other", "hostmy.oxahost.tn.evil"}, {"SESSIDc499", "other", "ahost.tn"},
		{"lang", "x", "my.oxahost.tn"}, {"SESSIDc499", "", "my.oxahost.tn"}}
	f := &fakeBrowser{cookies: [][]cookie{{}, append(others, sess("early")), append(others, sess("good"))}}
	var tried []string
	s, events, err := f.login(t, 5*time.Second, func(v string) bool {
		tried = append(tried, v)
		return v == "good"
	})
	if err != nil || s.Value != "good" || s.UserAgent != "UA/1" || s.Name != "SESSIDc499" {
		t.Fatal(s, err)
	}
	if !slices.Equal(tried, []string{"early", "good"}) {
		t.Errorf("tried %v: cookies of other sites must not be used", tried)
	}
	if f.calls[len(f.calls)-1] != "Browser.close" || f.args[len(f.args)-1] != portal+"/clientarea/" ||
		!slices.Equal(events, []Event{Waiting}) {
		t.Errorf("calls %v args %v events %v", f.calls, f.args, events)
	}
}

func TestLoginTimeout(t *testing.T) {
	f := &fakeBrowser{cookies: [][]cookie{{sess("anon")}}}
	_, _, err := f.login(t, 50*time.Millisecond, func(string) bool { return false })
	if err == nil || !strings.Contains(err.Error(), "Timed out") || f.calls[len(f.calls)-1] != "Browser.close" {
		t.Errorf("err %v", err)
	}
}

func TestWindowClosedByUser(t *testing.T) {
	f := &fakeBrowser{cookies: [][]cookie{{sess("anon")}}}
	_, _, err := f.login(t, 5*time.Second, func(string) bool {
		f.gone = true
		close(f.exited)
		return false
	})
	if !errors.Is(err, errLost) {
		t.Errorf("err %v", err)
	}
}

func TestMainSiteLoginIsHandedOver(t *testing.T) {
	f := &fakeBrowser{url: "https://www.oxahost.tn/", handoff: []string{"logged-out", "opened"},
		cookies: [][]cookie{{sess("anon")}, {sess("anon")}, {sess("good")}}}
	s, events, err := f.login(t, 5*time.Second, func(v string) bool { return v == "good" })
	if err != nil || s.Value != "good" || len(f.handoff) != 0 || !slices.Equal(events, []Event{Waiting}) {
		t.Errorf("err %v, handoff %v, events %v", err, f.handoff, events)
	}
}

func TestFailingHandoffStopsAndAsksTheUser(t *testing.T) {
	swap(t, &handoffWait, 0)
	f := &fakeBrowser{url: "https://www.oxahost.tn/", handoff: slices.Repeat([]string{"failed"}, 10),
		cookies: append(slices.Repeat([][]cookie{{sess("anon")}}, 8), []cookie{sess("good")})}
	_, events, err := f.login(t, 5*time.Second, func(v string) bool { return v == "good" })
	if err != nil || len(f.handoff) != 7 || !slices.Equal(events, []Event{Waiting, HandoffFailed}) {
		t.Errorf("err %v, handoff %v, events %v", err, f.handoff, events)
	}
}

func TestBrowserProblems(t *testing.T) {
	profile := t.TempDir()
	o := Options{PortalURL: portal, Profile: profile, Browser: filepath.Join(profile, "nope")}
	swap(t, &start, start)
	if _, err := Login(context.Background(), o); err == nil || !strings.Contains(err.Error(), "Could not start") {
		t.Errorf("missing browser: %v", err)
	}
	exited := make(chan struct{})
	close(exited)
	start = func(string, ...string) (*process, error) { return &process{exited, func() {}}, nil }
	if _, err := Login(context.Background(), o); err == nil || !strings.Contains(err.Error(), "exited immediately") {
		t.Errorf("browser that exits: %v", err)
	}
	killed := make(chan struct{})
	start = func(string, ...string) (*process, error) {
		return &process{killed, func() { close(killed) }}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Login(ctx, o); !errors.Is(err, context.Canceled) {
		t.Errorf("Ctrl+C: %v", err)
	}
}

func TestIsMainSite(t *testing.T) {
	for _, u := range []string{"https://www.oxahost.tn/", "https://oxahost.tn/connexion"} {
		if !isMainSite(u, "my.oxahost.tn") {
			t.Errorf("%s should match", u)
		}
	}
	for _, u := range []string{"http://www.oxahost.tn/", "https://my.oxahost.tn/", "https://evil-oxahost.tn/", "https://www.oxahost.tn.evil/"} {
		if isMainSite(u, "my.oxahost.tn") {
			t.Errorf("%s should not match", u)
		}
	}
	if isMainSite("https://www.tn/", "oxahost.tn") {
		t.Error("a top-level domain is not a main site")
	}
}
