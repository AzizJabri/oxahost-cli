package portal

import (
	"reflect"
	"strings"
	"testing"
)

func TestTreeNesting(t *testing.T) {
	doc := parseHTML(`<div><p>a<br>b<img src=x>c</p></b><table><form><tr><td> x <i>y</i>` + "\n" + ` z</td></tr>` +
		`<tr><td><input name=q value="1 &amp; 2"></table></form><script>var s="<td>no</td>";</script>&eacute;&nbsp;end</div>tail`)
	if got := doc.find(tag("div")).line(); got != "a b c x y z é end" {
		t.Errorf("text: %q", got)
	}
	form := doc.find(tag("form"))
	if form == nil || form.find(named("input", "q")).get("value") != "1 & 2" {
		t.Error("a form inside a table must keep its fields")
	}
	if doc.children[len(doc.children)-1].text != "tail" {
		t.Error("the outer div was not closed")
	}
}

func TestText(t *testing.T) {
	for in, want := range map[string]string{
		"a  b":                        "a  b",
		" a \n\n  b ":                 "a b",
		"a<br>\nb":                    "a b",
		"<span>\n v=1;  p=2\n</span>": "v=1;  p=2",
	} {
		if got := parseHTML("<td>" + in + "</td>").find(tag("td")).value(); got != want {
			t.Errorf("value(%q) = %q, want %q", in, got, want)
		}
	}
	area := parseHTML("<textarea name=x>\n a &lt;b&gt;\n</textarea>").find(tag("textarea"))
	if got := area.formValue(); got != " a <b>\n" {
		t.Errorf("textarea: %q", got)
	}
}

func TestIsLoggedIn(t *testing.T) {
	for page, want := range map[string]bool{
		`<a href="?action=logout&amp;security_token=ab12">x</a>`:                                       true,
		`<a href="?cmd=x&action=logout&security_token=ab12">x</a>`:                                     true,
		`<a href="?cmd=login&amp;languagechange=English&amp;security_token=ab12">x</a>`:                false,
		`action=logout ?action=logout&x=1`:                                                             false,
		`?action=logoutsecurity_token=`:                                                                false,
		`xaction=logout&security_token=1 <a href="/?action=logout&amp;security_token=ab12">x</a> more`: true,
		``: false,
	} {
		if got := isLoggedIn(page); got != want {
			t.Errorf("%s: got %v", page, got)
		}
	}
}

func TestRelativeName(t *testing.T) {
	for _, c := range [][3]string{
		{"www.example.tn.", "example.tn", "www"},
		{"example.tn.", "example.tn", "@"},
		{"", "example.tn", "@"},
		{"a.b.example.tn", "example.tn.", "a.b"},
		{"WWW.Example.tn", "example.tn", "www"},
		{"wwwexample.tn", "example.tn", "wwwexample.tn"},
	} {
		if got := relativeName(c[0], c[1]); got != c[2] {
			t.Errorf("%v: got %q", c, got)
		}
	}
}

func TestParseMessages(t *testing.T) {
	page := `<div class="mb-4 bg-danger-soft text-danger"><b>Bad</b> IP</div><p class="error">Oops</p>` +
		`<span class="text-danger">*</span><div id="errors"></div><div class="alert">` + strings.Repeat("x", 600) + `</div>`
	if got := parseMessages(page); !reflect.DeepEqual(got, []string{"Bad IP", "Oops"}) {
		t.Errorf("got %q", got)
	}
}

func TestZoneNameFromAnotherColumn(t *testing.T) {
	page := `<tr><td>Example.tn</td><td><a href="x/&amp;act=dns_manage&amp;domain_id=3">Gérer la zone</a></td></tr>` +
		`<tr><td><a href="x/&amp;act=dns_manage&amp;domain_id=3">example.tn</a></td></tr>`
	zones := parseZones(page, 9, "p")
	if len(zones) != 1 || zones[0].Name != "example.tn" || zones[0].ZoneID != 3 || zones[0].ServiceID != 9 {
		t.Errorf("got %+v", zones)
	}
}
