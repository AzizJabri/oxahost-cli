// Package portaltest is an in-memory stand-in for the Oxahost client area
// (HostBill, French UI) for tests.
//
// Pages copy the structure of the real ones (table column order, link formats,
// form field names) but every value is made up. Behaviour copied from the live
// panel:
//
//   - record ids are positions (FirstID + index): deleting renumbers later records;
//   - TTLs outside the dropdown are stored as 600;
//   - an empty name is the apex, "@" is silently ignored;
//   - a successful save redirects to /clientarea/;
//   - ?cmd=clientarea&action=services redirects there too;
//   - errors re-render the form with a "bg-danger-soft text-danger" div.
package portaltest

import (
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/AzizJabri/oxahost-cli/internal/session"
)

const (
	Cookie  = "goodcookie"
	UA      = "Mozilla/5.0 (TestOS) Chrome/150.0 Safari/537.36"
	Token   = "0123456789abcdef0123456789abcdef"
	FirstID = 10

	service = "clientarea/services/dns-management/500/"
	banner  = `<div class="mb-4 flex rounded-xl border bg-danger-soft p-3 text-sm text-danger">%s</div>`
	typesJS = `var types = {"A":[{"label":"Adresse IP","type":"text"}],` +
		`"TXT":[{"label":"Texte","type":"textarea"}],` +
		`"MX":[{"label":"Nom d'h\u00f4te","type":"text"}],` +
		`"CNAME":[{"label":"Nom d'h\u00f4te","type":"text"}],` +
		`"SRV":[{"label":"Poids","type":"text"},{"label":"Port","type":"text"},{"label":"Nom","type":"text"}]};`
)

var ttls = []int{600, 3600, 43200, 86400, 172800}

// Rec is a stored record.
type Rec struct {
	ID       int    // positional, assigned by the portal
	Name     string // FQDN with trailing dot
	Type     string
	Content  []string
	TTL      int
	Priority int
	Comment  string
}

// Request is a request the portal received.
type Request struct {
	Method, URL string
	Header      http.Header
	Form        url.Values
}

// Portal is the fake panel. Its fields may be changed between requests.
type Portal struct {
	URL     string
	Records []*Rec
	// LoggedOut makes every page the login page.
	LoggedOut bool
	// IgnoreWrites answers writes as if they worked, without storing them.
	IgnoreWrites bool
	// ForceTTL is stored whatever TTL is sent, if not zero.
	ForceTTL int
	// Cookie is the accepted session cookie value.
	Cookie string
	// RotateTo is handed out as the new cookie on the next dashboard view.
	RotateTo string
	// ZoneName is the name of the only zone, and ZoneID its id.
	ZoneName string
	ZoneID   int
	// EditBanner, if set, is shown instead of saving an edit.
	EditBanner string

	mu       sync.Mutex
	requests []Request
}

// New starts a portal with a few records in the zone example.tn.
func New(t testing.TB) *Portal {
	p := &Portal{Cookie: Cookie, ZoneName: "example.tn", ZoneID: 2, Records: []*Rec{
		{0, "example.tn.", "SOA", []string{"ns1.example.net", "hostmaster.example.tn", "1"}, 86400, 0, ""},
		{0, "example.tn.", "NS", []string{"ns1.example.net"}, 86400, 0, ""},
		{0, "www.example.tn.", "A", []string{"192.0.2.10"}, 14440, 0, ""},
		{0, "example.tn.", "MX", []string{"mail.example.tn"}, 3600, 10, "primary mx"},
		{0, "example.tn.", "TXT", []string{"v=spf1 include:_spf.example.net ~all"}, 3600, 0, ""},
		{0, "_dmarc.example.tn.", "TXT", []string{"v=DMARC1; p=none & rua=x"}, 3600, 0, ""},
	}}
	p.renumber()
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	p.URL = srv.URL
	return p
}

// Session is a session the portal accepts.
func Session() *session.Cookie { return session.NewCookie(Cookie, UA) }

// Append adds records behind the client's back.
func (p *Portal) Append(recs ...*Rec) {
	p.Records = append(p.Records, recs...)
	p.renumber()
}

func (p *Portal) renumber() {
	for i, r := range p.Records {
		r.ID = FirstID + i
	}
}

// Find returns the first record with this FQDN.
func (p *Portal) Find(fqdn string) *Rec {
	i := slices.IndexFunc(p.Records, func(r *Rec) bool { return r.Name == fqdn })
	if i < 0 {
		return nil
	}
	return p.Records[i]
}

