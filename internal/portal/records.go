package portal

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/AzizJabri/oxahost-cli/internal/model"
)

// Records manages the records of one zone.
//
// Every write re-reads the zone afterwards and only reports success when the
// change is visible there. Edits and deletes first re-check that the target is
// still the record the caller saw.
type Records struct {
	c    *Client
	zone model.Zone
	// unchecked: zone is a remembered location that was not yet seen to be right.
	unchecked bool
	last      []model.Record // the zone when it was last read

	// BeforeWrite, if set, gets the whole zone before the first change to it.
	BeforeWrite func([]model.Record)
}

// Records returns the record manager of the DNS zone with this name.
func (c *Client) Records(ctx context.Context, domain string) (*Records, error) {
	if zone, ok := c.cachedZone(model.NormalizeDomain(domain)); ok {
		return &Records{c: c, zone: zone, unchecked: true}, nil
	}
	zone, err := c.findZone(ctx, domain)
	if err != nil {
		return nil, err
	}
	return &Records{c: c, zone: zone}, nil
}

// Domain is the name of the zone.
func (m *Records) Domain() string { return m.zone.Name }

// Backend names the back end, for display.
func (m *Records) Backend() string { return "client area" }

// all reads the zone. Every write starts with it, so a remembered location is
// always checked before anything is changed.
func (m *Records) all(ctx context.Context) ([]model.Record, error) {
	recs, err := m.read(ctx)
	if err == nil {
		m.last = slices.Clone(recs)
	}
	return recs, err
}

// writing is called right before a change is sent.
func (m *Records) writing() {
	if m.BeforeWrite != nil {
		m.BeforeWrite(slices.Clone(m.last))
		m.BeforeWrite = nil
	}
}

func (m *Records) read(ctx context.Context) ([]model.Record, error) {
	recs, err := m.c.zoneRecords(ctx, m.zone)
	if !m.unchecked || err != nil && !errors.Is(err, model.ErrAPI) {
		return recs, err
	}
	m.unchecked = false
	if err == nil && slices.ContainsFunc(recs, func(r model.Record) bool { return r.Type == "SOA" && r.Name == "@" }) {
		return recs, nil
	}
	// The zone was moved or deleted: look it up again.
	if m.zone, err = m.c.findZone(ctx, m.zone.Name); err != nil {
		return nil, err
	}
	return m.c.zoneRecords(ctx, m.zone)
}

// List returns the records, optionally only those of a type and/or name.
func (m *Records) List(ctx context.Context, rtype, name *string) ([]model.Record, error) {
	want := ""
	if name != nil {
		var err error
		if want, err = m.relative(*name); err != nil {
			return nil, err
		}
	}
	recs, err := m.all(ctx)
	return slices.DeleteFunc(recs, func(r model.Record) bool {
		return (rtype != nil && r.Type != strings.ToUpper(*rtype)) || (name != nil && r.Name != want)
	}), err
}

// Get returns the record with this id.
func (m *Records) Get(ctx context.Context, id string) (model.Record, error) {
	recs, err := m.all(ctx)
	if err != nil {
		return model.Record{}, err
	}
	return m.pick(recs, id)
}

func (m *Records) pick(recs []model.Record, id string) (model.Record, error) {
	for _, r := range recs {
		if r.ID == id {
			return r, nil
		}
	}
	return model.Record{}, model.Errorf(model.ErrNotFound, "Record %s not found in %s", id, m.zone.Name)
}

// fresh re-reads the zone. If seen is given, the record must still be the same.
func (m *Records) fresh(ctx context.Context, id string, seen *model.Record) ([]model.Record, model.Record, error) {
	recs, err := m.all(ctx)
	if err != nil {
		return nil, model.Record{}, err
	}
	cur, err := m.pick(recs, id)
	if err == nil && seen != nil && identity(cur) != identity(*seen) {
		err = fmt.Errorf("Record %s changed since it was read (now %s %s %s); aborting",
			id, cur.Type, cur.Name, cur.ContentString())
	}
	return recs, cur, err
}

