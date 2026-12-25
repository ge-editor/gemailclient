package mailcomposeleaf

import (
	"strings"

	"github.com/ge-editor/gemailclient/addressbook"
	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/compose"
)

// InsertGroup（C-c C-r、mail-insert-group）は、アドレス帳のタグ（グループ）を選び（Tab で補完）、
// そのタグを持つ全員のアドレスを宛先に足す。カーソルが To・Cc・Bcc の行にあればその行に、
// それ以外は To に足す（一斉送信で互いのアドレスを見せないなら Bcc の行で使う）。
// もう To・Cc・Bcc にあるアドレスは足さない。「営業部」は「営業部/1課」なども含む。
func (l *Leaf) InsertGroup() {
	if !l.ownsBuffer() || !l.editable() {
		return
	}
	book, err := mailenv.Contacts()
	if book == nil {
		ui.ShowError(i18n.T("contact.op"), err)
		return
	}
	if err != nil {
		ui.ShowError(i18n.T("contact.op.skipped"), err)
	}
	tags := book.Tags()
	if len(tags) == 0 {
		ui.Echo(i18n.T("compose.group.notags"))
		return
	}
	target := l.groupTarget()
	ui.AskChoice(i18n.T("compose.group.prompt", "header", headerNames[target]), "", tags, false, func(tag string) {
		if tag == "" {
			return
		}
		members := book.WithTag(tag)
		if len(members) == 0 {
			ui.Echo(i18n.T("compose.group.empty", "tag", tag))
			return
		}
		added, skipped, err := l.insertAddresses(target, members)
		if err != nil {
			ui.ShowError(i18n.T("compose.group.op"), err)
			return
		}
		if added == 0 {
			ui.Echo(i18n.T("compose.group.already", "tag", tag))
			return
		}
		msg := i18n.Tn("compose.group.added", added, "header", headerNames[target], "tag", tag)
		if skipped > 0 {
			msg += i18n.Tn("compose.group.skipped", skipped)
		}
		ui.Echo(msg)
	})
}

// groupTarget はカーソルのあるヘッダ（to・cc・bcc）。それ以外なら "to"。
func (l *Leaf) groupTarget() string {
	hs, _, bodyLine, herr := splitDraft(l.Text())
	row := l.GetRowsPos().RowIndex
	if herr != nil || row >= bodyLine-1 {
		return "to"
	}
	for i, h := range hs {
		next := bodyLine - 1
		if i+1 < len(hs) {
			next = hs[i+1].line
		}
		if row >= h.line && row < next && (h.name == "to" || h.name == "cc" || h.name == "bcc") {
			return h.name
		}
	}
	return "to"
}

// insertAddresses は members の優先するアドレスを name（小文字）のヘッダの最後に足す。
// ヘッダが無ければ空行の前に作る。カーソルの位置は保つ。
func (l *Leaf) insertAddresses(name string, members []addressbook.Contact) (added, skipped int, err error) {
	text := l.Text()
	hs, _, bodyLine, herr := splitDraft(text)
	if herr != nil {
		l.GotoLine(herr.Line, 0)
		return 0, 0, herr
	}
	have := map[string]bool{}
	for _, h := range hs {
		if h.name == "to" || h.name == "cc" || h.name == "bcc" {
			for _, a := range compose.ParseAddresses(h.value) {
				have[strings.ToLower(a.Address)] = true
			}
		}
	}
	var add []string
	for _, c := range members {
		p := c.Primary()
		if p == "" || have[strings.ToLower(p)] {
			skipped++
			continue
		}
		have[strings.ToLower(p)] = true
		add = append(add, compose.FormatAddress(mailcore.Address{Name: c.DisplayName(), Address: p}))
	}
	if len(add) == 0 {
		return 0, skipped, nil
	}
	lines := strings.Split(text, "\n")
	pos := l.GetRowsPos()
	last := -1 // 足すヘッダの最後の行（続きの行を含む）
	for i, h := range hs {
		if h.name != name {
			continue
		}
		last = bodyLine - 2
		if i+1 < len(hs) {
			last = hs[i+1].line - 1
		}
	}
	if last >= 0 {
		sep := ", "
		if _, v, ok := strings.Cut(lines[last], ":"); ok && strings.TrimSpace(v) == "" && !strings.HasPrefix(lines[last], " ") {
			sep = " " // 「To:」だけの行
			lines[last] = strings.TrimRight(lines[last], " ")
		}
		lines[last] += sep + strings.Join(add, ", ")
	} else {
		at := max(0, bodyLine-1)
		lines = append(lines[:at], append([]string{headerNames[name] + ": " + strings.Join(add, ", ")}, lines[at:]...)...)
		if pos.RowIndex >= at {
			pos.RowIndex++
		}
	}
	if err := l.ReplaceAllBytes([]byte(strings.Join(lines, "\n"))); err != nil {
		return 0, 0, err
	}
	l.SetRowsPos(pos)
	return len(add), skipped, nil
}
