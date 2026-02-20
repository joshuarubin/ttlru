// Package ttlru provides a simple, goroutine-safe cache with a fixed number
// of entries. Each entry has a per-cache defined TTL. By default, this TTL is
// reset on both modification and access to the value; use [WithoutReset] to
// disable this. As a result, if the cache is full and no items have expired,
// when adding a new item, the item with the soonest expiration will be evicted.
//
// It is based on the LRU implementation in golang-lru:
// github.com/hashicorp/golang-lru
//
// Which in turn is based on the LRU implementation in groupcache:
// github.com/golang/groupcache/lru
package ttlru

import (
	"errors"
	"sync"
	"time"
)

type entry[K comparable, V any] struct {
	key     K
	value   V
	expires time.Time
	prev    *entry[K, V]
	next    *entry[K, V]
}

// Cache is a thread-safe, fixed-capacity cache with optional per-entry TTL.
type Cache[K comparable, V any] interface {
	// Set a key with value to the cache. Returns true if an item was
	// evicted.
	Set(key K, value V) bool

	// Get an item from the cache by key. Returns the value if it exists,
	// and a bool stating whether or not it existed.
	Get(key K) (V, bool)

	// Keys returns a slice of all the keys in the cache.
	Keys() []K

	// Len returns the number of non-expired items in the cache.
	Len() int

	// Cap returns the total number of items the cache can retain.
	Cap() int

	// Purge removes all items from the cache.
	Purge()

	// Del deletes an item from the cache by key. Returns if an item was
	// actually deleted.
	Del(key K) bool
}

type options struct {
	ttl     time.Duration
	noReset bool
}

// Option configures a [Cache]. Options are applied during [New].
type Option func(*options)

// WithTTL sets the time-to-live for cache entries. A zero TTL means entries
// never expire automatically. A negative TTL causes [New] to return an error.
func WithTTL(val time.Duration) Option {
	return func(o *options) {
		o.ttl = val
	}
}

// WithoutReset prevents [Cache.Get] and [Cache.Set] (for existing keys) from
// resetting an entry's TTL. By default, accessing or modifying an entry resets
// its expiration timer.
func WithoutReset() Option {
	return func(o *options) {
		o.noReset = true
	}
}

type cache[K comparable, V any] struct {
	options
	cap   int
	len   int
	items map[K]*entry[K, V]
	head  *entry[K, V] // oldest (evict from here)
	tail  *entry[K, V] // newest (insert/move here)
	// mu is a plain Mutex rather than RWMutex because most read operations
	// mutate state: Get moves entries (when noReset is false) and may delete
	// expired ones, while Len and Keys sweep expired entries.
	mu           sync.Mutex
	reaper       *time.Timer
	reaperTarget time.Time // expiration the current reaper is targeting
	reaperGen    uint64    // incremented on each schedule; detects stale callbacks
}

// New creates a new [Cache] with the given capacity. Use [WithTTL] to set entry
// expiration and [WithoutReset] to prevent access from resetting the TTL.
// Returns an error if cap is not positive or if an invalid option is provided.
func New[K comparable, V any](cap int, opts ...Option) (Cache[K, V], error) {
	c := cache[K, V]{cap: cap}

	for _, opt := range opts {
		opt(&c.options)
	}

	if c.cap <= 0 {
		return nil, errors.New("ttlru: cap must be positive")
	}

	if c.ttl < 0 {
		return nil, errors.New("ttlru: ttl must not be negative")
	}

	c.items = make(map[K]*entry[K, V], cap)

	return &c, nil
}

// pushBack appends an entry to the tail of the list. Caller must hold mu.
func (c *cache[K, V]) pushBack(e *entry[K, V]) {
	e.prev = c.tail
	e.next = nil
	if c.tail != nil {
		c.tail.next = e
	} else {
		c.head = e
	}
	c.tail = e
	c.len++
}

