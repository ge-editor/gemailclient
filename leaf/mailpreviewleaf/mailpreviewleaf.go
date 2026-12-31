// Package mailpreviewleaf はメール本文の Leaf（仕様書 6.3）。
//
// mailcore.ShowMessageRequest（"show-message"）で MessageID だけを受け取り、ヘッダ・本文・
// 添付の一覧を Core から取って、editorleaf の読み取り専用のバッファとして表示する
// （状態ディレクトリの preview/ の下に 0444 のファイルを書いて開く）。検索・範囲選択と
// コピー・URL を開く、などは ge の editorleaf のキーのまま使える。text/html は
// テキストにしたものだけを表示する（スクリプトは動かさず、外部の画像なども読まない）。
// 返信・全員に返信・転送は mailcomposeleaf に識別子だけを送る。
package mailpreviewleaf

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ge-editor/gecore/excommand"
	"github.com/ge-editor/gecore/tree"
	"github.com/ge-editor/keychord"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/addrhist"
	"github.com/ge-editor/gemailclient/leaf/internal/mailedit"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/internal/undoui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/leaf/mailmode"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/compose"
	"github.com/ge-editor/gemailclient/mailcore/htmltext"
	"github.com/ge-editor/gemailclient/undo"
)

// Name は登録名の既定値。
const Name = "mailpreviewleaf"

// MarkSeen が true なら、開いた（一覧で Enter を押した）メールを既読にする。カーソルが当たって
// 表示しただけのメールは既読にしない。
var MarkSeen = true

// KeyBinder はメール用のキー割り当てを決める関数（ge の editorleaf のキーの後に割り当てる）。
type KeyBinder func(km *keychord.RootNode, l *Leaf)

// NewLeafType は LeafType を作る。bind が nil なら DefaultKeys。
func NewLeafType(bind KeyBinder) tree.LeafType {
	if bind == nil {
		bind = DefaultKeys
	}
	return ui.NewLeafType(Name, "github.com/ge-editor/gemailclient/leaf/mailpreviewleaf",
		func(t *ui.LeafType) tree.Leaf { return New(t, bind) }, handle)
}

func handle(tl tree.Leaf, behavior string, data any) (bool, bool) {
	l, ok := tl.(*Leaf)
	if !ok {
		return false, false
	}
	if req, ok := data.(mailcore.ShowMessageRequest); ok {
		if req.Follow {
			l.Follow(req.Message)
		} else {
			l.Open(req.Message)
		}
		return true, !req.Follow
	}
	ui.Echo(i18n.T("preview.unknown.request", "behavior", string(behavior)))
	return false, false
}

// Leaf はメール本文の Leaf。
type Leaf struct {
	*mailedit.Pane

	id         mailcore.MessageID
	msg        *mailcore.Message
	body       string
	bodyKind   string // "text" / "html"（テキスト化したもの）
	charset    string
	lossy      bool
	preferHTML bool
	allHeaders bool
	notice     string // 削除された、などの知らせ
	full       bool   // 上限を超えた本文も全部出す（C-c C-l）
	omitted    int    // 上限で省いたバイト数

	attRows map[int]int        // 表示している行 → 一覧の番号（parts.go の listed）
	imgDir  string             // 取り出した画像のディレクトリ（images.go）
	images  map[int]shownImage // 添付の番号 → 取り出した画像
	inlined map[int]bool       // HTML の中に表示した画像（添付の一覧では画像を出さない）
	shown   string             // 表示している内容（同じなら書き直さない）
	gen     int
	opened  bool      // 開いたメール：読み込めたら既読にする（済んだら false）
	loads   ui.Latest // 読み込み（1 つずつ）
	loadSeq int       // 最後に頼んだ読み込みの番号（古い結果で上書きしない）
	loading bool
	loadErr error
	subStop func()
	started bool
	defs    []ui.KeyDef // キーの表（DefaultKeys が作る）
}

// New は Leaf を作る。
func New(t tree.LeafType, bind KeyBinder) *Leaf {
	l := &Leaf{}
	l.Pane = mailedit.NewPane(t, "preview", func(km *keychord.RootNode) { bind(km, l) })
	l.Ext = ".eml" // ge の言語モード Mail（mailmode）で色分けする
	l.Pane.BeforeDraw = l.beforeDraw
	l.Pane.Extra = l.commands
	l.Pane.Hints = func() []ui.Hint { return ui.Hints(l.defs) }
	l.render()
	l.Run.OnEnv(l.onEnv)
	return l
}

