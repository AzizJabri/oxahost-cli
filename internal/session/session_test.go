package session

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const base = "https://my.oxahost.tn"

func TestStoreRoundTrip(t *testing.T) {
	s := &Store{filepath.Join(t.TempDir(), "sub", "session.json")}
	if s.Cookie(base) != nil || s.Tokens(base) != nil {
		t.Fatal("an empty store must have no sessions")
	}
	c := NewCookie("abc", "UA/1")
	if err := s.SaveCookie(base+"/", c); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveTokens(base, &Tokens{Token: "T", Refresh: "R"}); err != nil {
		t.Fatal(err)
	}
	if got := s.Cookie(base); got == nil || *got != *c {
		t.Errorf("cookie not kept")
	}
	if got := s.Tokens(base); got == nil || got.Refresh != "R" {
		t.Errorf("tokens not kept")
	}
	if fi, _ := os.Stat(s.Path); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("mode is %v", fi.Mode())
	}
	entries, _ := os.ReadDir(filepath.Dir(s.Path))
	if len(entries) != 1 {
		t.Errorf("temporary files left: %v", entries)
	}
	s.ClearCookie(base)
	if s.Cookie(base) != nil || s.Tokens(base) == nil {
		t.Error("clearing one session must keep the other")
	}
	s.ClearTokens(base)
	if _, err := os.Stat(s.Path); !os.IsNotExist(err) {
		t.Error("an empty store should be deleted")
	}
}

func TestReadsFilesOfThePythonVersion(t *testing.T) {
	s := &Store{filepath.Join(t.TempDir(), "session.json")}
	os.WriteFile(s.Path, []byte(`{
  "clientarea:https://my.oxahost.tn": {"cookie": "c", "user_agent": "UA", "cookie_name": "SESSIDc499", "captured_at": 1},
  "https://my.oxahost.tn/api": {"token": "t", "refresh": null, "expires_at": null, "refresh_expires_at": null}
}`), 0o600)
	if c := s.Cookie(base); c == nil || c.Value != "c" || c.UserAgent != "UA" || c.CapturedAt != 1 {
		t.Error("cookie not read")
	}
	if tk := s.Tokens(base + "/api"); tk == nil || tk.Token != "t" || tk.Refresh != "" {
		t.Error("tokens not read")
	}
}

func TestUnreadableStoreIsTreatedAsEmpty(t *testing.T) {
	s := &Store{filepath.Join(t.TempDir(), "session.json")}
	for _, bad := range []string{"\xff\xfe not json", "null", "[]", `{"` + base + `": {"surprise": 1}}`, `{"` + base + `": 5}`} {
		os.WriteFile(s.Path, []byte(bad), 0o600)
		if s.Tokens(base) != nil || s.Cookie(base) != nil {
			t.Errorf("%q: expected no session", bad)
		}
		if err := s.SaveCookie(base, NewCookie("x", "y")); err != nil || s.Cookie(base) == nil {
			t.Errorf("%q: could not save over it: %v", bad, err)
		}
	}
}

func TestSecretsStayOutOfFormatting(t *testing.T) {
	c, tk := NewCookie("s3cret", "UA"), &Tokens{Token: "s3cret", Refresh: "s3cret"}
	for _, f := range []string{"%v", "%+v", "%#v", "%s"} {
		if out := fmt.Sprintf(f+f+f+f, c, tk, *c, *tk); strings.Contains(out, "s3cret") {
			t.Errorf("%s leaks: %s", f, out)
		}
	}
}
