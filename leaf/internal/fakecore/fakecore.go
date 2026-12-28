// Package fakecore は Leaf のテスト用の偽の mailcore.Core（メモリだけ）。
package fakecore

import (
	"context"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ge-editor/gemailclient/mailcore"
)

// Mail はメール 1 通。
type Mail struct {
	Summary     mailcore.Summary
	Headers     []mailcore.Header
	Text        string
	HTML        string
	Attachments map[mailcore.PartID][]byte
	Parts       []mailcore.Part
	Structure   mailcore.Part // MIME 構造（要るテストだけ）
	Raw         string        // OpenRaw の中身（空なら "raw"）
}

// Core は偽の Core。
type Core struct {
	mu    sync.Mutex
	Accts []mailcore.Account
	Boxes map[mailcore.AccountID][]mailcore.Mailbox
	Mails map[mailcore.MailboxID][]*Mail
	calls []string
	// Gate が nil でなければ、各メソッドは Gate から受け取れるまで待つ（UI を塞がないことの確認用）。
	Gate chan struct{}
	// Slow にアカウントがあれば、そのアカウントの Mailboxes はその chan が閉じるまで待つ
	// （応答しないサーバーの代わり）。
	Slow map[mailcore.AccountID]chan struct{}
	subs []chan mailcore.Event
	next int
}

// New は空の Core を作る。
func New() *Core {
	return &Core{Boxes: map[mailcore.AccountID][]mailcore.Mailbox{}, Mails: map[mailcore.MailboxID][]*Mail{}}
}

var _ mailcore.Core = (*Core)(nil)

func (c *Core) enter(ctx context.Context, call string) error {
	c.mu.Lock()
	c.calls = append(c.calls, call)
	g := c.Gate
	c.mu.Unlock()
	if g != nil {
		select {
		case <-g:
		case <-ctx.Done():
			return &mailcore.Error{Kind: mailcore.KindCanceled, Err: ctx.Err()}
		}
	}
	return ctx.Err()
}

// Calls は呼ばれたメソッド（引数の要約付き）を返す。
func (c *Core) Calls() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.calls...)
}

// Emit は購読者にイベントを送る。
func (c *Core) Emit(ev mailcore.Event) {
	c.mu.Lock()
	subs := append([]chan mailcore.Event(nil), c.subs...)
	c.mu.Unlock()
	for _, s := range subs {
		select {
		case s <- ev:
		default:
		}
	}
}

// AddAccount はアカウントを足す。
func (c *Core) AddAccount(id mailcore.AccountID, name, addr string) {
	c.Accts = append(c.Accts, mailcore.Account{ID: id, DisplayName: name, Address: mailcore.Address{Name: name, Address: addr},
		State: mailcore.AccountOnline})
}

// SetAccountState はアカウントの接続状態を変えて EventAccountState を送る。
func (c *Core) SetAccountState(id mailcore.AccountID, st mailcore.AccountState, lastErr error, retryAt time.Time) {
	c.mu.Lock()
	for i := range c.Accts {
		if c.Accts[i].ID == id {
			c.Accts[i].State, c.Accts[i].LastError, c.Accts[i].RetryAt = st, lastErr, retryAt
		}
	}
	c.mu.Unlock()
	c.Emit(mailcore.Event{Kind: mailcore.EventAccountState, Account: id})
}

// AddMailbox はメールボックスを足す。path は "/" 区切り。
func (c *Core) AddMailbox(acct mailcore.AccountID, path string, use mailcore.SpecialUse) mailcore.MailboxID {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := mailcore.MailboxID(string(acct) + ":" + path)
	c.Boxes[acct] = append(c.Boxes[acct], mailcore.Mailbox{ID: id, Account: acct, Path: strings.Split(path, "/"), Use: use,
		Subscribed: true, Selectable: true, Status: &mailcore.MailboxStatus{}})
	return id
}

// AddMail はメールを足す。
func (c *Core) AddMail(box mailcore.MailboxID, m *Mail) mailcore.MessageID {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.next++
	m.Summary.ID = mailcore.MessageID(fmt.Sprintf("%s#%d", box, c.next))
	m.Summary.Mailbox = box
	if m.Summary.InternalDate.IsZero() {
		m.Summary.InternalDate = time.Date(2026, 12, 1, 0, 0, c.next, 0, time.UTC)
	}
	c.Mails[box] = append(c.Mails[box], m)
	c.updateStatus(box)
	return m.Summary.ID
}

