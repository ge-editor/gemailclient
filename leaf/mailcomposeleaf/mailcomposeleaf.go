// Package mailcomposeleaf はメール作成の Leaf（仕様書 6.4）。
//
// mailcore.ComposeRequest（"compose"）を受け、新規・返信・全員に返信・転送・下書きの
// 編集再開を行う。下書きは状態ディレクトリの compose/ の下の RFC 822 風のテキスト
// （draftfile.go）にして、editorleaf のバッファとして編集する（ge の editorleaf の
// キーのまま）。保存（C-x C-s）はそのファイルに書いた後で Drafts メールボックスにも
// 保存し（mailcore.DraftStore）、送信は mailcore.Sender のジョブとして行う。返信の
// 引用・宛先・In-Reply-To・References は mailcore.Composer が作る。
//
// メール用のキー（ge の editorleaf のキーに足す）:
//
//	C-c C-c             送信（確かめる）
//	C-x C-s             ファイルに保存し、Drafts にも保存
//	C-c C-a             ファイルを添付（ge の C-x C-f と同じ選び方。Attach: の行を足す）
//	C-c C-o / C-c C-s   Attach: の行のファイルを開く / 別の場所に保存
//	C-c C-w             署名を選んで入れる（入っている署名は入れ替える）
//	C-c C-t             定型文を選んで本文に入れる（件名があれば件名も）
//	C-c C-k             作成をやめる（確かめる）
//
// 同じことをする Ex コマンド mail-send・mail-save-draft・mail-attach・mail-discard は、
// 下書きのファイルを普通の editorleaf の窓に開いているときにも使える（GlobalCommands）。
// 窓を閉じても、バッファは ge のバッファの一覧に残る（保存していない変更があれば
// Drafts に保存する）。
package mailcomposeleaf

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/gecore/excommand"
	"github.com/ge-editor/gecore/tree"
	"github.com/ge-editor/gelog"
	"github.com/ge-editor/keychord"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/addrhist"
	"github.com/ge-editor/gemailclient/leaf/internal/contactui"
	"github.com/ge-editor/gemailclient/leaf/internal/mailedit"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/compose"
)

// Name は登録名の既定値。
const Name = "mailcomposeleaf"

// KeyBinder はメール用のキー割り当てを決める関数（ge の editorleaf のキーの後に割り当てる）。
type KeyBinder func(km *keychord.RootNode, l *Leaf)

// OpenFileRequest は下書きのファイルを作成の窓で開く要求（"open"）。Then は開いた後に
// すること（"send"・"save"・"attach"・"discard"、空なら何もしない）。
type OpenFileRequest struct {
	Path string
	Then string
}

// NewLeafType は LeafType を作る。bind が nil なら DefaultKeys。
func NewLeafType(bind KeyBinder) tree.LeafType {
	if bind == nil {
		bind = DefaultKeys
	}
	t := ui.NewLeafType(Name, "github.com/ge-editor/gemailclient/leaf/mailcomposeleaf",
		func(t *ui.LeafType) tree.Leaf { return New(t, bind) }, nil)
	t.Handle = func(tl tree.Leaf, behavior string, data any) (bool, bool) { return handle(t, tl, behavior, data) }
	t.Place = func() (tree.Leaf, bool) {
		if n := takePreview(); n != nil {
			return n, false
		}
		return nil, false
	}
	return t
}

// previewName は本文の窓の LeafType の登録名（mailpreviewleaf.Name。import の循環を避ける）。
const previewName = "mailpreviewleaf"

// takePreview は本文の窓を作成の窓に入れ替える（新しく分割しない）。本文の窓が無ければ nil。
// 送信・破棄すると本文の窓に戻し、入れ替える前のメールを表示する。
func takePreview() *Leaf {
	p := ui.FindByName(previewName, nil)
	if p == nil {
		return nil
	}
	var back mailcore.MessageID
	if m, ok := p.(interface{ Message() mailcore.MessageID }); ok {
		back = m.Message()
	}
	n, ok := ui.Swap(p, Name).(*Leaf)
	if !ok {
		return nil
	}
	n.inPreview, n.back = true, back
	return n
}

// YieldPreview は本文の窓の LeafType の Place：本文の窓が作成に入れ替わっていれば、
// 書きかけでなければ本文の窓に戻して返す。書きかけなら戻さず、知らせて stop を返す。
func YieldPreview() (tree.Leaf, bool) {
	c, _ := ui.FindByName(Name, func(tl tree.Leaf) bool { l, ok := tl.(*Leaf); return ok && l.inPreview }).(*Leaf)
	if c == nil {
		return nil, false
	}
	if c.busy() {
		ui.Echo(i18n.T("compose.busy.keep"))
		return nil, true
	}
	c.back = "" // 呼び手が表示するメールを決める
	c.forget()  // 変えていない下書きのファイルを片付ける（Drafts の下書きは残る）
	return c.restorePreview(), false
}

// restorePreview は入れ替えた本文の窓を戻す（この Leaf は閉じる）。入れ替える前の
// メールがあれば表示する。
func (l *Leaf) restorePreview() tree.Leaf {
	if !l.inPreview {
		return nil
	}
	back := l.back
	p := ui.Swap(l, previewName)
	if p != nil && back != "" {
		ui.Dispatch(previewName, "show-message", tree.ActiveOrFirstLeaf, mailcore.ShowMessageRequest{Message: back, Follow: true}, func(bool, error) {})
	}
	return p
}

func handle(t *ui.LeafType, tl tree.Leaf, behavior string, data any) (bool, bool) {
	l, ok := tl.(*Leaf)
	if !ok {
		return false, false
	}
	switch req := data.(type) {
	case mailcore.ComposeRequest:
		if req.Draft != "" {
			if o := t.FindLeaf(func(tl tree.Leaf) bool { o, ok := tl.(*Leaf); return ok && o.showing(req.Draft) }); o != nil {
				return true, true // 同じ下書きを開いている窓がある
			}
		}
		if l = l.free(t); l == nil {
			return false, false
		}
		l.Start(req)
		return true, true
	case OpenFileRequest:
		if l.path != req.Path {
			if l = l.free(t); l == nil {
				return false, false
			}
			if err := l.openFile(req.Path); err != nil {
				ui.ShowError(i18n.T("compose.op.opendraft"), err)
				return true, true
			}
		}
		l.do(req.Then)
		return true, true
	}
	ui.Echo(i18n.T("compose.unknown.request", "behavior", string(behavior)))
	return false, false
}

// free は新しい作成に使える窓を返す。作成中のものがあれば消さずに、別の窓を開く。
func (l *Leaf) free(t *ui.LeafType) *Leaf {
	if !l.busy() {
		l.forget()
		return l
	}
	if n := takePreview(); n != nil {
		if tr := tree.TreeOfLeaf(n); tr != nil {
			tree.SetActiveTree(tr)
		}
		return n
	}
	n, ok := t.Open().(*Leaf)
	if !ok {
		ui.Echo(i18n.T("compose.busy.new"))
		return nil
	}
	if tr := tree.TreeOfLeaf(n); tr != nil {
		tree.SetActiveTree(tr)
	}
	return n
}