// ------------------------------------------------------------------ writes

var reType = regexp.MustCompile(`^[A-Z0-9]+$`)

// Add creates a record. Name, Type and Content are required.
func (m *Records) Add(ctx context.Context, f model.Fields) (any, error) {
	return m.add(ctx, f, nil)
}

// add creates a record. before holds the records with the same name and type if
// they were just read, else nil.
func (m *Records) add(ctx context.Context, f model.Fields, before []model.Record) (any, error) {
	rtype := strings.ToUpper(strings.TrimSpace(model.Deref(f.Type)))
	if !reType.MatchString(rtype) {
		return nil, fmt.Errorf("Invalid record type '%s'", model.Deref(f.Type))
	}
	if rtype == "SOA" {
		return nil, model.Errorf(model.ErrNotSupported, "SOA records cannot be added")
	}
	name, err := m.relative(model.Deref(f.Name))
	if err != nil {
		return nil, err
	}
	if before == nil {
		if before, err = m.List(ctx, &rtype, &name); err != nil {
			return nil, err
		}
	}
	path := fmt.Sprintf("%s&act=add_record&dom=%d&type=%s", m.zone.ServicePath, m.zone.ZoneID, rtype)
	form, err := m.form(ctx, path)
	if err != nil {
		return nil, err
	}
	content, err := splitContent(model.Deref(f.Content), form.fieldCount)
	if err != nil {
		return nil, err
	}
	ttl := f.TTL
	if ttl == nil {
		if ttl, err = form.defaultTTL(); err != nil {
			return nil, err
		}
	}
	sent := submission{rtype: rtype, dom: strconv.Itoa(m.zone.ZoneID), name: name, ttl: *ttl,
		comment: model.Deref(f.Comment), content: content}
	if name == "@" {
		sent.name = ""
	}
	if err := sent.check(f.Priority, form); err != nil {
		return nil, err
	}

	m.writing()
	answer, err := m.c.post(ctx, path, sent.values(form))
	if err != nil {
		return nil, err
	}
	after, err := m.List(ctx, &rtype, &name)
	if err != nil {
		return nil, unconfirmed(err)
	}
	known := map[string]int{}
	for _, r := range before {
		known[identity(r)]++
	}
	var added []model.Record
	for _, r := range after {
		if known[identity(r)]--; known[identity(r)] < 0 {
			added = append(added, r)
		}
	}
	if len(added) == 0 {
		return nil, failure("Record was not created", answer)
	}
	rec := added[0]
	for _, r := range added {
		if canonical(rtype, r.ContentString()) == canonical(rtype, strings.Join(content, " ")) {
			rec = r
			break
		}
	}
	return m.confirm(ctx, rec, sent, "created", answer)
}

// Update edits a record in place; nil fields keep their current value. If seen
// is given, the record must still be the same as when it was read.
func (m *Records) Update(ctx context.Context, id string, seen *model.Record, f model.Fields) (any, error) {
	if f == (model.Fields{}) {
		return nil, errors.New("Nothing to update: give a new name, content, TTL, priority or comment")
	}
	_, cur, err := m.fresh(ctx, id, seen)
	if err != nil {
		return nil, err
	}
	return m.update(ctx, cur, f)
}

