// Package hostbill is a client for the HostBill User API (https://HOST/api).
//
// Oxahost currently blocks this API; the package is kept for the day they
// enable it and for other HostBill-based providers. Authentication is a JWT
// obtained from POST /login with the client-area email and password, refreshed
// with POST /token. Accounts with MFA get an "mfa" object back from /login and
// must complete /mfa/challenge and /mfa/verify.
//
// Ordering, renewing and transferring domains cost money and are deliberately
// not wrapped.
package hostbill

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/AzizJabri/oxahost-cli/internal/model"
	"github.com/AzizJabri/oxahost-cli/internal/session"
)

// DefaultURL is the (blocked) User API of Oxahost.
const DefaultURL = "https://my.oxahost.tn/api"

// expiryMargin is how long before its expiry an access token is refreshed.
const expiryMargin = 60 * time.Second

// Client is a User API client.
type Client struct {
	baseURL   string
	store     *session.Store
	tokens    *session.Tokens
	userAgent string
	http      *http.Client
}

// New returns a client using the tokens in the store, if any.
func New(baseURL, version string, store *session.Store) *Client {
	c := &Client{
		baseURL:   strings.TrimRight(baseURL, "/"),
		store:     store,
		userAgent: "oxahost-cli/" + version,
		http: &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}
	c.tokens = store.Tokens(c.baseURL)
	return c
}

// LoggedIn reports whether there is a stored session.
func (c *Client) LoggedIn() bool { return c.tokens != nil }

// Login signs in. It fails with *model.MFARequiredError if the account uses MFA.
func (c *Client) Login(ctx context.Context, username, password string) error {
	c.tokens = nil // never mix a new login with an old account's tokens
	data, err := c.send(ctx, http.MethodPost, "/login", map[string]string{"username": username, "password": password}, "")
	if err != nil {
		return err
	}
	if mfa := object(data).Get("mfa"); truthy(mfa) {
		return &model.MFARequiredError{MFA: mfa}
	}
	return c.setTokens(data)
}

// MFAChallenge asks the server to send a code, e.g. for the method "email_mfa".
func (c *Client) MFAChallenge(ctx context.Context, mfaToken, method string) error {
	_, err := c.send(ctx, http.MethodPost, "/mfa/challenge", map[string]string{"method": method}, mfaToken)
	return err
}

// MFAVerify exchanges an MFA code for tokens.
func (c *Client) MFAVerify(ctx context.Context, mfaToken, method, code string) error {
	data, err := c.send(ctx, http.MethodPost, "/mfa/verify",
		map[string]any{"method": method, "payload": map[string]string{"code": code}}, mfaToken)
	if err != nil {
		return err
	}
	return c.setTokens(data)
}

// Logout revokes the tokens (best effort) and forgets them locally.
func (c *Client) Logout(ctx context.Context) error {
	if c.tokens != nil {
		if c.tokens.Refresh != "" {
			c.send(ctx, http.MethodPost, "/revoke", map[string]string{"refresh_token": c.tokens.Refresh}, c.tokens.Token)
		} else {
			c.send(ctx, http.MethodPost, "/logout", nil, c.tokens.Token)
		}
	}
	c.tokens = nil
	return c.store.ClearTokens(c.baseURL)
}

// Account returns the account's registration details.
func (c *Client) Account(ctx context.Context) (model.Object, error) {
	data, err := c.get(ctx, "/details")
	return object(object(data).Get("client")), err
}

func (c *Client) setTokens(data any) error {
	obj := object(data)
	t := &session.Tokens{Token: text(obj.Get("token")), Refresh: text(obj.Get("refresh")),
		ExpiresAt: int64(model.Deref(integer(obj.Get("expires_at")))),
	}
	if t.Token == "" {
		return model.Errorf(model.ErrAuth, "No token in the server's answer")
	}
	t.RefreshExpiresAt = int64(model.Deref(integer(obj.Get("refresh_expires_at"))))
	if t.Refresh == "" && c.tokens != nil { // the old refresh token stays in use
		t.Refresh, t.RefreshExpiresAt = c.tokens.Refresh, c.tokens.RefreshExpiresAt
	}
	c.tokens = t
	return c.store.SaveTokens(c.baseURL, t)
}

