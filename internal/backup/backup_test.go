package backup

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AzizJabri/oxahost-cli/internal/model"
)

func zone(www string) []model.Record {
	return []model.Record{
		{ID: "1", Name: "@", Type: "SOA", Content: "ns1 1"},
		{ID: "2", Name: "www", Type: "A", Content: www, TTL: model.Ptr(600), Comment: model.Ptr("é <b>")},
	}
}

func TestAutoBackups(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var names []string
	for i := range keep + 5 {
		name, err := SaveAuto("Example.tn.", zone(fmt.Sprint("192.0.2.", i)))
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	last := names[len(names)-1]
	if same, err := SaveAuto("example.tn", zone(fmt.Sprint("192.0.2.", keep+4))); err != nil || same != last {
		t.Errorf("an unchanged zone was saved again: %s, %v", same, err)
	}
	list, err := ListAuto("example.tn")
	if err != nil || len(list) != keep || list[0].Name != last || list[keep-1].Name != names[5] {
		t.Fatalf("%d backups, %v", len(list), err)
	}
	for _, ref := range []string{last, last + ".json", list[0].Path} {
		f, err := Load("example.tn", ref)
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Models()[1]; got.ID != "" || got.Content != "192.0.2.54" || *got.TTL != 600 || *got.Comment != "é <b>" {
			t.Errorf("%+v", got)
		}
	}
	if list, err := ListAuto("other.tn"); err != nil || len(list) != 0 {
		t.Errorf("%v, %v", list, err)
	}
	for _, domain := range []string{"../x", "a/b", `a\b`, "", ".."} {
		if _, err := SaveAuto(domain, zone("192.0.2.1")); err == nil {
			t.Errorf("%q was accepted", domain)
		}
	}
}

func TestUnusableBackups(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if _, err := New("example.tn", zone("192.0.2.1")[1:]); err == nil {
		t.Error("a zone without SOA was accepted")
	}
	f, err := New("example.tn", zone("192.0.2.1"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "b.json")
	if err := f.Create(path); err != nil {
		t.Fatal(err)
	}
	if f.Create(path) == nil {
		t.Error("a file was replaced")
	}
	good, _ := os.ReadFile(path)
	load := func(domain, content, want string) {
		t.Helper()
		os.WriteFile(path, []byte(content), 0o600)
		if _, err := Load(domain, path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v, want %s", err, want)
		}
	}
	load("other.tn", string(good), "is a backup of example.tn")
	load("example.tn", string(good[:len(good)/2]), "not a usable backup")
	load("example.tn", `[]`, "not a usable backup")
	load("example.tn", `{}`, "not made by")
	load("example.tn", strings.Replace(string(good), `"version": 1`, `"version": 2`, 1), "newer version")
	load("example.tn", strings.Replace(string(good), `"SOA"`, `"TXT"`, 1), "incomplete")
	load("example.tn", strings.Replace(string(good), `"192.0.2.1"`, `" "`, 1), "record 2")
	if _, err := Load("example.tn", "nothing"); err == nil || !strings.Contains(err.Error(), "There is no backup") {
		t.Error(err)
	}
}
