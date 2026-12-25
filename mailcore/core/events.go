package core

import (
	"github.com/ge-editor/gemailclient/mailcore"
)

type subscriber struct {
	ch chan mailcore.Event
	f  mailcore.EventFilter
}

// Subscribe は変更通知の購読を始める（配送の約束は mailcore/events.go）。
func (c *Core) Subscribe(f mailcore.EventFilter) (<-chan mailcore.Event, func()) {
	c.subMu.Lock()
	defer c.subMu.Unlock()
	ch := make(chan mailcore.Event, c.opt.EventBuffer)
	if c.closed {
		close(ch)
		return ch, func() {}
	}
	n := c.nextS
	c.nextS++
	c.subs[n] = &subscriber{ch: ch, f: f}
	return ch, func() {
		c.subMu.Lock()
		defer c.subMu.Unlock()
		if s, ok := c.subs[n]; ok {
			delete(c.subs, n)
			close(s.ch)
		}
	}
}

// publish はイベントを配る。受け手のバッファがいっぱいなら、溜まっているものを捨てて
// EventResync を 1 つ入れる（Core は受け手の遅れで止まらない）。
func (c *Core) publish(e mailcore.Event) {
	c.subMu.Lock()
	defer c.subMu.Unlock()
	for _, s := range c.subs {
		if !match(s.f, e) {
			continue
		}
		select {
		case s.ch <- e:
			continue
		default:
		}
	drain:
		for {
			select {
			case <-s.ch:
			default:
				break drain
			}
		}
		s.ch <- mailcore.Event{Kind: mailcore.EventResync}
	}
}

func match(f mailcore.EventFilter, e mailcore.Event) bool {
	if e.Kind == mailcore.EventResync && e.Account == "" {
		return true
	}
	if len(f.Accounts) > 0 && !contains(f.Accounts, e.Account) {
		return false
	}
	if e.Mailbox == "" {
		return len(f.Messages) == 0 || e.Kind == mailcore.EventResync
	}
	if len(f.Mailboxes) > 0 && !contains(f.Mailboxes, e.Mailbox) {
		return false
	}
	if len(f.Messages) > 0 {
		inBox := false
		for _, m := range f.Messages {
			if mb, _, _, err := parseMessageID(m); err == nil && mb == e.Mailbox {
				inBox = true
			}
		}
		if !inBox {
			return false
		}
		if e.Kind == mailcore.EventMailboxInvalidated || e.Kind == mailcore.EventMailboxRenamed {
			return true
		}
		for _, m := range e.Messages {
			if contains(f.Messages, m) {
				return true
			}
		}
		return false
	}
	return true
}

func contains[T comparable](l []T, x T) bool {
	for _, y := range l {
		if y == x {
			return true
		}
	}
	return false
}
