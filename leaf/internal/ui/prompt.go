package ui

import (
	"strings"

	"github.com/ge-editor/editorleaf"
	"github.com/ge-editor/keychord"
	"github.com/ge-editor/locale"
)

// Prompter は利用者に入力を求める（ge のミニバッファ）。done は UI ゴルーチンで呼ばれる。
// C-g で取り消したときは呼ばれない。
type Prompter interface {
	// Ask は 1 行の入力を求める。
	Ask(prompt, initial string, done func(text string))
	// Confirm は y/n を求め、y のとき yes を呼ぶ。
	Confirm(prompt string, yes func())
}

// Prompt は使う Prompter（テストで差し替える）。
var Prompt Prompter = minibuffer{}

type minibuffer struct{}

func (minibuffer) Ask(prompt, initial string, done func(string)) {
	mb := editorleaf.MinibufferManager()
	session := editorleaf.NewSession(prompt, func(km *keychord.RootNode, e *editorleaf.Editorleaf) {
		BindLineEditing(km, e)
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

func (minibuffer) Confirm(prompt string, yes func()) {
	editorleaf.AskAnswer(prompt, editorleaf.YesNo, func(a locale.Answer) {
		if a == locale.AnswerYes {
			yes()
		}
	})
}

// BindLineEditing は 1 行の入力欄の基本的な編集キーを付ける（ge の
// KeysetMinibufferCommon は ge の main パッケージにあって使えないので、よく使うものだけ）。
// 割り当てのない文字キーは editorleaf が入力する。
func BindLineEditing(km *keychord.RootNode, e *editorleaf.Editorleaf) {
	km.Bind("Left").Do(e.MoveCursorBackward)
	km.Bind("Ctrl+B").Do(e.MoveCursorBackward)
	km.Bind("Right").Do(e.MoveCursorForward)
	km.Bind("Ctrl+F").Do(e.MoveCursorForward)
	km.Bind("Home").Do(e.MoveCursorBeginningOfLine)
	km.Bind("Ctrl+A").Do(e.MoveCursorBeginningOfLine)
	km.Bind("End").Do(e.MoveCursorEndOfLine)
	km.Bind("Ctrl+E").Do(e.MoveCursorEndOfLine)
	km.Bind("Backspace").Do(e.DeleteRuneBackward)
	km.Bind("Ctrl+H").Do(e.DeleteRuneBackward)
	km.Bind("Delete").Do(e.DeleteRune)
	km.Bind("Ctrl+D").Do(e.DeleteRune)
	km.Bind("Ctrl+K").Do(e.KillLine)
	km.Bind("Ctrl+U").Do(e.BackwardKillLine)
	km.Bind("Ctrl+Y").Do(e.Yank)
	km.Bind("Ctrl+X", "i").Do(e.YankFromClipboard)
	km.Bind("Alt+f").Do(e.MoveCursorNextWord)
	km.Bind("Alt+b").Do(e.MoveCursorPreviousWord)
}
