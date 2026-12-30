package portal

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/AzizJabri/oxahost-cli/internal/model"
)

// The functions here turn page HTML into plain data. They lean on links, form
// field names and table positions rather than visible labels, because the
// labels are translated (the portal defaults to French).

var (
	reDate        = regexp.MustCompile(`^(\d{2})/(\d{2})/(\d{4})$`)
	reServiceLink = regexp.MustCompile(`clientarea/services/([a-z0-9\-_]+)/(\d+)/(?:$|[&?#])`)
	reCategory    = regexp.MustCompile(`clientarea/services/([a-z0-9\-_]+)/(?:$|[&?#])`)
	reZoneLink    = regexp.MustCompile(`act=dns_manage&(?:amp;)?domain_id=(\d+)`)
	reHostname    = regexp.MustCompile(`^[a-z0-9.\-]+\.[a-z]{2,}$`)
	reRecordID    = regexp.MustCompile(`record=(\d+)`)
	reDelete      = regexp.MustCompile(`[&?]delete=\d+`)
	reContentName = regexp.MustCompile(`^content\[(\d+)\]$`)
	reTypes       = regexp.MustCompile(`var\s+types\s*=\s*\{`)
)

// isLoggedIn: every authenticated page has a "?action=logout&security_token=" link.
func isLoggedIn(page string) bool {
	return strings.Contains(page, "?action=logout&amp;security_token=") ||
		strings.Contains(page, "?action=logout&security_token=") ||
		strings.Contains(page, "&action=logout&amp;security_token=") ||
		strings.Contains(page, "&action=logout&security_token=")
}

func parseLogoutPath(page string) string {
	a := parseHTML(page).find(link(isLoggedIn))
	if a == nil {
		return ""
	}
	return a.get("href")
}

// isoDate turns 05/05/2027 into 2027-05-05; anything else is kept, "" becomes nil.
func isoDate(s string) *string {
	if m := reDate.FindStringSubmatch(s); m != nil {
		s = m[3] + "-" + m[2] + "-" + m[1]
	}
	return orNil(s)
}

func orNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func parseBool(s string) *bool {
	switch strings.ToLower(s) {
	case "activé", "active", "actif", "enabled", "on", "oui", "yes", "1":
		return model.Ptr(true)
	case "désactivé", "desactive", "inactive", "inactif", "disabled", "off", "non", "no", "0":
		return model.Ptr(false)
	}
	return nil
}

func parseInt(s string) *int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return nil
	}
	return &n
}

func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// parseAccount reads ?cmd=clientarea&action=details.
func parseAccount(page string) model.Object {
	doc := parseHTML(page)
	out := model.Object{}
	for _, key := range []string{"firstname", "lastname", "email", "companyname"} {
		if in := doc.find(named("input", key)); in != nil {
			out = append(out, model.Member{Key: key, Value: in.get("value")})
		}
	}
	return out
}

// parseDomains reads the rows of ?cmd=clientarea&action=domains.
//
// Each row carries <input name="ids[]" value="ID" data-name="DOMAIN">. Columns:
// checkbox, label, domain, status, billing cycle, registered, expires,
// auto-renew, actions.
func parseDomains(page string) []model.Domain {
	domains := []model.Domain{}
	for _, box := range parseHTML(page).findAll(named("input", "ids[]")) {
		row := box.closest("tr")
		id, err := strconv.Atoi(box.get("value"))
		if row == nil || err != nil {
			continue
		}
		cells := make([]string, 8)
		for i, td := range row.childrenOf("td") {
			if i < len(cells) {
				cells[i] = td.line()
			}
		}
		name := box.get("data-name")
		if name == "" {
			name = cells[2]
		}
		name = strings.ToLower(strings.TrimSpace(name))
		d := model.Domain{ID: id, Name: name, Status: orNil(cells[3]), Expires: isoDate(cells[6]),
			AutoRenew: parseBool(cells[7]), Nameservers: []string{}}
		d.Details = model.Object{
			{Key: "id", Value: id},
			{Key: "name", Value: name},
			{Key: "status", Value: d.Status},
			{Key: "period", Value: orNil(cells[4])},
			{Key: "date_created", Value: isoDate(cells[5])},
			{Key: "expires", Value: d.Expires},
			{Key: "autorenew", Value: orNil(cells[7])},
		}
		domains = append(domains, d)
	}
	return domains
}

