package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sort"
	"strings"

	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/subject"
)

const fetchChunk = 500

func (a *account) toSummary(mbox mailcore.MailboxID, uv uint32, s mailcore.BackendSummary) mailcore.Summary {
	text, html := pickBody(s.Structure)
	return mailcore.Summary{
		ID: messageID(mbox, uv, s.UID), Mailbox: mbox, Envelope: fixEnvelope(s.Envelope),
		Flags: s.Flags, InternalDate: s.InternalDate, Size: s.Size,
		HasAttachments: hasAttachments(s.Structure, html), HasText: text != "", HasHTML: html != "", Preview: s.Preview,
	}
}

// fetchSummaries は UID の順に一覧行を取る（大きいときは分けて取る）。
func (a *account) fetchSummaries(ctx context.Context, mbox mailcore.MailboxID, name mailcore.MailboxName, uv uint32, uids []mailcore.UID) ([]mailcore.Summary, error) {
	var out []mailcore.Summary
	for len(uids) > 0 {
		n := min(len(uids), fetchChunk)
		l, err := a.b.FetchSummaries(ctx, name, uv, uids[:n])
		a.noteErr(err)
		if err != nil {
			a.staleFromBackend(ctx, mbox, name, err)
			return nil, err
		}
		for _, s := range l {
			out = append(out, a.toSummary(mbox, uv, s))
		}
		uids = uids[n:]
	}
	return out, nil
}

// List は一覧の 1 ページ。SORT が使えればサーバーで、使えなければ Core で並べる。
func (c *Core) List(ctx context.Context, mbox mailcore.MailboxID, q mailcore.ListQuery) (mailcore.MessagePage, error) {
	a, name, _, err := c.mailbox(ctx, mbox)
	if err != nil {
		return mailcore.MessagePage{}, opErr("List", accountOf(mbox), mbox, err)
	}
	var srt *mailcore.BackendSort
	serverSort := q.Sort == mailcore.SortArrival || a.b.Capabilities().Sort
	if q.Sort != mailcore.SortArrival && serverSort {
		srt = &mailcore.BackendSort{Key: q.Sort, Descending: q.Descending}
	}
	st, uids, err := a.b.UIDs(ctx, name, q.Filter, srt)
	a.noteErr(err)
	if err != nil {
		return mailcore.MessagePage{}, opErr("List", a.cfg.ID, mbox, err)
	}
	if a.checkUV(mbox, st.UIDValidity) && a.gone(ctx, mbox) {
		return mailcore.MessagePage{}, &mailcore.Error{Kind: mailcore.KindNotFound, Op: "List", Account: a.cfg.ID, Mailbox: mbox}
	}
	uv := st.UIDValidity
	if q.Sort == mailcore.SortArrival && q.Descending {
		reverse(uids)
	}
	needAll := !serverSort || (q.Filter != nil && q.Filter.HasAttachment != nil)
	var page []mailcore.Summary
	total := len(uids)
	if needAll {
		all, err := a.fetchSummaries(ctx, mbox, name, uv, uids)
		if err != nil {
			return mailcore.MessagePage{}, opErr("List", a.cfg.ID, mbox, err)
		}
		if q.Filter != nil && q.Filter.HasAttachment != nil {
			all = filterAttach(all, *q.Filter.HasAttachment)
		}
		if !serverSort {
			sortSummaries(all, q.Sort, q.Descending)
		}
		total = len(all)
		lo, hi := c.window(q, total)
		page = all[lo:hi]
	} else {
		lo, hi := c.window(q, total)
		page, err = a.fetchSummaries(ctx, mbox, name, uv, uids[lo:hi])
		if err != nil {
			return mailcore.MessagePage{}, opErr("List", a.cfg.ID, mbox, err)
		}
	}
	return mailcore.MessagePage{Items: page, Total: total, View: a.currentView(mbox)}, nil
}

func (c *Core) window(q mailcore.ListQuery, total int) (int, int) {
	limit := q.Limit
	if limit <= 0 {
		limit = c.opt.PageSize
	}
	lo := min(max(q.Offset, 0), total)
	return lo, min(lo+limit, total)
}

func reverse[T any](l []T) {
	for i, j := 0, len(l)-1; i < j; i, j = i+1, j-1 {
		l[i], l[j] = l[j], l[i]
	}
}

func filterAttach(l []mailcore.Summary, want bool) []mailcore.Summary {
	out := l[:0:0]
	for _, s := range l {
		if s.HasAttachments == want {
			out = append(out, s)
		}
	}
	return out
}

// sortKeyString は Core で並べるときのキー（IMAP SORT に近づける：件名は Re: などを除く）。
func addrKey(l []mailcore.Address) string {
	if len(l) == 0 {
		return ""
	}
	if l[0].Name != "" {
		return strings.ToLower(l[0].Name)
	}
	return strings.ToLower(l[0].Address)
}

func baseSubject(s string) string { return subject.Base(s) }

