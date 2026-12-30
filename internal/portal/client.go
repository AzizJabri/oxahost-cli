// Package portal drives the Oxahost web client area (https://my.oxahost.tn).
//
// Oxahost blocks the HostBill User API (/api answers 403 for everyone), so this
// client uses the same pages a browser does, with a session cookie that package
// browser captures after the user logged in by hand.
//
// These sessions are bound to the exact User-Agent of the browser that created
// them and to the public IP address of the login, and they cannot be renewed:
// once logged out, every call fails with model.ErrSessionExpired.
//
// Behaviour of the panel this code relies on (observed on the live site):
//
//   - Record ids are positions in the zone: deleting a record renumbers the ones
//     after it. An id is only meaningful until the zone changes. Editing a record
//     keeps its position.
//   - The panel only accepts the TTLs in its dropdown (600, 3600, 43200, 86400,
//     172800); anything else is stored as 600.
//   - The apex is written as an empty name ("@" is silently ignored).
//   - A successful save answers with a redirect; failures re-render the form with
//     a "text-danger" message.
package portal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/AzizJabri/oxahost-cli/internal/model"
	"github.com/AzizJabri/oxahost-cli/internal/session"
)

// DefaultURL is the Oxahost client area.
const DefaultURL = "https://my.oxahost.tn"

const (
	dashboardPath = "?cmd=clientarea"
	domainsPath   = "?cmd=clientarea&action=domains"
	detailsPath   = "?cmd=clientarea&action=details"

	requestTimeout = 60 * time.Second
	maxPageSize    = 32 << 20
)

// Client is a cookie-authenticated client-area client.
type Client struct {
	baseURL string
	base    *url.URL
	store   *session.Store // nil: nothing is written to disk
	session *session.Cookie
	http    *http.Client
	zones   []model.Zone
}

// New returns a client for the portal at baseURL. Without a session, the one in
// the store is used; both may be nil.
func New(baseURL string, sess *session.Cookie, store *session.Store) (*Client, error) {
	baseURL = strings.TrimRight(baseURL, "/")
	base, err := url.Parse(baseURL + "/")
	if err != nil || base.Host == "" || (base.Scheme != "http" && base.Scheme != "https") {
		return nil, model.Errorf(model.ErrNetwork, "invalid portal URL %q", baseURL)
	}
	c := &Client{baseURL: baseURL, base: base, store: store, http: &http.Client{Timeout: requestTimeout}}
	if sess == nil && store != nil {
		sess = store.Cookie(baseURL)
	}
	c.setSession(sess)
	return c, nil
}

// BaseURL is the portal's address, without a trailing slash.
func (c *Client) BaseURL() string { return c.baseURL }

// Session is the current session, or nil.
func (c *Client) Session() *session.Cookie { return c.session }

// setSession puts the cookie in a cookie jar, which survives redirects, follows
// changes made by the server and never sends the cookie to another host.
func (c *Client) setSession(s *session.Cookie) {
	c.session = s
	c.zones = nil // may belong to another account
	jar, _ := cookiejar.New(nil)
	if s != nil {
		jar.SetCookies(c.base, []*http.Cookie{{Name: s.Name, Value: s.Value, Path: "/", Secure: c.base.Scheme == "https"}})
	}
	c.http.Jar = jar
}

// keepRotatedCookie stores the new cookie if a logged-in answer replaced it.
func (c *Client) keepRotatedCookie() error {
	for _, ck := range c.http.Jar.Cookies(c.base) {
		if ck.Name != c.session.Name || ck.Value == "" || ck.Value == c.session.Value {
			continue
		}
		s, zones := *c.session, c.zones
		s.Value = ck.Value
		c.setSession(&s)
		c.zones = zones
		if c.store != nil {
			return c.store.SaveCookie(c.baseURL, &s)
		}
		return nil
	}
	return nil
}

