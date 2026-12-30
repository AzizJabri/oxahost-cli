package hostbill

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/AzizJabri/oxahost-cli/internal/model"
)

// Records manages the records of a domain in one of HostBill's two DNS back ends:
//
//   - "zone": the DNS-hosting module (/service/{sid}/dns/{zid}/records). Records
//     have real ids, TTLs and comments.
//   - "domain": the registrar's DNS management (/domain/{id}/dns). Records are
//     addressed by index, have no TTL, and only some types are supported.
type Records struct {
	c        *Client
	domain   string
	zone     *model.Zone // nil: the "domain" back end
	domainID int
}

// Zones lists every zone in the DNS-hosting module.
func (c *Client) Zones(ctx context.Context) ([]model.Zone, error) {
	data, err := c.get(ctx, "/dns")
	zones := []model.Zone{}
	for _, z := range list(object(data).Get("zones")) {
		obj := object(z)
		// The listing calls the zone id "domain_id".
		id := obj.Get("zone_id")
		if !obj.Has("zone_id") {
			id = obj.Get("domain_id")
		}
		zones = append(zones, model.Zone{ZoneID: model.Deref(integer(id)),
			ServiceID: model.Deref(integer(obj.Get("service_id"))), Name: text(obj.Get("name"))})
	}
	return zones, err
}

// Records picks a back end for the domain: "zone", "domain", or "auto" for the
// first one that has it.
func (c *Client) Records(ctx context.Context, domain, backend string) (*Records, error) {
	if !slices.Contains([]string{"auto", "zone", "domain"}, backend) {
		return nil, errors.New("backend must be one of auto, zone, domain")
	}
	domain = model.NormalizeDomain(domain)
	if backend != "domain" {
		zones, err := c.Zones(ctx)
		if err == nil {
			for _, z := range zones {
				if model.NormalizeDomain(z.Name) == domain {
					return &Records{c: c, domain: domain, zone: &z}, nil
				}
			}
			err = model.Errorf(model.ErrNotFound, "No DNS zone named '%s'", domain)
		}
		// /dns may be unavailable for accounts without a DNS service.
		if backend == "zone" || !errors.Is(err, model.ErrAPI) && !errors.Is(err, model.ErrNotFound) {
			return nil, err
		}
	}
	id, err := c.domainID(ctx, domain)
	if err != nil {
		return nil, err
	}
	return &Records{c: c, domain: domain, domainID: id}, nil
}

// Domain is the name of the domain.
func (m *Records) Domain() string { return m.domain }

// Backend names the back end, for display.
func (m *Records) Backend() string {
	if m.zone != nil {
		return "zone API"
	}
	return "domain API"
}

func (m *Records) path() string {
	if m.zone != nil {
		return fmt.Sprintf("/service/%d/dns/%d", m.zone.ServiceID, m.zone.ZoneID)
	}
	return fmt.Sprintf("/domain/%d/dns", m.domainID)
}

// List returns the records, optionally only those of a type and/or name.
func (m *Records) List(ctx context.Context, rtype, name *string) ([]model.Record, error) {
	data, err := m.c.get(ctx, m.path())
	recs := []model.Record{}
	for _, v := range list(object(data).Get("records")) {
		obj := object(v)
		r := model.Record{ID: text(obj.Get("id")), Name: text(obj.Get("name")), Type: strings.ToUpper(text(obj.Get("type"))),
			Content: obj.Get("content"), TTL: integer(obj.Get("ttl")), Priority: integer(obj.Get("priority")),
			Comment: textPtr(obj.Get("comment"))}
		if (rtype == nil || r.Type == strings.ToUpper(*rtype)) && (name == nil || r.Name == *name) {
			recs = append(recs, r)
		}
	}
	return recs, err
}

// Get returns the record with this id.
func (m *Records) Get(ctx context.Context, id string) (model.Record, error) {
	recs, err := m.List(ctx, nil, nil)
	if err != nil {
		return model.Record{}, err
	}
	for _, r := range recs {
		if r.ID == id {
			return r, nil
		}
	}
	return model.Record{}, model.Errorf(model.ErrNotFound, "Record %s not found in %s", id, m.domain)
}