func (c *Core) updateStatus(box mailcore.MailboxID) {
	for a := range c.Boxes {
		for i := range c.Boxes[a] {
			if c.Boxes[a][i].ID == box {
				st := mailcore.MailboxStatus{Messages: len(c.Mails[box])}
				for _, m := range c.Mails[box] {
					if !m.Summary.Has(mailcore.FlagSeen) {
						st.Unseen++
					}
				}
				c.Boxes[a][i].Status = &st
			}
		}
	}
}

// Mail はテスト用：ID のメール（無ければ nil）。
func (c *Core) Mail(id mailcore.MessageID) *Mail {
	c.mu.Lock()
	defer c.mu.Unlock()
	m, _ := c.find(id)
	return m
}

func (c *Core) find(id mailcore.MessageID) (*Mail, error) {
	for _, l := range c.Mails {
		for _, m := range l {
			if m.Summary.ID == id {
				return m, nil
			}
		}
	}
	return nil, c.notFound(string(id), "message")
}

// notFound は無い ID のエラー。本物の Core と同じく、アカウントごと無ければ ErrNoAccount を入れる。
func (c *Core) notFound(id, what string) error {
	acct, _, _ := strings.Cut(id, ":")
	for _, a := range c.Accts {
		if string(a.ID) == acct {
			return &mailcore.Error{Kind: mailcore.KindNotFound, Err: fmt.Errorf("%s %s", what, id)}
		}
	}
	return &mailcore.Error{Kind: mailcore.KindNotFound, Err: fmt.Errorf("%w %q", mailcore.ErrNoAccount, acct)}
}

func (c *Core) box(id mailcore.MailboxID) (*mailcore.Mailbox, error) {
	for a := range c.Boxes {
		for i := range c.Boxes[a] {
			if c.Boxes[a][i].ID == id {
				return &c.Boxes[a][i], nil
			}
		}
	}
	return nil, c.notFound(string(id), "mailbox")
}

func (c *Core) Accounts(ctx context.Context) ([]mailcore.Account, error) {
	if err := c.enter(ctx, "Accounts"); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]mailcore.Account(nil), c.Accts...), nil
}

func (c *Core) Connect(ctx context.Context, a mailcore.AccountID) error {
	return c.enter(ctx, "Connect "+string(a))
}

func (c *Core) Mailboxes(ctx context.Context, a mailcore.AccountID, _ mailcore.MailboxListOptions) ([]mailcore.Mailbox, error) {
	if err := c.enter(ctx, "Mailboxes "+string(a)); err != nil {
		return nil, err
	}
	c.mu.Lock()
	slow := c.Slow[a]
	c.mu.Unlock()
	if slow != nil {
		select {
		case <-slow:
		case <-ctx.Done():
			return nil, &mailcore.Error{Kind: mailcore.KindCanceled, Err: ctx.Err()}
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]mailcore.Mailbox, len(c.Boxes[a]))
	copy(out, c.Boxes[a])
	return out, nil
}

