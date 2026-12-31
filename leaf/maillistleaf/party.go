package maillistleaf

import (
	"context"
	"slices"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/compose"
	"github.com/ge-editor/gemailclient/mailcore/idn"
)

// 名前の列に出す「通信相手」。受信箱では Reply-To か From、下書きと送信済みでは宛先、
// ほかのメールボックスでは自分が出したメールなら宛先、そうでなければ受信箱と同じ。

// boxInfo は通信相手を決めるのに要る、アカウントとメールボックスの用途。
type boxInfo struct {
	accounts []mailcore.Account
	uses     map[mailcore.MailboxID]mailcore.SpecialUse
}

// loadBoxInfo は items のあるメールボックスの用途とアカウントを調べる。分からないものは用途なしとして扱う。
func loadBoxInfo(ctx context.Context, c mailcore.Core, items []mailcore.Summary) boxInfo {
	info := boxInfo{uses: map[mailcore.MailboxID]mailcore.SpecialUse{}}
	info.accounts, _ = c.Accounts(ctx)
	for _, it := range items {
		if _, ok := info.uses[it.Mailbox]; ok {
			continue
		}
		mb, err := c.Mailbox(ctx, it.Mailbox)
		if err != nil {
			mb.Use = mailcore.UseNone
		}
		info.uses[it.Mailbox] = mb.Use
	}
	return info
}

// add は続きのページで分かったものを足す。
func (b *boxInfo) add(o boxInfo) {
	if b.uses == nil {
		b.uses = map[mailcore.MailboxID]mailcore.SpecialUse{}
	}
	b.accounts = o.accounts
	for id, use := range o.uses {
		b.uses[id] = use
	}
}

func (b boxInfo) self(l []mailcore.Address) bool {
	return slices.ContainsFunc(l, func(a mailcore.Address) bool {
		_, ok := compose.AccountByAddress(b.accounts, a.Address, "")
		return ok
	})
}

// outgoing は宛先を出すメール（自分が書いたもの）なら true。
func (b boxInfo) outgoing(s mailcore.Summary) bool {
	switch b.uses[s.Mailbox] {
	case mailcore.UseInbox:
		return false
	case mailcore.UseDrafts, mailcore.UseSent:
		return true
	}
	return b.self(s.Envelope.From)
}

// party は通信相手の名前と、ほかにも宛先があるときの「他 N」（無ければ ""）。
func (b boxInfo) party(s mailcore.Summary) (name, others string) {
	env := s.Envelope
	if !b.outgoing(s) {
		return addrText(correspondent(env)), ""
	}
	for _, l := range [][]mailcore.Address{env.To, env.Cc, env.Bcc} {
		if len(l) == 0 {
			continue
		}
		if len(l) > 1 {
			others = i18n.T("list.party.others", "count", len(l)-1)
		}
		return addrText(l[0]), others
	}
	return i18n.T("list.party.none"), ""
}

// partyText は絞り込みに使う、切り詰めない通信相手。
func (b boxInfo) partyText(s mailcore.Summary) string {
	name, others := b.party(s)
	if others != "" {
		name += " " + others
	}
	return name
}

// partyCell は通信相手を幅 w に収める。「他 N」は残して名前のほうを切り詰める。
func (b boxInfo) partyCell(s mailcore.Summary, w int) string {
	name, others := b.party(s)
	if others == "" {
		return ui.Fit(name, w)
	}
	return ui.Fit(ui.Truncate(ui.Clean(name), w-1-ui.Width(others))+" "+others, w)
}

// correspondent は届いたメールの相手。Reply-To があればそれ。ただし次のときは From にする。
//   - メーリングリスト：Reply-To が To か Cc にもある（投稿した人が分からなくなる）
//   - 配信サービスなど：Reply-To に名前が無く、From と同じ組織のドメイン（From の名前のほうが分かりやすい）
//
// IMAP の ENVELOPE は、Reply-To ヘッダが無ければ From と同じものを返す。
func correspondent(env mailcore.Envelope) mailcore.Address {
	if len(env.From) == 0 {
		if len(env.ReplyTo) > 0 {
			return env.ReplyTo[0]
		}
		return mailcore.Address{}
	}
	from := env.From[0]
	if len(env.ReplyTo) == 0 {
		return from
	}
	for _, r := range env.ReplyTo {
		for _, l := range [][]mailcore.Address{env.To, env.Cc} {
			if slices.ContainsFunc(l, func(a mailcore.Address) bool { return compose.SameAddress(a.Address, r.Address) }) {
				return from
			}
		}
	}
	r := env.ReplyTo[0]
	if r.Address == "" || compose.SameAddress(r.Address, from.Address) {
		return from
	}
	if r.Name == "" && from.Name != "" && compose.SameOrg(compose.DomainOf(r.Address), compose.DomainOf(from.Address)) {
		return from
	}
	return r
}

func addrText(a mailcore.Address) string {
	if a.Name != "" {
		return a.Name
	}
	return idn.Unicode(a.Address)
}

// forUse はメールボックスの用途に合わせて問い合わせを直す（何度当てても同じ）。
//   - 下書き：既読として保存されるので、「未読だけ」では絞らず全部出す
//   - 下書き・送信済み：名前の列が宛先なので、差出人順は宛先順にする
func forUse(q mailcore.ListQuery, use mailcore.SpecialUse) mailcore.ListQuery {
	if use == mailcore.UseDrafts {
		q.Filter = nil
	}
	if q.Sort == mailcore.SortFrom && byRecipient(use) {
		q.Sort = mailcore.SortTo
	}
	return q
}

func byRecipient(use mailcore.SpecialUse) bool {
	return use == mailcore.UseDrafts || use == mailcore.UseSent
}
