// Package browser logs in through a real browser window and captures the
// client-area session.
//
// Oxahost has no OAuth or device flow, and its login form is protected by
// reCAPTCHA, so the CLI cannot log in by itself. Instead it:
//
//  1. starts Chrome/Edge/Brave/Chromium with a dedicated profile
//     (~/.config/oxahost/browser-profile) and the DevTools protocol enabled,
//  2. lets the user log in as usual (password, captcha, 2FA code),
//  3. once they are logged in on the main site (www.oxahost.tn), opens the
//     client area from there. The main site has a login of its own and stays on
//     its home page afterwards, so this does what its dashboard button does,
//  4. watches that window's cookies until the my.oxahost.tn session is logged
//     in, then returns the cookie together with the browser's User-Agent and
//     closes the window.
//
// Only the dedicated profile is touched, never the everyday browser profile.
package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/AzizJabri/oxahost-cli/internal/session"
)

// Event is a step of the login the user should know about.
type Event int

const (
	// Waiting: the window is open.
	Waiting Event = iota
	// HandoffFailed: logged in, but the user has to open the client area in the window.
	HandoffFailed
)

// Options configures Login.
type Options struct {
	PortalURL string
	Browser   string        // path; empty: Find()
	Profile   string        // directory; empty: the default one
	Timeout   time.Duration // for the user to log in
	// IsLoggedIn tells whether a captured session works.
	IsLoggedIn func(context.Context, *session.Cookie) bool
	OnEvent    func(Event)
}

var (
	pollInterval = 2 * time.Second
	handoffWait  = 10 * time.Second // for the client area to load before trying again
	startTimeout = 30 * time.Second
	start        = startProcess
)

const (
	handoffTries = 3
	callTimeout  = 10 * time.Second
)

// Login opens a browser window, waits for the user to log in and returns the session.
func Login(ctx context.Context, o Options) (*session.Cookie, error) {
	exe := o.Browser
	if exe == "" {
		exe = Find()
	}
	if exe == "" {
		return nil, errors.New("No Chrome, Edge, Brave or Chromium found. Install one, set OXAHOST_BROWSER, " +
			"or use `oxahost login --cookie ... --user-agent ...`")
	}
	portal, err := url.Parse(o.PortalURL)
	if err != nil {
		return nil, err
	}
	profile := o.Profile
	if profile == "" {
		profile = filepath.Join(session.ConfigDir(), "browser-profile")
	}
	if err := os.MkdirAll(profile, 0o700); err != nil {
		return nil, fmt.Errorf("Could not create the browser profile: %w", err)
	}
	portFile := filepath.Join(profile, "DevToolsActivePort")
	os.Remove(portFile)

	proc, err := start(exe, "--remote-debugging-port=0", "--user-data-dir="+profile, "--no-first-run",
		"--no-default-browser-check", "--new-window", strings.TrimRight(o.PortalURL, "/")+"/clientarea/")
	if err != nil {
		return nil, fmt.Errorf("Could not start the browser (%s): %w", exe, err)
	}
	defer proc.stop()

	port, path, err := waitForDevTools(ctx, portFile, proc)
	if err != nil {
		return nil, err
	}
	userAgent, wsURL, err := browserVersion(ctx, port)
	if err != nil {
		return nil, err
	}
	if wsURL == "" {
		wsURL = "ws://127.0.0.1:" + port + path
	}
	cdp, err := dial(ctx, wsURL)
	if err != nil {
		return nil, err
	}
	defer func() {
		cdp.call("", "Browser.close", nil, nil) // fails if the window is already gone
		cdp.close()
	}()
	o.OnEvent(Waiting)
	return waitForLogin(ctx, o, cdp, portal.Hostname(), userAgent)
}