func sortSummaries(l []mailcore.Summary, key mailcore.SortKey, desc bool) {
	less := func(a, b mailcore.Summary) int {
		switch key {
		case mailcore.SortDate:
			da, db := a.Envelope.Date, b.Envelope.Date
			if da.IsZero() {
				da = a.InternalDate
			}
			if db.IsZero() {
				db = b.InternalDate
			}
			return da.Compare(db)
		case mailcore.SortFrom:
			return strings.Compare(addrKey(a.Envelope.From), addrKey(b.Envelope.From))
		case mailcore.SortTo:
			return strings.Compare(addrKey(a.Envelope.To), addrKey(b.Envelope.To))
		case mailcore.SortSubject:
			return strings.Compare(baseSubject(a.Envelope.Subject), baseSubject(b.Envelope.Subject))
		case mailcore.SortSize:
			return int(a.Size - b.Size)
		}
		return 0
	}
	sort.SliceStable(l, func(i, j int) bool {
		c := less(l[i], l[j])
		if desc {
			c = -c
		}
		return c < 0
	})
}

// Summaries は ID の一覧行を返す（古い・存在しない ID は除く）。
func (c *Core) Summaries(ctx context.Context, ids []mailcore.MessageID) ([]mailcore.Summary, error) {
	groups, _, _ := c.groupMessages(ctx, ids)
	if err := ctx.Err(); err != nil {
		return nil, opErr("Summaries", "", "", err)
	}
	byID := map[mailcore.MessageID]mailcore.Summary{}
	for _, g := range groups {
		l, err := g.a.fetchSummaries(ctx, g.mbox, g.name, g.uv, g.uids)
		if err != nil {
			if k := mailcore.KindOf(err); k == mailcore.KindStale || k == mailcore.KindNotFound {
				continue
			}
			return nil, opErr("Summaries", g.a.cfg.ID, g.mbox, err)
		}
		for _, s := range l {
			byID[s.ID] = s
		}
	}
	var out []mailcore.Summary
	for _, id := range ids {
		if s, ok := byID[id]; ok {
			out = append(out, s)
		}
	}
	return out, nil
}

// Search はメールボックスごとに SEARCH して、結果の ID を保持する。
func (c *Core) Search(ctx context.Context, scope mailcore.SearchScope, cr mailcore.Criteria) (mailcore.SearchID, error) {
	a, err := c.account(scope.Account)
	if err != nil {
		return "", err
	}
	boxes := scope.Mailboxes
	if len(boxes) == 0 {
		if err := a.refresh(ctx); err != nil {
			return "", opErr("Search", a.cfg.ID, "", err)
		}
		for _, m := range a.sortedBoxes() {
			if m.Selectable {
				id, _ := a.idOf(m.Name)
				boxes = append(boxes, id)
			}
		}
	}
	var ids []mailcore.MessageID
	for _, mb := range boxes {
		ma, name, _, err := c.mailbox(ctx, mb)
		if err != nil {
			return "", opErr("Search", a.cfg.ID, mb, err)
		}
		st, uids, err := ma.b.UIDs(ctx, name, &cr, nil)
		ma.noteErr(err)
		if err != nil {
			return "", opErr("Search", a.cfg.ID, mb, err)
		}
		ma.checkUV(mb, st.UIDValidity)
		if cr.HasAttachment != nil {
			l, err := ma.fetchSummaries(ctx, mb, name, st.UIDValidity, uids)
			if err != nil {
				return "", opErr("Search", a.cfg.ID, mb, err)
			}
			for _, s := range filterAttach(l, *cr.HasAttachment) {
				ids = append(ids, s.ID)
			}
			continue
		}
		for _, u := range uids {
			ids = append(ids, messageID(mb, st.UIDValidity, u))
		}
	}
	var b [12]byte
	rand.Read(b[:])
	sid := mailcore.SearchID(hex.EncodeToString(b[:]))
	c.searchMu.Lock()
	c.searches[sid] = ids
	c.searchMu.Unlock()
	return sid, nil
}

// SearchResults は検索結果の 1 ページ（到着順以外は全件の一覧行を取って並べる）。
func (c *Core) SearchResults(ctx context.Context, sid mailcore.SearchID, q mailcore.ListQuery) (mailcore.MessagePage, error) {
	c.searchMu.Lock()
	ids, ok := c.searches[sid]
	c.searchMu.Unlock()
	if !ok {
		return mailcore.MessagePage{}, &mailcore.Error{Kind: mailcore.KindNotFound, Op: "SearchResults"}
	}
	ids = append([]mailcore.MessageID(nil), ids...)
	if q.Sort == mailcore.SortArrival {
		if q.Descending {
			reverse(ids)
		}
		lo, hi := c.window(q, len(ids))
		items, err := c.Summaries(ctx, ids[lo:hi])
		if err != nil {
			return mailcore.MessagePage{}, opErr("SearchResults", "", "", err)
		}
		return mailcore.MessagePage{Items: items, Total: len(ids)}, nil
	}
	all, err := c.Summaries(ctx, ids)
	if err != nil {
		return mailcore.MessagePage{}, opErr("SearchResults", "", "", err)
	}
	sortSummaries(all, q.Sort, q.Descending)
	lo, hi := c.window(q, len(all))
	return mailcore.MessagePage{Items: all[lo:hi], Total: len(all)}, nil
}

func (c *Core) CloseSearch(id mailcore.SearchID) {
	c.searchMu.Lock()
	delete(c.searches, id)
	c.searchMu.Unlock()
}