// Leaf はメール作成の Leaf。
type Leaf struct {
	*mailedit.Pane

	path     string // 下書きのファイル（compose/<名前>.eml）
	meta     meta
	accounts []mailcore.Account
	initial  string // 作ったときの中身（変えていなければ、新しい作成で置き換えてよい）
	saved    string // Drafts に最後に保存した中身

	ready     bool
	saving    bool
	sending   bool
	sent      bool
	discarded bool
	job       *mailcore.SendJob
	jobStop   func()
	loadErr   error
	pending   *mailcore.ComposeRequest // 復元した要求（Resume で開始）
	inPreview bool                     // 本文の窓を入れ替えたもの（送信・破棄で本文に戻す）
	back      mailcore.MessageID       // 入れ替える前に本文の窓が表示していたメール
	pendFile  string                   // 復元する下書きのファイル
	gen       int
	fromSeen  string      // followFrom が最後に見た From の値
	defs      []ui.KeyDef // キーの表（DefaultKeys が作る）
}

// New は Leaf を作る。
func New(t tree.LeafType, bind KeyBinder) *Leaf {
	l := &Leaf{}
	l.Pane = mailedit.NewPane(t, filepath.Join("compose", "panes"), func(km *keychord.RootNode) { bind(km, l) })
	l.Pane.BeforeDraw = func() { l.Resume(); l.followFrom() }
	l.Pane.Extra = l.commands
	l.Pane.Hints = l.hints
	l.note(i18n.T("compose.name.new"), i18n.T("compose.note.new")+"\n")
	l.Run.OnEnv(l.onEnv)
	return l
}

// onEnv は設定の読み直しを受ける。送信待ちのジョブがあれば、作り直した Sender で見張り直す
// （送っていないジョブは、同じ状態ディレクトリから新しい Sender が送る）。
func (l *Leaf) onEnv(ev mailenv.EnvEvent) {
	if !ev.Reloaded || l.job == nil {
		return
	}
	switch l.job.State {
	case mailcore.SendQueued, mailcore.SendSending, mailcore.SendSent:
	default:
		return
	}
	id, acct, gen := l.job.ID, l.job.Account, l.gen
	l.Go(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		if err != nil {
			return nil
		}
		s := env.Senders[acct]
		if s == nil {
			return nil
		}
		jobs, stop := s.Watch()
		j, err := s.Job(ctx, id)
		return func() {
			if gen != l.gen || err != nil {
				stop()
				return
			}
			l.setJob(j)
			l.watchJob(id, jobs, stop)
		}
	})
}

// DefaultKeys は既定のメール用のキー。
func DefaultKeys(km *keychord.RootNode, l *Leaf) {
	l.defs = l.keyDefs()
	ui.BindKeys(km, l.defs)
}

// BoundKeys はこの窓が割り当てるキー（ge のキーとの衝突の確認用）。
func BoundKeys() []string { return ui.BoundKeys((&Leaf{}).keyDefs()) }

// keyDefs は作成の窓のキーの表（割り当て・キー案内行・全キーの一覧のもと）。
func (l *Leaf) keyDefs() []ui.KeyDef {
	return []ui.KeyDef{
		{Group: "list.group.ops", Keys: []string{"Ctrl+C Ctrl+C"}, Label: "compose.key.send", Hint: true, Fn: l.Send},
		{Keys: []string{"Ctrl+X Ctrl+S"}, Label: "compose.key.save", Hint: true, Fn: l.SaveDraft},
		{Keys: []string{"Ctrl+C Ctrl+K"}, Label: "compose.key.discard", Hint: true, Fn: l.Discard},
		{Keys: []string{"Ctrl+C Ctrl+A"}, Label: "compose.key.attach", Hint: true, Fn: l.Attach},
		{Keys: []string{"Ctrl+C Ctrl+O"}, Label: "compose.key.openatt", Fn: l.OpenAttached},
		{Keys: []string{"Ctrl+C Ctrl+S"}, Label: "compose.key.saveatt", Fn: l.SaveAttached},
		{Keys: []string{"Ctrl+C Tab", "F3"}, Label: "compose.key.complete", Hint: true, Fn: l.Complete},
		{Keys: []string{"Ctrl+C Ctrl+R"}, Label: "compose.key.group", Hint: true, Fn: l.InsertGroup}, // アドレス帳のタグの全員を宛先に
		{Keys: []string{"Ctrl+C Ctrl+W"}, Label: "compose.key.signature", Hint: true, Fn: l.InsertSignature},
		{Keys: []string{"Ctrl+C Ctrl+T"}, Label: "compose.key.template", Hint: true, Fn: l.InsertTemplate},
		{Group: "key.group.ge", Keys: []string{"Ctrl+S"}, Label: "key.ge.search"},
		{Keys: []string{"Ctrl+Space"}, Label: "key.ge.mark"},
		{Keys: []string{"Alt+w", "Ctrl+W"}, Label: "key.ge.copycut"},
		{Keys: []string{"Ctrl+Y"}, Label: "key.ge.yank"},
		{Keys: []string{"Ctrl+X i"}, Label: "key.ge.yankclip"},
		{Keys: []string{"Ctrl+_"}, Label: "key.ge.undo"},
		{Group: "key.group.other", Keys: []string{"Ctrl+C ?"}, Label: "key.allkeys", Hint: true, Fn: l.ShowKeys},
	}
}

// hints はキー案内行の項目。Attach: の行にカーソルがあれば、開く・保存を先に出す。
func (l *Leaf) hints() []ui.Hint {
	hs := ui.Hints(l.defs)
	if l.onAttachLine() {
		hs = append([]ui.Hint{{Key: "C-c C-o", Label: i18n.T("compose.hint.openatt")}, {Key: "C-c C-s", Label: i18n.T("compose.hint.saveatt")}}, hs...)
	}
	return hs
}

// onAttachLine はカーソルがヘッダの Attach: の行にあれば true（エコー行には何も出さない）。
func (l *Leaf) onAttachLine() bool {
	if !l.ready || !l.ownsBuffer() {
		return false
	}
	text := l.Text()
	_, _, bodyLine, _ := splitDraft(text)
	row := l.CursorRowIndex()
	lines := strings.Split(text, "\n")
	if row < 0 || row >= len(lines) || (bodyLine > 0 && row >= bodyLine-1) {
		return false
	}
	name, value, ok := strings.Cut(lines[row], ":")
	return ok && strings.EqualFold(strings.TrimSpace(name), "attach") && strings.TrimSpace(value) != ""
}

