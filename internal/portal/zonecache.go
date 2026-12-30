package portal

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/AzizJabri/oxahost-cli/internal/model"
	"github.com/AzizJabri/oxahost-cli/internal/session"
)

// Finding a zone takes three page views, so where zones live is remembered in
// zones.json next to the session. It is only a hint: Records checks that the page
// it leads to is that of the right zone, and looks the zone up again if not.
// Sessions that are not stored (OXAHOST_COOKIE) do not use it.

type cachedZone struct {
	Name        string `json:"name"`
	ZoneID      int    `json:"zone_id"`
	ServiceID   int    `json:"service_id"`
	ServicePath string `json:"service_path"`
}

func (c *Client) zoneCachePath() string {
	return filepath.Join(filepath.Dir(c.store.Path), "zones.json")
}

func (c *Client) readZoneCache() map[string][]cachedZone {
	all := map[string][]cachedZone{}
	data, err := os.ReadFile(c.zoneCachePath())
	if err != nil || json.Unmarshal(data, &all) != nil || all == nil {
		return map[string][]cachedZone{}
	}
	return all
}

func (c *Client) cachedZone(name string) (model.Zone, bool) {
	if c.store == nil {
		return model.Zone{}, false
	}
	for _, z := range c.readZoneCache()[c.baseURL] {
		if z.Name == name && z.ServicePath != "" {
			return model.Zone{Name: z.Name, ZoneID: z.ZoneID, ServiceID: z.ServiceID, ServicePath: z.ServicePath}, true
		}
	}
	return model.Zone{}, false
}

// cacheZones remembers zones; failing to do so only costs time later.
func (c *Client) cacheZones(zones []model.Zone) {
	if c.store == nil {
		return
	}
	entries := make([]cachedZone, len(zones))
	for i, z := range zones {
		entries[i] = cachedZone{z.Name, z.ZoneID, z.ServiceID, z.ServicePath}
	}
	all := c.readZoneCache()
	all[c.baseURL] = entries
	if data, err := json.MarshalIndent(all, "", "  "); err == nil {
		session.WriteFile(c.zoneCachePath(), data)
	}
}

// forgetZones is for logins and logouts: the next account has other zones.
func (c *Client) forgetZones() error {
	c.zones = nil
	if c.store == nil {
		return nil
	}
	all := c.readZoneCache()
	delete(all, c.baseURL)
	if len(all) > 0 {
		data, err := json.MarshalIndent(all, "", "  ")
		if err != nil {
			return err
		}
		return session.WriteFile(c.zoneCachePath(), data)
	}
	if err := os.Remove(c.zoneCachePath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