// DefaultKeys は既定のメール用のキー。ge の editorleaf のキー（移動・検索・範囲選択と
// コピー（Alt+w）など）はそのまま使える。
func DefaultKeys(km *keychord.RootNode, l *Leaf) {
	l.defs = l.keyDefs()
	ui.BindKeys(km, l.defs)
}

// BoundKeys はこの窓が割り当てるキー（ge のキーとの衝突の確認用）。
func BoundKeys() []string { return ui.BoundKeys((&Leaf{}).keyDefs()) }

// keyDefs は本文の窓のキーの表（割り当て・キー案内行・全キーの一覧のもと）。Fn の無いものは
// ge の editorleaf のキーで、一覧に代表的なものだけ載せる。
func (l *Leaf) keyDefs() []ui.KeyDef {
	return []ui.KeyDef{
		{Group: "list.group.ops", Keys: []string{"Alt+r"}, Label: "key.reply", Hint: true, Fn: func() { l.Compose(mailcore.DraftReply) }},
		{Keys: []string{"Alt+a"}, Label: "key.replyall", Hint: true, Fn: func() { l.Compose(mailcore.DraftReplyAll) }},
		{Keys: []string{"Alt+f", "Ctrl+C Ctrl+F"}, Label: "key.forward", Hint: true, Fn: func() { l.Compose(mailcore.DraftForward) }},
		{Keys: []string{"Alt+n"}, Label: "key.new", Fn: func() { l.Compose(mailcore.DraftNew) }},
		{Keys: []string{"Space"}, Label: "preview.key.halfpage", Hint: true, Fn: func() { l.MoveViewHalfForward() }},
		{Keys: []string{"Ctrl+C Ctrl+O"}, Label: "preview.key.open", Hint: true, Fn: l.OpenAttachment}, // 添付の行でなければ ge と同じく URL を開く
		{Keys: []string{"Ctrl+C Ctrl+S"}, Label: "preview.key.save", Hint: true, Fn: l.SaveAttachment},
		{Keys: []string{"Alt+t"}, Label: "preview.key.html", Hint: true, Fn: l.ToggleHTML},
		{Keys: []string{"Alt+h"}, Label: "preview.key.headers", Hint: true, Fn: l.ToggleHeaders},
		{Keys: []string{"Ctrl+C Ctrl+U"}, Label: "preview.key.unread", Fn: l.MarkUnread}, // M-u は ge のマーク一覧
		{Keys: []string{"!", "Ctrl+C Ctrl+T"}, Label: "key.flag", Fn: l.ToggleFlagged},
		{Keys: []string{"Delete", "Ctrl+C Ctrl+D"}, Label: "key.delete", Fn: l.Delete},
		{Keys: []string{"Ctrl+_"}, Label: "key.undomove", Fn: l.Undo}, // 読み取り専用なので ge の元に戻すは要らない
		{Keys: []string{"Ctrl+C Ctrl+V"}, Label: "preview.key.raw", Fn: func() { l.ShowRaw(false) }},
		{Keys: []string{"Ctrl+C Ctrl+L"}, Label: "preview.key.loadall", Fn: l.LoadAll},
		{Keys: []string{"Ctrl+C Ctrl+B"}, Label: "preview.key.contact", Hint: true, Fn: l.AddContact}, // address Book
		{Group: "key.group.ge", Keys: []string{"Ctrl+S"}, Label: "preview.key.isearch"},
		{Keys: []string{"Ctrl+Space"}, Label: "key.ge.mark"},
		{Keys: []string{"Alt+w"}, Label: "key.ge.copy"},
		{Keys: []string{"Ctrl+X o"}, Label: "key.ge.other"},
		{Keys: []string{"Alt+u"}, Label: "key.ge.marklist"},
		{Keys: []string{"Alt+p"}, Label: "key.ge.quickopen"},
		{Group: "key.group.other", Keys: []string{"Ctrl+C ?"}, Label: "key.allkeys", Hint: true, Fn: l.ShowKeys},
	}
}

