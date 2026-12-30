package model

import (
	"context"
	"errors"
	"fmt"
	"net/url"
)

// Error kinds. Test for them with errors.Is.
var (
	// ErrAuth: not logged in, or the login failed.
	ErrAuth = errors.New("authentication error")
	// ErrSessionExpired: the client-area session is no longer logged in.
	ErrSessionExpired = fmt.Errorf("session expired: %w", ErrAuth)
	// ErrNotFound: no such domain, zone or record.
	ErrNotFound = errors.New("not found")
	// ErrNotSupported: not available with this kind of session.
	ErrNotSupported = errors.New("not supported")
	// ErrAPI: the server refused the request or answered something unexpected.
	ErrAPI = errors.New("server error")
	// ErrNetwork: no usable answer from the server.
	ErrNetwork = errors.New("network error")
)

type kindError struct {
	kind error
	msg  string
}

func (e *kindError) Error() string { return e.msg }
func (e *kindError) Unwrap() error { return e.kind }

// Errorf returns an error of the given kind whose text is only the message.
func Errorf(kind error, format string, args ...any) error {
	return &kindError{kind, fmt.Sprintf(format, args...)}
}

// MFARequiredError is returned by a User API login that needs a second factor.
type MFARequiredError struct {
	MFA any // the "mfa" value of the login answer
}

func (e *MFARequiredError) Error() string { return "Multi-factor authentication required" }

// NetworkError describes a failed request without its URL, which may hold a
// security token. Cancellation is passed through.
func NetworkError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		if ue.Timeout() {
			return Errorf(ErrNetwork, "the server did not answer in time")
		}
		err = ue.Err
	}
	return Errorf(ErrNetwork, "%v", err)
}
