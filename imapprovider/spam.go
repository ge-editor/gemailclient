package imapprovider

import (
	"context"
	"io"
	"time"
)

// junkMailbox は迷惑メールの置き場所（specialUse で \Junk になる名前。無ければ取り込みが作る）。
const junkMailbox = "Junk"

// judge は POP3 で取り込んだメールを迷惑メールのフィルタで調べる（pop3.Fetcher.Judge）。判定できなければ
// INBOX に置く。取り込みは止めない。
func (p *Provider) judge(raw io.Reader) (mailbox string, keywords []string, note string) {
	if !p.spam.Enabled() {
		return "", nil, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	v, err := p.spam.Judge(ctx, raw)
	if err != nil {
		return "", nil, err.Error()
	}
	if k := v.Keyword(); k != "" {
		keywords = []string{string(k)}
	}
	if v.Move {
		mailbox = junkMailbox
	}
	return mailbox, keywords, v.String()
}