// ShowKeys は全キーの一覧を読み取り専用の窓に出す。
func (l *Leaf) ShowKeys() {
	ui.ShowKeys(i18n.T("compose.window"), l.defs)
}

// note は下書きでない知らせを表示する。
func (l *Leaf) note(name, text string) {
	if err := l.ShowText(name, text); err != nil {
		gelog.Error("gemail: compose note", "err", err)
	}
}

// ---- tree.Leaf ----

// Resume は復元した下書きを開く（ge は選ばれていない Leaf の Resume を呼ばないので、
// 最初の描画でも呼ぶ）。
func (l *Leaf) Resume() {
	switch {
	case l.pendFile != "":
		p := l.pendFile
		l.pendFile = ""
		if err := l.openFile(p); err != nil {
			l.note(i18n.T("compose.name.draft"), i18n.T("compose.note.cantopen", "error", err.Error())+"\n")
		}
	case l.pending != nil:
		req := *l.pending
		l.pending = nil
		l.Start(req)
	}
}

// Kill（C-x k）は作成をやめるか確かめる。
func (l *Leaf) Kill(leaf tree.Leaf, _ bool) tree.Leaf {
	if l.ownsBuffer() && !l.sent {
		l.Discard()
	} else {
		ui.Echo(i18n.T("compose.noclose"))
	}
	return leaf
}

// WillClose は、作成中なら保存していない変更を Drafts に保存する（バッファは ge の
// 一覧に残す）。送信・破棄したものはバッファを片付ける。
func (l *Leaf) WillClose() {
	if l.jobStop != nil {
		l.jobStop()
	}
	eb := l.draftBuffer()
	// 送信を始めたもの（送信の受け付け待ち・送信待ち・送信中）は保存しない：Drafts に同じメールが増え、
	// 送信後に Sender が下書きを消すのとも食い違う（受け付けられずに終わっても、下書きのファイルは残る）
	if l.ready && !l.sent && !l.sending && !l.discarded && eb != nil {
		text := l.Text()
		if d, herr := parseDraft(text, l.meta, l.accounts, false); herr == nil && text != l.saved && text != l.initial {
			m, path := l.meta, l.path
			go func() { // 窓を閉じても続ける
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				env, err := mailenv.Wait(ctx)
				var id mailcore.MessageID
				if err == nil {
					err = setAccount(ctx, env, &d, m)
				}
				if err == nil && env.Drafts != nil {
					id, err = env.Drafts.Save(ctx, d, m.Draft)
				}
				if id != "" {
					m.Draft = id
					_ = writeMeta(path, m)
				}
				if err != nil {
					gelog.Error("gemail: save the draft of a closed compose pane", "err", err)
				}
			}()
		}
	}
	l.Pane.WillClose()
	if (l.sent || l.discarded) && eb != nil {
		mailedit.Release(eb)
	}
	l.Pane.Cleanup()
}

func (l *Leaf) commands() []excommand.ExCommand {
	cmd := func(n, d string, f func()) ui.Command {
		return ui.Command{N: n, D: d, Run: func([]string) error { f(); return nil }}
	}
	return ui.Commands(
		cmd("mail-send-retry", "compose.cmd.retry", func() { l.retry(false) }),
		cmd("mail-send-force", "compose.cmd.force", func() { l.retry(true) }),
	)
}

// GlobalCommands は作成の操作の Ex コマンド。今の窓が作成の窓ならそれに、下書きの
// ファイルを開いた普通の editorleaf の窓なら、そのファイルを作成の窓で開いてから行う。
func GlobalCommands() []ui.Command {
	cmd := func(n, d, then string, f func(l *Leaf)) ui.Command {
		return ui.Command{N: n, D: d, Run: func([]string) error {
			a := tree.GetActiveTree()
			if a == nil {
				return errors.New(n + ": there is no active window")
			}
			if l, ok := a.GetLeaf().(*Leaf); ok {
				f(l)
				return nil
			}
			p, ok := a.GetLeaf().(interface{ GetPath() string })
			if !ok || !IsDraftFile(p.GetPath()) {
				return errors.New(n + ": " + i18n.T("compose.notdraft"))
			}
			ui.Dispatch(Name, "open", tree.ActiveOrFirstLeaf, OpenFileRequest{Path: p.GetPath(), Then: then}, func(bool, error) {})
			return nil
		}}
	}
	return []ui.Command{
		cmd("mail-send", "compose.cmd.send", "send", (*Leaf).Send),
		cmd("mail-save-draft", "compose.cmd.save", "save", (*Leaf).SaveDraft),
		cmd("mail-attach", "compose.cmd.attach", "attach", (*Leaf).Attach),
		cmd("mail-discard", "compose.cmd.discard", "discard", (*Leaf).Discard),
		cmd("mail-insert-group", "compose.cmd.group", "group", (*Leaf).InsertGroup),
		cmd("mail-insert-signature", "compose.cmd.signature", "signature", (*Leaf).InsertSignature),
		cmd("mail-insert-template", "compose.cmd.template", "template", (*Leaf).InsertTemplate),
	}
}

// IsDraftFile は path が下書きのファイル（状態ディレクトリの compose/ の下の .eml）なら true。
func IsDraftFile(path string) bool {
	if filepath.Ext(path) != ".eml" || mailenv.StateDir == nil {
		return false
	}
	base, err := mailenv.StateDir()
	if err != nil {
		return false
	}
	return filepath.Dir(path) == filepath.Join(base, "compose")
}

func (l *Leaf) do(then string) {
	switch then {
	case "send":
		l.Send()
	case "save":
		l.SaveDraft()
	case "attach":
		l.Attach()
	case "discard":
		l.Discard()
	case "group":
		l.InsertGroup()
	case "signature":
		l.InsertSignature()
	case "template":
		l.InsertTemplate()
	}
}

// busy は作成中（開いてから変えた・送信中）なら true。変えていない窓は、新しい作成や
// 別の下書きを開くのに使う（Drafts に保存した下書きはそのまま残る）。
func (l *Leaf) busy() bool {
	if l.sending {
		return true
	}
	if !l.ready || l.sent || l.discarded {
		return false
	}
	if eb := l.draftBuffer(); eb != nil && eb.IsDirtyFlag() {
		return true
	}
	text := l.Text()
	return text != l.initial && text != l.saved // Drafts に保存した後に変えていなければ作成中でない
}

// showing は Drafts の下書き id を開いていれば true。
func (l *Leaf) showing(id mailcore.MessageID) bool {
	return l.ready && !l.sent && !l.discarded && l.meta.Draft == id && l.draftBuffer() != nil
}

// forget は変えていない下書きを片付ける（新しい作成で置き換えるとき）。
func (l *Leaf) forget() {
	if l.ready && !l.sent && !l.discarded && l.path != "" {
		eb := l.draftBuffer()
		removeDraftFiles(l.path)
		l.note(i18n.T("compose.name.new"), i18n.T("compose.note.preparing")+"\n")
		mailedit.Release(eb)
	}
	l.reset()
}