// UseSession adopts a session and stores it, after checking it if verify is set.
func (c *Client) UseSession(ctx context.Context, s *session.Cookie, verify bool) error {
	c.setSession(s)
	if verify {
		ok, err := c.Verify(ctx)
		if err != nil {
			return err
		}
		if !ok {
			c.setSession(nil)
			return model.Errorf(model.ErrSessionExpired, "That session is not logged in to the client area "+
				"(wrong cookie, expired, or a different User-Agent or public IP address)")
		}
	}
	if c.store != nil {
		return c.store.SaveCookie(c.baseURL, c.session)
	}
	return nil
}

// Verify reports whether the current session is logged in.
func (c *Client) Verify(ctx context.Context) (bool, error) {
	if c.session == nil {
		return false, nil
	}
	_, err := c.page(ctx, dashboardPath)
	if errors.Is(err, model.ErrSessionExpired) {
		return false, nil
	}
	return err == nil, err
}

// Account returns the name and email of the logged-in client.
func (c *Client) Account(ctx context.Context) (model.Object, error) {
	page, err := c.page(ctx, detailsPath)
	if err != nil {
		return nil, err
	}
	return parseAccount(page), nil
}

// Logout ends the session on the server (best effort) and forgets it locally.
func (c *Client) Logout(ctx context.Context) error {
	if c.session != nil {
		if page, err := c.page(ctx, dashboardPath); err == nil {
			if path := parseLogoutPath(page); path != "" {
				c.fetch(ctx, http.MethodGet, path, nil)
			}
		}
	}
	c.setSession(nil)
	if c.store != nil {
		return c.store.ClearCookie(c.baseURL)
	}
	return nil
}

// ---------------------------------------------------------------- requests

var reToken = regexp.MustCompile(`security_token=\w+`)

// fetch makes one request. GETs follow redirects; for POSTs the redirect that
// confirms a save is reported instead (see post).
func (c *Client) fetch(ctx context.Context, method, path string, form url.Values) (page string, redirected bool, err error) {
	if c.session == nil {
		return "", false, model.Errorf(model.ErrSessionExpired, "Not logged in")
	}
	target := strings.TrimLeft(path, "/")
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		target = c.baseURL + "/" + target
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.ReplaceAll(target, " ", "%20"), strings.NewReader(form.Encode()))
	if err != nil {
		return "", false, model.Errorf(model.ErrNetwork, "invalid URL")
	}
	req.Header.Set("User-Agent", c.session.UserAgent)
	req.Header.Set("Accept", "*/*")
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}

	client := *c.http
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if method == http.MethodPost {
			return http.ErrUseLastResponse
		}
		if len(via) >= 20 {
			return errors.New("too many redirects")
		}
		next.Header.Del("Referer") // may hold a security token
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", false, NetworkError(ctx, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPageSize))
	if err != nil {
		return "", false, NetworkError(ctx, err)
	}
	if resp.StatusCode >= 400 {
		return "", false, model.Errorf(model.ErrAPI, "HTTP %d for %s", resp.StatusCode,
			reToken.ReplaceAllString(path, "security_token=***"))
	}
	return string(body), resp.StatusCode >= 300 && resp.Header.Get("Location") != "", nil
}

// NetworkError describes a failed request without its URL, which may hold a
// security token. Cancellation is passed through.
func NetworkError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		if ue.Timeout() {
			return model.Errorf(model.ErrNetwork, "the server did not answer in time")
		}
		err = ue.Err
	}
	return model.Errorf(model.ErrNetwork, "%v", err)
}

// page GETs an authenticated page.
func (c *Client) page(ctx context.Context, path string) (string, error) {
	page, _, err := c.fetch(ctx, http.MethodGet, path, nil)
	if err != nil {
		return "", err
	}
	if !isLoggedIn(page) {
		return "", model.Errorf(model.ErrSessionExpired, "The client-area session has expired, "+
			"or your public IP address changed since you logged in")
	}
	return page, c.keepRotatedCookie()
}

