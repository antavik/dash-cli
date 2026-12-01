package dash

import (
	"sync"
	"testing"
)

// TestPageCacheHit checks that an entry put under key, digest and length is
// returned by get with exactly those three.
func TestPageCacheHit(t *testing.T) {
	c := newPageCache()
	body := []byte("<html><body><p>page</p></body></html>")
	sum := c.digest(body)
	c.put("k", sum, len(body), "page md")

	md, ok := c.get("k", c.digest(body), len(body))
	if !ok || md != "page md" {
		t.Errorf("get(same key, digest, length) = %q, %v; want %q, true", md, ok, "page md")
	}
}

// TestPageCacheMiss checks every way get must miss: an empty cache (even for
// the empty key, which marks "no entry"), another key, another length, and
// the same key and length with other bytes (another digest).
func TestPageCacheMiss(t *testing.T) {
	body := []byte("<p>alpha</p>")
	other := []byte("<p>gamma</p>") // same length, other bytes
	if len(body) != len(other) {
		t.Fatalf("test bodies differ in length (%d, %d): the digest row needs equal lengths", len(body), len(other))
	}
	tests := []struct {
		name  string
		fill  bool // put ("k", digest(body), len(body)) first
		key   string
		input []byte
		n     int
	}{
		{"empty cache", false, "k", body, len(body)},
		{"empty cache, empty key", false, "", nil, 0},
		{"other key", true, "k2", body, len(body)},
		{"other length", true, "k", body, len(body) + 1},
		{"same length, other bytes", true, "k", other, len(other)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newPageCache()
			if tt.fill {
				c.put("k", c.digest(body), len(body), "page md")
			}
			if md, ok := c.get(tt.key, c.digest(tt.input), tt.n); ok {
				t.Errorf("get(%q, ..., %d) = %q, true; want a miss", tt.key, tt.n, md)
			}
		})
	}
}

// TestPageCacheSingleEntry checks that put replaces the one entry: after a
// put for another key the first key misses.
func TestPageCacheSingleEntry(t *testing.T) {
	c := newPageCache()
	a, b := []byte("page a"), []byte("page b")
	c.put("a", c.digest(a), len(a), "md a")
	c.put("b", c.digest(b), len(b), "md b")

	if md, ok := c.get("a", c.digest(a), len(a)); ok {
		t.Errorf("get(a) = %q, true after put(b); want a miss (one entry)", md)
	}
	if md, ok := c.get("b", c.digest(b), len(b)); !ok || md != "md b" {
		t.Errorf("get(b) = %q, %v; want %q, true", md, ok, "md b")
	}
}

// TestPageCacheDrop checks that drop clears the entry only for its own key.
func TestPageCacheDrop(t *testing.T) {
	body := []byte("page")
	t.Run("other key leaves the entry", func(t *testing.T) {
		c := newPageCache()
		c.put("k", c.digest(body), len(body), "md")
		c.drop("other")
		if md, ok := c.get("k", c.digest(body), len(body)); !ok || md != "md" {
			t.Errorf("get after drop(other) = %q, %v; want %q, true", md, ok, "md")
		}
	})
	t.Run("own key clears it", func(t *testing.T) {
		c := newPageCache()
		c.put("k", c.digest(body), len(body), "md")
		c.drop("k")
		if md, ok := c.get("k", c.digest(body), len(body)); ok {
			t.Errorf("get after drop(k) = %q, true; want a miss", md)
		}
	})
	t.Run("empty cache", func(t *testing.T) {
		c := newPageCache()
		c.drop("k") // must not panic
		if md, ok := c.get("k", c.digest(body), len(body)); ok {
			t.Errorf("get after drop on an empty cache = %q, true; want a miss", md)
		}
	})
}

// TestPageCacheConcurrent runs get, put and drop from several goroutines
// (for -race). Each key always maps to its own Markdown, so a hit that
// returns another key's Markdown means the entry was read half-written.
func TestPageCacheConcurrent(t *testing.T) {
	c := newPageCache()
	keys := []string{"a", "b", "c"}
	mdOf := func(k string) string { return "md of " + k }
	bodyOf := func(k string) []byte { return []byte("body of " + k) }

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for i := range 200 {
				k := keys[(g+i)%len(keys)]
				body := bodyOf(k)
				switch i % 3 {
				case 0:
					c.put(k, c.digest(body), len(body), mdOf(k))
				case 1:
					if md, ok := c.get(k, c.digest(body), len(body)); ok && md != mdOf(k) {
						t.Errorf("get(%q) = %q, want %q", k, md, mdOf(k))
					}
				case 2:
					c.drop(keys[(g+i+1)%len(keys)])
				}
			}
		})
	}
	wg.Wait()

	body := bodyOf("z")
	c.put("z", c.digest(body), len(body), "md z")
	if md, ok := c.get("z", c.digest(body), len(body)); !ok || md != "md z" {
		t.Errorf("after the goroutines: get(z) = %q, %v; want %q, true", md, ok, "md z")
	}
}