// remove unlinks an entry from the list. Caller must hold mu.
func (c *cache[K, V]) remove(e *entry[K, V]) {
	if e.prev != nil {
		e.prev.next = e.next
	} else {
		c.head = e.next
	}
	if e.next != nil {
		e.next.prev = e.prev
	} else {
		c.tail = e.prev
	}
	e.prev = nil
	e.next = nil
	c.len--
}

// moveToBack unlinks an entry and re-appends it to the tail. Caller must hold mu.
func (c *cache[K, V]) moveToBack(e *entry[K, V]) {
	if c.tail == e {
		return
	}
	c.remove(e)
	c.pushBack(e)
}

// resetEntryTTL updates the entry's expiration and moves it to the back of
// the list. Caller must hold mu.
func (c *cache[K, V]) resetEntryTTL(e *entry[K, V], now time.Time) {
	if c.ttl > 0 {
		e.expires = now.Add(c.ttl)
	}
	c.moveToBack(e)
}

// unlinkAndDelete removes an entry from the list and map. Caller must hold mu
// and is responsible for calling rescheduleIfHeadChanged after mutations complete.
func (c *cache[K, V]) unlinkAndDelete(e *entry[K, V]) {
	c.remove(e)
	delete(c.items, e.key)
}

// rescheduleIfHeadChanged calls scheduleReaper when the head entry differs from
// oldHead. Caller must hold mu.
func (c *cache[K, V]) rescheduleIfHeadChanged(oldHead *entry[K, V]) {
	if c.head != oldHead {
		c.scheduleReaper()
	}
}

// tryUpdateEntry attempts to update the value of an existing entry. It returns
// true if the update succeeded. It returns false when noReset is true and the
// entry has already expired, indicating the caller should remove and replace the
// entry. Caller must hold mu and is responsible for calling
// rescheduleIfHeadChanged after mutations complete.
func (c *cache[K, V]) tryUpdateEntry(ent *entry[K, V], value V, now time.Time) bool {
	if c.noReset && !c.isValid(ent, now) {
		return false
	}
	ent.value = value
	if !c.noReset {
		c.resetEntryTTL(ent, now)
	}
	return true
}

// stopReaper stops and clears the reaper timer. Caller must hold mu.
func (c *cache[K, V]) stopReaper() {
	if c.reaper != nil {
		c.reaper.Stop()
		c.reaper = nil
		c.reaperTarget = time.Time{}
	}
}

// scheduleReaper ensures a reaper timer is scheduled to fire when the head
// entry expires. It avoids unnecessary timer churn by skipping rescheduling
// when the current timer already targets an earlier or equal expiration. A
// generation counter detects stale callbacks from superseded timers so they
// exit without interfering with newer timers. Caller must hold mu.
func (c *cache[K, V]) scheduleReaper() {
	if c.ttl <= 0 || c.head == nil {
		c.stopReaper()
		return
	}

	target := c.head.expires
	if c.reaper != nil && !target.Before(c.reaperTarget) {
		// Current timer targets an earlier or equal expiration; keep it.
		return
	}

	c.stopReaper()

	c.reaperTarget = target
	c.reaperGen++
	gen := c.reaperGen
	delay := max(time.Until(target), 0)

	c.reaper = time.AfterFunc(delay, func() {
		c.mu.Lock()
		defer c.mu.Unlock()

		if gen != c.reaperGen {
			return // stale callback; a newer reaper has been scheduled
		}

		c.sweepExpired(c.now())
		c.reaper = nil
		c.reaperTarget = time.Time{}
		c.scheduleReaper()
	})
}

// isValid reports whether an entry has not expired. Entries in a cache with
// zero TTL never expire.
func (c *cache[K, V]) isValid(e *entry[K, V], now time.Time) bool {
	return c.ttl == 0 || now.Before(e.expires)
}