func (l *Leaf) reset() {
	l.gen++
	l.path, l.meta, l.initial, l.saved = "", meta{}, "", ""
	l.ready, l.saving, l.sending, l.sent, l.discarded, l.loadErr = false, false, false, false, false, nil
	l.job, l.fromSeen = nil, ""
	if l.jobStop != nil {
		l.jobStop()
		l.jobStop = nil
	}
}

// draftBuffer は窓が下書きのファイルを表示していればそのバッファ。
func (l *Leaf) draftBuffer() *editbuffer.EditBuffer {
	if l.path == "" {
		return nil
	}
	eb := l.EditBuffer()
	if eb == nil || eb.GetPath() != l.path {
		return nil
	}
	return eb
}

// ownsBuffer は窓が下書きを表示していれば true。違えば（C-x b で別のバッファにした）知らせる。
func (l *Leaf) ownsBuffer() bool {
	if !l.ready {
		return false
	}
	if l.draftBuffer() == nil {
		ui.Echo(i18n.T("compose.notshown", "file", filepath.Base(l.path)))
		return false
	}
	return true
}

// Path は下書きのファイル（テスト用）。
func (l *Leaf) Path() string { return l.path }

// ---- 開始 ----

// Start は要求に従って下書きを作る（Core を使うので別のゴルーチン）。
func (l *Leaf) Start(req mailcore.ComposeRequest) {
	l.reset()
	gen := l.gen
	l.note(i18n.T("compose.name.new"), i18n.T("compose.note.preparing")+"\n")
	l.Go(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		var (
			d     mailcore.Draft
			accts []mailcore.Account
			path  string
			werr  error // 署名のファイルが読めないなど（下書きは作る）
		)
		if err == nil {
			d, err = makeDraft(ctx, env, req)
		}
		if err == nil {
			accts, _ = env.Core.Accounts(ctx)
			m := metaOf(d)
			m.Draft = req.Draft
			text := formatDraft(d)
			if req.Draft == "" {
				text, m.Auto, werr = applyDefaults(env, text, autoState{}, d.Account)
			}
			path, err = createDraftFile(d.Kind, text, m)
		}
		return func() {
			if gen != l.gen {
				if path != "" {
					removeDraftFiles(path)
				}
				return
			}
			l.loadErr = err
			if err != nil {
				l.note(i18n.T("preview.name.error"), ui.ErrorText(i18n.T("compose.op.create"), err)+"\n")
				ui.ShowError(i18n.T("compose.op.create"), err)
				return
			}
			l.accounts = accts
			if err := l.openFile(path); err != nil {
				ui.ShowError(i18n.T("compose.op.create"), err)
				return
			}
			if req.Draft != "" {
				l.saved = l.initial
			}
			if len(d.To) == 0 {
				l.GotoLine(headerLine(l.initial, "to"), len("To: "))
			} else {
				_, _, bodyLine, _ := splitDraft(l.initial)
				l.GotoLine(bodyLine, 0)
			}
			if werr != nil {
				ui.ShowError(i18n.T("compose.op.signature"), werr)
			}
		}
	})
}

func makeDraft(ctx context.Context, env *mailenv.Env, req mailcore.ComposeRequest) (mailcore.Draft, error) {
	if env.Composer == nil || env.Drafts == nil {
		return mailcore.Draft{}, errors.New(i18n.T("compose.err.nocomposer"))
	}
	switch {
	case req.Draft != "":
		return env.Drafts.Load(ctx, req.Draft)
	case req.Kind == mailcore.DraftReply || req.Kind == mailcore.DraftReplyAll:
		return env.Composer.ReplyDraft(ctx, req.Source, req.Kind == mailcore.DraftReplyAll)
	case req.Kind == mailcore.DraftForward:
		return env.Composer.ForwardDraft(ctx, req.Source)
	}
	acct := req.Account
	if acct == "" {
		accts, err := env.Core.Accounts(ctx)
		if err != nil {
			return mailcore.Draft{}, err
		}
		if len(accts) == 0 {
			return mailcore.Draft{}, errors.New(i18n.T("compose.err.noaccount"))
		}
		acct = accts[0].ID
	}
	d, err := env.Composer.NewDraft(ctx, acct)
	if err == nil && len(req.To) > 0 {
		d.To = append(d.To, req.To...)
	}
	return d, err
}

// createDraftFile は下書きのファイル（0600）と meta を書く。
func createDraftFile(k mailcore.DraftKind, text string, m meta) (string, error) {
	dir, err := mailenv.Dir("compose")
	if err != nil {
		return "", err
	}
	kind := map[mailcore.DraftKind]string{mailcore.DraftReply: "reply", mailcore.DraftReplyAll: "reply-all",
		mailcore.DraftForward: "forward"}[k]
	if kind == "" {
		kind = "new"
	}
	path := filepath.Join(dir, fmt.Sprintf("%s-%s-%s.eml", kind, time.Now().Format("20060102-150405"), randomHex(3)))
	if err := writeMeta(path, m); err != nil {
		return "", err
	}
	if err := mailedit.WriteFile(path, []byte(text), 0o600); err != nil {
		os.Remove(metaPath(path))
		return "", err
	}
	return path, nil
}

func writeMeta(eml string, m meta) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return mailedit.WriteFile(metaPath(eml), b, 0o600)
}

func removeDraftFiles(eml string) {
	os.Remove(eml)
	os.Remove(metaPath(eml))
	removeBackups(eml)
}

// removeBackups は ge が保存の前に作るバックアップ（<path>.~日時-番号~、権限は元の
// ファイルと違う）を消す。下書きの中身を状態ディレクトリに残さないため。
func removeBackups(path string) {
	dir, base := filepath.Split(path)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		if n := e.Name(); strings.HasPrefix(n, base+".~") && strings.HasSuffix(n, "~") {
			os.Remove(filepath.Join(dir, n))
		}
	}
}

// watched は保存のたびにバックアップを消すようにしたバッファ。
var watched = map[*editbuffer.EditBuffer]bool{}

// watchSaves は下書きのバッファが保存されるたび（どの窓からでも）にバックアップを消す。
func watchSaves(eb *editbuffer.EditBuffer, path string) {
	if eb == nil || watched[eb] {
		return
	}
	watched[eb] = true
	eb.AddSaveListener(func() { removeBackups(path) })
}