func (c *Client) refresh(ctx context.Context) error {
	if c.tokens.Refresh == "" {
		return model.Errorf(model.ErrAuth, "No refresh token; please log in again")
	}
	data, err := c.send(ctx, http.MethodPost, "/token", map[string]string{"refresh_token": c.tokens.Refresh}, "")
	if errors.Is(err, model.ErrAPI) {
		return model.Errorf(model.ErrAuth, "Token refresh failed: %v", err)
	}
	if err != nil {
		return err
	}
	return c.setTokens(data)
}

// ---------------------------------------------------------------- requests

func (c *Client) get(ctx context.Context, path string) (any, error) {
	return c.request(ctx, http.MethodGet, path, nil)
}

// request makes an authenticated request, refreshing the token once if needed.
func (c *Client) request(ctx context.Context, method, path string, body any) (any, error) {
	if c.tokens == nil {
		return nil, model.Errorf(model.ErrAuth, "Not logged in")
	}
	if t := c.tokens; t.ExpiresAt != 0 && t.Refresh != "" && time.Until(time.Unix(t.ExpiresAt, 0)) < expiryMargin {
		if err := c.refresh(ctx); err != nil {
			return nil, err
		}
	}
	data, err := c.send(ctx, method, path, body, c.tokens.Token)
	if !errors.Is(err, model.ErrAuth) || c.tokens.Refresh == "" {
		return data, err
	}
	if err := c.refresh(ctx); err != nil {
		return nil, err
	}
	return c.send(ctx, method, path, body, c.tokens.Token)
}

func (c *Client) send(ctx context.Context, method, path string, body any, token string) (any, error) {
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		payload = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, payload)
	if err != nil {
		return nil, model.Errorf(model.ErrNetwork, "invalid API URL %q", c.baseURL)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, model.NetworkError(ctx, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, model.NetworkError(ctx, err)
	}
	return parse(resp.StatusCode, raw)
}

func parse(status int, raw []byte) (any, error) {
	data, jsonErr := model.DecodeJSON(raw)
	msg := errorMessage(data)
	switch {
	case status == http.StatusUnauthorized:
		if msg == "" {
			msg = "Unauthorized"
		}
		return nil, model.Errorf(model.ErrAuth, "%s", msg)
	case status >= 400:
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", status)
		}
		return nil, model.Errorf(model.ErrAPI, "%s", msg)
	case truthy(object(data).Get("error")): // HostBill often answers 200 with {"error": ["..."]}
		return nil, model.Errorf(model.ErrAPI, "%s", msg)
	case len(raw) == 0:
		return model.Object{}, nil
	case jsonErr != nil || data == nil:
		return nil, model.Errorf(model.ErrAPI, "Response was not JSON")
	}
	return data, nil
}

func errorMessage(data any) string {
	obj := object(data)
	err := obj.Get("error")
	if !truthy(err) {
		err = obj.Get("message")
	}
	if list, ok := err.([]any); ok {
		parts := make([]string, len(list))
		for i, e := range list {
			parts[i] = text(e)
		}
		return strings.Join(parts, "; ")
	}
	return text(err)
}

// ------------------------------------------------------------ loose values

// HostBill is loose with types ("47" or 47, "1" or true), so values are converted.

func object(v any) model.Object {
	obj, _ := v.(model.Object)
	return obj
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}

func text(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func textPtr(v any) *string {
	if v == nil {
		return nil
	}
	return model.Ptr(text(v))
}

func integer(v any) *int {
	n, err := json.Number(strings.TrimSpace(text(v))).Int64()
	if err != nil {
		return nil
	}
	return model.Ptr(int(n))
}

func truthy(v any) bool {
	switch v := v.(type) {
	case nil:
		return false
	case bool:
		return v
	case []any:
		return len(v) > 0
	case model.Object:
		return len(v) > 0
	}
	return text(v) != "" && text(v) != "0"
}

func escape(id string) string { return url.PathEscape(id) }
