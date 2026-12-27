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

// lineEditing は 1 行の入力欄の基本的な編集キー（ge の KeysetMinibufferCommon は ge の main パッケージに
// あって使えないので、よく使うものだけ。キーは ge と同じにする。M-b は ge がどこでも Explorer の
// 切り替えに使うので、入力欄には届かない）。
func lineEditing(e *editorleaf.Editorleaf) []KeyDef {
	return []KeyDef{
		{Keys: []string{"Left", "Ctrl+B"}, Fn: e.MoveCursorBackward},
		{Keys: []string{"Right", "Ctrl+F"}, Fn: e.MoveCursorForward},
		{Keys: []string{"Home", "Ctrl+A"}, Fn: e.MoveCursorBeginningOfLine},
		{Keys: []string{"End", "Ctrl+E"}, Fn: e.MoveCursorEndOfLine},
		{Keys: []string{"Backspace", "Ctrl+H"}, Fn: e.DeleteRuneBackward},
		{Keys: []string{"Delete", "Ctrl+D"}, Fn: e.DeleteRune},
		{Keys: []string{"Ctrl+K"}, Fn: e.KillLine},
		{Keys: []string{"Ctrl+U"}, Fn: e.BackwardKillLine},
		{Keys: []string{"Ctrl+Y"}, Fn: e.Yank},
		{Keys: []string{"Ctrl+X i"}, Fn: e.YankFromClipboard},
		{Keys: []string{"Shift+Right"}, Fn: e.MoveCursorNextWord},
		{Keys: []string{"Shift+Left"}, Fn: e.MoveCursorPreviousWord},
	}
}

// BindLineEditing は 1 行の入力欄の基本的な編集キーを付ける。割り当てのない文字キーは editorleaf が入力する。
func BindLineEditing(km *keychord.RootNode, e *editorleaf.Editorleaf) { BindKeys(km, lineEditing(e)) }

// LineEditingKeys は BindLineEditing が割り当てるキー（ge のキーとの衝突の確認用）。
func LineEditingKeys() []string { return BoundKeys(lineEditing(nil)) }