// ShowKeys は全キーの一覧を読み取り専用の窓に出す。
func (l *Leaf) ShowKeys() {
	ui.ShowKeys(i18n.T("preview.window"), l.defs)
}

// ---- tree.Leaf ----

func (l *Leaf) Resume() {
	if !l.started {
		l.started = true
		if l.id != "" {
			l.Reload()
		}
	}
}

func (l *Leaf) beforeDraw() {
	l.Resume() // ge は作業領域を戻すとき、選ばれていない Leaf の Resume を呼ばないので、最初の描画で始める
}

// Kill（C-x k）では本文のバッファを閉じない。
func (l *Leaf) Kill(leaf tree.Leaf, _ bool) tree.Leaf {
	ui.Echo(i18n.T("preview.noclose"))
	return leaf
}

func (l *Leaf) WillClose() {
	if l.subStop != nil {
		l.subStop()
	}
	l.dropImages()
	l.Pane.WillClose()
	l.Pane.Cleanup()
}

func (l *Leaf) commands() []excommand.ExCommand {
	cmd := func(n, d string, f func()) ui.Command {
		return ui.Command{N: n, D: d, Run: func([]string) error { f(); return nil }}
	}
	return ui.Commands(
		cmd("mail-preview-refresh", "preview.cmd.refresh", l.Reload),
		cmd("mail-toggle-headers", "preview.cmd.headers", l.ToggleHeaders),
		cmd("mail-toggle-html", "preview.cmd.html", l.ToggleHTML),
		cmd("mail-save-attachment", "preview.cmd.save", l.SaveAttachment),
		cmd("mail-mark-unread", "preview.cmd.unread", l.MarkUnread),
		cmd("mail-toggle-flagged", "list.cmd.flag", l.ToggleFlagged),
		cmd("mail-delete", "preview.cmd.delete", l.Delete),
		cmd("mail-undo", "cmd.undomove", l.Undo),
		cmd("mail-reply", "cmd.reply", func() { l.Compose(mailcore.DraftReply) }),
		cmd("mail-reply-all", "cmd.replyall", func() { l.Compose(mailcore.DraftReplyAll) }),
		cmd("mail-forward", "cmd.forward", func() { l.Compose(mailcore.DraftForward) }),
		cmd("mail-contact-add", "preview.cmd.contact", l.AddContact),
		cmd("mail-raw", "preview.cmd.raw", func() { l.ShowRaw(false) }),
		cmd("mail-raw-full", "preview.cmd.rawfull", func() { l.ShowRaw(true) }),
		cmd("mail-load-all", "preview.cmd.loadall", l.LoadAll),
	)
}

// ---- 表示 ----

// loadingDelay を過ぎても読めなければ、前のメールの本文を「読み込み中…」に替える
// （すぐ読めるときにちらつかせない）。
const loadingDelay = 300 * time.Millisecond

// Follow は、一覧のカーソルが当たったメールを表示する（既読にしない）。
func (l *Leaf) Follow(id mailcore.MessageID) {
	if id != l.id || l.loadErr != nil {
		l.show(id, false)
	}
}

// Open は一覧で選んだメールを開く：表示して既読にする。もう表示していれば読み直さない。
func (l *Leaf) Open(id mailcore.MessageID) {
	if id != l.id || l.loadErr != nil || l.notice != "" {
		l.Show(id)
		return
	}
	l.opened = true
	if l.msg != nil {
		l.markSeen() // 読み込み中なら、読み込めたときに付ける
	}
}

// Show はメールを読み込んで表示し、既読にする。
func (l *Leaf) Show(id mailcore.MessageID) { l.show(id, true) }

func (l *Leaf) show(id mailcore.MessageID, opened bool) {
	if id == "" {
		return
	}
	l.id, l.opened = id, opened
	l.msg, l.body, l.notice, l.loadErr = nil, "", "", nil
	l.full, l.omitted = false, 0
	l.started = true
	l.gen++
	if l.subStop != nil {
		l.subStop()
		l.subStop = nil
	}
	l.Reload()
	gen := l.gen
	l.Run.After(loadingDelay, func() {
		if gen == l.gen && l.loading && l.msg == nil {
			l.dropImages()
			l.render()
		}
	})
}

