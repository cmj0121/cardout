// The ETag cache of GitHub responses, bounded by entries and bytes and keyed per token.

package gitsrc

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strings"
)

// maxCached and maxCachedBytes bound the ETag cache by entries and by bytes; a new entry past
// either evicts the least recently used ones.
const (
	maxCached      = 512
	maxCachedBytes = 32 << 20
)

type cached struct {
	url  string
	etag string
	body []byte
	next string
}

// etagCache is an LRU of responses bounded by entries and by the bytes they hold.
type etagCache struct {
	maxBytes int
	size     int
	order    *list.List               // of *etagEntry, most recently used first
	index    map[string]*list.Element // key -> its element in order
}

type etagEntry struct {
	key string
	cached
}

func (e *etagEntry) bytes() int {
	return len(e.key) + len(e.url) + len(e.etag) + len(e.body) + len(e.next)
}

func newETagCache() *etagCache {
	return &etagCache{maxBytes: maxCachedBytes, order: list.New(), index: map[string]*list.Element{}}
}

func (c *etagCache) len() int { return c.order.Len() }

// get returns key's entry and marks it the most recently used.
func (c *etagCache) get(key string) (cached, bool) {
	el, ok := c.index[key]
	if !ok {
		return cached{}, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*etagEntry).cached, true
}

// put stores v under key, evicting the least recently used entries to stay within the bounds;
// a v larger than the byte bound is not kept.
func (c *etagCache) put(key string, v cached) {
	if el, ok := c.index[key]; ok {
		c.remove(el)
	}
	e := &etagEntry{key: key, cached: v}
	n := e.bytes()
	if n > c.maxBytes {
		return
	}
	for c.order.Len() > 0 && (c.size+n > c.maxBytes || c.order.Len() >= maxCached) {
		c.remove(c.order.Back())
	}
	c.index[key] = c.order.PushFront(e)
	c.size += n
}

func (c *etagCache) remove(el *list.Element) {
	e := c.order.Remove(el).(*etagEntry)
	delete(c.index, e.key)
	c.size -= e.bytes()
}

// tokenKey is a SHA-256 fingerprint of token, "" for anonymous.
func tokenKey(token string) string {
	if token == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// cacheKey keeps one ETag entry per repository endpoint, page and token: the commits window
// (since) and the compare base change between calls, so they are not part of the key.
func cacheKey(u, token string) string {
	p, err := url.Parse(u)
	if err != nil {
		return u + " " + tokenKey(token)
	}
	q := p.Query()
	q.Del("since")
	p.RawQuery = q.Encode()
	if before, _, ok := strings.Cut(p.Path, "/compare/"); ok {
		p.Path = before + "/compare"
		p.RawPath = ""
	}
	return p.String() + " " + tokenKey(token)
}
