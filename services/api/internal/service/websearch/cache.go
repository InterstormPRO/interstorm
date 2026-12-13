package websearchsvc

// The result cache.
//
// A conversation searches the same fact twice in a row more often than it
// doesn't, and an engine that is asked the same question twice within a minute
// starts treating the address as a scraper. So an identical query is answered
// from memory for a short window, in this process only: Redis would make the
// budget outlive a restart, but it would also make a stale answer survive a
// provider change the administrator just made, and 15 minutes of that is worth
// more than the saved request.

import (
	"strconv"
	"strings"
	"sync"
	"time"

	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
	"github.com/InterstormPRO/interstorm/services/api/internal/websearch"
)

// cacheEntry is one remembered search.
type cacheEntry struct {
	results   []websearchdom.Result
	expiresAt time.Time
}

// queryCache is a bounded, expiring, in-process memo keyed by everything that
// could change an answer: the provider, the knobs that change what it shows, the
// query and the two counts.
type queryCache struct {
	mu     sync.Mutex
	window time.Duration
	max    int
	items  map[string]*cacheEntry
	order  []string
	now    func() time.Time
}

func newQueryCache(max int, ttl time.Duration) *queryCache {
	if max <= 0 {
		max = websearchdom.CacheMaxEntries
	}
	if ttl <= 0 {
		ttl = websearchdom.CacheTTL
	}
	return &queryCache{max: max, window: ttl, items: map[string]*cacheEntry{}, now: time.Now}
}

// get returns a remembered search, dropping the entry when it has expired.
func (c *queryCache) get(key string) ([]websearchdom.Result, bool) {
	if c == nil || key == "" {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.items[key]
	if !ok {
		return nil, false
	}
	if c.now().After(entry.expiresAt) {
		c.drop(key)
		return nil, false
	}
	// A copy, so a caller that fills in fetched page text cannot write into what
	// the next caller reads.
	out := make([]websearchdom.Result, len(entry.results))
	copy(out, entry.results)
	return out, true
}

// set remembers one search, evicting the oldest entry when the bound is reached.
func (c *queryCache) set(key string, results []websearchdom.Result) {
	if c == nil || key == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.items[key]; !exists && len(c.items) >= c.max {
		// FIFO rather than LRU: the eviction cost is one extra engine call, and
		// a linked list to maintain is not worth that.
		if len(c.order) > 0 {
			c.drop(c.order[0])
		}
	}
	if _, exists := c.items[key]; !exists {
		c.order = append(c.order, key)
	}
	stored := make([]websearchdom.Result, len(results))
	copy(stored, results)
	c.items[key] = &cacheEntry{results: stored, expiresAt: c.now().Add(c.window)}
}

// drop removes one entry from both indexes. The caller holds the lock.
func (c *queryCache) drop(key string) {
	delete(c.items, key)
	for i, k := range c.order {
		if k == key {
			c.order = append(c.order[:i], c.order[i+1:]...)
			break
		}
	}
}

// invalidate clears everything. The settings page calls it after saving, so an
// administrator who switches provider sees the new engine's answer immediately
// instead of the old one's cache.
func (c *queryCache) invalidate() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items = map[string]*cacheEntry{}
	c.order = nil
}

// cacheKey is the memo's identity. The provider is taken from the resolved row,
// so a key never mixes two engines' answers.
func cacheKey(settings *websearchdom.Settings, query string, top, fetchTop int) string {
	if settings == nil {
		settings = &websearchdom.Settings{Provider: websearchdom.ProviderDDG}
	}
	parts := []string{
		websearch.ProviderOf(settings),
		settings.DDGLocale,
		settings.SearXNGBaseURL,
		settings.SearXNGLanguages,
		settings.YandexIndex,
		// Lowercased: "OpenStax" and "openstax" are one query to an engine and
		// were two entries here, doubling the traffic for a typo.
		strings.ToLower(strings.Join(strings.Fields(query), " ")),
	}
	parts = append(parts, strconv.Itoa(top), strconv.Itoa(fetchTop))
	return strings.Join(parts, "\x1f")
}