// markSeen は表示しているメールを既読にし、差出人を送受信の履歴に入れる。
func (l *Leaf) markSeen() {
	l.opened = false
	if !MarkSeen || l.msg == nil || l.msg.Summary.Has(mailcore.FlagSeen) {
		return
	}
	gen, id, from := l.gen, l.id, l.msg.Summary.Envelope.From
	l.Go(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		if err == nil {
			err = env.Core.SetFlags(ctx, []mailcore.MessageID{id}, mailcore.FlagChange{Add: []mailcore.Flag{mailcore.FlagSeen}})
		}
		if err != nil {
			return nil
		}
		// 初めて読んだメールの差出人を送受信の履歴に（宛先の補完の候補）
		_ = addrhist.Record(false, from...)
		return func() {
			if gen == l.gen && l.msg != nil && !l.msg.Summary.Has(mailcore.FlagSeen) {
				l.msg.Summary.Flags = append(l.msg.Summary.Flags, mailcore.FlagSeen)
			}
		}
	})
}

// onEnv は設定の読み直しを受ける。Core を作り直したら、表示中のメールの変更通知を購読し直す。
func (l *Leaf) onEnv(ev mailenv.EnvEvent) {
	if !ev.Reloaded || !ev.CoreChanged {
		return
	}
	if l.subStop != nil {
		l.subStop()
		l.subStop = nil
	}
	env := mailenv.Current()
	if l.id == "" || env == nil {
		return
	}
	gen, id := l.gen, l.id
	l.subStop = l.Run.Subscribe(env.Core, mailcore.EventFilter{Messages: []mailcore.MessageID{id}}, func(ev mailcore.Event) {
		if gen == l.gen {
			l.onEvent(ev)
		}
	})
}

// forgetMessage は表示するメールを無しに戻す（「メールを選んでください」を出す）。前回の画面の記録や
// 設定の読み直しで、今の設定に無いアカウントのメールを指していたときに使う。
func (l *Leaf) forgetMessage() {
	l.gen++
	if l.subStop != nil {
		l.subStop()
		l.subStop = nil
	}
	l.id, l.opened = "", false
	l.msg, l.body, l.notice, l.loadErr = nil, "", "", nil
	l.full, l.omitted = false, 0
	l.render()
}

// Message は表示しているメールの ID。
func (l *Leaf) Message() mailcore.MessageID { return l.id }

// Reload はメールを取り直す。
func (l *Leaf) Reload() {
	if l.id == "" {
		return
	}
	if l.subStop == nil {
		if env := mailenv.Current(); env != nil {
			gen, id := l.gen, l.id
			l.subStop = l.Run.Subscribe(env.Core, mailcore.EventFilter{Messages: []mailcore.MessageID{id}}, func(ev mailcore.Event) {
				if gen == l.gen {
					l.onEvent(ev)
				}
			})
		}
	}
	l.loading = true
	l.loadSeq++
	seq, gen := l.loadSeq, l.gen
	id := l.id
	preferHTML := l.preferHTML
	withImages := imagesEnabled()
	full := l.full
	bodyLimit, htmlLimit, _ := ui.Limits()
	l.loads.Go(&l.Run, func(ctx context.Context, stale func() bool) func() {
		var (
			omitted int
			msg     mailcore.Message
			tb      mailcore.TextBody
			kind    = "text"
			core    mailcore.Core
			imgDir  string
			images  map[int]shownImage
		)
		env, err := mailenv.Wait(ctx)
		if err == nil {
			core = env.Core
			msg, err = core.Message(ctx, id)
		}
		if err == nil && !stale() { // 次のメールを頼まれていたら、残りは読まない
			part := msg.TextPart
			if part == "" || (preferHTML && msg.HTMLPart != "") {
				if msg.HTMLPart != "" {
					part, kind = msg.HTMLPart, "html"
				}
			}
			limit := bodyLimit
			if kind == "html" {
				limit = htmlLimit // HTML は先頭だけテキストにする
			}
			switch {
			case part == "":
			case full:
				tb, err = core.Text(ctx, id, part)
			default:
				// サーバーからも上限＋余裕の分だけ読む（行の終わりで切るための余裕）
				tb, err = core.TextPrefix(ctx, id, part, limit+prefixMargin)
			}
			if err == nil && !full {
				tb.Text, omitted = cutText(tb.Text, limit)
				if tb.Truncated {
					omitted += int(tb.Remaining)
				}
			}
		}
		if err == nil && withImages && !stale() {
			var ierr error
			if imgDir, images, ierr = extractImages(ctx, core, msg, stale); ierr != nil {
				images = nil // 画像は出さずに本文は表示する
			}
		}
		return func() {
			if seq != l.loadSeq {
				if imgDir != "" {
					os.RemoveAll(imgDir)
				}
				return
			}
			l.dropImages()
			l.imgDir, l.images = imgDir, images
			l.loading = false
			if errors.Is(err, mailcore.ErrNoAccount) {
				l.forgetMessage()
				return
			}
			l.loadErr = err
			if err != nil {
				l.render()
				return
			}
			l.msg = &msg
			l.body = strings.ReplaceAll(tb.Text, "\r\n", "\n")
			l.inlined = map[int]bool{}
			if kind == "html" {
				l.body = htmltext.ConvertWith(l.body, htmltext.Options{Image: l.htmlImage})
			}
			l.omitted = omitted
			if omitted > 0 {
				l.body = strings.TrimRight(l.body, "\n") + "\n\n" + i18n.T("preview.omitted", "size", ui.Size(int64(omitted))) + "\n"
			}
			l.bodyKind, l.charset, l.lossy = kind, tb.Charset, tb.Lossy
			l.render()
			l.GotoLine(0, 0)
			if l.opened {
				l.markSeen()
			}
			if l.subStop == nil && core != nil {
				l.subStop = l.Run.Subscribe(core, mailcore.EventFilter{Messages: []mailcore.MessageID{id}}, func(ev mailcore.Event) {
					if gen == l.gen {
						l.onEvent(ev)
					}
				})
			}
		}
	})
}

