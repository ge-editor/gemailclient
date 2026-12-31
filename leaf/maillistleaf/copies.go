package maillistleaf

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/ge-editor/gemailclient/dedupe"
	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
)

// MarkCopies（mail-mark-copies）は、表示しているメールボックスの未読のメールのうち、同じメールがゴミ箱や
// ほかのメールボックスに先に届いているものに印を付ける（今の印は付け直す）。動かしはしない：利用者が印を
// 見て、d などで片付ける。送信済みと下書きの写しは見ない。
func (l *Leaf) MarkCopies() {
	if l.search != "" {
		ui.Echo(i18n.T("list.copies.search"))
		return
	}
	if l.mailbox == "" {
		ui.Echo(i18n.T("list.choose.mailbox.first"))
		return
	}
	box, gen := l.mailbox, l.gen
	op := i18n.T("list.op.copies")
	ui.Echo(i18n.T("list.copies.checking"))
	l.Go(func(ctx context.Context) func() {
		var found []dedupe.Copy
		checked := 0
		env, err := mailenv.Wait(ctx)
		var mb mailcore.Mailbox
		if err == nil {
			mb, err = env.Core.Mailbox(ctx, box)
		}
		if err == nil {
			switch mb.Use {
			case mailcore.UseTrash, mailcore.UseDrafts, mailcore.UseSent:
				return func() { ui.Echo(i18n.T("list.copies.where")) }
			}
			found, checked, err = findCopies(ctx, env.Core, mb)
		}
		if err != nil {
			return func() { l.handleErr(op, err) }
		}
		if len(found) == 0 {
			return func() { ui.Echo(i18n.Tn("list.copies.none", checked)) }
		}
		return func() {
			if gen != l.gen {
				return // 別のメールボックスに移った
			}
			l.markFound(op, found)
		}
	})
}

// findCopies は mb と、アカウントのほかのメールボックスを照合する。checked は mb の未読の数。
func findCopies(ctx context.Context, c mailcore.Core, mb mailcore.Mailbox) (found []dedupe.Copy, checked int, err error) {
	here := dedupe.Listing{Box: mb}
	if here.Items, err = allMessages(ctx, c, mb.ID); err != nil {
		return nil, 0, err
	}
	for _, s := range here.Items {
		if !s.Has(mailcore.FlagSeen) {
			checked++
		}
	}
	if checked == 0 {
		return nil, 0, nil
	}
	boxes, err := c.Mailboxes(ctx, mb.Account, mailcore.MailboxListOptions{})
	if err != nil {
		return nil, 0, err
	}
	var others []dedupe.Listing
	for _, o := range boxes {
		if !o.Selectable || o.ID == mb.ID || o.Use == mailcore.UseSent || o.Use == mailcore.UseDrafts {
			continue
		}
		items, err := allMessages(ctx, c, o.ID)
		if err != nil {
			return nil, 0, err
		}
		others = append(others, dedupe.Listing{Box: o, Items: items})
	}
	found, err = dedupe.Copies(ctx, c, here, others)
	return found, checked, err
}

// markFound は found に印を付ける。印は読み込んである行にしか付かないので、先に一覧を全部読む。
func (l *Leaf) markFound(op string, found []dedupe.Copy) {
	box, gen, q := l.mailbox, l.gen, l.query(0, 0)
	l.Go(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		var items []mailcore.Summary
		if err == nil {
			items, err = allWith(ctx, env.Core, box, q)
		}
		return func() {
			if err != nil {
				l.handleErr(op, err)
				return
			}
			if gen != l.gen || l.query(0, 0).Sort != q.Sort || l.desc != q.Descending || (l.query(0, 0).Filter != nil) != (q.Filter != nil) {
				return // 読んでいる間に表示を変えた
			}
			in := map[mailcore.MessageID]mailcore.Mailbox{}
			for _, f := range found {
				in[f.Message.ID] = f.In
			}
			l.filter = ""                        // 印が絞り込みで隠れないように
			l.items, l.total = items, len(items) // 同じメールボックスなので l.info はそのまま使える
			l.marked = map[mailcore.MessageID]bool{}
			first := -1
			places := map[string]int{}
			for i, s := range items {
				if mb, ok := in[s.ID]; ok {
					l.marked[s.ID] = true
					places[ui.MailboxPath(mb)]++
					if first < 0 {
						first = i
					}
				}
			}
			if first >= 0 {
				l.cur.Sel = first
				l.selected = items[first].ID
			}
			l.cur.Clamp(len(items), l.listHeight())
			text := i18n.Tn("list.copies.marked", len(l.marked), "detail", placesText(places))
			ui.Echo(ui.Truncate(text, ui.EchoWidth()-1))
		}
	})
}

// placesText は写しのある場所と数を、多い順に書く。
func placesText(places map[string]int) string {
	names := make([]string, 0, len(places))
	for n := range places {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		if places[names[i]] != places[names[j]] {
			return places[names[i]] > places[names[j]]
		}
		return names[i] < names[j]
	})
	for i, n := range names {
		names[i] = fmt.Sprintf("%s %d", n, places[n])
	}
	return strings.Join(names, ", ")
}