// Requests returns every request so far.
func (p *Portal) Requests() []Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.requests)
}

// Reset forgets the requests so far.
func (p *Portal) Reset() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.requests = nil
}

// Posts returns the POST requests so far.
func (p *Portal) Posts() []Request {
	return slices.DeleteFunc(p.Requests(), func(r Request) bool { return r.Method != http.MethodPost })
}

var (
	reDelete = regexp.MustCompile(`delete=(\d+)&security_token=(\w+)`)
	reAdd    = regexp.MustCompile(`^` + regexp.QuoteMeta(service) + `&act=add_record&dom=\d+&type=(\w+)$`)
	reEdit   = regexp.MustCompile(`^` + regexp.QuoteMeta(service) + `&act=edit_record&domain_id=\d+&record=(\d+)$`)
)

func (p *Portal) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	form, _ := url.ParseQuery(string(body))
	path := strings.TrimPrefix(r.URL.String(), "/")
	p.mu.Lock()
	p.requests = append(p.requests, Request{r.Method, path, r.Header.Clone(), form})
	p.mu.Unlock()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	if p.LoggedOut || r.Header.Get("Cookie") != session.DefaultCookieName+"="+p.Cookie || r.Header.Get("User-Agent") != UA {
		write(w, false, "<h1>Connexion</h1>")
		return
	}
	switch {
	case path == "?cmd=clientarea&action=services":
		p.saved(w)
	case path == "clientarea/":
		write(w, true, "<h1>Tableau de bord</h1>")
	case strings.HasPrefix(path, "?action=logout&security_token="):
		p.LoggedOut = true
		write(w, false, "<h1>Au revoir</h1>")
	case path == "?cmd=clientarea":
		if p.RotateTo != "" {
			p.Cookie, p.RotateTo = p.RotateTo, ""
			w.Header().Set("Set-Cookie", session.DefaultCookieName+"="+p.Cookie+"; path=/; HttpOnly")
		}
		write(w, true, "<h1>Tableau de bord</h1>")
	case path == "?cmd=clientarea&action=details":
		write(w, true, `<input type="hidden" value="Jane" name="firstname"/><input type="hidden" value="Doe" name="lastname"/>`+
			`<input type="hidden" value="jane@example.tn" name="email"/>`)
	case path == "?cmd=clientarea&action=domains":
		write(w, true, domainsHTML())
	case strings.HasPrefix(path, "clientarea/domains/7001/example.tn/"):
		write(w, true, domainHTML)
	case path == "clientarea/services/dns-management/":
		write(w, true, `<table><tr><td><a href="`+service+`">#500</a></td><td>DNS Manage</td></tr></table>`)
	case path == service:
		write(w, true, fmt.Sprintf(`<table><tr><th></th><th>Domaine</th></tr><tr><td></td><td>`+
			`<a href="%s&amp;act=dns_manage&amp;domain_id=%d">%s</a></td><td></td><td>06/12/2025 20:40:05</td></tr></table>`,
			service, p.ZoneID, p.ZoneName))
	case strings.HasPrefix(path, fmt.Sprintf("%s&act=dns_manage&domain_id=%d", service, p.ZoneID)):
		if m := reDelete.FindStringSubmatch(path); m != nil && m[2] == Token && !p.IgnoreWrites {
			p.Records = slices.DeleteFunc(p.Records, func(r *Rec) bool { return strconv.Itoa(r.ID) == m[1] })
			p.renumber()
		}
		write(w, true, p.zoneHTML())
	case strings.HasPrefix(path, service+"&act=dns_manage"):
		write(w, true, "<p>not found</p>")
	case reAdd.MatchString(path):
		rtype := reAdd.FindStringSubmatch(path)[1]
		switch {
		case r.Method == http.MethodPost:
			p.add(w, rtype, form)
		case !strings.Contains(typesJS, `"`+rtype+`":`): // e.g. CAA: a page without a form
			write(w, true, "")
		default:
			write(w, true, p.formHTML(rtype, nil))
		}
	case reEdit.MatchString(path):
		id := reEdit.FindStringSubmatch(path)[1]
		i := slices.IndexFunc(p.Records, func(r *Rec) bool { return strconv.Itoa(r.ID) == id })
		switch {
		case i < 0:
			write(w, true, "<p>not found</p>")
		case r.Method == http.MethodPost:
			p.edit(w, p.Records[i], form)
		default:
			write(w, true, p.formHTML(p.Records[i].Type, p.Records[i]))
		}
	default:
		w.WriteHeader(http.StatusNotFound)
		write(w, true, "<h1>404</h1>")
	}
}