func (l *Leaf) onEvent(ev mailcore.Event) {
	switch ev.Kind {
	case mailcore.EventFlagsChanged:
		id := l.id
		gen := l.gen
		l.Go(func(ctx context.Context) func() {
			env, err := mailenv.Wait(ctx)
			var sums []mailcore.Summary
			if err == nil {
				sums, err = env.Core.Summaries(ctx, []mailcore.MessageID{id})
			}
			return func() {
				if gen == l.gen && err == nil && len(sums) == 1 && l.msg != nil {
					l.msg.Summary = sums[0]
					l.render()
				}
			}
		})
	case mailcore.EventMessagesRemoved:
		for _, m := range ev.Messages {
			if m == l.id {
				l.notice = i18n.T("preview.notice.gone")
				l.render()
			}
		}
	case mailcore.EventMailboxInvalidated:
		l.notice = i18n.T("preview.notice.recreated")
		l.render()
	}
}

// ToggleHeaders はすべてのヘッダの表示を切り替える。
func (l *Leaf) ToggleHeaders() {
	l.allHeaders = !l.allHeaders
	l.render()
	l.GotoLine(0, 0)
}

// ToggleHTML は HTML 本文（テキスト化）と text/plain を切り替える。
func (l *Leaf) ToggleHTML() {
	if l.msg == nil {
		return
	}
	if l.msg.HTMLPart == "" || l.msg.TextPart == "" {
		ui.Echo(i18n.T("preview.html.none"))
		return
	}
	l.preferHTML = !l.preferHTML
	l.Reload()
}

// ---- 操作 ----

// Compose は返信・転送のメールを作らせる。
func (l *Leaf) Compose(kind mailcore.DraftKind) {
	if l.id == "" {
		return
	}
	ui.Dispatch("mailcomposeleaf", "compose", tree.ActiveOrFirstLeaf, mailcore.ComposeRequest{Kind: kind, Source: l.id}, func(bool, error) {})
}

func (l *Leaf) change(op string, f func(ctx context.Context, c mailcore.Core) error, okMsg string) {
	l.changeRec(op, nil, f, okMsg)
}

// changeMoving は change と同じで、メールを動かす操作（Undo で元に戻せる）。
func (l *Leaf) changeMoving(op string, f func(ctx context.Context, c mailcore.Core) error, okMsg string) {
	l.changeRec(op, mailenv.Moves.Begin(op), f, okMsg)
}