// post sends a form and returns the answer's HTML, or "" after a redirect.
//
// A successful save redirects. Callers re-read the affected page to confirm the
// change (which also detects an expired session), so the redirect is not
// followed. Failures re-render the form with an error message.
func (c *Client) post(ctx context.Context, path string, form url.Values) (string, error) {
	page, redirected, err := c.fetch(ctx, http.MethodPost, path, form)
	if redirected {
		page = ""
	}
	return page, err
}

// ----------------------------------------------------------------- domains

// Domains lists the domains on the account.
func (c *Client) Domains(ctx context.Context) ([]model.Domain, error) {
	page, err := c.page(ctx, domainsPath)
	if err != nil {
		return nil, err
	}
	return parseDomains(page), nil
}

// Domain returns the domain with this name or id, with its nameservers.
func (c *Client) Domain(ctx context.Context, ref string) (model.Domain, error) {
	domains, err := c.Domains(ctx)
	if err != nil {
		return model.Domain{}, err
	}
	key := model.NormalizeDomain(ref)
	i := slices.IndexFunc(domains, func(d model.Domain) bool { return d.Name == key || strconv.Itoa(d.ID) == key })
	if i < 0 {
		return model.Domain{}, model.Errorf(model.ErrNotFound, "Domain '%s' not found on this account", ref)
	}
	d := domains[i]
	page, err := c.page(ctx, fmt.Sprintf("clientarea/domains/%d/%s/", d.ID, d.Name))
	if err != nil {
		return model.Domain{}, err
	}
	d.Nameservers = parseNameservers(page)
	d.Details = append(d.Details, model.Member{Key: "nameservers", Value: d.Nameservers})
	return d, nil
}

// ------------------------------------------------------------------- zones

// Zones lists every zone in every DNS service on the account.
func (c *Client) Zones(ctx context.Context) ([]model.Zone, error) {
	if c.zones != nil {
		return c.zones, nil
	}
	dashboard, err := c.page(ctx, dashboardPath)
	if err != nil {
		return nil, err
	}
	// DNS services first; other services (e.g. hosting) only if those have no zone.
	categories := parseServiceCategories(dashboard)
	isDNS := func(slug string) bool { return strings.Contains(slug, "dns") }
	slices.SortStableFunc(categories, func(a, b string) int {
		switch {
		case isDNS(a) == isDNS(b):
			return 0
		case isDNS(a):
			return -1
		}
		return 1
	})
	zones := []model.Zone{}
	for _, slug := range categories {
		if len(zones) > 0 && !isDNS(slug) {
			break
		}
		listing, err := c.page(ctx, "clientarea/services/"+slug+"/")
		if err != nil {
			return nil, err
		}
		for _, svc := range parseServiceLinks(listing) {
			if svc.slug != slug {
				continue
			}
			path := fmt.Sprintf("clientarea/services/%s/%d/", slug, svc.id)
			page, err := c.page(ctx, path)
			if err != nil {
				return nil, err
			}
			zones = append(zones, parseZones(page, svc.id, path)...)
		}
	}
	c.zones = zones
	return zones, nil
}

func (c *Client) findZone(ctx context.Context, name string) (model.Zone, error) {
	name = model.NormalizeDomain(name)
	zones, err := c.Zones(ctx)
	if err != nil {
		return model.Zone{}, err
	}
	for _, z := range zones {
		if z.Name == name {
			return z, nil
		}
	}
	return model.Zone{}, model.Errorf(model.ErrNotFound, "No DNS zone named '%s' (see `oxahost dns zones`)", name)
}

func (c *Client) zoneRecords(ctx context.Context, z model.Zone) ([]model.Record, error) {
	page, err := c.page(ctx, fmt.Sprintf("%s&act=dns_manage&domain_id=%d", z.ServicePath, z.ZoneID))
	if err != nil {
		return nil, err
	}
	return parseRecords(page, z.Name), nil
}
