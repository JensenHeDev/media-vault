package workbench

import (
	"container/list"
	"sync"
)

// Only the last small report is retained. The busy channel also coalesces
// concurrent duplicate requests. Its owner releases it before network writes.
type reportCache struct {
	annotations int64
	busy        chan struct{}
	revision    int64
	threshold   int
	data        []byte
}

type thumbnail struct {
	digest string
	data   []byte
}

// Keep only rendered JPEGs, never full-resolution source data. Cached slices
// are immutable so eviction is safe while another request is serving one.
type previewCache struct {
	mu          sync.Mutex
	limit, used int
	recent      list.List
	entries     map[string]*list.Element
}

func (c *previewCache) get(digest string) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.entries[digest]; e != nil {
		c.recent.MoveToFront(e)
		return e.Value.(thumbnail).data
	}
	return nil
}

func (c *previewCache) drop(digest string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.entries[digest]; e != nil {
		v := c.recent.Remove(e).(thumbnail)
		delete(c.entries, digest)
		c.used -= cap(v.data)
	}
}

func (c *previewCache) put(digest string, data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(data) == 0 || cap(data) > c.limit || c.entries[digest] != nil {
		return
	}
	if c.entries == nil {
		c.entries = make(map[string]*list.Element)
	}
	for c.used+cap(data) > c.limit || len(c.entries) >= 1024 {
		e := c.recent.Back()
		v := c.recent.Remove(e).(thumbnail)
		delete(c.entries, v.digest)
		c.used -= cap(v.data)
	}
	c.entries[digest] = c.recent.PushFront(thumbnail{digest, data})
	c.used += cap(data)
}
