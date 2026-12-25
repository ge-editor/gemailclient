// Package leaftest は Leaf のテストの準備（偽の画面・偽の Core・送った要求の記録）。
package leaftest

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atotto/clipboard"
	"github.com/gdamore/tcell/v3"
	"github.com/gdamore/tcell/v3/vt"

	"github.com/ge-editor/gecore/lang"
	"github.com/ge-editor/gecore/screen"
	"github.com/ge-editor/gecore/tree"

	"github.com/ge-editor/gemailclient/leaf/internal/fakecore"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
)

// EditorW・EditorH は editorleaf が描く画面（プロセスで 1 つ）の大きさ。
const EditorW, EditorH = 100, 30

var editorScreen tcell.Screen

// テストのコピーで、本物のクリップボードを書き換えない（xclip などの応答も待たない）。
// ge のキルバッファには入る。
func init() { clipboard.Unsupported = true }

// editorleaf は screen.Get()（最初の 1 回だけ端末を開く）で画面を得るので、テストでは
// 本物の端末を開かないよう、最初に偽の画面を差し込んでおく。言語モードも 1 つ要る。
func init() {
	mt := vt.NewMockTerm(vt.MockOptSize{X: EditorW, Y: EditorH})
	scr, err := tcell.NewTerminfoScreenFromTty(mt)
	if err != nil {
		panic(err)
	}
	editorScreen = scr
	tcell.ShimScreen(scr)
	if screen.Get() == nil {
		panic("leaftest: no editor screen")
	}
	if len(lang.Modes.GetModes()) == 0 {
		lang.Modes.Register(fundamental{})
	}
}

// fundamental はテスト用の言語モード（ge の Fundamental の代わり）。
type fundamental struct{}

func (fundamental) Name() string                        { return "Fundamental" }
func (fundamental) HasMatchingExtension(string) bool    { return false }
func (fundamental) IsFormattingBeforeSave() bool        { return false }
func (fundamental) Formatting(b []byte) ([]byte, error) { return b, nil }
func (fundamental) GetDefaultTabWidth() int             { return 4 }
func (fundamental) GetTabWidth() int                    { return 4 }
func (fundamental) SetTabWidth(int)                     {}
func (fundamental) GetDefaultSoftTab() bool             { return false }
func (fundamental) GetSoftTab() bool                    { return false }
func (fundamental) SetSoftTab(bool)                     {}
func (fundamental) RecommendedColumnWidth() int         { return 80 }
func (fundamental) PageLineCount() int                  { return 60 }
func (fundamental) ShowTrailingWhitespace() bool        { return false }

// EditorText は editorleaf が描いた画面の文字（右端の空白は除く）。
func EditorText() string { return screenText(editorScreen) }

// Request は Leaf が送った DispatchLeafRequest。
type Request struct {
	Dest, Behavior string
	Data           any
}

// Env はテストの環境。
type Env struct {
	T      *testing.T
	Core   *fakecore.Core
	Screen *screen.Screen
	Prompt *Prompt
	// Picker は選ぶポップアップの代わり（ui.Pick）。
	Picker *Picker
	Env    *mailenv.Env
	// StateDir は状態ディレクトリ（テストごとの一時ディレクトリ）。
	StateDir string

	mu       sync.Mutex
	requests []Request
	echo     []string
	wakes    chan struct{}
}

// Setup は偽の画面（w×h）と偽の Core を用意する。
func Setup(t *testing.T, w, h int) *Env {
	t.Helper()
	mt := vt.NewMockTerm(vt.MockOptSize{X: vt.Col(w), Y: vt.Row(h)})
	scr, err := tcell.NewTerminfoScreenFromTty(mt)
	if err != nil {
		t.Fatal(err)
	}
	if err := scr.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(scr.Fini)
	e := &Env{T: t, Core: fakecore.New(), Screen: &screen.Screen{Screen: scr, Rect: screen.Rect{Width: w, Height: h}},
		Prompt: &Prompt{}, wakes: make(chan struct{}, 1024)}
	e.Env = &mailenv.Env{Core: e.Core, Senders: map[mailcore.AccountID]mailcore.Sender{}}
	mailenv.Set(e.Env)
	mailenv.Moves.Clear()
	e.StateDir = t.TempDir()
	oldState := mailenv.StateDir
	mailenv.StateDir = func() (string, error) { return e.StateDir, nil }
	t.Cleanup(func() { mailenv.StateDir = oldState })

	// カーソルに連動した要求は既定で送らない（送った要求を数えるテストのため）。連動のテストは短くする
	oldFollow := ui.FollowDelay
	ui.FollowDelay = time.Hour
	t.Cleanup(func() { ui.FollowDelay = oldFollow })
	// キー案内行は既定で出さない（行の位置を確かめるテストのため）。案内行のテストは ui.SetKeyHints(true) で出す
	oldHints := ui.KeyHintsShown()
	ui.SetKeyHints(false)
	t.Cleanup(func() { ui.SetKeyHints(oldHints) })
	// 役割のあるメールボックスはサーバーの名前（INBOX など）で出す。言語の名前のテストは ui.SpecialNames.Store(true)
	oldNames := ui.SpecialNames.Load()
	ui.SpecialNames.Store(false)
	t.Cleanup(func() { ui.SpecialNames.Store(oldNames) })
	oldScreen, oldWake, oldEcho, oldDispatch, oldPrompt := ui.Screen, ui.Wake, ui.Echo, ui.Dispatch, ui.Prompt
	ui.Screen = func() *screen.Screen { return e.Screen }
	ui.Wake = func() {
		select {
		case e.wakes <- struct{}{}:
		default:
		}
	}
	ui.Echo = func(s string) {
		e.mu.Lock()
		e.echo = append(e.echo, s)
		e.mu.Unlock()
	}
	ui.Dispatch = func(dest, behavior string, _ tree.OpenerFlag, data any, _ func(bool, error)) {
		e.mu.Lock()
		e.requests = append(e.requests, Request{dest, behavior, data})
		e.mu.Unlock()
	}
	ui.Prompt = e.Prompt
	e.Picker = &Picker{}
	oldPick := ui.Pick
	ui.Pick = e.Picker
	t.Cleanup(func() { ui.Pick = oldPick })
	t.Cleanup(func() {
		ui.Screen, ui.Wake, ui.Echo, ui.Dispatch, ui.Prompt = oldScreen, oldWake, oldEcho, oldDispatch, oldPrompt
		mailenv.Set(nil)
	})
	return e
}

