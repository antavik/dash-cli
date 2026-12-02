package dash

import (
	"hash/maphash"
	"sync"
)

// pageCache holds one converted page's Markdown, so paging through it costs
// one conversion, not one per chunk (design §10.1). It never saves a request:
// an entry is used only if the refetched body's length and digest match. One
// entry bounds memory to one page.
type pageCache struct {
	// seed is set once by newPageCache and read without the lock.
	seed maphash.Seed

	// mu guards the entry: key is the checked URL and anchor ("" when empty);
	// sum and n are the digest and length of the body md came from.
	mu  sync.Mutex
	key string
	sum uint64
	n   int
	md  string
}

func newPageCache() *pageCache {
	return &pageCache{seed: maphash.MakeSeed()}
}

// digest takes no lock; hash before get or put to keep the lock short.
func (c *pageCache) digest(body []byte) uint64 {
	return maphash.Bytes(c.seed, body)
}

// get returns key's Markdown if it came from a body with digest sum and
// length n. An empty cache misses for every key, "" included.
func (c *pageCache) get(key string, sum uint64, n int) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.key == "" || key != c.key || sum != c.sum || n != c.n {
		return "", false
	}
	return c.md, true
}

func (c *pageCache) put(key string, sum uint64, n int, md string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.key, c.sum, c.n, c.md = key, sum, n, md
}

// drop clears the entry only if it is key's; another key's entry may belong
// to a read still in progress.
func (c *pageCache) drop(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.key == key {
		c.key, c.sum, c.n, c.md = "", 0, 0, ""
	}
}
