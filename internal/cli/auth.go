package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/AzizJabri/oxahost-cli/internal/browser"
	"github.com/AzizJabri/oxahost-cli/internal/model"
	"github.com/AzizJabri/oxahost-cli/internal/portal"
	"github.com/AzizJabri/oxahost-cli/internal/session"
)

type loginFlags struct {
	cookie, userAgent, cookieName string
	browser                       string
	timeout                       int

	api                                    bool
	username, password, mfaMethod, mfaCode string
}

func (a *app) loginCmd() *cobra.Command {
	var f loginFlags
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Log in through a browser window (password, captcha and 2FA are entered there)",
		Long: "Log in through a browser window (password, captcha and 2FA are entered there).\n\n" +
			"The session is captured automatically; the CLI never sees or stores your password.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fromEnv(cmd, "browser", "OXAHOST_BROWSER")
			if f.api {
				fromEnv(cmd, "username", "OXAHOST_USERNAME")
				fromEnv(cmd, "password", "OXAHOST_PASSWORD")
				return a.runAPILogin(cmd.Context(), f)
			}
			return a.runLogin(cmd.Context(), f)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&f.cookie, "cookie", "", "save this client-area session cookie instead of opening a browser "+
		"(arguments end up in shell history; $OXAHOST_COOKIE works without logging in)")
	fl.StringVar(&f.userAgent, "user-agent", "", "exact User-Agent of the browser the cookie came from")
	fl.StringVar(&f.cookieName, "cookie-name", session.DefaultCookieName, "")
	fl.MarkHidden("cookie-name")
	fl.StringVar(&f.browser, "browser", "", "`path` to Chrome, Edge, Brave or Chromium (env OXAHOST_BROWSER)")
	fl.IntVar(&f.timeout, "timeout", 600, "`seconds` to wait for the browser login")
	fl.BoolVar(&f.api, "api", false, "log in to the HostBill User API with email and password instead (Oxahost currently blocks it)")
	fl.StringVarP(&f.username, "username", "u", "", "[--api] client-area email (env OXAHOST_USERNAME)")
	fl.StringVar(&f.password, "password", "", "[--api] password (env OXAHOST_PASSWORD)")
	fl.StringVar(&f.mfaMethod, "mfa-method", "", "[--api] MFA method, e.g. email_mfa")
	fl.StringVar(&f.mfaCode, "mfa-code", "", "[--api] MFA code, if you already have one")
	return cmd
}

func (a *app) runLogin(ctx context.Context, f loginFlags) error {
	p, err := a.storedPortal()
	if err != nil {
		return err
	}
	if f.cookie != "" {
		if f.userAgent == "" {
			return errors.New("--user-agent is required with --cookie: Oxahost ties the session to the browser's " +
				"exact User-Agent (run `navigator.userAgent` in its DevTools console)")
		}
		s := session.NewCookie(strings.TrimSpace(f.cookie), strings.TrimSpace(f.userAgent))
		s.Name = f.cookieName
		err = p.UseSession(ctx, s, true)
	} else {
		var s *session.Cookie
		if s, err = a.captureSession(ctx, p.BaseURL(), f); err == nil {
			err = p.UseSession(ctx, s, false)
		}
	}
	if err != nil {
		return err
	}

	if os.Getenv("OXAHOST_COOKIE") != "" {
		a.err.println(a.err.yellow("Note: OXAHOST_COOKIE is set, so commands use that session, not this one."))
	}
	who, err := p.Account(ctx)
	if err != nil {
		return err
	}
	if a.json {
		return a.printJSON(who)
	}
	msg := "Logged in."
	if name := fullName(who); name != "" {
		msg = fmt.Sprintf("Logged in as %s <%s>", name, show(who.Get("email")))
	}
	a.out.println(a.out.green(msg))
	return nil
}

func (a *app) captureSession(ctx context.Context, portalURL string, f loginFlags) (*session.Cookie, error) {
	say := a.out
	if a.json {
		say = a.err
	}
	return browserLogin(ctx, browser.Options{
		PortalURL: portalURL,
		Browser:   f.browser,
		Timeout:   time.Duration(f.timeout) * time.Second,
		IsLoggedIn: func(ctx context.Context, s *session.Cookie) bool {
			probe, err := portal.New(portalURL, s, nil)
			if err != nil {
				return false
			}
			ok, _ := probe.Verify(ctx) // on e.g. a network hiccup, keep polling
			return ok
		},
		OnEvent: func(e browser.Event) {
			switch e {
			case browser.Waiting:
				say.println("A browser window has opened. Log in to Oxahost there (password, captcha and 2FA code).\n" +
					"This command finishes and closes the window by itself once you're in.")
			case browser.HandoffFailed:
				say.println("You are logged in, but the client area did not open by itself. Please open it in that window: " + portalURL)
			}
		},
	})
}