func (l *Leaf) changeRec(op string, rec *undo.Op, f func(ctx context.Context, c mailcore.Core) error, okMsg string) {
	l.Go(func(ctx context.Context) func() {
		defer rec.End()
		env, err := mailenv.Wait(ctx)
		if err == nil {
			err = f(ctx, rec.Core(env.Core))
		}
		return func() {
			if err != nil {
				ui.ShowError(op, err)
			} else if okMsg != "" {
				ui.Echo(okMsg)
			}
		}
	})
}

// MarkUnread は未読に戻す。
func (l *Leaf) MarkUnread() {
	if l.msg == nil {
		return
	}
	id := l.id
	l.change(i18n.T("preview.op.unread"), func(ctx context.Context, c mailcore.Core) error {
		return c.SetFlags(ctx, []mailcore.MessageID{id}, mailcore.FlagChange{Remove: []mailcore.Flag{mailcore.FlagSeen}})
	}, i18n.T("preview.unread.done"))
}

// ToggleFlagged はフラグを切り替える。
func (l *Leaf) ToggleFlagged() {
	if l.msg == nil {
		return
	}
	id := l.id
	ch := mailcore.FlagChange{Add: []mailcore.Flag{mailcore.FlagFlagged}}
	msg := i18n.T("preview.flag.on")
	if l.msg.Summary.Has(mailcore.FlagFlagged) {
		ch = mailcore.FlagChange{Remove: []mailcore.Flag{mailcore.FlagFlagged}}
		msg = i18n.T("preview.flag.off")
	}
	l.change(i18n.T("list.op.flags"), func(ctx context.Context, c mailcore.Core) error {
		return c.SetFlags(ctx, []mailcore.MessageID{id}, ch)
	}, msg)
}

// Delete はこのメールを削除する。
func (l *Leaf) Delete() {
	if l.msg == nil {
		return
	}
	id := l.id
	l.changeMoving(i18n.T("op.delete"), func(ctx context.Context, c mailcore.Core) error {
		_, err := c.Delete(ctx, []mailcore.MessageID{id})
		return err
	}, i18n.T("preview.deleted"))
}

// Undo は最後にメールを動かした操作を元に戻す（一覧の窓の z と同じ）。
func (l *Leaf) Undo() { undoui.Undo(l.Go) }

// SaveDir は添付の保存先の既定のディレクトリ（空ならホームの Downloads、無ければホーム）。
var SaveDir = ""

