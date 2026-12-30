// Package model holds the types shared by both back ends (the client area and
// the HostBill User API).
package model

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Domain is a registered domain.
type Domain struct {
	ID          int      `json:"id"`
	Name        string   `json:"name"`
	Status      *string  `json:"status"`
	Expires     *string  `json:"expires"`
	AutoRenew   *bool    `json:"autorenew"`
	Nameservers []string `json:"nameservers"`

	// Details is everything known about the domain, for `domains info`.
	Details Object `json:"-"`
}

// Zone is a DNS zone inside a hosting or DNS service.
type Zone struct {
	ZoneID    int    `json:"zone_id"`
	ServiceID int    `json:"service_id"`
	Name      string `json:"name"`

	// ServicePath is the client-area page of the service holding the zone.
	ServicePath string `json:"-"`
}

// Record is a DNS record. Name is relative to the zone; the apex is "@".
type Record struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Type     string  `json:"type"`
	Content  any     `json:"content"` // a string; the User API may also send a list
	TTL      *int    `json:"ttl"`
	Priority *int    `json:"priority"`
	Comment  *string `json:"comment"`

	// Client-area links for this row. DeletePath is empty for SOA records.
	EditPath   string `json:"-"`
	DeletePath string `json:"-"`
}

// ContentString is the content as one line of text.
func (r Record) ContentString() string {
	switch v := r.Content.(type) {
	case nil:
		return ""
	case string:
		return v
	case []any:
		parts := make([]string, len(v))
		for i, p := range v {
			parts[i] = fmt.Sprint(p)
		}
		return strings.Join(parts, " ")
	default:
		return fmt.Sprint(v)
	}
}

// Fields are the parts of a record a caller wants to set; nil means "not given".
type Fields struct {
	Name, Type, Content, Comment *string
	TTL, Priority                *int
}

// Ptr returns a pointer to v.
func Ptr[T any](v T) *T { return &v }

// Deref returns *p, or the zero value when p is nil.
func Deref[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

// NormalizeDomain lower-cases a domain name and drops the trailing dot.
func NormalizeDomain(name string) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(name)), ".")
}

// Object is a JSON object that keeps its key order, so API answers are
// printed the way the server sent them.
type Object []Member

// Member is one key of an Object.
type Member struct {
	Key   string
	Value any
}

// Get returns the value of key, or nil.
func (o Object) Get(key string) any {
	for _, m := range o {
		if m.Key == key {
			return m.Value
		}
	}
	return nil
}

// Has reports whether key is present, even if null.
func (o Object) Has(key string) bool {
	for _, m := range o {
		if m.Key == key {
			return true
		}
	}
	return false
}

// MarshalJSON writes the members in order.
func (o Object) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	b.WriteByte('{')
	for i, m := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		if err := enc.Encode(m.Key); err != nil {
			return nil, err
		}
		b.WriteByte(':')
		if err := enc.Encode(m.Value); err != nil {
			return nil, err
		}
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

// DecodeJSON decodes a document into Object, []any, string, json.Number, bool or nil.
func DecodeJSON(data []byte) (any, error) {
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.UseNumber()
	v, err := decodeValue(dec)
	if err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("unexpected data after the JSON value")
	}
	return v, nil
}

func decodeValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch tok {
	case json.Delim('{'):
		obj := Object{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return nil, err
			}
			v, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			obj = append(obj, Member{key.(string), v})
		}
		_, err := dec.Token()
		return obj, err
	case json.Delim('['):
		list := []any{}
		for dec.More() {
			v, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		_, err := dec.Token()
		return list, err
	}
	return tok, nil
}