func waitForLogin(ctx context.Context, o Options, cdp *devTools, host, userAgent string) (*session.Cookie, error) {
	deadline := time.Now().Add(o.Timeout)
	tries, nextTry := 0, time.Time{}
	for time.Now().Before(deadline) {
		var jar struct{ Cookies []cookie }
		if err := cdp.call("", "Storage.getCookies", nil, &jar); err != nil {
			return nil, err
		}
		for _, ck := range jar.Cookies {
			if !ck.isSessionOf(host) {
				continue
			}
			s := session.NewCookie(ck.Value, userAgent)
			s.Name = ck.Name
			if o.IsLoggedIn(ctx, s) {
				return s, nil
			}
		}
		if !time.Now().Before(nextTry) {
			switch {
			case tries < handoffTries:
				tried, err := openClientArea(cdp, host)
				if err != nil {
					return nil, err
				}
				if tried {
					tries++
					nextTry = time.Now().Add(handoffWait)
				}
			case tries == handoffTries:
				tries++
				o.OnEvent(HandoffFailed)
			}
		}
		if err := sleep(ctx, pollInterval); err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("Timed out after %s waiting for the login to finish", o.Timeout)
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

type cookie struct{ Name, Value, Domain string }

func (c cookie) isSessionOf(host string) bool {
	domain := strings.ToLower(strings.TrimLeft(c.Domain, "."))
	return strings.HasPrefix(c.Name, "SESSID") && c.Value != "" && domain != "" &&
		(host == domain || strings.HasSuffix(host, "."+domain))
}

// ----------------------------------------------------- main site handoff

// openClientAreaJS runs inside the main site's page, with the user's own login
// there: the same two requests as its "dashboard" button, which yield a one-time
// client-area URL. Only a status word is returned, so neither the URL nor any
// token leaves the browser.
const openClientAreaJS = `(async host => {
  const get = async (url, opts) => {
    const r = await fetch(url, {credentials: "include", signal: AbortSignal.timeout(4000), ...opts});
    return r.ok ? await r.json() : null;
  };
  let s = null;
  try { s = await get("/api/auth/session"); } catch {}
  if (!s || !s.authenticated || !s.user) return "logged-out";
  try {
    const headers = {"Content-Type": "application/json"};
    if (/^\d{1,10}$/.test(s.user.brand_id)) headers["X-Target-Brand-Id"] = String(s.user.brand_id);
    const r = await get("/api/auth/autologin",
                        {method: "POST", headers, body: JSON.stringify({_csrf: s.csrf_token})});
    const url = new URL(r.url);
    if (url.protocol !== "https:" || url.hostname !== host) return "failed";
    location.assign(url.href);
    return "opened";
  } catch { return "failed"; }
})(%s)`

// isMainSite matches https://www.oxahost.tn/... (or without www) for my.oxahost.tn.
func isMainSite(page, host string) bool {
	u, err := url.Parse(page)
	_, parent, _ := strings.Cut(host, ".")
	return err == nil && u.Scheme == "https" && strings.Contains(parent, ".") &&
		(u.Hostname() == parent || u.Hostname() == "www."+parent)
}

// openClientArea sends a tab that shows the main site, logged in, to the client
// area. It reports whether there was such a tab.
func openClientArea(cdp *devTools, host string) (bool, error) {
	var targets struct {
		TargetInfos []struct{ Type, URL, TargetID string }
	}
	if err := cdp.call("", "Target.getTargets", nil, &targets); err != nil {
		return false, err
	}
	quoted, _ := json.Marshal(host)
	for _, t := range targets.TargetInfos {
		if t.Type != "page" || !isMainSite(t.URL, host) {
			continue
		}
		var tab struct{ SessionID string }
		var res struct{ Result struct{ Value string } }
		// On errors the tab navigated or was closed meanwhile; the next poll looks again.
		if cdp.call("", "Target.attachToTarget", params{"targetId": t.TargetID, "flatten": true}, &tab) != nil {
			continue
		}
		err := cdp.call(tab.SessionID, "Runtime.evaluate", params{
			"expression": fmt.Sprintf(openClientAreaJS, quoted), "awaitPromise": true, "returnByValue": true}, &res)
		cdp.call("", "Target.detachFromTarget", params{"sessionId": tab.SessionID}, nil)
		if err == nil && (res.Result.Value == "opened" || res.Result.Value == "failed") {
			return true, nil
		}
	}
	return false, nil
}

// --------------------------------------------------------------- process

type process struct {
	exited <-chan struct{}
	kill   func()
}

func startProcess(exe string, args ...string) (*process, error) {
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return nil, errors.New("this machine has no display; Oxahost logins need a browser window")
	}
	cmd := exec.Command(exe, args...)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan struct{})
	go func() {
		cmd.Wait()
		close(exited)
	}()
	return &process{exited, func() { cmd.Process.Kill() }}, nil
}

func (p *process) running() bool {
	select {
	case <-p.exited:
		return false
	default:
		return true
	}
}

// stop gives a closing browser a moment to save its profile.
func (p *process) stop() {
	select {
	case <-p.exited:
	case <-time.After(5 * time.Second):
		p.kill()
	}
}

var rePort = regexp.MustCompile(`^(\d+)\r?\n(/\S+)`)

// waitForDevTools waits for Chrome to write its DevTools port and path to a file.
func waitForDevTools(ctx context.Context, portFile string, proc *process) (port, path string, err error) {
	for deadline := time.Now().Add(startTimeout); time.Now().Before(deadline); {
		running := proc.running() // checked first: the file may be written just before the exit
		data, _ := os.ReadFile(portFile)
		if m := rePort.FindSubmatch(data); m != nil {
			return string(m[1]), string(m[2]), nil
		}
		if !running {
			return "", "", errors.New("The browser exited immediately. If an Oxahost login window is already open, " +
				"close it and try again")
		}
		if err := sleep(ctx, 100*time.Millisecond); err != nil {
			proc.kill()
			return "", "", err
		}
	}
	proc.kill()
	return "", "", errors.New("The browser did not start its DevTools endpoint in time")
}

func browserVersion(ctx context.Context, port string) (userAgent, wsURL string, err error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+port+"/json/version", nil)
	if err != nil {
		return "", "", err
	}
	// A transport without a proxy: this request must stay on this computer.
	resp, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
	if err != nil {
		return "", "", fmt.Errorf("Could not talk to the browser: %w", err)
	}
	defer resp.Body.Close()
	var v struct {
		UserAgent string `json:"User-Agent"`
		URL       string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return "", "", fmt.Errorf("Could not talk to the browser: %w", err)
	}
	if v.UserAgent == "" || strings.Contains(v.UserAgent, "Headless") {
		return "", "", errors.New("Could not read the browser's User-Agent")
	}
	return v.UserAgent, v.URL, nil
}