func write(w io.Writer, loggedIn bool, body string) {
	nav := `<p>Vous devez vous connecter pour accéder à cette page.</p>`
	if loggedIn {
		nav = `<a href="?action=logout&amp;security_token=` + Token + `">Se déconnecter</a>` +
			`<a href="clientarea/services/dns-management/">DNS Management</a>` +
			`<a href="?cmd=clientarea&amp;action=domains&amp;languagechange=English&amp;security_token=` + Token + `">english</a>`
	}
	fmt.Fprintf(w, "<!DOCTYPE html><html><head><title>Oxahost</title></head><body>%s<main>%s</main></body></html>", nav, body)
}

// ------------------------------------------------------------------ writes

func (p *Portal) saved(w http.ResponseWriter) {
	w.Header().Set("Location", p.URL+"/clientarea/")
	w.WriteHeader(http.StatusFound)
}

func (p *Portal) ttl(form url.Values) int {
	if p.ForceTTL != 0 {
		return p.ForceTTL
	}
	if ttl, _ := strconv.Atoi(form.Get("ttl")); slices.Contains(ttls, ttl) {
		return ttl
	}
	return ttls[0]
}

func content(rtype string, form url.Values) []string {
	if rtype == "SRV" {
		return []string{form.Get("content[0]"), form.Get("content[1]"), form.Get("content[2]")}
	}
	return []string{form.Get("content[0]")}
}

var reIPv4 = regexp.MustCompile(`^\d+\.\d+\.\d+\.\d+$`)

func (p *Portal) add(w http.ResponseWriter, rtype string, form url.Values) {
	values := content(rtype, form)
	switch {
	case form.Get("security_token") != Token:
		write(w, true, fmt.Sprintf(banner, "Jeton de sécurité invalide"))
		return
	case rtype == "A" && !reIPv4.MatchString(values[0]):
		write(w, true, fmt.Sprintf(banner, "Ceci n'est pas une adresse IPv4 valide.")+p.formHTML(rtype, nil))
		return
	}
	if name := form.Get("name"); !p.IgnoreWrites && name != "@" {
		fqdn := p.ZoneName + "."
		if name != "" {
			fqdn = name + "." + fqdn
		}
		prio, _ := strconv.Atoi(form.Get("priority"))
		p.Append(&Rec{0, fqdn, rtype, values, p.ttl(form), prio, form.Get("comment")})
	}
	p.saved(w)
}

func (p *Portal) edit(w http.ResponseWriter, rec *Rec, form url.Values) {
	switch {
	case form.Get("security_token") != Token:
		write(w, true, fmt.Sprintf(banner, "Jeton de sécurité invalide"))
		return
	case p.EditBanner != "":
		write(w, true, fmt.Sprintf(banner, p.EditBanner))
		return
	}
	if !p.IgnoreWrites {
		rec.Name, rec.TTL, rec.Content = form.Get("name"), p.ttl(form), content(rec.Type, form)
		rec.Priority, _ = strconv.Atoi(form.Get("priority"))
		rec.Comment = form.Get("comment")
	}
	p.saved(w)
}

// ------------------------------------------------------------------- pages

func domainsHTML() string {
	rows := ""
	for _, d := range [][3]string{{"7001", "example.tn", "05/05/2027"}, {"7002", "example2.tn", "30/04/2027"}} {
		rows += `<tr class="group"><td><input type="checkbox" name="ids[]" value="` + d[0] + `" data-name="` + d[1] + `"/></td>` +
			`<td><span class="service_label"></span></td>` +
			`<td><div><a href="clientarea/domains/` + d[0] + `/` + d[1] + `/">` + d[1] + `</a></div></td>` +
			`<td><span class="bg-success-soft">Actif</span></td><td data-label="Cycle de facturation:">1 Année(s)</td>` +
			`<td data-label="Date d&#039;enregistrement:">05/05/2024</td><td> ` + d[2] + ` </td>` +
			`<td><span>Activé</span></td><td><a href="#">Afficher les détails</a></td></tr>`
	}
	return `<table><thead><tr><th></th><th>Étiquette</th><th>Domaine</th></tr></thead><tbody>` + rows + `</tbody></table>`
}

