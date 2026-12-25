package imapclient

import (
	"container/list"
	"sync"

	"github.com/emersion/go-message/charset"

	"github.com/ge-editor/gemailclient/mailcore"
)

var charsetReader = charset.Reader

// summaryCache は一覧用の情報（エンベロープ・構造・サイズ・日付）のメモリ上のキャッシュ。
//
// キーは (メールボックス名, UIDVALIDITY, UID)。IMAP では UID と UIDVALIDITY が同じなら
// 中身は変わらないので、サーバーの状態と矛盾しない（UIDVALIDITY が変われば別のキーになる）。
// フラグは変わるのでキャッシュしない。上限を超えたら古いものから捨てる（LRU）。
type summaryCache struct {
	mu    sync.Mutex
	max   int
	ll    *list.List
	items map[cacheKey]*list.Element
}

type cacheKey struct {
	name string
	uv   uint32
	uid  mailcore.UID
}

type cacheEntry struct {
	key cacheKey
	s   mailcore.BackendSummary
}

func newSummaryCache(max int) *summaryCache {
	return &summaryCache{max: max, ll: list.New(), items: map[cacheKey]*list.Element{}}
}

func (c *summaryCache) get(name string, uv uint32, uid mailcore.UID) (mailcore.BackendSummary, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.items[cacheKey{name, uv, uid}]
	if !ok {
		return mailcore.BackendSummary{}, false
	}
	c.ll.MoveToFront(e)
	return e.Value.(*cacheEntry).s, true
}

func (c *summaryCache) put(name string, uv uint32, s mailcore.BackendSummary) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := cacheKey{name, uv, s.UID}
	s.Flags = nil
	if e, ok := c.items[k]; ok {
		e.Value.(*cacheEntry).s = s
		c.ll.MoveToFront(e)
		return
	}
	c.items[k] = c.ll.PushFront(&cacheEntry{key: k, s: s})
	for c.ll.Len() > c.max {
		e := c.ll.Back()
		c.ll.Remove(e)
		delete(c.items, e.Value.(*cacheEntry).key)
	}
}

func (c *summaryCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}