// update edits cur, which was just read.
func (m *Records) update(ctx context.Context, cur model.Record, f model.Fields) (any, error) {
	if cur.Type == "SOA" {
		return nil, model.Errorf(model.ErrNotSupported, "SOA records cannot be edited")
	}
	if f.Type != nil && *f.Type != "" && strings.ToUpper(*f.Type) != cur.Type {
		return nil, model.Errorf(model.ErrNotSupported,
			"Changing a record's type is not supported; delete it and add a new one")
	}
	form, err := m.form(ctx, cur.EditPath)
	if err != nil {
		return nil, err
	}
	if !m.isFormOf(form, cur) {
		return nil, fmt.Errorf("The edit form for record %s does not match the record "+
			"(did the zone just change?); nothing was saved", cur.ID)
	}

	sent := submission{rtype: cur.Type, dom: form.dom, name: form.name, comment: form.comment, content: form.content}
	if sent.dom == "" {
		sent.dom = strconv.Itoa(m.zone.ZoneID)
	}
	wantName := cur.Name
	if f.Name != nil {
		if wantName, err = m.relative(*f.Name); err != nil {
			return nil, err
		}
		sent.name = m.fqdn(wantName)
	}
	switch {
	case f.TTL != nil:
		sent.ttl = *f.TTL
	case cur.TTL != nil && (len(form.ttlOptions) == 0 || slices.Contains(form.ttlOptions, *cur.TTL)):
		sent.ttl = *cur.TTL
	case len(form.ttlOptions) == 0:
		return nil, errors.New("This record's TTL is unknown. Pass a TTL explicitly.")
	default:
		return nil, fmt.Errorf("This record's TTL (%s) is not one the panel accepts; saving it would reset it to %d. "+
			"Pass a TTL explicitly (one of %s).", showInt(cur.TTL), form.ttlOptions[0], joinInts(form.ttlOptions))
	}
	if f.Comment != nil {
		sent.comment = *f.Comment
	}
	if f.Content != nil {
		if sent.content, err = splitContent(*f.Content, form.fieldCount); err != nil {
			return nil, err
		}
	} else if err := checkContent(form.content, form.fieldCount); err != nil {
		return nil, err
	}
	if err := sent.check(f.Priority, form); err != nil {
		return nil, err
	}

	m.writing()
	answer, err := m.c.post(ctx, cur.EditPath, sent.values(form))
	if err != nil {
		return nil, err
	}
	// An edit keeps the record's position, so the result must be at the same id:
	// a look-alike elsewhere in the zone does not prove this edit was saved.
	after, err := m.all(ctx)
	if err != nil {
		return nil, unconfirmed(err)
	}
	rec, err := m.pick(after, cur.ID)
	if err != nil || rec.Type != cur.Type || rec.Name != wantName {
		return nil, failure("Record was not updated", answer)
	}
	return m.confirm(ctx, rec, sent, "updated", answer)
}

// Delete removes a record. If seen is given, the record must still be the same
// as when it was read.
func (m *Records) Delete(ctx context.Context, id string, seen *model.Record) (any, error) {
	recs, cur, err := m.fresh(ctx, id, seen)
	if err != nil {
		return nil, err
	}
	if cur.DeletePath == "" {
		return nil, model.Errorf(model.ErrNotSupported, "%s records cannot be deleted", cur.Type)
	}
	count := func(recs []model.Record) (n int) {
		for _, r := range recs {
			if identity(r) == identity(cur) {
				n++
			}
		}
		return n
	}
	m.writing()
	answer, _, err := m.c.fetch(ctx, http.MethodGet, cur.DeletePath, nil)
	if err != nil {
		return nil, err
	}
	after, err := m.all(ctx)
	if err != nil {
		return nil, unconfirmed(err)
	}
	if count(after) >= count(recs) {
		return nil, failure("Record was not deleted", answer)
	}
	return cur, nil
}

// Set makes the single record with this name and type have this content, adding
// it if missing. It does nothing when the record already matches, so it is safe
// to repeat.
func (m *Records) Set(ctx context.Context, f model.Fields) (any, error) {
	matches, err := m.List(ctx, f.Type, f.Name)
	if err != nil {
		return nil, err
	}
	switch len(matches) {
	case 0:
		return m.add(ctx, f, []model.Record{})
	case 1:
	default:
		return nil, fmt.Errorf("%d %s records named '%s'; update one by id",
			len(matches), strings.ToUpper(model.Deref(f.Type)), model.Deref(f.Name))
	}
	cur := matches[0]
	if canonical(cur.Type, cur.ContentString()) == canonical(cur.Type, model.Deref(f.Content)) &&
		(f.TTL == nil || cur.TTL != nil && *f.TTL == *cur.TTL) &&
		(f.Priority == nil || cur.Priority != nil && *f.Priority == *cur.Priority) &&
		(f.Comment == nil || squash(*f.Comment) == squash(model.Deref(cur.Comment))) {
		return cur, nil
	}
	f.Name, f.Type = nil, nil
	return m.update(ctx, cur, f)
}

