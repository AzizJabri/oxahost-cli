package model

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestDecodeJSONKeepsOrderAndNumbers(t *testing.T) {
	in := `{"z":1,"a":[1.50,"x\/y",null,true,{}],"m":{"b":"é","a":12345678901234567890}}`
	v, err := DecodeJSON([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	out, err := v.(Object).MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	var compact json.RawMessage = out
	got, _ := json.Marshal(compact)
	want := `{"z":1,"a":[1.50,"x/y",null,true,{}],"m":{"b":"é","a":12345678901234567890}}`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	for _, bad := range []string{``, `{`, `{"a":1} x`, `[1,`, `<html>`} {
		if _, err := DecodeJSON([]byte(bad)); err == nil {
			t.Errorf("%q: expected an error", bad)
		}
	}
}

func TestContentString(t *testing.T) {
	for _, c := range []struct {
		in   any
		want string
	}{{nil, ""}, {"a  b", "a  b"}, {[]any{json.Number("5"), "x"}, "5 x"}} {
		if got := (Record{Content: c.in}).ContentString(); got != c.want {
			t.Errorf("%v: got %q", c.in, got)
		}
	}
}

func TestErrorKinds(t *testing.T) {
	err := Errorf(ErrSessionExpired, "gone %d", 1)
	if err.Error() != "gone 1" || !errors.Is(err, ErrSessionExpired) || !errors.Is(err, ErrAuth) {
		t.Errorf("unexpected: %v", err)
	}
}