func defaultDir() string {
	if SaveDir != "" {
		return SaveDir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	if st, err := os.Stat(filepath.Join(home, "Downloads")); err == nil && st.IsDir() {
		return filepath.Join(home, "Downloads")
	}
	return home
}

// SaveAttachment は添付を選んで（カーソルが添付の行にあればそれ、無ければ 1 つならそれ、
// 2 つ以上なら番号を聞く）保存先を聞き、保存する。
// 同じ名前のファイルがあれば上書きするか確かめる。
func (l *Leaf) SaveAttachment() {
	if l.msg == nil {
		ui.Echo(i18n.T("list.choose.message"))
		return
	}
	atts := listed(l.msg)
	if i, ok := l.attRows[l.CursorRowIndex()]; ok && i < len(atts) {
		l.askPath(atts[i], i+1)
		return
	}
	if len(atts) == 0 {
		l.SaveEML() // 添付が無ければメール全体
		return
	}
	// 添付の行の外：番号を聞く（空のまま Enter ならメール全体を .eml）
	ui.Prompt.Ask(i18n.T("preview.att.numbereml", "max", len(atts)), "", func(s string) {
		if strings.TrimSpace(s) == "" {
			l.SaveEML()
			return
		}
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || n < 1 || n > len(atts) {
			ui.Echo(i18n.T("preview.att.badnumber"))
			return
		}
		l.askPath(atts[n-1], n)
	})
}

func (l *Leaf) askPath(p mailcore.Part, n int) {
	name := fileName(l.msg, n-1)
	id := l.id
	// 保存先は ge の C-x C-f と同じ選び方（Tab で補完、ディレクトリは "/" で終えて Enter）
	ui.AskFile(ui.FileRequest{Prompt: i18n.T("preview.att.saveto"), Initial: ui.TildePath(filepath.Join(defaultDir(), name), false), Save: true, Done: func(path string) {
		if path == "" {
			return
		}
		path = expandHome(path)
		if st, err := os.Stat(path); err == nil && st.IsDir() {
			path = filepath.Join(path, name)
		}
		save := func(overwrite bool) {
			l.Go(func(ctx context.Context) func() {
				err := savePart(ctx, id, p.ID, path, overwrite)
				return func() {
					if err != nil {
						ui.ShowError(i18n.T("preview.op.save"), err)
						return
					}
					ui.Echo(i18n.T("preview.saved", "path", path))
				}
			})
		}
		if _, err := os.Stat(path); err == nil {
			ui.ConfirmLong(ui.Confirmation{Full: i18n.T("preview.overwrite", "path", path), Short: i18n.T("preview.overwrite.short"), Details: []string{path}, Yes: func() { save(true) }})
			return
		}
		save(false)
	}})
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}

// savePart はパートを path に書く。一時ファイルに書いてから名前を変える。
func savePart(ctx context.Context, id mailcore.MessageID, part mailcore.PartID, path string, overwrite bool) error {
	return saveFrom(ctx, path, overwrite, func(env *mailenv.Env) (io.ReadCloser, error) { return env.Core.OpenPart(ctx, id, part) })
}

// saveFrom は open が返す中身を path に書く（0600 の一時ファイルに書いてから名前を変える）。
func saveFrom(ctx context.Context, path string, overwrite bool, open func(*mailenv.Env) (io.ReadCloser, error)) error {
	env, err := mailenv.Wait(ctx)
	if err != nil {
		return err
	}
	r, err := open(env)
	if err != nil {
		return err
	}
	defer r.Close()
	tmp, err := os.CreateTemp(filepath.Dir(path), ".gemail-save-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, r); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if !overwrite {
		// 確かめた後で作られていたら上書きしない
		if err := os.Link(tmp.Name(), path); err == nil {
			return nil
		} else if _, statErr := os.Stat(path); statErr == nil {
			return errors.New(i18n.T("preview.exists", "path", path))
		}
	}
	return os.Rename(tmp.Name(), path)
}

// ---- 表示する内容 ----

// render は今の状態を表示する（内容が変わったときだけファイルを書き直す）。
func (l *Leaf) render() {
	name, text := l.content()
	if text == l.shown {
		return
	}
	if err := l.ShowText(name, text); err != nil {
		ui.ShowError(i18n.T("preview.op.body"), err)
		return
	}
	l.shown = text
}

// content は表示するファイルの名前の元と中身。添付の行を attRows に記録する。
func (l *Leaf) content() (name, text string) {
	l.attRows = map[int]int{}
	switch {
	case l.loadErr != nil:
		hint := i18n.T("preview.retry")
		if mailcore.KindOf(l.loadErr) == mailcore.KindStale {
			hint = i18n.T("preview.retry.stale")
		}
		return i18n.T("preview.name.error"), ui.ErrorText(i18n.T("preview.op.show"), l.loadErr) + "\n" + hint + "\n"
	case l.msg == nil && l.id != "":
		return i18n.T("preview.name.loading"), i18n.T("key.loading") + "\n"
	case l.msg == nil:
		return i18n.T("preview.name.body"), i18n.T("list.choose.message") + "\n"
	}
	var b strings.Builder
	rows := 0
	add := func(s string) {
		s = strings.ReplaceAll(s, "\r", "")
		b.WriteString(s)
		b.WriteByte('\n')
		rows += strings.Count(s, "\n") + 1
	}
	if l.notice != "" {
		add(i18n.T("preview.notice", "notice", l.notice))
	}
	m := l.msg
	env := m.Summary.Envelope
	if l.allHeaders {
		for _, h := range m.Headers {
			add(h.Name + ": " + oneLine(h.Value))
		}
	} else {
		hdr := func(name, v string) {
			if v != "" {
				add(ui.Pad(name+":", 9) + oneLine(v))
			}
		}
		hdr("From", compose.FormatAddresses(env.From))
		if replyElsewhere(env) { // 返信が From と違う所へ行く（一覧にはこちらが出る）
			add("Reply-To: " + oneLine(compose.FormatAddresses(env.ReplyTo))) // 名前が長いので桁はそろわない
		}
		hdr("To", compose.FormatAddresses(env.To))
		hdr("Cc", compose.FormatAddresses(env.Cc))
		hdr("Bcc", compose.FormatAddresses(env.Bcc)) // 自分が送ったメールの写し（送信済み）と下書きにある
		if !env.Date.IsZero() {
			hdr("Date", i18n.LongDate(env.Date))
		}
		subj := env.Subject
		if subj == "" {
			subj = i18n.T("mail.nosubject")
		}
		add(ui.Pad("Subject:", 9) + oneLine(subj))
		var fl []string
		if m.Summary.Has(mailcore.FlagFlagged) {
			fl = append(fl, i18n.T("key.flag"))
		}
		if m.Summary.Has(mailcore.FlagAnswered) {
			fl = append(fl, i18n.T("preview.answered"))
		}
		if len(fl) > 0 {
			add(ui.Pad(i18n.T("preview.marks")+":", 9) + strings.Join(fl, i18n.T("key.comma")))
		}
	}
	var info []string
	if l.bodyKind == "html" {
		info = append(info, i18n.T("preview.info.html"))
		if m.TextPart != "" {
			info = append(info, i18n.T("preview.info.totext"))
		}
	} else if m.HTMLPart != "" {
		info = append(info, i18n.T("preview.info.tohtml"))
	}
	if l.lossy {
		info = append(info, i18n.T("preview.info.lossy", "charset", l.charset))
	}
	if len(info) > 0 {
		add("-- " + strings.Join(info, i18n.T("key.comma")) + " --")
	} else {
		add("")
	}
	if m.TextPart == "" && m.HTMLPart == "" {
		add(i18n.T("preview.nobody"))
	} else {
		add(strings.TrimRight(l.body, "\n"))
	}
	if parts := listed(m); len(parts) > 0 {
		inHTML := htmlResources(m)
		add("")
		add(i18n.T("preview.att.header"))
		for i, a := range parts {
			name := a.Filename
			if name == "" && i >= len(m.Attachments) {
				name = fileName(m, i)
			} else if name == "" {
				name = a.ContentType
			}
			s := fmt.Sprintf("[%d] %s", i+1, oneLine(name))
			if n := decodedSize(a); n > 0 {
				s += " (" + ui.Size(n) + ")"
			}
			switch {
			case i >= len(m.Attachments):
				s += " " + a.ContentType
			case inHTML[a.ID]:
				s += " " + i18n.T("preview.att.inhtml")
			}
			im, isImg := l.images[i]
			if isImg && im.Err != "" {
				s += " " + i18n.T("preview.image.error", "reason", im.Err)
			}
			l.attRows[rows] = i
			add(s)
			if isImg && im.Path != "" && !l.inlined[i] {
				l.attRows[rows] = i // 画像の上でも C-c C-s・C-c C-o が使える
				add(mailmode.ImageLine(oneLine(name), im.Path))
			}
		}
	}
	subj := env.Subject
	if subj == "" {
		subj = i18n.T("preview.name.nosubject")
	}
	return subj, b.String()
}

// oneLine は改行をなくす（ヘッダの折り返しなど）。
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "\n", " ")), " ")
}

