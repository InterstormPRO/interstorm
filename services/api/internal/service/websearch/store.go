package websearchsvc

// Budgets.
//
// Two numbers keep the web tools from becoming the thing that gets a deployment
// blocked: a per-minute rate, because every agent shares this stand's egress
// address, and a per-day count of pages saved into a knowledge base, because a
// saved page is refetched forever and is therefore the one web action with a
// cost that outlives the conversation.
//
// Redis holds both when it is configured, so a restart does not hand an agent a
// fresh budget mid-abuse and two API replicas do not each allow twelve searches.
// The in-process store is the development fallback and the test double.

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// MemoryStore keeps budgets for one process.
type MemoryStore struct {
	mu      sync.Mutex
	windows map[string]*countWindow
	saves   map[string]int
	now     func() time.Time
}

type countWindow struct {
	count   int
	resetAt time.Time
}

// NewMemoryStore returns an empty budget keeper.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		windows: map[string]*countWindow{},
		saves:   map[string]int{},
		now:     time.Now,
	}
}

// Allow spends one unit of a per-minute budget.
func (m *MemoryStore) Allow(ctx context.Context, key string, perMinute int) bool {
	_ = ctx
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	w, ok := m.windows[key]
	if !ok || now.After(w.resetAt) {
		w = &countWindow{resetAt: now.Add(time.Minute)}
		m.windows[key] = w
	}
	if w.count >= perMinute {
		return false
	}
	w.count++
	// Cheap housekeeping: a stand with a thousand agents should not hold a
	// thousand expired windows forever.
	if len(m.windows) > 4096 {
		for k, other := range m.windows {
			if now.After(other.resetAt) {
				delete(m.windows, k)
			}
		}
	}
	return true
}

// SavesToday returns how many pages this agent stored since UTC midnight.
func (m *MemoryStore) SavesToday(ctx context.Context, agentID uuid.UUID) (int, error) {
	_ = ctx
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.saves[saveKey(agentID, m.now())], nil
}

// RecordSave adds one to today's count.
func (m *MemoryStore) RecordSave(ctx context.Context, agentID uuid.UUID) error {
	_ = ctx
	m.mu.Lock()
	defer m.mu.Unlock()
	key := saveKey(agentID, m.now())
	m.saves[key]++
	if len(m.saves) > 4096 {
		// Only today's key matters, so the rest can go.
		keep := key
		for k := range m.saves {
			if k != keep {
				delete(m.saves, k)
			}
		}
	}
	return nil
}

// saveKey is the day-scoped counter name. Carrying the date is what makes the
// budget reset at midnight without a timer anywhere.
func saveKey(agentID uuid.UUID, at time.Time) string {
	return agentID.String() + ":" + at.UTC().Format("2006-01-02")
}

// RedisStore keeps the same budgets across processes. A Redis failure is
// reported as "allowed": the budget exists to protect a third party's rate limit,
// and a cache outage must not turn into an agent that cannot answer a question.
type RedisStore struct {
	rdb    *redis.Client
	prefix string
	now    func() time.Time
}

// NewRedisStore returns a store over the shared client, under its own key
// namespace so it cannot collide with another feature's counters.
func NewRedisStore(rdb *redis.Client) *RedisStore {
	return &RedisStore{rdb: rdb, prefix: "interstorm:websearch:", now: time.Now}
}

// Allow spends one unit of a per-minute budget.
func (r *RedisStore) Allow(ctx context.Context, key string, perMinute int) bool {
	name := r.prefix + "rl:" + key
	count, err := r.rdb.Incr(ctx, name).Result()
	if err != nil {
		return true
	}
	if count == 1 {
		// Set the window on the first hit only; an Expire on every call would
		// slide the window forever and never let the budget refill.
		if err := r.rdb.Expire(ctx, name, time.Minute).Err(); err != nil {
			return true
		}
	}
	return count <= int64(perMinute) //nolint:gosec // a counter that fits a minute.
}

// SavesToday returns how many pages this agent stored since UTC midnight.
func (r *RedisStore) SavesToday(ctx context.Context, agentID uuid.UUID) (int, error) {
	raw, err := r.rdb.Get(ctx, r.prefix+"save:"+saveKey(agentID, r.now())).Result()
	if err == redis.Nil {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("websearch: read the daily save count: %w", err)
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, nil
	}
	return n, nil
}

// RecordSave adds one to today's count, with the day's remaining seconds as TTL
// so an idle agent leaves no keys behind.
func (r *RedisStore) RecordSave(ctx context.Context, agentID uuid.UUID) error {
	name := r.prefix + "save:" + saveKey(agentID, r.now())
	count, err := r.rdb.Incr(ctx, name).Result()
	if err != nil {
		return fmt.Errorf("websearch: record the daily save: %w", err)
	}
	if count == 1 {
		next := r.now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
		if err := r.rdb.Expire(ctx, name, next.Sub(r.now())).Err(); err != nil {
			return nil
		}
	}
	return nil
}