func (c *Core) Mailbox(ctx context.Context, id mailcore.MailboxID) (mailcore.Mailbox, error) {
	if err := c.enter(ctx, "Mailbox "+string(id)); err != nil {
		return mailcore.Mailbox{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	b, err := c.box(id)
	if err != nil {
		return mailcore.Mailbox{}, err
	}
	return *b, nil
}

func (c *Core) Status(ctx context.Context, id mailcore.MailboxID) (mailcore.MailboxStatus, error) {
	mb, err := c.Mailbox(ctx, id)
	if err != nil || mb.Status == nil {
		return mailcore.MailboxStatus{}, err
	}
	return *mb.Status, nil
}

func (c *Core) CreateMailbox(ctx context.Context, a mailcore.AccountID, parent mailcore.MailboxID, name string) (mailcore.MailboxID, error) {
	if err := c.enter(ctx, "CreateMailbox "+string(parent)+" "+name); err != nil {
		return "", err
	}
	path := name
	if parent != "" {
		c.mu.Lock()
		p, err := c.box(parent)
		c.mu.Unlock()
		if err != nil {
			return "", err
		}
		path = strings.Join(p.Path, "/") + "/" + name
	}
	return c.AddMailbox(a, path, mailcore.UseNone), nil
}

func (c *Core) DeleteMailbox(ctx context.Context, id mailcore.MailboxID) error {
	if err := c.enter(ctx, "DeleteMailbox "+string(id)); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for a, l := range c.Boxes {
		for i := range l {
			if l[i].ID == id {
				c.Boxes[a] = append(l[:i:i], l[i+1:]...)
				return nil
			}
		}
	}
	return &mailcore.Error{Kind: mailcore.KindNotFound}
}

func (c *Core) RenameMailbox(ctx context.Context, id mailcore.MailboxID, newName string) error {
	if err := c.enter(ctx, "RenameMailbox "+string(id)+" "+newName); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	b, err := c.box(id)
	if err != nil {
		return err
	}
	b.Path[len(b.Path)-1] = newName
	return nil
}

func (c *Core) MoveMailbox(ctx context.Context, id, parent mailcore.MailboxID) error {
	if err := c.enter(ctx, "MoveMailbox "+string(id)+" "+string(parent)); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	b, err := c.box(id)
	if err != nil {
		return err
	}
	var to []string
	if parent != "" {
		p, err := c.box(parent)
		if err != nil {
			return err
		}
		to = p.Path
	}
	old := append([]string(nil), b.Path...)
	l := c.Boxes[b.Account]
	for i := range l {
		if p := l[i].Path; len(p) >= len(old) && slices.Equal(p[:len(old)], old) {
			l[i].Path = append(append([]string(nil), to...), p[len(old)-1:]...)
		}
	}
	return nil
}

func (c *Core) SetSubscribed(ctx context.Context, id mailcore.MailboxID, sub bool) error {
	if err := c.enter(ctx, fmt.Sprintf("SetSubscribed %s %v", id, sub)); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	b, err := c.box(id)
	if err != nil {
		return err
	}
	b.Subscribed = sub
	return nil
}

func (c *Core) SpecialMailbox(ctx context.Context, a mailcore.AccountID, use mailcore.SpecialUse) (mailcore.MailboxID, error) {
	if err := c.enter(ctx, "SpecialMailbox "+string(use)); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, b := range c.Boxes[a] {
		if b.Use == use {
			return b.ID, nil
		}
	}
	return "", &mailcore.Error{Kind: mailcore.KindNotFound}
}

func (c *Core) page(items []mailcore.Summary, q mailcore.ListQuery) mailcore.MessagePage {
	sort.SliceStable(items, func(i, j int) bool {
		var less bool
		switch q.Sort {
		case mailcore.SortSubject:
			less = items[i].Envelope.Subject < items[j].Envelope.Subject
		case mailcore.SortDate:
			less = items[i].Envelope.Date.Before(items[j].Envelope.Date)
		default:
			less = items[i].InternalDate.Before(items[j].InternalDate)
		}
		if q.Descending {
			return !less
		}
		return less
	})
	total := len(items)
	limit := q.Limit
	if limit <= 0 {
		limit = 100
	}
	if q.Offset < len(items) {
		items = items[q.Offset:]
	} else {
		items = nil
	}
	if len(items) > limit {
		items = items[:limit]
	}
	return mailcore.MessagePage{Items: items, Total: total}
}

func (c *Core) List(ctx context.Context, box mailcore.MailboxID, q mailcore.ListQuery) (mailcore.MessagePage, error) {
	if err := c.enter(ctx, fmt.Sprintf("List %s %d+%d", box, q.Offset, q.Limit)); err != nil {
		return mailcore.MessagePage{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := c.box(box); err != nil {
		return mailcore.MessagePage{}, err
	}
	var items []mailcore.Summary
	for _, m := range c.Mails[box] {
		if q.Filter != nil && q.Filter.Seen != nil && m.Summary.Has(mailcore.FlagSeen) != *q.Filter.Seen {
			continue
		}
		items = append(items, m.Summary)
	}
	return c.page(items, q), nil
}

func (c *Core) Summaries(ctx context.Context, ids []mailcore.MessageID) ([]mailcore.Summary, error) {
	if err := c.enter(ctx, fmt.Sprintf("Summaries %v", ids)); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []mailcore.Summary
	for _, id := range ids {
		if m, err := c.find(id); err == nil {
			out = append(out, m.Summary)
		}
	}
	return out, nil
}

func (c *Core) Message(ctx context.Context, id mailcore.MessageID) (mailcore.Message, error) {
	if err := c.enter(ctx, "Message "+string(id)); err != nil {
		return mailcore.Message{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	m, err := c.find(id)
	if err != nil {
		return mailcore.Message{}, err
	}
	msg := mailcore.Message{Summary: m.Summary, Headers: m.Headers, Attachments: m.Parts, Structure: m.Structure}
	if m.Text != "" {
		msg.TextPart = "1"
	}
	if m.HTML != "" {
		msg.HTMLPart = "2"
		msg.BodyParts = []mailcore.Part{{ID: "2", ContentType: "text/html", Size: int64(len(m.HTML))}}
	}
	return msg, nil
}

func (c *Core) Text(ctx context.Context, id mailcore.MessageID, part mailcore.PartID) (mailcore.TextBody, error) {
	if err := c.enter(ctx, "Text "+string(id)+" "+string(part)); err != nil {
		return mailcore.TextBody{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	m, err := c.find(id)
	if err != nil {
		return mailcore.TextBody{}, err
	}
	if part == "2" {
		return mailcore.TextBody{Part: part, Text: m.HTML, Charset: "utf-8"}, nil
	}
	return mailcore.TextBody{Part: "1", Text: m.Text, Charset: "iso-2022-jp"}, nil
}

// TextPrefix は Text を max バイトで切ったもの。
func (c *Core) TextPrefix(ctx context.Context, id mailcore.MessageID, part mailcore.PartID, max int64) (mailcore.TextBody, error) {
	tb, err := c.Text(ctx, id, part)
	c.mu.Lock()
	c.calls = append(c.calls, fmt.Sprintf("TextPrefix %s %d", id, max))
	c.mu.Unlock()
	if err == nil && max > 0 && int64(len(tb.Text)) > max {
		tb.Remaining = int64(len(tb.Text)) - max
		tb.Text, tb.Truncated = tb.Text[:max], true
	}
	return tb, err
}

// OpenRawPrefix は原文の先頭 max バイトまで。
func (c *Core) OpenRawPrefix(ctx context.Context, id mailcore.MessageID, max int64) (io.ReadCloser, error) {
	rc, err := c.OpenRaw(ctx, id)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.calls = append(c.calls, fmt.Sprintf("OpenRawPrefix %s %d", id, max))
	c.mu.Unlock()
	return io.NopCloser(io.LimitReader(rc, max)), nil
}

func (c *Core) OpenPart(ctx context.Context, id mailcore.MessageID, part mailcore.PartID) (io.ReadCloser, error) {
	if err := c.enter(ctx, "OpenPart "+string(id)+" "+string(part)); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	m, err := c.find(id)
	if err != nil {
		return nil, err
	}
	b, ok := m.Attachments[part]
	if !ok && part == "2" && m.HTML != "" {
		b, ok = []byte(m.HTML), true
	}
	if !ok {
		return nil, &mailcore.Error{Kind: mailcore.KindNotFound}
	}
	return io.NopCloser(strings.NewReader(string(b))), nil
}

func (c *Core) OpenRaw(ctx context.Context, id mailcore.MessageID) (io.ReadCloser, error) {
	if err := c.enter(ctx, "OpenRaw "+string(id)); err != nil {
		return nil, err
	}
	c.mu.Lock()
	m, err := c.find(id)
	c.mu.Unlock()
	if err == nil && m.Raw != "" {
		return io.NopCloser(strings.NewReader(m.Raw)), nil
	}
	return io.NopCloser(strings.NewReader("raw")), nil
}

func (c *Core) SetFlags(ctx context.Context, ids []mailcore.MessageID, ch mailcore.FlagChange) error {
	if err := c.enter(ctx, fmt.Sprintf("SetFlags %v +%v -%v", ids, ch.Add, ch.Remove)); err != nil {
		return err
	}
	c.mu.Lock()
	for _, id := range ids {
		m, err := c.find(id)
		if err != nil {
			c.mu.Unlock()
			return err
		}
		set := map[mailcore.Flag]bool{}
		for _, f := range m.Summary.Flags {
			set[f] = true
		}
		for _, f := range ch.Add {
			set[f] = true
		}
		for _, f := range ch.Remove {
			delete(set, f)
		}
		m.Summary.Flags = nil
		for f := range set {
			m.Summary.Flags = append(m.Summary.Flags, f)
		}
		sort.Slice(m.Summary.Flags, func(i, j int) bool { return m.Summary.Flags[i] < m.Summary.Flags[j] })
		c.updateStatus(m.Summary.Mailbox)
	}
	c.mu.Unlock()
	if len(ids) > 0 {
		c.Emit(mailcore.Event{Kind: mailcore.EventFlagsChanged, Messages: ids})
	}
	return nil
}

func (c *Core) remove(id mailcore.MessageID) (*Mail, mailcore.MailboxID) {
	for box, l := range c.Mails {
		for i, m := range l {
			if m.Summary.ID == id {
				c.Mails[box] = append(l[:i:i], l[i+1:]...)
				c.updateStatus(box)
				return m, box
			}
		}
	}
	return nil, ""
}

func (c *Core) Move(ctx context.Context, ids []mailcore.MessageID, to mailcore.MailboxID) ([]mailcore.MessageID, error) {
	if err := c.enter(ctx, fmt.Sprintf("Move %v %s", ids, to)); err != nil {
		return nil, err
	}
	var out []mailcore.MessageID
	for _, id := range ids {
		c.mu.Lock()
		m, from := c.remove(id)
		c.mu.Unlock()
		if m == nil {
			out = append(out, "")
			continue
		}
		cp := *m
		nu := c.AddMail(to, &cp)
		out = append(out, nu)
		c.Emit(mailcore.Event{Kind: mailcore.EventMessagesRemoved, Mailbox: from, Messages: []mailcore.MessageID{id}})
		c.Emit(mailcore.Event{Kind: mailcore.EventMessagesAdded, Mailbox: to, Messages: []mailcore.MessageID{nu}})
	}
	return out, nil
}

func (c *Core) Copy(ctx context.Context, ids []mailcore.MessageID, to mailcore.MailboxID) ([]mailcore.MessageID, error) {
	if err := c.enter(ctx, fmt.Sprintf("Copy %v %s", ids, to)); err != nil {
		return nil, err
	}
	var out []mailcore.MessageID
	for _, id := range ids {
		c.mu.Lock()
		m, err := c.find(id)
		c.mu.Unlock()
		if err != nil {
			return out, err
		}
		cp := *m
		out = append(out, c.AddMail(to, &cp))
	}
	return out, nil
}

// Delete はゴミ箱があればそこへ移し、無ければ（ゴミ箱の中のものも）消す。
func (c *Core) Delete(ctx context.Context, ids []mailcore.MessageID) ([]mailcore.Placement, error) {
	if err := c.enter(ctx, fmt.Sprintf("Delete %v", ids)); err != nil {
		return nil, err
	}
	out := make([]mailcore.Placement, len(ids))
	for i, id := range ids {
		c.mu.Lock()
		m, from := c.remove(id)
		var trash mailcore.MailboxID
		for _, l := range c.Boxes {
			for _, b := range l {
				if b.Use == mailcore.UseTrash && b.ID != from {
					trash = b.ID
				}
			}
		}
		c.mu.Unlock()
		if m != nil && trash != "" {
			cp := *m
			out[i] = mailcore.Placement{Mailbox: trash, ID: c.AddMail(trash, &cp)}
		}
		c.Emit(mailcore.Event{Kind: mailcore.EventMessagesRemoved, Mailbox: from, Messages: []mailcore.MessageID{id}})
	}
	return out, nil
}

func (c *Core) Expunge(ctx context.Context, box mailcore.MailboxID, ids []mailcore.MessageID) error {
	return c.enter(ctx, fmt.Sprintf("Expunge %s %v", box, ids))
}

func (c *Core) Append(ctx context.Context, box mailcore.MailboxID, raw io.Reader, opt mailcore.AppendOptions) (mailcore.MessageID, error) {
	if err := c.enter(ctx, "Append "+string(box)); err != nil {
		return "", err
	}
	b, _ := io.ReadAll(raw)
	return c.AddMail(box, &Mail{Summary: mailcore.Summary{Flags: opt.Flags}, Text: string(b)}), nil
}

func (c *Core) Search(ctx context.Context, scope mailcore.SearchScope, q mailcore.Criteria) (mailcore.SearchID, error) {
	if err := c.enter(ctx, fmt.Sprintf("Search %v %q", scope.Mailboxes, q.Text)); err != nil {
		return "", err
	}
	return mailcore.SearchID(q.Text), nil
}

func (c *Core) SearchResults(ctx context.Context, id mailcore.SearchID, q mailcore.ListQuery) (mailcore.MessagePage, error) {
	if err := c.enter(ctx, "SearchResults "+string(id)); err != nil {
		return mailcore.MessagePage{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var items []mailcore.Summary
	for _, l := range c.Mails {
		for _, m := range l {
			if strings.Contains(m.Summary.Envelope.Subject, string(id)) || strings.Contains(m.Text, string(id)) {
				items = append(items, m.Summary)
			}
		}
	}
	return c.page(items, q), nil
}

func (c *Core) CloseSearch(id mailcore.SearchID) {
	c.mu.Lock()
	c.calls = append(c.calls, "CloseSearch "+string(id))
	c.mu.Unlock()
}

func (c *Core) Subscribe(f mailcore.EventFilter) (<-chan mailcore.Event, func()) {
	ch := make(chan mailcore.Event, 64)
	c.mu.Lock()
	c.subs = append(c.subs, ch)
	c.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			c.mu.Lock()
			for i, s := range c.subs {
				if s == ch {
					c.subs = append(c.subs[:i:i], c.subs[i+1:]...)
				}
			}
			c.mu.Unlock()
		})
	}
}

func (c *Core) Close() error { return nil }