// Requests は送られた要求。
func (e *Env) Requests() []Request {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]Request(nil), e.requests...)
}

// Echoes はエコー行に出たもの。
func (e *Env) Echoes() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.echo...)
}

// LastEcho は最後にエコー行に出たもの。
func (e *Env) LastEcho() string {
	l := e.Echoes()
	if len(l) == 0 {
		return ""
	}
	return l[len(l)-1]
}

// Drawer は Draw できる Leaf。
type Drawer interface {
	Draw(context.Context) bool
	Resize(screen.Rect)
}

// Until は Leaf を描き直しながら（非同期処理の結果が反映される）cond が真になるのを待つ。
func (e *Env) Until(l Drawer, what string, cond func() bool) {
	e.T.Helper()
	deadline := time.After(5 * time.Second)
	for {
		l.Draw(context.Background())
		if cond() {
			return
		}
		select {
		case <-e.wakes:
		case <-time.After(20 * time.Millisecond):
		case <-deadline:
			e.T.Fatalf("timeout waiting for %s\nscreen:\n%s\necho: %q", what, e.Text(), e.Echoes())
		}
	}
}

// Text は画面の文字を行ごとに返す（右端の空白は除く）。
func (e *Env) Text() string { return screenText(e.Screen.Screen) }

func screenText(scr tcell.Screen) string {
	w, h := scr.Size()
	var b strings.Builder
	for y := 0; y < h; y++ {
		var line strings.Builder
		for x := 0; x < w; {
			s, _, cw := scr.Get(x, y)
			if s == "" {
				s = " "
			}
			line.WriteString(s)
			x += max(cw, 1)
		}
		b.WriteString(strings.TrimRight(line.String(), " "))
		b.WriteByte('\n')
	}
	return b.String()
}

// Row は画面の y 行目。
func (e *Env) Row(y int) string {
	lines := strings.Split(e.Text(), "\n")
	if y < len(lines) {
		return lines[y]
	}
	return ""
}

// Key はキーの Event を作る。name は "Enter"、"Down" などか、1 文字。
func Key(name string) tcell.EventKey {
	keys := map[string]tcell.Key{"Enter": tcell.KeyEnter, "Down": tcell.KeyDown, "Up": tcell.KeyUp, "Left": tcell.KeyLeft,
		"Right": tcell.KeyRight, "Delete": tcell.KeyDelete, "Insert": tcell.KeyInsert, "Tab": tcell.KeyTab,
		"Backspace": tcell.KeyBackspace, "PgDn": tcell.KeyPgDn, "PgUp": tcell.KeyPgUp, "Home": tcell.KeyHome, "End": tcell.KeyEnd,
		"F2": tcell.KeyF2, "F3": tcell.KeyF3, "Esc": tcell.KeyEscape}
	if k, ok := keys[name]; ok {
		return *tcell.NewEventKey(k, "", tcell.ModNone)
	}
	if r, ok := strings.CutPrefix(name, "Ctrl+"); ok && len(r) == 1 && r[0] >= 'A' && r[0] <= 'Z' {
		return *tcell.NewEventKey(tcell.KeyCtrlA+tcell.Key(r[0]-'A'), "", tcell.ModCtrl)
	}
	if r, ok := strings.CutPrefix(name, "Alt+"); ok && len([]rune(r)) == 1 {
		return *tcell.NewEventKey(tcell.KeyRune, r, tcell.ModAlt)
	}
	return *tcell.NewEventKey(tcell.KeyRune, name, tcell.ModNone)
}

// Prompt は偽の Prompter。次の答えを Answers に入れておく。
type Prompt struct {
	mu      sync.Mutex
	Answers []string // Ask の答え（"\x00" は取り消し）
	Yes     bool     // Confirm の答え
	Asked   []string
}

func (p *Prompt) Ask(prompt, initial string, done func(string)) {
	p.mu.Lock()
	p.Asked = append(p.Asked, prompt+"["+initial+"]")
	var a string
	ok := len(p.Answers) > 0
	if ok {
		a, p.Answers = p.Answers[0], p.Answers[1:]
	}
	p.mu.Unlock()
	if ok && a != "\x00" {
		done(a)
	}
}

func (p *Prompt) Confirm(prompt string, yes func()) {
	p.mu.Lock()
	p.Asked = append(p.Asked, prompt)
	y := p.Yes
	p.mu.Unlock()
	if y {
		yes()
	}
}
