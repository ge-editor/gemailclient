package core

import (
	"context"
	"io"
	"time"

	"github.com/ge-editor/gemailclient/mailcore"
)

// partial は一部だけ失敗したときのエラーを作る（全部成功なら nil）。
func partial(op string, ok, failed []mailcore.MessageID, err error) error {
	if len(failed) == 0 {
		return nil
	}
	e := opErr(op, "", "", err).(*mailcore.Error)
	e.Partial = &mailcore.PartialResult{Succeeded: ok, Failed: failed}
	return e
}

// SetFlags はフラグを変える（Add と Remove の両方にあれば Remove が勝つ）。
func (c *Core) SetFlags(ctx context.Context, ids []mailcore.MessageID, ch mailcore.FlagChange) error {
	groups, failed, firstErr := c.groupMessages(ctx, ids)
	if firstErr != nil && mailcore.KindOf(firstErr) == mailcore.KindCanceled {
		return opErr("SetFlags", "", "", firstErr)
	}
	var ok []mailcore.MessageID
	for _, g := range groups {
		err := g.a.b.StoreFlags(ctx, g.name, g.uv, g.uids, ch)
		g.a.noteErr(err)
		if err != nil {
			g.a.staleFromBackend(ctx, g.mbox, g.name, err)
			failed = append(failed, g.ids...)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		ok = append(ok, g.ids...)
		c.publish(mailcore.Event{Kind: mailcore.EventFlagsChanged, Account: g.a.cfg.ID, Mailbox: g.mbox, Messages: g.ids, View: g.a.bumpView(g.mbox)})
		if contains(ch.Add, mailcore.FlagSeen) || contains(ch.Remove, mailcore.FlagSeen) {
			c.publishStatus(g.a, g.mbox, g.name) // 未読数が変わる
		}
	}
	return partial("SetFlags", ok, failed, firstErr)
}

// Move / Copy は移動先での新しい ID を ids と同じ順で返す（分からなければ空文字列）。
func (c *Core) Move(ctx context.Context, ids []mailcore.MessageID, to mailcore.MailboxID) ([]mailcore.MessageID, error) {
	return c.transfer(ctx, "Move", ids, to, true)
}

func (c *Core) Copy(ctx context.Context, ids []mailcore.MessageID, to mailcore.MailboxID) ([]mailcore.MessageID, error) {
	return c.transfer(ctx, "Copy", ids, to, false)
}

func (c *Core) transfer(ctx context.Context, op string, ids []mailcore.MessageID, to mailcore.MailboxID, move bool) ([]mailcore.MessageID, error) {
	ta, tname, _, err := c.mailbox(ctx, to)
	if err != nil {
		return nil, opErr(op, accountOf(to), to, err)
	}
	groups, failed, firstErr := c.groupMessages(ctx, ids)
	if firstErr != nil && mailcore.KindOf(firstErr) == mailcore.KindCanceled {
		return nil, opErr(op, "", "", firstErr)
	}
	newIDs := map[mailcore.MessageID]mailcore.MessageID{}
	var ok, added []mailcore.MessageID
	var moved []*group
	var tuv uint32
	for _, g := range groups {
		if g.a != ta {
			// アカウントをまたぐ移動は APPEND が要る（未対応）
			failed = append(failed, g.ids...)
			if firstErr == nil {
				firstErr = &mailcore.Error{Kind: mailcore.KindUnsupported}
			}
			continue
		}
		if g.mbox == to {
			failed = append(failed, g.ids...)
			if firstErr == nil {
				firstErr = &mailcore.Error{Kind: mailcore.KindInvalid}
			}
			continue
		}
		var nu []mailcore.UID
		if move {
			nu, err = g.a.b.Move(ctx, g.name, g.uv, g.uids, tname)
		} else {
			nu, err = g.a.b.Copy(ctx, g.name, g.uv, g.uids, tname)
		}
		g.a.noteErr(err)
		if err != nil {
			g.a.staleFromBackend(ctx, g.mbox, g.name, err)
			failed = append(failed, g.ids...)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if tuv == 0 {
			if st, err := ta.b.Status(ctx, tname); err == nil {
				ta.checkUV(to, st.UIDValidity)
				tuv = st.UIDValidity
			}
		}
		if move {
			moved = append(moved, g)
		}
		for i, id := range g.ids {
			if i < len(nu) && nu[i] != 0 && tuv != 0 {
				newIDs[id] = messageID(to, tuv, nu[i])
				added = append(added, newIDs[id])
			}
		}
		ok = append(ok, g.ids...)
		if move {
			c.publish(mailcore.Event{Kind: mailcore.EventMessagesRemoved, Account: g.a.cfg.ID, Mailbox: g.mbox, Messages: g.ids, View: g.a.bumpView(g.mbox)})
		}
	}
	if len(ok) > 0 {
		c.publish(mailcore.Event{Kind: mailcore.EventMessagesAdded, Account: ta.cfg.ID, Mailbox: to, Messages: added, View: ta.bumpView(to)})
		for _, g := range moved {
			c.publishStatus(g.a, g.mbox, g.name)
		}
		c.publishStatus(ta, to, tname)
	}
	out := make([]mailcore.MessageID, len(ids))
	for i, id := range ids {
		out[i] = newIDs[id]
	}
	return out, partial(op, ok, failed, firstErr)
}

// statusTimeout は操作の後に件数を調べるときの上限。
const statusTimeout = 10 * time.Second

// publishStatus は今の件数を調べて知らせる（調べられなければ何もしない）。見張っていない
// メールボックス（既定では INBOX 以外）の件数はほかからは届かないので、件数の変わる操作の後に呼ぶ。
// 操作は済んでいるので、呼び出し側の窓が閉じても知らせる（取り消すのは Core の終了だけ）。
func (c *Core) publishStatus(a *account, mbox mailcore.MailboxID, name mailcore.MailboxName) {
	// 調べてから知らせるまでを順に行う（続けて操作したとき、古い件数が後から届かないように）
	a.statusMu.Lock()
	defer a.statusMu.Unlock()
	ctx, cancel := context.WithTimeout(c.ctx, statusTimeout)
	defer cancel()
	if st, err := a.b.Status(ctx, name); err == nil {
		c.publish(mailcore.Event{Kind: mailcore.EventMailboxStatus, Account: a.cfg.ID, Mailbox: mbox, Status: toStatus(st)})
	}
}

// trash はゴミ箱を探し、無ければ作る。
func (c *Core) trash(ctx context.Context, a *account) (mailcore.MailboxID, error) {
	if id, err := c.SpecialMailbox(ctx, a.cfg.ID, mailcore.UseTrash); err == nil {
		return id, nil
	} else if mailcore.KindOf(err) != mailcore.KindNotFound {
		return "", err
	}
	return c.CreateMailbox(ctx, a.cfg.ID, "", string(a.cfg.TrashName))
}

// Delete はアカウントの DeletePolicy に従って消す。既定はゴミ箱へ移動で、ゴミ箱の中の
// メールは \Deleted を付けて EXPUNGE する（ゴミ箱が無ければ作る）。今の場所を ids と同じ順で返す。
func (c *Core) Delete(ctx context.Context, ids []mailcore.MessageID) ([]mailcore.Placement, error) {
	groups, failed, firstErr := c.groupMessages(ctx, ids)
	if firstErr != nil && mailcore.KindOf(firstErr) == mailcore.KindCanceled {
		return nil, opErr("Delete", "", "", firstErr)
	}
	placed := map[mailcore.MessageID]mailcore.Placement{}
	var ok []mailcore.MessageID
	for _, g := range groups {
		policy := g.a.cfg.DeletePolicy
		if policy == mailcore.DeleteToTrash {
			tr, err := c.trash(ctx, g.a)
			if err != nil {
				failed = append(failed, g.ids...)
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			if tr != g.mbox {
				nu, err := c.Move(ctx, g.ids, tr)
				if err != nil {
					failed = append(failed, g.ids...)
					if firstErr == nil {
						firstErr = err
					}
				} else {
					ok = append(ok, g.ids...)
					for i, id := range g.ids {
						placed[id] = mailcore.Placement{Mailbox: tr, ID: nu[i]}
					}
				}
				continue
			}
			policy = mailcore.DeleteMarkAndExpunge
		}
		err := g.a.b.StoreFlags(ctx, g.name, g.uv, g.uids, mailcore.FlagChange{Add: []mailcore.Flag{mailcore.FlagDeleted}})
		if err == nil && policy == mailcore.DeleteMarkAndExpunge {
			err = g.a.b.Expunge(ctx, g.name, g.uv, g.uids)
		}
		g.a.noteErr(err)
		if err != nil {
			g.a.staleFromBackend(ctx, g.mbox, g.name, err)
			failed = append(failed, g.ids...)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		ok = append(ok, g.ids...)
		kind := mailcore.EventFlagsChanged
		if policy == mailcore.DeleteMarkAndExpunge {
			kind = mailcore.EventMessagesRemoved
		} else {
			for _, id := range g.ids {
				placed[id] = mailcore.Placement{Mailbox: g.mbox, ID: id}
			}
		}
		c.publish(mailcore.Event{Kind: kind, Account: g.a.cfg.ID, Mailbox: g.mbox, Messages: g.ids, View: g.a.bumpView(g.mbox)})
		if kind == mailcore.EventMessagesRemoved {
			c.publishStatus(g.a, g.mbox, g.name)
		}
	}
	out := make([]mailcore.Placement, len(ids))
	for i, id := range ids {
		out[i] = placed[id]
	}
	return out, partial("Delete", ok, failed, firstErr)
}

// Expunge は \Deleted のメールを消す（ids があればそれだけ）。
func (c *Core) Expunge(ctx context.Context, mbox mailcore.MailboxID, ids []mailcore.MessageID) error {
	a, name, _, err := c.mailbox(ctx, mbox)
	if err != nil {
		return opErr("Expunge", accountOf(mbox), mbox, err)
	}
	var uids []mailcore.UID
	uv := a.knownUV(mbox)
	for _, id := range ids {
		r, err := c.resolveMessage(ctx, id)
		if err != nil {
			return opErr("Expunge", a.cfg.ID, mbox, err)
		}
		if r.mbox != mbox {
			return &mailcore.Error{Kind: mailcore.KindInvalid, Op: "Expunge", Account: a.cfg.ID, Mailbox: mbox}
		}
		uids, uv = append(uids, r.uid), r.uv
	}
	err = a.b.Expunge(ctx, name, uv, uids)
	a.noteErr(err)
	if err != nil {
		a.staleFromBackend(ctx, mbox, name, err)
		return opErr("Expunge", a.cfg.ID, mbox, err)
	}
	c.publish(mailcore.Event{Kind: mailcore.EventMessagesRemoved, Account: a.cfg.ID, Mailbox: mbox, Messages: ids, View: a.bumpView(mbox)})
	c.publishStatus(a, mbox, name)
	return nil
}

// Append はメールを追加し、その ID を返す（サーバーが UIDPLUS を持たなければ空）。
func (c *Core) Append(ctx context.Context, mbox mailcore.MailboxID, raw io.Reader, opt mailcore.AppendOptions) (mailcore.MessageID, error) {
	a, name, _, err := c.mailbox(ctx, mbox)
	if err != nil {
		return "", opErr("Append", accountOf(mbox), mbox, err)
	}
	date := opt.Date
	if date.IsZero() {
		date = time.Now()
	}
	uv, uid, err := a.b.Append(ctx, name, raw, opt.Flags, date)
	a.noteErr(err)
	if err != nil {
		return "", opErr("Append", a.cfg.ID, mbox, err)
	}
	a.checkUV(mbox, uv)
	id := messageID(mbox, uv, uid)
	var msgs []mailcore.MessageID
	if id != "" {
		msgs = []mailcore.MessageID{id}
	}
	c.publish(mailcore.Event{Kind: mailcore.EventMessagesAdded, Account: a.cfg.ID, Mailbox: mbox, Messages: msgs, View: a.bumpView(mbox)})
	c.publishStatus(a, mbox, name)
	return id, nil
}
