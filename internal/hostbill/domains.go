package hostbill

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/AzizJabri/oxahost-cli/internal/model"
)

func toDomain(v any) model.Domain {
	obj := object(v)
	d := model.Domain{
		ID:          model.Deref(integer(obj.Get("id"))),
		Name:        text(obj.Get("name")),
		Status:      textPtr(obj.Get("status")),
		Expires:     textPtr(obj.Get("expires")),
		Nameservers: hostnames(obj.Get("nameservers")),
		Details:     obj,
	}
	if ar := obj.Get("autorenew"); ar != nil {
		on := strings.ToLower(text(ar))
		d.AutoRenew = model.Ptr(on == "1" || on == "true")
	}
	return d
}

// hostnames reads a list, or an object with the hostnames as values.
func hostnames(v any) []string {
	values := list(v)
	for _, m := range object(v) {
		values = append(values, m.Value)
	}
	out := []string{}
	for _, v := range values {
		if s, ok := v.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Domains lists the domains on the account.
func (c *Client) Domains(ctx context.Context) ([]model.Domain, error) {
	data, err := c.get(ctx, "/domain")
	domains := []model.Domain{}
	for _, d := range list(object(data).Get("domains")) {
		domains = append(domains, toDomain(d))
	}
	return domains, err
}

// Domain returns the details of the domain with this name or id.
func (c *Client) Domain(ctx context.Context, ref string) (model.Domain, error) {
	id, err := c.domainID(ctx, ref)
	if err != nil {
		return model.Domain{}, err
	}
	data, err := c.get(ctx, fmt.Sprintf("/domain/%d", id))
	if err != nil {
		return model.Domain{}, err
	}
	details := domainDetails(data)
	if !truthy(details) {
		return model.Domain{}, model.Errorf(model.ErrNotFound, "Domain %d not found", id)
	}
	return toDomain(details), nil
}

func domainDetails(data any) any {
	if d := object(data).Get("details"); truthy(d) {
		return d
	}
	return object(data).Get("domain")
}

func (c *Client) domainID(ctx context.Context, ref string) (int, error) {
	if id, err := strconv.Atoi(ref); err == nil {
		return id, nil
	}
	name := model.NormalizeDomain(ref)
	isIt := func(d model.Domain) bool { return strings.ToLower(d.Name) == name }

	data, err := c.get(ctx, "/domain/name/"+escape(name))
	if err != nil && !errors.Is(err, model.ErrAPI) {
		return 0, err
	}
	// On an API error the name is unknown or the route is disabled: use the full list.
	if err == nil {
		details := domainDetails(data)
		for _, d := range list(details) {
			if d := toDomain(d); isIt(d) {
				return d.ID, nil
			}
		}
		if obj := object(details); len(obj) > 0 {
			return toDomain(obj).ID, nil
		}
	}
	domains, err := c.Domains(ctx)
	if err != nil {
		return 0, err
	}
	if i := slices.IndexFunc(domains, isIt); i >= 0 {
		return domains[i].ID, nil
	}
	return 0, model.Errorf(model.ErrNotFound, "Domain '%s' not found on this account", name)
}

// domainRequest makes a request to /domain/{id}/path.
func (c *Client) domainRequest(ctx context.Context, method, ref, path string, body map[string]any) (any, error) {
	id, err := c.domainID(ctx, ref)
	if err != nil {
		return nil, err
	}
	if body == nil {
		return c.request(ctx, method, fmt.Sprintf("/domain/%d/%s", id, path), nil)
	}
	body["id"] = id
	return c.request(ctx, method, fmt.Sprintf("/domain/%d/%s", id, path), body)
}

// Nameservers returns the nameservers set at the registry.
func (c *Client) Nameservers(ctx context.Context, ref string) ([]string, error) {
	data, err := c.domainRequest(ctx, http.MethodGet, ref, "ns", nil)
	if obj := object(data); obj.Has("nameservers") {
		data = obj.Get("nameservers")
	}
	return hostnames(data), err
}

// SetNameservers changes the nameservers; an empty list restores the defaults.
func (c *Client) SetNameservers(ctx context.Context, ref string, nameservers []string) (any, error) {
	if nameservers == nil {
		nameservers = []string{}
	}
	return c.domainRequest(ctx, http.MethodPut, ref, "ns", map[string]any{"nameservers": nameservers})
}

// Sync re-reads status and expiry from the registrar.
func (c *Client) Sync(ctx context.Context, ref string) (any, error) {
	return c.domainRequest(ctx, http.MethodGet, ref, "sync", nil)
}

// RecordTypes lists the types supported by the registrar's DNS editor.
func (c *Client) RecordTypes(ctx context.Context, ref string) ([]string, error) {
	data, err := c.domainRequest(ctx, http.MethodGet, ref, "dns/types", nil)
	return hostnames(object(data).Get("types")), err
}

// Availability checks whether a domain can be registered. No order is placed.
func (c *Client) Availability(ctx context.Context, name string) (result any, available bool, err error) {
	data, err := c.request(ctx, http.MethodPost, "/domain/lookup", map[string]string{"name": name})
	obj := object(data)
	return data, truthy(obj.Get("available")) || text(obj.Get("status")) == "ok", err
}
