package portal

import (
	"os"
	"strings"
	"testing"

	"github.com/AzizJabri/oxahost-cli/internal/model"
	"github.com/AzizJabri/oxahost-cli/internal/portal/portaltest"
	"github.com/AzizJabri/oxahost-cli/internal/session"
)

// records opens the zone in a new client, as each run of the CLI does.
func records(t *testing.T, p *portaltest.Portal, store *session.Store) *Records {
	t.Helper()
	p.Reset()
	rm, err := client(t, p.URL, nil, store).Records(ctx, "Example.tn.")
	ok(t, err)
	return rm
}

func loggedInStore(t *testing.T, p *portaltest.Portal) *session.Store {
	t.Helper()
	store := tempStore(t)
	ok(t, client(t, p.URL, nil, store).UseSession(ctx, portaltest.Session(), true))
	return store
}

func TestZoneLocationIsRemembered(t *testing.T) {
	p, _ := setup(t)
	store := loggedInStore(t, p)
	for _, want := range []int{4, 1, 1} { // requests
		recs, err := records(t, p, store).List(ctx, nil, nil)
		if ok(t, err); len(recs) != 6 || len(p.Requests()) != want {
			t.Errorf("%d records in %d requests, want %d", len(recs), len(p.Requests()), want)
		}
	}
	c := client(t, p.URL, nil, store)
	ok(t, c.Logout(ctx))
	if _, err := os.Stat(c.zoneCachePath()); !os.IsNotExist(err) {
		t.Error("remembered after the logout")
	}
}

func TestMovedZoneIsLookedUpAgain(t *testing.T) {
	p, _ := setup(t)
	store := loggedInStore(t, p)
	_, err := records(t, p, store).List(ctx, nil, nil)
	ok(t, err)

	p.ZoneID = 7
	v, err := records(t, p, store).Add(ctx, fields("x", "TXT", "y"))
	if rec(t, v, err); lastPost(t, p).Get("dom") != "7" {
		t.Errorf("written to the old zone: %v", lastPost(t, p))
	}
	_, err = records(t, p, store).List(ctx, nil, nil)
	if ok(t, err); len(p.Requests()) != 1 {
		t.Error("the new location was not remembered")
	}
}

func TestAnotherZoneAtARememberedLocationIsNotTouched(t *testing.T) {
	p, _ := setup(t)
	store := loggedInStore(t, p)
	_, err := records(t, p, store).List(ctx, nil, nil)
	ok(t, err)

	p.ZoneName = "other.tn"
	for _, r := range p.Records {
		r.Name = strings.Replace(r.Name, "example.tn", "other.tn", 1)
	}
	for _, do := range []func(*Records) (any, error){
		func(m *Records) (any, error) { return m.Add(ctx, fields("www", "A", "192.0.2.1")) },
		func(m *Records) (any, error) { return m.Set(ctx, fields("www", "A", "192.0.2.1")) },
		func(m *Records) (any, error) { return m.Update(ctx, "12", nil, change("192.0.2.1", ttl(600))) },
		func(m *Records) (any, error) { return m.Delete(ctx, "12", nil) },
	} {
		client(t, p.URL, nil, store).cacheZones([]model.Zone{{Name: "example.tn", ZoneID: 2, ServiceID: 500,
			ServicePath: "clientarea/services/dns-management/500/"}})
		_, err := do(records(t, p, store))
		check(t, err, model.ErrNotFound, "No DNS zone named 'example.tn'")
		noPosts(t, p)
	}
	if len(p.Records) != 6 {
		t.Error("a record was deleted from another zone")
	}
}

func TestExpiredSessionWithARememberedZone(t *testing.T) {
	p, _ := setup(t)
	store := loggedInStore(t, p)
	_, err := records(t, p, store).List(ctx, nil, nil)
	ok(t, err)
	p.LoggedOut = true
	_, err = records(t, p, store).List(ctx, nil, nil)
	check(t, err, model.ErrSessionExpired, "expired")
}

func TestUnstoredSessionRemembersNothing(t *testing.T) {
	p, c := setup(t)
	_, err := c.Records(ctx, "example.tn")
	ok(t, err)
	p.Reset()
	_, err = client(t, p.URL, portaltest.Session(), nil).Records(ctx, "example.tn")
	if ok(t, err); len(p.Requests()) != 3 {
		t.Errorf("%d requests", len(p.Requests()))
	}
}
