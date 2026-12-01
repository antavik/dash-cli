package dash

import (
	"hash/maphash"
	"sync"
)

// pageCache holds the Markdown of one converted page, so that an agent
// paging through a long page pays for one conversion instead of one per
// chunk (design §10.1). It never saves a request: LoadPage fetches the page on
// every call and uses an entry only when the fetched body has the length
// and the digest of the body it was converted from, so a changed page is
// converted again. One entry is enough for the usual pattern, one page read
// chunk by chunk, and bounds the memory to one page's Markdown.
type pageCache struct {
	// seed keys digest. It is set once by newPageCache and read without
	// the lock.
	seed maphash.Seed

	// mu guards the entry: key is the checked URL and anchor ("" when
	// there is no entry), sum and n are the digest and length of the body
	// md was converted from.
	mu  sync.Mutex
	key string
	sum uint64
	n   int
	md  string
}

// newPageCache returns an empty cache with a fresh seed.
func newPageCache() *pageCache {
	return &pageCache{seed: maphash.MakeSeed()}
}

// digest returns the digest of a page body. It takes no lock, so callers
// hash the body before get or put and keep the lock short.
func (c *pageCache) digest(body []byte) uint64 {
	return maphash.Bytes(c.seed, body)
}

// get returns the Markdown cached for key when the entry was converted from
// a body of digest sum and length n. An empty cache misses for every key,
// "" included.
func (c *pageCache) get(key string, sum uint64, n int) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.key == "" || key != c.key || sum != c.sum || n != c.n {
		return "", false
	}
	return c.md, true
}

// put replaces the one entry with md, converted from a body of digest sum
// and length n for key.
func (c *pageCache) put(key string, sum uint64, n int, md string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.key, c.sum, c.n, c.md = key, sum, n, md
}

// drop clears the entry when it is key's, so the Markdown is not kept past
// the last chunk. Another key's entry stays: it may belong to a read still
// in progress.
func (c *pageCache) drop(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.key == key {
		c.key, c.sum, c.n, c.md = "", 0, 0, ""
	}
}