// current re-reads a record. If seen is given it must be unchanged (registrar
// records are addressed by index, which shifts).
func (m *Records) current(ctx context.Context, id string, seen *model.Record) (model.Record, error) {
	cur, err := m.Get(ctx, id)
	if err == nil && seen != nil && (cur.Name != seen.Name || cur.Type != seen.Type || cur.ContentString() != seen.ContentString()) {
		err = fmt.Errorf("Record %s changed since it was read (now %s %s %s); aborting",
			id, cur.Type, cur.Name, cur.ContentString())
	}
	return cur, err
}

func (m *Records) checkFields(f model.Fields) error {
	if m.zone == nil && (f.TTL != nil || f.Comment != nil) {
		return model.Errorf(model.ErrNotSupported, "The registrar's DNS has no TTLs or comments")
	}
	return nil
}

func (m *Records) body(name, rtype string, content any, ttl, priority *int, comment *string) map[string]any {
	body := map[string]any{"name": name, "type": strings.ToUpper(rtype), "content": content}
	if m.zone == nil {
		body["id"] = m.domainID
		if priority != nil {
			body["priority"] = fmt.Sprint(*priority)
		}
		return body
	}
	body["service_id"], body["zone_id"] = m.zone.ServiceID, m.zone.ZoneID
	if ttl != nil {
		body["ttl"] = *ttl
	}
	if priority != nil {
		body["priority"] = *priority
	}
	if comment != nil {
		body["comment"] = *comment
	}
	return body
}

// Add creates a record. Name, Type and Content are required.
func (m *Records) Add(ctx context.Context, f model.Fields) (any, error) {
	if err := m.checkFields(f); err != nil {
		return nil, err
	}
	path := m.path()
	if m.zone != nil {
		path += "/records"
	}
	return m.c.request(ctx, http.MethodPost, path,
		m.body(model.Deref(f.Name), model.Deref(f.Type), model.Deref(f.Content), f.TTL, f.Priority, f.Comment))
}

// Update edits a record; nil fields keep their current value.
func (m *Records) Update(ctx context.Context, id string, seen *model.Record, f model.Fields) (any, error) {
	if err := m.checkFields(f); err != nil {
		return nil, err
	}
	cur, err := m.current(ctx, id, seen)
	if err != nil {
		return nil, err
	}
	return m.update(ctx, cur, f)
}

func (m *Records) update(ctx context.Context, cur model.Record, f model.Fields) (any, error) {
	if f.Name != nil {
		cur.Name = *f.Name
	}
	if f.Type != nil {
		cur.Type = *f.Type
	}
	if f.Content != nil {
		cur.Content = *f.Content
	}
	if f.TTL != nil {
		cur.TTL = f.TTL
	}
	if f.Priority != nil {
		cur.Priority = f.Priority
	}
	if f.Comment != nil {
		cur.Comment = f.Comment
	}
	body := m.body(cur.Name, cur.Type, cur.Content, cur.TTL, cur.Priority, cur.Comment)
	body["record_id"] = cur.ID
	return m.c.request(ctx, http.MethodPut, m.recordPath(cur.ID), body)
}

func (m *Records) recordPath(id string) string {
	if m.zone != nil {
		return m.path() + "/records/" + escape(id)
	}
	return m.path() + "/" + escape(id)
}

// Delete removes a record.
func (m *Records) Delete(ctx context.Context, id string, seen *model.Record) (any, error) {
	cur, err := m.current(ctx, id, seen)
	if err != nil {
		return nil, err
	}
	path := m.recordPath(cur.ID)
	if m.zone == nil {
		path += "?record_id=" + escape(cur.ID)
	}
	return m.c.request(ctx, http.MethodDelete, path, nil)
}

// Set updates the single record with this name and type, or adds it.
func (m *Records) Set(ctx context.Context, f model.Fields) (any, error) {
	if err := m.checkFields(f); err != nil {
		return nil, err
	}
	matches, err := m.List(ctx, f.Type, f.Name)
	if err != nil {
		return nil, err
	}
	switch len(matches) {
	case 0:
		return m.Add(ctx, f)
	case 1:
		f.Name, f.Type = nil, nil
		return m.update(ctx, matches[0], f)
	}
	return nil, fmt.Errorf("%d %s records named '%s'; update one by id",
		len(matches), strings.ToUpper(model.Deref(f.Type)), model.Deref(f.Name))
}