const domainHTML = `<h1>Détails du domaine example.tn</h1><section><div><h2>Serveurs de noms</h2></div>` +
	`<table><thead><tr><th>Nom d'hôte</th><th>Adresse IP :</th></tr></thead><tbody>` +
	`<tr><td>ns1.example.net</td><td> </td></tr><tr><td>ns2.example.net</td><td> </td></tr></tbody></table>` +
	`<div><a href="clientarea/domains/7001/example.tn/&amp;widget=nameservers#nameservers">Serveurs de noms</a></div></section>`

func (p *Portal) zoneHTML() string {
	var out strings.Builder
	for _, rtype := range []string{"SOA", "A", "MX", "TXT", "NS", "CNAME", "SRV"} {
		var rows string
		for _, r := range slices.Backward(p.Records) {
			if r.Type != rtype {
				continue
			}
			del := ""
			if rtype != "SOA" {
				del = fmt.Sprintf(` | <a class="fs11 lmore" href="%s&amp;act=dns_manage&amp;domain_id=%d&amp;delete=%d`+
					`&amp;security_token=%s" onclick="return ask()">Supprimer</a>`, service, p.ZoneID, r.ID, Token)
			}
			rows += fmt.Sprintf(`<tr class="even"><td><span class="rr-name">%s</span></td><td>%d</td><td>%d</td><td>%s</td>`+
				`<td align="left"><span class="rr-content">%s</span></td><td>%s</td><td><div class="dns-actions">`+
				`<a class="fs11" href="%s&amp;act=edit_record&amp;domain_id=%d&amp;record=%d">Modifier</a>%s</div></td></tr>`,
				html.EscapeString(r.Name), r.Priority, r.TTL, r.Type, html.EscapeString(strings.Join(r.Content, " ")),
				html.EscapeString(r.Comment), service, p.ZoneID, r.ID, del)
		}
		if rows == "" {
			continue
		}
		if rtype != "SOA" {
			rows += fmt.Sprintf(`<tr><td colspan="7"><a href="%s&amp;act=add_record&amp;dom=%d&amp;type=%s">`+
				`Ajouter un nouveau enregistrement</a></td></tr>`, service, p.ZoneID, rtype)
		}
		fmt.Fprintf(&out, `<table><tr><th colspan="7">%s Enregistrements</th></tr><tr><th>Nom</th><th>Priorité</th>`+
			`<th>TTL</th><th>Type</th><th>Données</th><th>Record comment</th><th></th></tr>%s</table>`, rtype, rows)
	}
	return out.String()
}

func (p *Portal) formHTML(rtype string, rec *Rec) string {
	var opts, prio, inputs string
	shown := Rec{}
	if rec != nil {
		shown = *rec
		for i, c := range rec.Content {
			inputs += fmt.Sprintf(`<input type="text" name="content[%d]" value="%s" /> <br>`, i, html.EscapeString(c))
		}
	}
	for _, t := range ttls {
		selected := ""
		if rec != nil && t == rec.TTL {
			selected = " selected"
		}
		opts += fmt.Sprintf(`<option value="%d"%s>%d</option>`, t, selected, t)
	}
	if rtype == "MX" || rtype == "SRV" {
		prio = fmt.Sprintf(`<div><label>Priorité</label><input type="text" name="priority" value="%d"/></div>`, shown.Priority)
	}
	return fmt.Sprintf(`<script type="text/javascript">%s;</script><form action="" method="POST">`+
		`<input id="type" type="hidden" name="type" value="%s" /><input type="hidden" name="dom" value="%d" />`+
		`<div class="recordbox"><label>Nom:</label><input type="text" name="name" value="%s" /></div>`+
		`<div class="recordbox"><label>TTL</label><select name="ttl">%s</select></div>%s`+
		`<div class="recordbox"><label>Contenu</label><div id="contentbox">%s</div></div>`+
		`<div class="recordbox"><label>Record comment</label><input type="text" name="comment" value="%s" /></div>`+
		`<button type="submit" name="submit" value="Soumettre">Soumettre</button>`+
		`<input type="hidden" name="security_token" value="%s" /></form>`,
		typesJS, rtype, p.ZoneID, html.EscapeString(shown.Name), opts, prio, inputs, html.EscapeString(shown.Comment), Token)
}
