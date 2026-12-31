package mailcomposeleaf

import (
	"strings"

	"github.com/ge-editor/editorleaf/editbuffer"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
)

// templateChoice は選ぶ定型文。
type templateChoice struct{ name, subject, text string }

// InsertTemplate（C-c C-t）は定型文（[[template]]）を選んで、本文のカーソルの所に入れる。署名と違い、
// 区切りの "-- " は付けず、入っているものと入れ替えもしない。定型文に件名があれば件名も入れる。
func (l *Leaf) InsertTemplate() {
	if !l.ownsBuffer() || !l.editable() {
		return
	}
	env := mailenv.Current()
	if env == nil || len(env.Templates) == 0 {
		ui.Echo(i18n.T("compose.template.unset"))
		return
	}
	var items []ui.PickItem
	var subjects []string
	for _, t := range env.Templates {
		if t.Subject != "" {
			subjects = append(subjects, oneSpace(t.Subject))
		}
		s, err := t.Text()
		if err != nil {
			items = append(items, ui.PickItem{Label: t.Name, Disabled: err.Error()})
			continue
		}
		s = strings.TrimRight(strings.TrimLeft(strings.ReplaceAll(s, "\r\n", "\n"), "\n"), " \t\n")
		label := t.Name + firstLine(s)
		if t.Subject != "" {
			label = t.Name + "  " + t.Subject
		}
		items = append(items, ui.PickItem{Label: label, Value: templateChoice{t.Name, t.Subject, s}})
	}
	gen := l.gen
	ui.Pick.Pick(ui.PickRequest{
		Prompt: i18n.T("compose.template.prompt"),
		Items:  filterItems(items),
		Done: func(it ui.PickItem) {
			if c, ok := it.Value.(templateChoice); ok && gen == l.gen && l.ownsBuffer() && l.editable() {
				l.putTemplate(c, subjects)
			}
		},
	})
}

func oneSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

// putTemplate は定型文を入れる（本文と件名を合わせて、元に戻す 1 回分）。定型文に件名が
// あれば、今の件名の前に付ける（joinSubject）。subjects は全部の定型文の件名。
func (l *Leaf) putTemplate(c templateChoice, subjects []string) {
	text := l.Text()
	e, ok := newDraftText(text)
	if !ok {
		l.parse(false) // 誤りの行に移して知らせる
		return
	}
	_, _, bodyLine, _ := splitDraft(text)
	pos := l.GetRowsPos()
	row, col := pos.RowIndex-bodyLine, pos.ColIndex
	if row < 0 { // ヘッダにいれば本文の始め
		row, col = 0, 0
	}
	e.body, row, col = templateAt(e.body, row, col, c.text)
	if c.subject != "" {
		e.set("subject", joinSubject(c.subject, e.value("subject"), subjects))
	}
	if err := l.setText(e.String()); err != nil {
		ui.ShowError(i18n.T("compose.op.template"), err)
		return
	}
	_, _, bodyLine, _ = splitDraft(l.Text()) // 件名の行を足すとずれる
	l.SetRowsPos(editbuffer.RowsPos{RowIndex: bodyLine + row, ColIndex: col})
	ui.Echo(i18n.T("compose.template.inserted", "name", c.name))
}

// subjectSep は定型文の件名と元の件名の間。
const subjectSep = "; "

// joinSubject は「定型文の件名; 元の件名」を返す（元が空なら定型文の件名だけ）。元の件名の前に、もう定型文の
// 件名（subjects のどれか。一方が他方の始まりなら長いほう）が付いていれば、重ねずに付け替える。
func joinSubject(subject, now string, subjects []string) string {
	cut := 0
	for _, s := range subjects {
		switch {
		case now == s:
			return subject
		case strings.HasPrefix(now, s+subjectSep):
			cut = max(cut, len(s+subjectSep))
		}
	}
	if now = now[cut:]; now == "" {
		return subject
	}
	return subject + subjectSep + now
}

// templateAt は text を body の row 行目の col に入れ、本文と、カーソルを置く所を返す。1 行の定型文は文の途中にも
// そのまま入り、カーソルはその後ろ。複数行の定型文は前後の文とは別の行にし、カーソルはその頭（宛名などを書き足す所）。
func templateAt(body string, row, col int, text string) (string, int, int) {
	lines := strings.Split(body, "\n")
	row = min(row, len(lines)-1)
	col = min(col, len(lines[row]))
	before, after := lines[row][:col], lines[row][col:]
	at := row
	if !strings.Contains(text, "\n") {
		col += len(text)
	} else {
		if blank(before) {
			before = ""
		} else {
			before += "\n"
			at++
		}
		if blank(after) {
			after = ""
		} else {
			after = "\n" + after
		}
		col = 0
	}
	lines[row] = before + text + after
	return strings.Join(lines, "\n"), at, col
}
