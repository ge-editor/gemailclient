package dedupe

import (
	"context"
	"crypto/sha256"

	"github.com/ge-editor/gemailclient/mailcore"
)

// Listing はメールボックスと、その中のメール。
type Listing struct {
	Box   mailcore.Mailbox
	Items []mailcore.Summary
}

// Copy は、ほかのメールボックスに先に届いた写しのあるメール。
type Copy struct {
	Message mailcore.Summary
	// In は先に届いた写しのあるメールボックス（ゴミ箱とほかの両方にあれば、ほかの方）。
	In mailcore.Mailbox
}

// Copies は here のメールのうち、others のどれかに同じメール（Find と同じ決まり）が先に届いているものを
// 返す（here の順）。取り込み直しで、捨てた・整理したメールがまた入ったものを探すためのもの。
//
// 未読のものだけを見る：フォルダに残した方のメールにも、ゴミ箱に古い写しのあることがあるため。下書きと
// 削除の印の付いたものは、どちらの側でも見ない。
func Copies(ctx context.Context, c mailcore.Core, here Listing, others []Listing) ([]Copy, error) {
	type source struct {
		s   mailcore.Summary
		box mailcore.Mailbox
	}
	skip := func(s mailcore.Summary) bool { return s.Has(mailcore.FlagDeleted) || s.Has(mailcore.FlagDraft) }
	byKey := map[string][]source{}
	for _, s := range here.Items {
		if !s.Has(mailcore.FlagSeen) && !skip(s) {
			byKey[candidateKey(s)] = nil
		}
	}
	// ゴミ箱は後で見る
	for _, trash := range []bool{false, true} {
		for _, o := range others {
			if o.Box.ID == here.Box.ID || (o.Box.Use == mailcore.UseTrash) != trash {
				continue
			}
			for _, s := range o.Items {
				k := candidateKey(s)
				if l, ok := byKey[k]; ok && !skip(s) {
					byKey[k] = append(l, source{s, o.Box})
				}
			}
		}
	}

	type digest struct {
		exact, same [sha256.Size]byte
		ok          bool
	}
	known := map[mailcore.MessageID]digest{}
	read := func(id mailcore.MessageID) (digest, error) {
		if d, ok := known[id]; ok {
			return d, nil
		}
		var d digest
		raw, err := readRaw(ctx, c, id)
		if err != nil {
			if k := mailcore.KindOf(err); k != mailcore.KindNotFound && k != mailcore.KindStale {
				return d, err
			}
		} else if len(raw) > 0 {
			d.exact, d.same = digests(raw)
			d.ok = true
		}
		known[id] = d
		return d, nil
	}
	var out []Copy
	for _, s := range here.Items {
		if s.Has(mailcore.FlagSeen) || skip(s) {
			continue
		}
		for _, o := range byKey[candidateKey(s)] {
			if !o.s.InternalDate.Before(s.InternalDate) {
				continue
			}
			a, err := read(s.ID)
			if err != nil {
				return nil, err
			}
			b, err := read(o.s.ID)
			if err != nil {
				return nil, err
			}
			if a.ok && b.ok && (a.exact == b.exact || messageID(s) != "" && a.same == b.same) {
				out = append(out, Copy{Message: s, In: o.box})
				break
			}
		}
	}
	return out, nil
}