// openFile は下書きのファイルを開く（作業領域の復元・普通の窓からの要求）。
func (l *Leaf) openFile(path string) error {
	m, err := readMeta(path)
	if err != nil {
		return fmt.Errorf("%s: %w", i18n.T("compose.err.meta", "file", filepath.Base(path)), err)
	}
	if _, err := os.Stat(path); err != nil {
		return err
	}
	l.reset()
	if _, err := l.OpenFile(path); err != nil {
		return err
	}
	l.path, l.meta, l.ready = path, m, true
	watchSaves(l.EditBuffer(), path)
	l.initial = l.Text()
	if m.Draft != "" {
		l.saved = l.initial
	}
	if l.accounts == nil {
		gen := l.gen
		l.Go(func(ctx context.Context) func() {
			env, err := mailenv.Wait(ctx)
			var accts []mailcore.Account
			if err == nil {
				accts, _ = env.Core.Accounts(ctx)
			}
			return func() {
				if gen == l.gen {
					l.accounts = accts
				}
			}
		})
	}
	return nil
}

// parse は今の中身を Draft にする。誤りがあればその行にカーソルを移して知らせる。
func (l *Leaf) parse(strict bool) (mailcore.Draft, bool) {
	d, herr := parseDraft(l.Text(), l.meta, l.accounts, strict)
	if herr != nil {
		l.GotoLine(herr.Line, 0)
		ui.Echo(herr.Msg)
		return d, false
	}
	return d, true
}

// saveFile は変更があればファイルに保存してから then を呼ぶ。
func (l *Leaf) saveFile(then func()) {
	if eb := l.draftBuffer(); eb != nil && eb.IsDirtyFlag() {
		l.SaveFileThen(func() {
			if eb.IsDirtyFlag() {
				return // 保存しなかった（答えが「いいえ」など）
			}
			then()
		})
		return
	}
	then()
}

// ---- 添付 ----

// LastAttachDir は最後に添付したファイルのディレクトリ（次の添付はここから選ぶ。空なら作業ディレクトリ）。
var LastAttachDir string

// Getwd は作業ディレクトリ（テストで差し替える）。
var Getwd = os.Getwd

// attachStart は添付を選び始めるディレクトリ（~/... の形、"/" で終わる）。
func attachStart() string {
	dir := LastAttachDir
	if dir == "" {
		if wd, err := Getwd(); err == nil {
			dir = wd
		}
	}
	return ui.TildePath(dir, true)
}

// Attach はファイルを添付する。ge の C-x C-f と同じミニバッファ（Tab で補完、ディレクトリは
// Enter で中に入る、~ はホーム）で選び、Attach: の行をヘッダの最後に足す。選んだら同じ
// ディレクトリから続けて選べる（C-g で終わる）。
func (l *Leaf) Attach() {
	if !l.ownsBuffer() || !l.editable() {
		return
	}
	l.askAttach(i18n.T("compose.attach.prompt"), attachStart())
}

func (l *Leaf) askAttach(prompt, initial string) {
	gen := l.gen
	ui.AskFile(ui.FileRequest{Prompt: prompt, Initial: initial, Done: func(path string) {
		if gen != l.gen || !l.addAttach(path) {
			return
		}
		LastAttachDir = filepath.Dir(path)
		l.askAttach(i18n.T("compose.attach.more"), ui.TildePath(LastAttachDir, true))
	}})
}

// addAttach は Attach: の行を足す。足したら true。
func (l *Leaf) addAttach(path string) bool {
	st, err := os.Stat(path)
	if err != nil {
		ui.Echo(i18n.T("compose.attach.cannot", "error", err.Error()))
		return false
	}
	if st.IsDir() {
		ui.Echo(i18n.T("compose.attach.dir", "path", path))
		return false
	}
	abs, _ := filepath.Abs(path)
	text := l.Text()
	_, _, bodyLine, herr := splitDraft(text)
	if herr != nil {
		l.GotoLine(herr.Line, 0)
		ui.Echo(herr.Msg)
		return false
	}
	lines := strings.Split(text, "\n")
	at := max(0, bodyLine-1) // ヘッダの後の空行の位置に入れる
	if at > len(lines) {
		at = len(lines)
	}
	pos := l.GetRowsPos()
	out := append(append(append([]string{}, lines[:at]...), "Attach: "+abs), lines[at:]...)
	if err := l.ReplaceAllBytes([]byte(strings.Join(out, "\n"))); err != nil {
		ui.ShowError(i18n.T("compose.op.attach"), err)
		return false
	}
	if pos.RowIndex >= at {
		pos.RowIndex++
	}
	l.SetRowsPos(pos)
	ui.Echo(i18n.T("compose.attached", "name", filepath.Base(abs), "size", ui.Size(st.Size())))
	return true
}

// Opener は添付するファイルを開く（既定は xdg-open。テストで差し替える）。
var Opener = ui.DesktopOpen

// attachAtCursor はカーソルの行が（ヘッダの）Attach: の行なら、そのファイルのパスを返す
// （パスか file:// の URL。~ は展開する）。
func (l *Leaf) attachAtCursor() (string, bool) {
	text := l.Text()
	_, _, bodyLine, _ := splitDraft(text)
	row := l.CursorRowIndex()
	lines := strings.Split(text, "\n")
	if row < 0 || row >= len(lines) || (bodyLine > 0 && row >= bodyLine-1) {
		return "", false
	}
	name, value, ok := strings.Cut(lines[row], ":")
	if !ok || !strings.EqualFold(strings.TrimSpace(name), "attach") || strings.TrimSpace(value) == "" {
		return "", false
	}
	p, err := ui.LocalPath(value)
	if err != nil {
		ui.Echo(err.Error())
		return "", false
	}
	return p, true
}

// OpenAttached（C-c C-o）は Attach: の行のファイルを開く（実行できるファイルかもしれなければ
// 確かめる）。Attach: の行でなければ ge と同じくカーソルの URL を開く。
func (l *Leaf) OpenAttached() {
	path, ok := l.attachAtCursor()
	if !ok {
		l.OpenURL()
		return
	}
	st, err := os.Stat(path)
	if err != nil {
		ui.Echo(i18n.T("compose.attach.missing", "path", path))
		return
	}
	if st.IsDir() {
		ui.Echo(i18n.T("compose.attach.dir", "path", path))
		return
	}
	name := filepath.Base(path)
	open := func() {
		if err := Opener(path); err != nil {
			ui.ShowError(i18n.T("preview.open.op"), err)
			return
		}
		ui.Echo(i18n.T("preview.opened", "name", name))
	}
	if ui.Risky(name, ui.FileHead(path, 8)) {
		ui.ConfirmLong(ui.Confirmation{Full: i18n.T("preview.open.risky", "name", name), Short: i18n.T("preview.open.risky.short"), Details: []string{name}, Yes: open})
		return
	}
	open()
}

// LastSaveDir は最後に添付を保存したディレクトリ（空なら ~/Downloads、無ければホーム）。
var LastSaveDir string

func saveStart(name string) string {
	dir := LastSaveDir
	if dir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			dir = home
			if st, err := os.Stat(filepath.Join(home, "Downloads")); err == nil && st.IsDir() {
				dir = filepath.Join(home, "Downloads")
			}
		}
	}
	return ui.TildePath(filepath.Join(dir, name), false)
}

