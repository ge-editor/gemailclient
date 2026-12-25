package maillistleaf

import (
	"context"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/keychord"
	"strings"
	"testing"

	"github.com/ge-editor/gecore"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
)

// 検索結果は b か空の検索で解除して元の一覧に戻る。モード行に解除のキーを出す。
func TestSearchRelease(t *testing.T) {
	for _, how := range []string{"b", "empty"} {
		t.Run(how, func(t *testing.T) {
			e, inbox, _ := setup(t)
			l := newLeaf(t, e)
			l.ShowMailbox(inbox)
			e.Until(l, "list", func() bool { return len(l.items) == 3 })
			e.Prompt.Answers = []string{"会議"}
			l.DispatchKey(leaftest.Key("s"))
			e.Until(l, "search", func() bool { return l.search != "" && len(l.items) == 1 })
			if !strings.Contains(e.Row(11), "[検索結果 b で解除]") {
				t.Errorf("mode line %q", e.Row(11))
			}
			switch how {
			case "empty":
				e.Prompt.Answers = []string{""}
				l.DispatchKey(leaftest.Key("s"))
			default:
				l.DispatchKey(leaftest.Key(how))
			}
			e.Until(l, "back", func() bool { return l.search == "" && len(l.items) == 3 })
			if !hasCall(e, "CloseSearch 会議") || !strings.Contains(e.Row(11), "[一覧]") {
				t.Errorf("calls %v mode %q", e.Core.Calls(), e.Row(11))
			}
		})
	}
}

// 文字は絞り込みに入らず 1 文字のキーになる。Space で印を付けて次へ、m・d は印のメール
// （無ければカーソル行）に。
func TestListKeys(t *testing.T) {
	e, inbox, arch := setup(t)
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return len(l.items) == 3 })
	// 印なしの d はカーソル行（いちばん上：下書きのメモ）
	top := l.Current()
	e.Prompt.Yes = true
	l.DispatchKey(leaftest.Key("d"))
	e.Until(l, "deleted one", func() bool { return len(l.items) == 2 })
	if l.filter != "" || !hasCallPrefix(e, "Delete ["+string(top)+"]") && !hasCallPrefix(e, "Move ["+string(top)+"]") {
		t.Errorf("filter %q calls %v", l.filter, e.Core.Calls())
	}
	// Space で 2 通に印（印を付けると次の行へ）、m で 2 通とも移動
	a := l.Current()
	l.DispatchKey(leaftest.Key(" "))
	b := l.Current()
	l.DispatchKey(leaftest.Key(" "))
	if len(l.marked) != 2 || a == b {
		t.Fatalf("marked %v", l.marked)
	}
	l.DispatchKey(leaftest.Key("m"))
	choose(t, e, l, "", "2026")
	e.Until(l, "moved", func() bool { return len(l.items) == 0 })
	if !hasCallPrefix(e, "Move ["+string(a)+" "+string(b)+"] "+string(arch)) &&
		!hasCallPrefix(e, "Move ["+string(b)+" "+string(a)+"] "+string(arch)) {
		t.Errorf("calls %v", e.Core.Calls())
	}
	if l.filter != "" {
		t.Errorf("letters went into the filter: %q", l.filter)
	}
}

// f で入力：文字・Space は絞り込みに入る。C-g（ge の CancelManager）と Enter で一覧の操作に戻り、
// 絞り込みはそのまま。f で入って消すと解除。
func TestFilterInputFlow(t *testing.T) {
	e, inbox, _ := setup(t)
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return len(l.items) == 3 })
	l.DispatchKey(leaftest.Key("f"))
	if !l.Filter.Editing {
		t.Fatal("f did not start the filter input")
	}
	for _, k := range []string{"見", "積", " ", "d"} {
		l.DispatchKey(leaftest.Key(k))
	}
	if l.filter != "見積 d" || len(l.marked) != 0 {
		t.Errorf("filter %q marked %v", l.filter, l.marked)
	}
	l.DispatchKey(leaftest.Key("Backspace"))
	l.DispatchKey(leaftest.Key("Backspace"))
	gecore.CancelManager().CancelAll() // C-g
	l.Draw(context.Background())
	if l.Filter.Editing || l.filter != "見積" || len(l.visible()) != 1 {
		t.Errorf("after C-g: editing %v filter %q visible %d", l.Filter.Editing, l.filter, len(l.visible()))
	}
	// 絞り込んだまま Space で印（文字は絞り込みに入らない）
	l.DispatchKey(leaftest.Key(" "))
	if len(l.marked) != 1 || l.filter != "見積" {
		t.Errorf("marked %v filter %q", l.marked, l.filter)
	}
	// ↑↓ は入力中でも一覧を動かす
	l.DispatchKey(leaftest.Key("f"))
	l.DispatchKey(leaftest.Key("Ctrl+U"))
	l.DispatchKey(leaftest.Key("Down"))
	if l.cur.Sel != 1 || !l.Filter.Editing {
		t.Errorf("down while editing: sel %d editing %v", l.cur.Sel, l.Filter.Editing)
	}
	l.DispatchKey(leaftest.Key("Enter"))
	if l.Filter.Editing || l.filter != "" || len(l.visible()) != 3 {
		t.Errorf("after Enter: editing %v filter %q", l.Filter.Editing, l.filter)
	}
}

// 表に無いキー（以前の割り当て）は割り当てない。
func TestRemovedKeys(t *testing.T) {
	e, inbox, _ := setup(t)
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return len(l.items) == 3 })
	have := map[string]bool{}
	for _, d := range l.defs {
		if d.Fn != nil {
			for _, k := range d.Keys {
				have[k] = true
			}
		}
	}
	for _, k := range []string{"n", "r", "a", "w", "/", "Insert", "Delete", "Alt+u", "Alt+m", "Alt+c", "Alt+o",
		"Alt+d", "Alt+s", "Alt+b", "Alt+w", "Esc b"} {
		if have[k] {
			t.Errorf("%s is still bound", k)
		}
	}
	// 実際に押しても何も起きない（Alt+… は窓の割り当てに無い）
	for _, k := range []string{"Alt+m", "Alt+u", "Delete", "Insert", "Alt+b"} {
		if _, res := l.Keys.Dispatch(leaftest.Key(k)); res == keychord.DispatchExecuted {
			t.Errorf("%s runs something", k)
		}
	}
	n := len(e.Core.Calls())
	for _, k := range []string{"n", "r", "a", "w", "/"} {
		l.DispatchKey(leaftest.Key(k))
	}
	if len(e.Core.Calls()) != n || len(e.Requests()) != 0 || len(e.Prompt.Asked) != 0 {
		t.Errorf("removed letters did something: calls %v requests %v asked %v", e.Core.Calls()[n:], e.Requests(), e.Prompt.Asked)
	}
	// M-f は転送（以前はフラグ）
	l.DispatchKey(leaftest.Key("Alt+f"))
	rs := e.Requests()
	if len(rs) != 1 {
		t.Fatalf("requests %+v", rs)
	}
	if req, ok := rs[0].Data.(mailcore.ComposeRequest); !ok || req.Kind != mailcore.DraftForward {
		t.Errorf("M-f sent %+v", rs[0].Data)
	}
}
