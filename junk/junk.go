// Package junk は迷惑メールの指定と解除：キーワード $Junk・$NotJunk を付け替え、迷惑メールの
// メールボックス（役割 \Junk。無ければ "Junk" を作る）と受信箱の間を動かす。
//
// 手元のフィルタ（spam）を使っていれば、指定と解除はその教師になる：動かす前に学ばせる。
//
// ge には依存しない。
package junk

import (
	"context"

	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/spam"
)

// MailboxName は迷惑メールのメールボックスが無いときに作る名前（IMAP Provider はこの名前に \Junk を付ける）。
const MailboxName = "Junk"

// Result は Mark の結果。
type Result struct {
	// Moved は動かした数（もう行き先にあったものは数えない）。
	Moved int
	// To は行き先のメールボックス。解除で動かすものが無かったときは空。
	To mailcore.MailboxID
	// Learned はフィルタが新しく学んだ数、LearnErr は学べなかった最初の理由（学べなくても移動はする）。
	Learned  int
	LearnErr error
	// Lessons は学んだこと（元に戻すときに取り消す）。
	Lessons []spam.Lesson
}

// InJunk は mailbox が迷惑メールのメールボックスか。
func InJunk(ctx context.Context, c mailcore.Core, mailbox mailcore.MailboxID) (bool, error) {
	mb, err := c.Mailbox(ctx, mailbox)
	if err != nil {
		return false, err
	}
	if mb.Use == mailcore.UseJunk {
		return true, nil
	}
	id, err := c.SpecialMailbox(ctx, mb.Account, mailcore.UseJunk)
	if err != nil {
		if mailcore.KindOf(err) == mailcore.KindNotFound {
			return false, nil
		}
		return false, err
	}
	return id == mailbox, nil
}

// Mark は msgs（同じアカウントのメール）を迷惑メールに指定する（spam）・指定を解除する。
//
//   - 指定：$Junk を付けて $NotJunk を外し、迷惑メールのメールボックスに移す。
//   - 解除：$NotJunk を付けて $Junk を外し、迷惑メールのメールボックスにあるものを受信箱に移す
//     （ほかのメールボックスにあるものは動かさない）。
//
// どちらもフィルタの付けた印を外す。f を使っていれば学ばせる（使っていなければ f は nil でよい）。
func Mark(ctx context.Context, c mailcore.Core, msgs []mailcore.Summary, isSpam bool, f *spam.Filter) (Result, error) {
	var res Result
	if len(msgs) == 0 {
		return res, nil
	}
	first, err := c.Mailbox(ctx, msgs[0].Mailbox)
	if err != nil {
		return res, err
	}
	in := map[mailcore.MailboxID]bool{} // 迷惑メールのメールボックスか
	var all, move []mailcore.MessageID
	for _, m := range msgs {
		if _, ok := in[m.Mailbox]; !ok {
			if in[m.Mailbox], err = InJunk(ctx, c, m.Mailbox); err != nil {
				return res, err
			}
		}
		all = append(all, m.ID)
		if in[m.Mailbox] != isSpam {
			move = append(move, m.ID)
		}
	}
	if isSpam {
		res.To, err = junkMailbox(ctx, c, first.Account)
	} else if len(move) > 0 {
		res.To, err = c.SpecialMailbox(ctx, first.Account, mailcore.UseInbox)
	}
	if err != nil {
		return res, err
	}
	// 移動すると ID が変わるので、学ぶのとキーワードを付けるのを先にする
	if f.Enabled() {
		for _, id := range all {
			ok, lesson, err := f.TeachMessage(ctx, c, id, isSpam)
			if ok {
				res.Learned++
				res.Lessons = append(res.Lessons, lesson)
			}
			if err != nil && res.LearnErr == nil {
				res.LearnErr = err
			}
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
		}
	}
	ch := mailcore.FlagChange{Add: []mailcore.Flag{mailcore.KeywordJunk}, Remove: []mailcore.Flag{mailcore.KeywordNotJunk}}
	if !isSpam {
		ch.Add, ch.Remove = ch.Remove, ch.Add
	}
	ch.Remove = append(ch.Remove, mailcore.KeywordAutoJunk, mailcore.KeywordMaybeJunk)
	flagErr := c.SetFlags(ctx, all, ch)
	if len(move) == 0 {
		return res, flagErr
	}
	// キーワードを受け付けないサーバーもあるので、付けられなくても移動はする
	if _, err := c.Move(ctx, move, res.To); err != nil {
		return res, err
	}
	res.Moved = len(move)
	return res, nil
}

// junkMailbox は迷惑メールのメールボックス。無ければ作って購読する。
func junkMailbox(ctx context.Context, c mailcore.Core, a mailcore.AccountID) (mailcore.MailboxID, error) {
	id, err := c.SpecialMailbox(ctx, a, mailcore.UseJunk)
	if err == nil || mailcore.KindOf(err) != mailcore.KindNotFound {
		return id, err
	}
	if id, err = c.CreateMailbox(ctx, a, "", MailboxName); err != nil {
		return "", err
	}
	return id, c.SetSubscribed(ctx, id, true)
}