// now returns the current time when TTL-based expiration is enabled, or the
// zero time when TTL is zero (entries never expire). Caller must hold mu.
func (c *cache[K, V]) now() time.Time {
	if c.ttl > 0 {
		return time.Now()
	}
	return time.Time{}
}

// sweepExpired removes expired entries from the head of the list. Since
// entries are ordered by expiration time, iteration stops at the first
// non-expired entry. Caller must hold mu and is responsible for calling
// rescheduleIfHeadChanged after mutations complete.
func (c *cache[K, V]) sweepExpired(now time.Time) {
	if c.ttl == 0 {
		return
	}
	for c.head != nil && !c.isValid(c.head, now) {
		c.unlinkAndDelete(c.head)
	}
}

// Set adds or updates a key-value pair in the cache. Returns true if an
// existing entry was evicted to make room for a new key. If the key already
// exists and is valid, its value is updated in place (and its TTL is reset
// unless [WithoutReset] was used).
func (c *cache[K, V]) Set(key K, value V) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now()
	oldHead := c.head
	defer func() { c.rescheduleIfHeadChanged(oldHead) }()

	if ent, ok := c.items[key]; ok {
		if c.tryUpdateEntry(ent, value, now) {
			return false
		}
		// Entry expired in noReset mode; remove and fall through to
		// insert a fresh entry with a new TTL.
		c.unlinkAndDelete(ent)
	}

	// Evict oldest if at capacity
	evict := c.len == c.cap
	if evict {
		c.unlinkAndDelete(c.head)
	}

	ent := &entry[K, V]{
		key:   key,
		value: value,
	}
	if c.ttl > 0 {
		ent.expires = now.Add(c.ttl)
	}
	c.pushBack(ent)
	c.items[key] = ent

	return evict
}

// Get retrieves a value by key. Returns the value and true if found and not
// expired. When [WithoutReset] was not used, accessing an entry resets its TTL
// and moves it to the back of the eviction list.
func (c *cache[K, V]) Get(key K) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now()
	oldHead := c.head
	defer func() { c.rescheduleIfHeadChanged(oldHead) }()

	if ent, ok := c.items[key]; ok {
		if c.isValid(ent, now) {
			if !c.noReset {
				c.resetEntryTTL(ent, now)
			}
			return ent.value, true
		}
		c.unlinkAndDelete(ent)
	}

	var zero V
	return zero, false
}

// Keys returns a slice of all non-expired keys in the cache, ordered from
// oldest to newest. Expired entries at the head are swept before collecting
// keys.
func (c *cache[K, V]) Keys() []K {
	c.mu.Lock()
	defer c.mu.Unlock()

	oldHead := c.head
	c.sweepExpired(c.now())
	c.rescheduleIfHeadChanged(oldHead)

	keys := make([]K, 0, c.len)
	for e := c.head; e != nil; e = e.next {
		keys = append(keys, e.key)
	}

	return keys
}

// Len returns the number of non-expired items in the cache.
func (c *cache[K, V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	oldHead := c.head
	c.sweepExpired(c.now())
	c.rescheduleIfHeadChanged(oldHead)

	return c.len
}

// Cap returns the total number of items the cache can retain. The capacity is
// fixed at creation time and never changes.
func (c *cache[K, V]) Cap() int {
	return c.cap
}

// Purge removes all items from the cache and stops the reaper timer.
func (c *cache[K, V]) Purge() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.stopReaper()
	// Invalidate any in-flight reaper callback that acquired the lock
	// concurrently.
	c.reaperGen++

	c.head = nil
	c.tail = nil
	c.len = 0
	c.items = make(map[K]*entry[K, V], c.cap)
}

// Del removes the entry for key from the cache. Returns true if the key was
// present.
func (c *cache[K, V]) Del(key K) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	ent, ok := c.items[key]
	if !ok {
		return false
	}

	oldHead := c.head
	c.unlinkAndDelete(ent)
	c.rescheduleIfHeadChanged(oldHead)

	return true
}