func (a *app) runAPILogin(ctx context.Context, f loginFlags) error {
	var err error
	if f.username == "" {
		if f.username, err = a.ask("Email"); err != nil {
			return err
		}
	}
	if f.password == "" {
		if f.password, err = a.askPassword(); err != nil {
			return err
		}
	}
	c := a.api()
	err = c.Login(ctx, f.username, f.password)
	var mfa *model.MFARequiredError
	if errors.As(err, &mfa) {
		obj, _ := mfa.MFA.(model.Object)
		token, _ := obj.Get("token").(string)
		if token == "" {
			return errors.New("MFA required but no MFA token in response")
		}
		method := f.mfaMethod
		if method == "" {
			method = firstMFAMethod(obj)
		}
		if f.mfaCode == "" {
			if err := c.MFAChallenge(ctx, token, method); err != nil { // authenticator apps need no challenge
				a.err.println(fmt.Sprintf("(challenge skipped: %s)", err))
			} else {
				a.err.println(fmt.Sprintf("MFA challenge sent (%s).", method))
			}
			if f.mfaCode, err = a.ask("MFA code"); err != nil {
				return err
			}
		}
		err = c.MFAVerify(ctx, token, method, f.mfaCode)
	}
	if err != nil {
		return err
	}
	who, err := c.Account(ctx)
	if err != nil {
		return err
	}
	if a.json {
		return a.printJSON(who)
	}
	email := f.username
	if who.Has("email") {
		email = show(who.Get("email"))
	}
	a.out.println(a.out.green("Logged in as " + email))
	return nil
}

func (a *app) askPassword() (string, error) {
	f, ok := a.stdin.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return a.ask("Password")
	}
	a.err.print("Password: ")
	pw, err := term.ReadPassword(int(f.Fd()))
	a.err.println("")
	if err == nil && len(pw) == 0 {
		err = errors.New("Password is required")
	}
	return string(pw), err
}

// firstMFAMethod picks a method from the "methods" (or "available") value, which
// may be a list of names, a list of objects, or an object keyed by name.
func firstMFAMethod(mfa model.Object) string {
	methods := mfa.Get("methods")
	if methods == nil {
		methods = mfa.Get("available")
	}
	if obj, ok := methods.(model.Object); ok && len(obj) > 0 {
		return obj[0].Key
	}
	list, _ := methods.([]any)
	for _, m := range list {
		if name, ok := m.(string); ok && name != "" {
			return name
		}
		obj, _ := m.(model.Object)
		for _, key := range []string{"id", "method", "name"} {
			if name, ok := obj.Get(key).(string); ok && name != "" {
				return name
			}
		}
	}
	return "email_mfa"
}

func (a *app) logoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "End the session on the server and remove it locally",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			p, err := a.storedPortal()
			if err != nil {
				return err
			}
			if err := p.Logout(cmd.Context()); err != nil {
				return err
			}
			if err := a.api().Logout(cmd.Context()); err != nil {
				return err
			}
			a.out.println("Logged out.")
			return nil
		},
	}
}

func (a *app) whoamiCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show the logged-in account",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			acc, err := a.login()
			if err != nil {
				return err
			}
			who, err := acc.Account(cmd.Context())
			if err != nil {
				return err
			}
			if a.json {
				return a.printJSON(who)
			}
			id, via := "", "API"
			if v := who.Get("id"); v != nil {
				id = fmt.Sprintf(" (id %v)", v)
			}
			if _, ok := acc.(*portal.Client); ok {
				via = "browser session"
			}
			a.out.println(fmt.Sprintf("%s <%s>%s [%s]", fullName(who), show(who.Get("email")), id, via))
			return nil
		},
	}
}

func fullName(who model.Object) string {
	first, _ := who.Get("firstname").(string)
	last, _ := who.Get("lastname").(string)
	return strings.TrimSpace(first + " " + last)
}