// parseNameservers reads a domain details page. The nameserver card is the
// <section> holding the "widget=nameservers" link; the first column of its
// table is the hostname.
func parseNameservers(page string) []string {
	out := []string{}
	a := parseHTML(page).find(link(func(h string) bool { return strings.Contains(h, "widget=nameservers") }))
	if a == nil {
		return out
	}
	section := a.closest("section")
	if section == nil {
		return out
	}
	for _, tr := range section.findAll(tag("tr")) {
		if tr.closest("tbody") == nil {
			continue
		}
		if td := tr.find(tag("td")); td != nil {
			if host := td.line(); strings.Contains(host, ".") {
				out = append(out, model.NormalizeDomain(host))
			}
		}
	}
	return out
}

type serviceLink struct {
	slug string
	id   int
}

// parseServiceLinks finds clientarea/services/SLUG/ID/ links, without duplicates.
func parseServiceLinks(page string) []serviceLink {
	var out []serviceLink
	seen := map[serviceLink]bool{}
	for _, a := range parseHTML(page).findAll(tag("a")) {
		m := reServiceLink.FindStringSubmatch(a.get("href"))
		if m == nil {
			continue
		}
		id, err := strconv.Atoi(m[2])
		if s := (serviceLink{m[1], id}); err == nil && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// parseServiceCategories finds the clientarea/services/SLUG/ links of the service menu.
func parseServiceCategories(page string) []string {
	var out []string
	seen := map[string]bool{}
	for _, a := range parseHTML(page).findAll(tag("a")) {
		if m := reCategory.FindStringSubmatch(a.get("href")); m != nil && !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	return out
}

// parseZones reads the zones listed on a DNS service page.
func parseZones(page string, serviceID int, servicePath string) []model.Zone {
	var zones []model.Zone
	seen := map[int]bool{}
	for _, a := range parseHTML(page).findAll(link(reZoneLink.MatchString)) {
		id, err := strconv.Atoi(reZoneLink.FindStringSubmatch(a.get("href"))[1])
		if err != nil || seen[id] {
			continue
		}
		name := a.line()
		if tr := a.closest("tr"); tr != nil && (name == "" || strings.Contains(name, " ")) {
			name = ""
			for _, td := range tr.childrenOf("td") {
				if t := strings.ToLower(td.line()); reHostname.MatchString(t) {
					name = t
					break
				}
			}
		}
		if name = model.NormalizeDomain(name); name != "" {
			seen[id] = true
			zones = append(zones, model.Zone{ZoneID: id, ServiceID: serviceID, Name: name, ServicePath: servicePath})
		}
	}
	return zones
}

// relativeName turns www.example.tn. into www; the apex becomes @.
func relativeName(fqdn, zone string) string {
	name, zone := model.NormalizeDomain(fqdn), model.NormalizeDomain(zone)
	if name == "" || name == zone {
		return "@"
	}
	return strings.TrimSuffix(name, "."+zone)
}

// parseRecords reads the record rows of a zone page. Columns: name (FQDN),
// priority, TTL, type, data, comment, actions. Rows without an edit link
// (headers, "add record" rows) are skipped. The SOA row has no delete link.
func parseRecords(page, zone string) []model.Record {
	records := []model.Record{}
	for _, tr := range parseHTML(page).findAll(tag("tr")) {
		edit := tr.find(link(func(h string) bool { return strings.Contains(h, "act=edit_record") }))
		if edit == nil {
			continue
		}
		tds := tr.childrenOf("td")
		m := reRecordID.FindStringSubmatch(edit.get("href"))
		if len(tds) < 6 || m == nil {
			continue
		}
		r := model.Record{
			ID:       m[1],
			Name:     relativeName(tds[0].line(), zone),
			Type:     strings.ToUpper(tds[3].line()),
			Content:  tds[4].value(),
			TTL:      parseInt(tds[2].line()),
			Comment:  orNil(tds[5].line()),
			EditPath: edit.get("href"),
		}
		if r.Type == "MX" || r.Type == "SRV" {
			r.Priority = parseInt(tds[1].line())
		}
		if del := tr.find(link(reDelete.MatchString)); del != nil {
			r.DeletePath = del.get("href")
		}
		records = append(records, r)
	}
	return records
}

// recordForm is the add/edit record form.
type recordForm struct {
	rtype       string
	dom         string
	name        string
	ttl         *int // the selected choice
	ttlOptions  []int
	priority    string
	hasPriority bool
	content     []string
	fieldCount  int // how many content values this record type has
	comment     string
	token       string
}

func parseRecordForm(page string) (*recordForm, error) {
	doc := parseHTML(page)
	form := doc.find(func(n *node) bool {
		return n.tag == "form" && n.find(named("input", "type")) != nil && n.find(named("select", "ttl")) != nil
	})
	if form == nil {
		return nil, model.Errorf(model.ErrAPI,
			"The panel has no form for this record (unsupported record type, or its pages changed)")
	}
	val := func(name string) string {
		if el := form.find(named("", name)); el != nil {
			return el.formValue()
		}
		return ""
	}
	f := &recordForm{
		rtype:       strings.ToUpper(val("type")),
		dom:         val("dom"),
		name:        val("name"),
		priority:    val("priority"),
		hasPriority: form.find(named("", "priority")) != nil,
		comment:     val("comment"),
		token:       val("security_token"),
	}
	if f.token == "" {
		return nil, model.Errorf(model.ErrAPI, "The record form has no security token (the panel's pages may have changed)")
	}

	for _, o := range form.find(named("select", "ttl")).findAll(tag("option")) {
		if !isDigits(o.get("value")) {
			continue
		}
		ttl := parseInt(o.get("value"))
		if ttl == nil {
			continue
		}
		f.ttlOptions = append(f.ttlOptions, *ttl)
		if _, selected := o.attr("selected"); selected && f.ttl == nil {
			f.ttl = ttl
		}
	}

	contents := map[int]string{}
	var order []int
	form.walk(func(n *node) bool {
		if m := reContentName.FindStringSubmatch(n.get("name")); m != nil {
			i, _ := strconv.Atoi(m[1])
			if _, dup := contents[i]; !dup {
				order = append(order, i)
			}
			contents[i] = n.formValue()
		}
		return true
	})
	sort.Ints(order)
	for _, i := range order {
		f.content = append(f.content, contents[i])
	}
	f.fieldCount = max(typeFieldCount(page, f.rtype), len(f.content), 1)
	return f, nil
}

// typeFieldCount looks a record type up in the page's "var types = {...}"
// script, which lists the content fields of every type.
func typeFieldCount(page, rtype string) int {
	loc := reTypes.FindStringIndex(page)
	if loc == nil {
		return 0
	}
	var types map[string]json.RawMessage
	if json.NewDecoder(strings.NewReader(page[loc[1]-1:])).Decode(&types) != nil {
		return 0
	}
	var fields []json.RawMessage
	json.Unmarshal(types[rtype], &fields)
	return len(fields)
}

// parseMessages returns the error banners of a page, to explain a failed write.
func parseMessages(page string) []string {
	var out []string
	for _, el := range parseHTML(page).findAll(isMessage) {
		t := el.line()
		dup := t == "" || len(t) >= 500
		for _, seen := range out {
			dup = dup || seen == t
		}
		if !dup {
			out = append(out, t)
		}
	}
	return out
}

func isMessage(n *node) bool {
	if n.tag == "div" && (n.hasClass("bg-danger-soft") || n.hasClass("text-danger")) {
		return true
	}
	for _, c := range []string{"alert", "alert-danger", "alert-error", "errors", "error"} {
		if n.hasClass(c) {
			return true
		}
	}
	return n.get("id") == "errors"
}