// ---- Workspace の保存と復元 ----

type workspaceData struct {
	Message    mailcore.MessageID `json:"message,omitempty"`
	AllHeaders bool               `json:"allHeaders,omitempty"`
}

// MarshalWorkspaceData は識別子だけを保存する。
func (l *Leaf) MarshalWorkspaceData() (json.RawMessage, error) {
	return json.Marshal(workspaceData{Message: l.id, AllHeaders: l.allHeaders})
}

// UnmarshalWorkspaceData は保存したものを戻す。本文は Resume で読む。
func (l *Leaf) UnmarshalWorkspaceData(b json.RawMessage) error {
	var d workspaceData
	if err := json.Unmarshal(b, &d); err != nil {
		return err
	}
	l.id, l.allHeaders = d.Message, d.AllHeaders
	l.started = false
	if l.id != "" {
		l.render()
	}
	return nil
}

var _ tree.WorkspaceLeafData = (*Leaf)(nil)

// replyElsewhere は、Reply-To に From に無いアドレスがあれば true（IMAP は Reply-To が無いとき From と同じものを返す）。
func replyElsewhere(env mailcore.Envelope) bool {
	for _, r := range env.ReplyTo {
		if !slices.ContainsFunc(env.From, func(a mailcore.Address) bool { return compose.SameAddress(a.Address, r.Address) }) {
			return true
		}
	}
	return false
}
