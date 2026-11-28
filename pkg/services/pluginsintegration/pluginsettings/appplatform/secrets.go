package appplatform

import (
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
)

// decryptedTTL matches how long the legacy plugin context keeps settings, and
// the settings API its decrypted values.
const decryptedTTL = 5 * time.Second

// decryptedCache keeps the decrypted secure values of each plugin's settings
// per org, since plugin contexts ask for them on every request. An entry is
// reused only for the same secure value names, which change whenever a value
// does, and for at most decryptedTTL.
type decryptedCache struct {
	mu      sync.Mutex
	entries map[string]decryptedEntry
}

type decryptedEntry struct {
	names   string
	expires time.Time
	values  map[string]string
}

func (c *decryptedCache) get(ps *pluginsettings.DTO, decrypt func(*pluginsettings.DTO) (map[string]string, error)) (map[string]string, error) {
	key := strconv.FormatInt(ps.OrgID, 10) + "/" + ps.PluginID
	names := secureValueNames(ps)
	now := time.Now()

	c.mu.Lock()
	entry, ok := c.entries[key]
	c.mu.Unlock()
	if ok && entry.names == names && now.Before(entry.expires) {
		return entry.values, nil
	}

	values, err := decrypt(ps)
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]decryptedEntry{}
	}
	// Expired entries are dropped, so decrypted values do not outlive the TTL
	// for plugins no one asks about again.
	for k, e := range c.entries {
		if !now.Before(e.expires) {
			delete(c.entries, k)
		}
	}
	c.entries[key] = decryptedEntry{names: names, expires: now.Add(decryptedTTL), values: values}
	return values, nil
}

func secureValueNames(ps *pluginsettings.DTO) string {
	pairs := make([]string, 0, len(ps.SecureJSONData))
	for key, name := range ps.SecureJSONData {
		pairs = append(pairs, key+"="+string(name))
	}
	slices.Sort(pairs)
	return strings.Join(pairs, ",")
}