// SaveAttached（C-c C-s）は Attach: の行のファイルを別の場所に写す。保存先は ge の C-x C-f と
// 同じミニバッファで選ぶ（"/" で終わるディレクトリなら同じ名前で入れる）。同じ名前のファイルが
// あれば上書きするか確かめる。
func (l *Leaf) SaveAttached() {
	src, ok := l.attachAtCursor()
	if !ok {
		ui.Echo(i18n.T("compose.attach.online"))
		return
	}
	if st, err := os.Stat(src); err != nil || st.IsDir() {
		ui.Echo(i18n.T("compose.attach.missing", "path", src))
		return
	}
	name := filepath.Base(src)
	ui.AskFile(ui.FileRequest{Prompt: i18n.T("preview.att.saveto"), Initial: saveStart(name), Save: true, Done: func(dst string) {
		if st, err := os.Stat(dst); err == nil && st.IsDir() {
			dst = filepath.Join(dst, name)
		}
		if same(src, dst) {
			ui.Echo(i18n.T("compose.samefile", "path", dst))
			return
		}
		save := func(overwrite bool) {
			if err := ui.CopyFile(src, dst, overwrite); err != nil {
				ui.ShowError(i18n.T("preview.op.save"), err)
				return
			}
			LastSaveDir = filepath.Dir(dst)
			ui.Echo(i18n.T("preview.saved", "path", dst))
		}
		if _, err := os.Stat(dst); err == nil {
			ui.ConfirmLong(ui.Confirmation{Full: i18n.T("preview.overwrite", "path", dst), Short: i18n.T("preview.overwrite.short"), Details: []string{dst}, Yes: func() { save(true) }})
			return
		}
		save(false)
	}})
}

func same(a, b string) bool {
	sa, err1 := os.Stat(a)
	sb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(sa, sb)
}

func (l *Leaf) editable() bool {
	if l.sent || l.sending {
		ui.Echo(i18n.T("compose.noedit"))
		return false
	}
	return true
}

// ---- 保存・送信 ----

// SaveDraft はファイルに保存し、Drafts にも保存する（前の版は消す）。
func (l *Leaf) SaveDraft() {
	if l.path == "" || l.draftBuffer() == nil {
		l.SaveFile() // 下書きでないバッファは、ge の C-x C-s と同じ
		return
	}
	if !l.ready || l.sent {
		return
	}
	if l.saving {
		ui.Echo(i18n.T("compose.saving"))
		return
	}
	l.saveFile(func() {
		d, ok := l.parse(false)
		if !ok {
			return
		}
		text := l.Text()
		l.saving = true
		m, path, gen := l.meta, l.path, l.gen
		l.Go(func(ctx context.Context) func() {
			env, err := mailenv.Wait(ctx)
			var id mailcore.MessageID
			if err == nil {
				err = setAccount(ctx, env, &d, m)
			}
			if err == nil {
				if env.Drafts == nil {
					err = errors.New(i18n.T("compose.err.nodrafts"))
				} else {
					id, err = env.Drafts.Save(ctx, d, m.Draft)
				}
			}
			if id != "" {
				m.Draft = id
				if werr := writeMeta(path, m); werr != nil && err == nil {
					err = werr
				}
			}
			return func() {
				if gen != l.gen {
					return
				}
				l.saving = false
				if id != "" {
					l.meta.Draft = id
					l.saved = text
				}
				if l.meta.Auto != m.Auto {
					l.saveMeta() // 保存の間に署名を選んだ
				}
				if err != nil {
					ui.ShowError(i18n.T("compose.op.save"), err) // id があれば保存はできたが前の版が残った
					return
				}
				ui.Echo(i18n.T("compose.saved"))
			}
		})
	})
}

// Send は確かめてから送信する。
func (l *Leaf) Send() {
	if !l.ownsBuffer() {
		return
	}
	if l.sent {
		ui.Echo(i18n.T("compose.alreadysent"))
		return
	}
	if l.sending {
		ui.Echo(i18n.T("compose.sending"))
		return
	}
	l.followFrom() // From を書き換えてから一度も描いていなくても、確認の前に入れ替える
	d, ok := l.parse(true)
	if !ok {
		return
	}
	n := len(d.To) + len(d.Cc) + len(d.Bcc)
	if n == 0 {
		l.GotoLine(headerLine(l.Text(), "to"), len("To: "))
		ui.Echo(i18n.T("compose.norecipients"))
		return
	}
	c := check(&d) // 重複を除き、注意することを集める
	accts := l.accounts
	if env := mailenv.Current(); env != nil && env.Core != nil {
		if a, err := env.Core.Accounts(l.Run.Context()); err == nil { // 今の設定（通信しない）
			accts = a
		}
	}
	c.UnknownFrom = unknownFrom(accts, d)
	ui.ConfirmLong(sendConfirmation(d, c, func() {
		l.saveFile(func() {
			if d, ok := l.parse(true); ok { // 保存の間に変わったかもしれない
				dedupe(&d)
				l.submit(d)
			}
		})
	}))
}

// setAccount は今の設定のアカウントで、d の差出人のアドレスを持つアカウントを d.Account にする
// （合うものが無ければ下書きのアカウント）。窓が覚えているアカウントの一覧は、まだ読んでいないか、
// 設定を読み直す前のことがあり、そのままでは From と違うアカウントの SMTP で送りかねない。
func setAccount(ctx context.Context, env *mailenv.Env, d *mailcore.Draft, m meta) error {
	accts, err := env.Core.Accounts(ctx)
	if err != nil {
		return err
	}
	d.Account = m.Account
	if a, ok := compose.AccountByAddress(accts, d.From.Address, m.Account); ok {
		d.Account = a.ID
	}
	return nil
}

func (l *Leaf) submit(d mailcore.Draft) {
	l.sending = true
	m, path, gen := l.meta, l.path, l.gen
	text := l.Text()
	l.Go(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		var (
			job   mailcore.SendJob
			draft = m.Draft
			s     mailcore.Sender
		)
		if err == nil {
			err = setAccount(ctx, env, &d, m)
		}
		if err == nil {
			s = env.Senders[d.Account]
			if s == nil {
				err = errors.New(i18n.T("compose.err.nosmtp", "account", mailenv.AccountName(ctx, env.Core, d.Account)))
			}
		}
		// 保存した下書きが古ければ保存し直す（送信後に Sender が下書きを消す）
		if err == nil && draft != "" && text != l.saved && env.Drafts != nil {
			var id mailcore.MessageID
			id, err = env.Drafts.Save(ctx, d, draft)
			if id != "" {
				draft = id
				m.Draft = id
				_ = writeMeta(path, m)
			}
		}
		var jobs <-chan mailcore.SendJob
		var stop func()
		if err == nil {
			jobs, stop = s.Watch()
			job, err = s.Submit(ctx, d, draft)
			if err != nil {
				stop()
			} else {
				// 宛先を送受信の履歴に（宛先の補完の候補）
				_ = addrhist.Record(true, append(append(append([]mailcore.Address(nil), d.To...), d.Cc...), d.Bcc...)...)
			}
		}
		return func() {
			if gen != l.gen {
				if stop != nil {
					stop()
				}
				return
			}
			l.meta.Draft = draft
			if err != nil {
				l.sending = false
				ui.ShowError(i18n.T("compose.op.send"), err)
				return
			}
			l.setJob(job)
			l.watchJob(job.ID, jobs, stop)
			l.offerContacts(d)
		}
	})
}

