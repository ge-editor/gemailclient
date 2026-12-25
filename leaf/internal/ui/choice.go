package ui

import (
	"strings"

	"github.com/ge-editor/editorleaf"
	"github.com/ge-editor/keychord"

	"github.com/ge-editor/gemailclient/i18n"
)

// AskChoice は choices から選ぶ 1 行の入力を求める（ミニバッファ）。Tab で補完し、候補が
// 複数ならエコー行に並べる。choices に無い文字も入力できる（done にそのまま渡す）。
// multi なら「a, b」のように , で区切って複数を入力でき、補完は最後の項目に効く。
// テストなどで Prompt を差し替えているときは Prompt.Ask を使う（補完はしない）。
func AskChoice(prompt, initial string, choices []string, multi bool, done func(string)) {
	if _, ok := Prompt.(minibuffer); !ok {
		Prompt.Ask(prompt, initial, done)
		return
	}
	mb := editorleaf.MinibufferManager()
	session := editorleaf.NewSession(prompt, func(km *keychord.RootNode, e *editorleaf.Editorleaf) {
		BindLineEditing(km, e)
		km.Bind("Tab").Do(func() {
			b, _, _ := mb.GetBytes()
			s, matches := Complete(string(b), choices, multi)
			if s != string(b) {
				mb.SetStringAtEnd(s)
			}
			switch {
			case len(matches) == 0:
				Echo(i18n.T("ui.choice.none"))
			case len(matches) > 1:
				Echo(choiceList(matches))
			}
		})
		km.Bind("Enter").Do(func() {
			b, _, _ := mb.GetBytes()
			mb.Close()
			done(strings.TrimSpace(string(b)))
		})
	})
	mb.Start(session, nil)
	if initial != "" {
		mb.SetStringAtEnd(initial)
	}
}

// choiceList は候補を 1 行に並べる（多すぎれば後を省く）。
func choiceList(m []string) string {
	const max = 12
	s := strings.Join(m[:min(len(m), max)], "  ")
	if len(m) > max {
		s += "  …"
	}
	return s
}

// Complete は input の（multi なら最後の , の後の）項目を choices で補完する。先頭が合うもの、
// 無ければどこかに含むもの（大文字小文字を区別しない）を候補にし、候補が 1 つならそれに、
// 複数なら共通の先頭まで伸ばした入力と候補を返す。
func Complete(input string, choices []string, multi bool) (string, []string) {
	head, word := "", input
	if multi {
		if i := strings.LastIndex(input, ","); i >= 0 {
			head, word = input[:i+1]+" ", strings.TrimSpace(input[i+1:])
		}
	}
	w := strings.ToLower(strings.TrimSpace(word))
	var pre, sub []string
	for _, c := range choices {
		lc := strings.ToLower(c)
		switch {
		case strings.HasPrefix(lc, w):
			pre = append(pre, c)
		case strings.Contains(lc, w):
			sub = append(sub, c)
		}
	}
	m := pre
	if len(m) == 0 {
		m = sub
	}
	switch len(m) {
	case 0:
		return input, nil
	case 1:
		return head + m[0], m
	}
	if len(pre) == 0 { // どこかに含むものだけ：共通の先頭は無いので入力はそのまま
		return input, m
	}
	cp := []rune(m[0])
	for _, c := range m[1:] {
		r := []rune(c)
		n := 0
		for n < len(cp) && n < len(r) && strings.EqualFold(string(cp[n]), string(r[n])) {
			n++
		}
		cp = cp[:n]
	}
	if len([]rune(word)) >= len(cp) {
		return input, m
	}
	return head + string(cp), m
}