// ----------------------------------------------------------------- helpers

func (m *Records) form(ctx context.Context, path string) (*recordForm, error) {
	page, err := m.c.page(ctx, path)
	if err != nil {
		return nil, err
	}
	return parseRecordForm(page)
}

// relative turns a name given by the user into one relative to the zone.
func (m *Records) relative(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == "@" {
		return "@", nil
	}
	rel := relativeName(name, m.zone.Name)
	if strings.HasSuffix(name, ".") && rel != "@" && rel+"."+m.zone.Name != model.NormalizeDomain(name) {
		return "", fmt.Errorf("'%s' is not inside the zone %s", name, m.zone.Name)
	}
	return rel, nil
}

func (m *Records) fqdn(relative string) string {
	if relative == "@" {
		return m.zone.Name + "."
	}
	return relative + "." + m.zone.Name + "."
}

// isFormOf checks that a form, which is fetched by position, is the one of rec.
func (m *Records) isFormOf(form *recordForm, rec model.Record) bool {
	name, err := m.relative(form.name)
	if err != nil || form.rtype != rec.Type || name != rec.Name || len(form.content) == 0 {
		return false
	}
	// Types with several values may be listed with labels, so only one value can be compared.
	return len(form.content) > 1 ||
		squash(canonical(rec.Type, form.content[0])) == squash(canonical(rec.Type, rec.ContentString()))
}

// submission is what a form sends.
type submission struct {
	rtype, dom, name, comment string
	ttl                       int
	priority                  *string // nil: the type has no priority
	content                   []string
}

// check validates the TTL and fills in the priority.
func (s *submission) check(priority *int, form *recordForm) error {
	if len(form.ttlOptions) > 0 && !slices.Contains(form.ttlOptions, s.ttl) {
		return fmt.Errorf("TTL must be one of %s seconds", joinInts(form.ttlOptions))
	}
	switch {
	case !form.hasPriority && priority != nil:
		return fmt.Errorf("%s records have no priority", s.rtype)
	case !form.hasPriority:
	case priority != nil:
		s.priority = model.Ptr(strconv.Itoa(*priority))
	case form.priority != "":
		s.priority = &form.priority
	default:
		s.priority = model.Ptr("0")
	}
	return nil
}

func (s *submission) values(form *recordForm) url.Values {
	v := url.Values{
		"type":           {s.rtype},
		"dom":            {s.dom},
		"name":           {s.name},
		"ttl":            {strconv.Itoa(s.ttl)},
		"comment":        {s.comment},
		"submit":         {"Soumettre"},
		"security_token": {form.token},
	}
	if s.priority != nil {
		v.Set("priority", *s.priority)
	}
	for i, c := range s.content {
		v.Set(fmt.Sprintf("content[%d]", i), c)
	}
	return v
}