// watchJob はジョブの状態の変化を UI に届ける。
func (l *Leaf) watchJob(id mailcore.SendJobID, jobs <-chan mailcore.SendJob, stop func()) {
	if l.jobStop != nil {
		l.jobStop()
	}
	ctx, cancel := context.WithCancel(l.Run.Context())
	l.jobStop = func() { cancel(); stop() }
	gen := l.gen
	go func() {
		defer stop()
		for {
			select {
			case <-ctx.Done():
				return
			case j, ok := <-jobs:
				if !ok {
					return
				}
				if j.ID != id {
					continue
				}
				l.Run.Q.Run(func() {
					if gen == l.gen && ctx.Err() == nil {
						l.setJob(j)
					}
				})
			}
		}
	}()
}

// setJob は送信ジョブの状態を反映する。送ったら、下書きのファイルを消してバッファを
// 読み取り専用にする（表示は残す）。
func (l *Leaf) setJob(j mailcore.SendJob) {
	prev := mailcore.SendQueued
	if l.job != nil {
		prev = l.job.State
	}
	l.job = &j
	switch j.State {
	case mailcore.SendQueued, mailcore.SendSending:
		if prev != j.State || l.job == nil {
			ui.Echo(i18n.T("compose.state", "state", stateName(j.State)))
		}
	case mailcore.SendSent, mailcore.SendSaved, mailcore.SendSaveFailed:
		if !l.sent {
			l.sent = true
			l.sending = false
			if eb := l.draftBuffer(); eb != nil {
				eb.SetDiskWatch(false)
				eb.SetReadonly(true)
			}
			removeDraftFiles(l.path)
			l.markSource()
		}
		if j.State == mailcore.SendSaved && prev != mailcore.SendSaved {
			if j.CharsetFallback != "" {
				ui.Echo(i18n.T("compose.state.saved") + i18n.T("compose.charset.fallback", "char", j.CharsetFallback))
			} else {
				ui.Echo(i18n.T("compose.state.saved"))
			}
		}
		if j.State == mailcore.SendSaveFailed {
			ui.ShowError(i18n.T("compose.op.savesent"), j.LastError)
		}
		if j.State != mailcore.SendSent && l.inPreview {
			l.restorePreview() // Sent への保存まで済んだら本文の窓に戻す
		}
	case mailcore.SendFailed:
		l.sending = false
		ui.ShowError(i18n.T("compose.op.send"), j.LastError)
	case mailcore.SendUnknown:
		l.sending = false
		msg := i18n.T("compose.unknown")
		if j.LastError != nil {
			msg += i18n.T("compose.paren", "text", j.LastError.Error())
		}
		ui.Echo(msg)
	}
}

// Sent は送信が済んだら true（テスト用）。
func (l *Leaf) Sent() bool { return l.sent }

// markSource は返信元に \Answered、転送元に $Forwarded を付ける。
func (l *Leaf) markSource() {
	src := l.meta.InReplyTo
	if src == "" {
		return
	}
	var f mailcore.Flag
	switch l.meta.Kind {
	case mailcore.DraftReply, mailcore.DraftReplyAll:
		f = mailcore.FlagAnswered
	case mailcore.DraftForward:
		f = mailcore.KeywordForwarded
	default:
		return
	}
	l.Go(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		if err == nil {
			err = env.Core.SetFlags(ctx, []mailcore.MessageID{src}, mailcore.FlagChange{Add: []mailcore.Flag{f}})
		}
		if err != nil && mailcore.KindOf(err) != mailcore.KindNotFound {
			return func() { ui.ShowError(i18n.T("compose.op.answered"), err) }
		}
		return nil
	})
}

// retry は失敗・不明の送信を再試行する。
func (l *Leaf) retry(force bool) {
	if l.job == nil {
		ui.Echo(i18n.T("compose.retry.none"))
		return
	}
	j := *l.job
	if j.State == mailcore.SendUnknown && !force {
		ui.Echo(i18n.T("compose.retry.useforce"))
		return
	}
	do := func() {
		l.sending = j.State != mailcore.SendSaveFailed
		l.Go(func(ctx context.Context) func() {
			env, err := mailenv.Wait(ctx)
			if err == nil {
				if s := env.Senders[j.Account]; s != nil {
					err = s.Retry(ctx, j.ID, force)
				} else {
					err = errors.New(i18n.T("compose.err.nosender"))
				}
			}
			return func() {
				if err != nil {
					l.sending = false
					ui.ShowError(i18n.T("compose.op.retry"), err)
				}
			}
		})
	}
	if j.State == mailcore.SendSaveFailed {
		do() // 送信済みへの保存だけをやり直す（SMTP には送らない）
		return
	}
	// 送り直す先は今の設定のサーバー、差出人はジョブを作ったときのまま。確かめてから送る
	gen := l.gen
	l.Go(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		var cur mailcore.SendJob
		if err == nil {
			if s := env.Senders[j.Account]; s != nil {
				cur, err = s.Job(ctx, j.ID)
			} else {
				err = errors.New(i18n.T("compose.err.nosender"))
			}
		}
		return func() {
			if gen != l.gen {
				return
			}
			if err != nil {
				ui.ShowError(i18n.T("compose.op.retry"), err)
				return
			}
			ui.ConfirmLong(retryConfirmation(cur, force, do))
		}
	})
}

// retryPrompt は送り直す前の確認の文。送る先は今の設定のサーバーで、差出人（エンベロープの
// 送信元とヘッダ）はジョブを作ったときのままであることを示す。
func retryPrompt(j mailcore.SendJob, force bool) string {
	q, detail := retryParts(j, force)
	return q + i18n.T("compose.paren", "text", detail) + " "
}

// retryConfirmation は送り直しの確認（幅に収まらなければ、問いだけにしてサーバー・差出人を内訳に）。
func retryConfirmation(j mailcore.SendJob, force bool, yes func()) ui.Confirmation {
	short := i18n.T("compose.retry.ask") + " "
	if force {
		short = i18n.T("compose.retry.ask.force.short")
	}
	_, detail := retryParts(j, force)
	return ui.Confirmation{Full: retryPrompt(j, force), Short: short, Details: []string{detail}, Yes: yes}
}

