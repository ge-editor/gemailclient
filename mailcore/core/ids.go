package core

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/ge-editor/gemailclient/mailcore"
)

// MessageID は "<MailboxID>#<UIDVALIDITY>.<UID>"（Leaf は解釈しない）。

func messageID(mbox mailcore.MailboxID, uv uint32, uid mailcore.UID) mailcore.MessageID {
	if uid == 0 {
		return ""
	}
	return mailcore.MessageID(fmt.Sprintf("%s#%d.%d", mbox, uv, uid))
}

func parseMessageID(id mailcore.MessageID) (mailcore.MailboxID, uint32, mailcore.UID, error) {
	s := string(id)
	i := strings.LastIndexByte(s, '#')
	if i < 0 {
		return "", 0, 0, badID(id)
	}
	uvs, uids, ok := strings.Cut(s[i+1:], ".")
	if !ok {
		return "", 0, 0, badID(id)
	}
	uv, err1 := strconv.ParseUint(uvs, 10, 32)
	uid, err2 := strconv.ParseUint(uids, 10, 32)
	if err1 != nil || err2 != nil || uid == 0 {
		return "", 0, 0, badID(id)
	}
	return mailcore.MailboxID(s[:i]), uint32(uv), mailcore.UID(uid), nil
}

func badID(id any) error {
	return &mailcore.Error{Kind: mailcore.KindNotFound, Err: fmt.Errorf("malformed id %q", id)}
}

func accountOf(id mailcore.MailboxID) mailcore.AccountID {
	a, _, _ := strings.Cut(string(id), ":")
	return mailcore.AccountID(a)
}

// mailbox は MailboxID のアカウントと名前を返す。
func (c *Core) mailbox(ctx context.Context, id mailcore.MailboxID) (*account, mailcore.MailboxName, *mailcore.BackendMailbox, error) {
	a := c.accounts[accountOf(id)]
	if a == nil {
		return nil, "", nil, &mailcore.Error{Kind: mailcore.KindNotFound, Account: accountOf(id), Mailbox: id,
			Err: fmt.Errorf("%w %q", mailcore.ErrNoAccount, accountOf(id))}
	}
	name, m, err := a.resolve(ctx, id)
	if err != nil {
		return nil, "", nil, err
	}
	return a, name, m, nil
}

// msgRef は解決した MessageID。
type msgRef struct {
	id   mailcore.MessageID
	a    *account
	mbox mailcore.MailboxID
	name mailcore.MailboxName
	uv   uint32
	uid  mailcore.UID
}

// resolveMessage は MessageID を解決し、UIDVALIDITY が今と違えば KindStale を返す。
func (c *Core) resolveMessage(ctx context.Context, id mailcore.MessageID) (msgRef, error) {
	mbox, uv, uid, err := parseMessageID(id)
	if err != nil {
		return msgRef{}, err
	}
	a, name, _, err := c.mailbox(ctx, mbox)
	if err != nil {
		return msgRef{}, err
	}
	cur := a.knownUV(mbox)
	if cur == 0 {
		st, err := a.b.Status(ctx, name)
		a.noteErr(err)
		if err != nil {
			return msgRef{}, err
		}
		a.checkUV(mbox, st.UIDValidity)
		cur = st.UIDValidity
	}
	if cur != uv {
		if a.gone(ctx, mbox) {
			return msgRef{}, &mailcore.Error{Kind: mailcore.KindNotFound, Account: a.cfg.ID, Mailbox: mbox, Err: fmt.Errorf("mailbox of %s is gone", id)}
		}
		return msgRef{}, &mailcore.Error{Kind: mailcore.KindStale, Account: a.cfg.ID, Mailbox: mbox, Err: fmt.Errorf("message %s is stale", id)}
	}
	return msgRef{id: id, a: a, mbox: mbox, name: name, uv: uv, uid: uid}, nil
}

// group はメールボックスごとにまとめた MessageID。
type group struct {
	a    *account
	mbox mailcore.MailboxID
	name mailcore.MailboxName
	uv   uint32
	uids []mailcore.UID
	ids  []mailcore.MessageID
}

// groupMessages は ID をメールボックスごとにまとめる。解決できない ID は bad に入れる。
func (c *Core) groupMessages(ctx context.Context, ids []mailcore.MessageID) (groups []*group, bad []mailcore.MessageID, firstErr error) {
	idx := map[mailcore.MailboxID]*group{}
	for _, id := range ids {
		r, err := c.resolveMessage(ctx, id)
		if err != nil {
			if mailcore.KindOf(err) == mailcore.KindCanceled {
				return nil, nil, err
			}
			bad = append(bad, id)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		g := idx[r.mbox]
		if g == nil {
			g = &group{a: r.a, mbox: r.mbox, name: r.name, uv: r.uv}
			idx[r.mbox] = g
			groups = append(groups, g)
		}
		g.uids = append(g.uids, r.uid)
		g.ids = append(g.ids, id)
	}
	return groups, bad, firstErr
}

// staleFromBackend は Backend が KindStale を返したときに UIDVALIDITY を取り直す。
func (a *account) staleFromBackend(ctx context.Context, mbox mailcore.MailboxID, name mailcore.MailboxName, err error) {
	if mailcore.KindOf(err) != mailcore.KindStale {
		return
	}
	if st, serr := a.b.Status(ctx, name); serr == nil {
		a.checkUV(mbox, st.UIDValidity)
	}
}