// confirm fails if the panel stored something other than what was sent.
func (m *Records) confirm(ctx context.Context, rec model.Record, sent submission, verb, answer string) (any, error) {
	stored, want := rec.ContentString(), strings.Join(sent.content, " ")
	same := canonical(rec.Type, stored) == canonical(rec.Type, want)
	if !same && len(sent.content) > 1 {
		// Types with several values may be listed with labels; the edit form has the raw values.
		form, err := m.form(ctx, rec.EditPath)
		if err != nil {
			return nil, unconfirmed(err)
		}
		stored = strings.Join(form.content, " ")
		same = slices.EqualFunc(form.content, sent.content, func(a, b string) bool {
			return canonical("CNAME", a) == canonical("CNAME", b)
		})
	}
	var problems []string
	if !same {
		problems = append(problems, fmt.Sprintf("content '%s' (sent '%s')", stored, want))
	}
	if rec.TTL != nil && *rec.TTL != sent.ttl {
		problems = append(problems, fmt.Sprintf("TTL %d (sent %d)", *rec.TTL, sent.ttl))
	}
	if sent.priority != nil && rec.Priority != nil && strconv.Itoa(*rec.Priority) != strings.TrimSpace(*sent.priority) {
		problems = append(problems, fmt.Sprintf("priority %d (sent %s)", *rec.Priority, *sent.priority))
	}
	if comment := model.Deref(rec.Comment); squash(comment) != squash(sent.comment) {
		problems = append(problems, fmt.Sprintf("comment '%s' (sent '%s')", comment, sent.comment))
	}
	if len(problems) > 0 {
		return nil, failure(fmt.Sprintf("Record %s was not %s as requested: the panel has %s",
			rec.ID, verb, strings.Join(problems, ", ")), answer)
	}
	return rec, nil
}

func (f *recordForm) defaultTTL() (*int, error) {
	if f.ttl != nil {
		return f.ttl, nil
	}
	if len(f.ttlOptions) == 0 {
		return nil, errors.New("The panel offered no default TTL; pass one explicitly")
	}
	return &f.ttlOptions[0], nil
}

// splitContent splits content into the values of a type with count fields.
func splitContent(content string, count int) ([]string, error) {
	parts := []string{content}
	if count > 1 {
		parts = nil
		rest := strings.TrimLeftFunc(content, unicode.IsSpace)
		for rest != "" {
			i := strings.IndexFunc(rest, unicode.IsSpace)
			if i < 0 || len(parts) == count-1 {
				parts = append(parts, rest)
				break
			}
			parts = append(parts, rest[:i])
			rest = strings.TrimLeftFunc(rest[i:], unicode.IsSpace)
		}
	}
	return parts, checkContent(parts, count)
}

func checkContent(parts []string, count int) error {
	if len(parts) != count {
		return fmt.Errorf("This record type needs %d content values, got %d", count, len(parts))
	}
	if strings.TrimSpace(strings.Join(parts, "")) == "" {
		return errors.New("Record content cannot be empty")
	}
	return nil
}

// identity is what tells records apart in this panel, where ids are positions.
func identity(r model.Record) string {
	return r.Name + "\x00" + r.Type + "\x00" + canonical(r.Type, r.ContentString())
}

// canonical makes contents comparable. Case matters except in hostnames and IPs.
func canonical(rtype, content string) string {
	v := joinLines(content)
	switch rtype {
	case "CNAME", "DNAME", "MX", "NS", "PTR":
		return strings.ToLower(strings.TrimRight(v, "."))
	case "A", "AAAA":
		if ip, err := netip.ParseAddr(v); err == nil {
			return ip.String()
		}
		return v
	}
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		return v[1 : len(v)-1]
	}
	return v
}

// failure explains a failed write with the panel's own messages, if any.
func failure(what, page string) error {
	if msgs := parseMessages(page); len(msgs) > 0 {
		what += ": " + strings.Join(msgs, "; ")
	}
	return model.Errorf(model.ErrAPI, "%s", what)
}

// unconfirmed marks an error that hit after a write was sent.
func unconfirmed(err error) error {
	return fmt.Errorf("The change was sent but could not be confirmed, so check the zone before retrying: %w", err)
}

func showInt(n *int) string {
	if n == nil {
		return "unknown"
	}
	return strconv.Itoa(*n)
}

func joinInts(ns []int) string {
	s := make([]string, len(ns))
	for i, n := range ns {
		s[i] = strconv.Itoa(n)
	}
	return strings.Join(s, ", ")
}