func retryParts(j mailcore.SendJob, force bool) (q, detail string) {
	q = i18n.T("compose.retry.ask")
	if force {
		q = i18n.T("compose.retry.ask.force")
	}
	detail = i18n.T("compose.retry.detail", "server", j.Server, "from", j.From)
	if mailcore.IsExampleAddress(j.From) {
		detail += i18n.T("compose.retry.example")
	}
	return q, detail
}

// formatAll はアドレスを 1 つずつ「名前 <アドレス>」にする。
func formatAll(l []mailcore.Address) []string {
	out := make([]string, len(l))
	for i, a := range l {
		out[i] = compose.FormatAddress(a)
	}
	return out
}

// Discard は確かめてから作成をやめる。下書きのファイルと、保存した下書きがあればそれも
// 消す（ゴミ箱には入れない）。窓が他にもあれば窓を閉じる。
func (l *Leaf) Discard() {
	if !l.ready || l.sending {
		return
	}
	prompt := i18n.T("compose.discard.ask")
	id := l.meta.Draft
	if id != "" && !l.sent {
		prompt = i18n.T("compose.discard.ask.draft")
	}
	ui.Prompt.Confirm(prompt, func() {
		if id != "" && !l.sent {
			go func() { // Leaf を閉じても続ける
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				env, err := mailenv.Wait(ctx)
				if err == nil {
					if dd, ok := env.Drafts.(interface {
						Discard(context.Context, mailcore.MessageID) error
					}); ok {
						err = dd.Discard(ctx, id)
					} else {
						_, err = env.Core.Delete(ctx, []mailcore.MessageID{id})
					}
				}
				if err != nil {
					gelog.Error("gemail: discard draft", "err", err)
				}
			}()
		}
		eb := l.draftBuffer()
		removeDraftFiles(l.path)
		l.discarded = true
		ui.Echo(i18n.T("compose.discarded"))
		if l.inPreview && l.restorePreview() != nil {
			return
		}
		if tr := tree.TreeOfLeaf(l); tr != nil && tr.Parent() != nil {
			tr.DeleteWindow() // WillClose がバッファを片付ける
			return
		}
		l.note(i18n.T("compose.name.new"), i18n.T("compose.discarded")+i18n.T("compose.period")+i18n.T("compose.note.new")+"\n")
		if eb != nil {
			mailedit.Release(eb)
		}
		l.reset()
	})
}

func stateName(s mailcore.SendState) string {
	switch s {
	case mailcore.SendQueued:
		return i18n.T("compose.state.queued")
	case mailcore.SendSending:
		return i18n.T("compose.state.sending")
	case mailcore.SendSent:
		return i18n.T("compose.state.sent")
	case mailcore.SendSaved:
		return i18n.T("compose.state.saved")
	case mailcore.SendFailed:
		return i18n.T("compose.state.failed")
	case mailcore.SendUnknown:
		return i18n.T("compose.state.unknown")
	case mailcore.SendSaveFailed:
		return i18n.T("compose.state.savefailed")
	}
	return "?"
}

// ---- Workspace の保存と復元（下書きのファイル） ----

type workspaceData struct {
	File      string             `json:"file,omitempty"`
	Draft     mailcore.MessageID `json:"draft,omitempty"` // 前の形（Drafts の ID）
	InPreview bool               `json:"inPreview,omitempty"`
	Back      mailcore.MessageID `json:"back,omitempty"`
}

// MarshalWorkspaceData は下書きのファイルを保存する。
func (l *Leaf) MarshalWorkspaceData() (json.RawMessage, error) {
	if !l.ready || l.sent || l.discarded {
		return json.Marshal(workspaceData{InPreview: l.inPreview, Back: l.back})
	}
	return json.Marshal(workspaceData{File: l.path, InPreview: l.inPreview, Back: l.back})
}

// UnmarshalWorkspaceData は下書きのファイルを Resume で開く。
func (l *Leaf) UnmarshalWorkspaceData(b json.RawMessage) error {
	var d workspaceData
	if err := json.Unmarshal(b, &d); err != nil {
		return err
	}
	l.inPreview, l.back = d.InPreview, d.Back
	switch {
	case d.File != "":
		l.pendFile = d.File
	case d.Draft != "":
		l.pending = &mailcore.ComposeRequest{Draft: d.Draft}
	}
	return nil
}

var _ tree.WorkspaceLeafData = (*Leaf)(nil)

// Complete（C-c Tab、F3）は ge の補完（ESC x lsp-completion）を出す。宛先の行ではアドレス帳の候補、
// From の行ではアカウントのアドレス（どちらも WrapLanguageService）、それ以外は ge の LSP の候補。
func (l *Leaf) Complete() {
	cmd := excommand.Find(l.Pane.Editorleaf.Commands(), "lsp-completion")
	if cmd == nil {
		ui.Echo("lsp-completion: no such command")
		return
	}
	if _, err := cmd.Execute(context.Background(), nil); err != nil {
		ui.Echo(err.Error())
	}
}

// offerContacts は、送った宛先のうちアドレス帳に無いものを登録するか聞く（[addressbook] ask_on_send、
// 既定は聞く）。y ならタグを聞いて（Tab で補完、空でよい）全員を登録する。
func (l *Leaf) offerContacts(d mailcore.Draft) {
	env := mailenv.Current()
	if env == nil || !env.AskAddContacts {
		return
	}
	book, _ := mailenv.Contacts()
	if book == nil {
		return
	}
	var unknown []mailcore.Address
	seen := map[string]bool{}
	for _, a := range append(append(append([]mailcore.Address(nil), d.To...), d.Cc...), d.Bcc...) {
		k := strings.ToLower(strings.TrimSpace(a.Address))
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		if _, ok := book.Find(a.Address); !ok {
			unknown = append(unknown, a)
		}
	}
	if len(unknown) == 0 {
		return
	}
	prompt := i18n.Tn("compose.addcontacts.confirm", len(unknown), "who", compose.FormatAddress(unknown[0]))
	ui.ConfirmLong(ui.Confirmation{Full: prompt, Short: i18n.Tn("compose.addcontacts.confirm.short", len(unknown)), Details: formatAll(unknown), Yes: func() {
		ui.AskChoice(i18n.T("contact.prompt.tags"), "", book.Tags(), true, func(s string) {
			n := 0
			for _, a := range unknown {
				if _, _, err := book.Add(strings.TrimSpace(a.Name), a.Address, contactui.SplitTags(s)...); err != nil {
					ui.ShowError(i18n.T("contact.op"), err)
					break
				}
				n++
			}
			mailenv.ContactsChanged()
			ui.Echo(i18n.Tn("compose.addcontacts.done", n))
		})
	}})
}
