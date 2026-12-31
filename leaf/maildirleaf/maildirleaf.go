// Package maildirleaf はアカウントとメールボックスの階層を表示する Leaf（仕様書 6.1）。
//
// 選んだメールボックスの MailboxID だけを maillistleaf に送る（DispatchLeafRequest の
// "select-mailbox"、mailcore.ShowMailboxRequest）。メールボックスの作成・削除・改名・移動・購読も行う。
// Core の呼び出しはすべて別のゴルーチンで行い、結果は Draw・DispatchKey の頭で反映する。
package maildirleaf

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ge-editor/gecore/excommand"
	"github.com/ge-editor/gecore/tree"
	"github.com/ge-editor/keychord"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
)

// Name は登録名の既定値。
const Name = "maildirleaf"

// KeyBinder はキー割り当てを決める関数（ge 側で差し替えられる）。
type KeyBinder func(km *keychord.RootNode, l *Leaf)

// NewLeafType は LeafType を作る。bind が nil なら DefaultKeys。
func NewLeafType(bind KeyBinder) tree.LeafType {
	if bind == nil {
		bind = DefaultKeys
	}
	return ui.NewLeafType(Name, "github.com/ge-editor/gemailclient/leaf/maildirleaf",
		func(t *ui.LeafType) tree.Leaf { return New(t, bind) },
		func(l tree.Leaf, behavior string, data any) (bool, bool) { return false, false })
}

// row は表示の 1 行。
type row struct {
	account mailcore.AccountID
	box     *mailcore.Mailbox // nil ならアカウントの行、または中間の（存在しない）階層
	key     string            // 折りたたみの記憶用（アカウント ID か MailboxID か中間のパス）
	label   string
	depth   int
	hasKids bool
	path    string // メールボックスのパス（"\x00" でつなぐ）。アカウントの行は ""
}

// Leaf はメールボックス一覧の Leaf。
type Leaf struct {
	ui.Base

	accounts  []mailcore.Account // 表示するアカウント（hide_mailboxes のものは入れない）
	allHidden bool               // アカウントはあるが、全部が hide_mailboxes
	boxes     map[mailcore.AccountID][]mailcore.Mailbox
	acctErr   map[mailcore.AccountID]error
	sharedGen map[mailcore.MailboxID]int // onSharedStatus の世代（古い件数を後から入れない）
	rows      []row
	cur       ui.Cursor
	filter    string
	shown     int // 絞り込みに合ったメールボックスの数（filter があるとき）
	total     int // メールボックスの数（filter があるとき）
	collapsed map[string]bool
	defs      []ui.KeyDef // キーの表（DefaultKeys が作る）
	subOnly   bool
	unread    bool               // 未読があるメールボックス（と、その親）だけを出す
	selected  mailcore.MailboxID // 最後に開いたメールボックス
	follow    ui.Follower        // カーソルの当たったメールボックスを一覧に出す

	loading   bool
	reloadAgn bool
	loadErr   error
	started   bool
	subStop   func()

	acctSeq     uint64                        // Accounts を取りに行った回数（古い結果で上書きしない）
	acctApplied uint64                        // 反映した Accounts の番号
	boxGen      map[mailcore.AccountID]uint64 // アカウントごとの読み込みの世代
	ticking     bool                          // 再接続までの秒数を数え直すための起床を待っている
	pendingSel  mailcore.MailboxID            // 作業領域から戻した選択（そのメールボックスが読めたら選ぶ）
	echoed      map[string]string             // エコー行に出した案内（同じものを繰り返さない）
}

// Now は現在時刻（テストで差し替える）。
var Now = time.Now

// New は Leaf を作る。
func New(t tree.LeafType, bind KeyBinder) *Leaf {
	l := &Leaf{boxes: map[mailcore.AccountID][]mailcore.Mailbox{}, acctErr: map[mailcore.AccountID]error{},
		collapsed: map[string]bool{}, boxGen: map[mailcore.AccountID]uint64{}, echoed: map[string]string{}}
	l.Type = t
	l.Keys = keychord.NewRootNode()
	l.Filter = &ui.FilterInput{Insert: l.typed, Backspace: l.BackspaceFilter, Clear: l.ClearFilter}
	bind(l.Keys, l)
	l.Hints, l.HintMinHeight = l.hints, minHeightForFilterRow+1
	l.Run.OnEnv(l.onEnv)
	return l
}

// onEnv は設定の読み直し・設定の更新の案内を受ける。エコー行への知らせはメールボックスの窓が出す。
func (l *Leaf) onEnv(ev mailenv.EnvEvent) {
	if ev.Message != "" {
		ui.Echo(ev.Message)
	}
	if ev.Notice {
		for _, k := range noticeKeys {
			n := mailenv.NoticeOf(k)
			if n != "" && n != l.echoed[k] {
				ui.Echo(n)
			}
			l.echoed[k] = n
		}
	}
	if ev.Reloaded {
		if ev.CoreChanged {
			// 前の Core の購読は閉じられている。つなぎ直した Core で読み直す
			if l.subStop != nil {
				l.subStop()
				l.subStop = nil
			}
			l.acctErr = map[mailcore.AccountID]error{}
		}
		l.Reload()
	}
}

// warnings は設定への注意（見本のままのアドレスなど）。
func (l *Leaf) warnings(id mailcore.AccountID) []string {
	if env := mailenv.Current(); env != nil {
		return env.Warnings[id]
	}
	return nil
}

// noticeKeys は一覧の上に出す案内の種類（この順に出す）。
var noticeKeys = []string{mailenv.NoticeConfig, mailenv.NoticePerms}

// noticeLines は一覧の上に出す案内（設定の更新、権限が緩いファイル）の行。窓が狭ければ「（」の
// 前と括弧の中の 2 行に分ける。窓が低ければ出さない（エコー行には出している）。
func (l *Leaf) noticeLines() []string {
	var lines []string
	w := l.Body().Width
	for _, k := range noticeKeys {
		n := mailenv.NoticeOf(k)
		if n == "" {
			continue
		}
		if i, open, close := noticeSplit(n); ui.Width(n)+1 > w && i > 0 {
			lines = append(lines, strings.TrimSpace(n[:i]), strings.TrimSuffix(n[i+len(open):], close))
		} else {
			lines = append(lines, n)
		}
	}
	if l.Body().Height < minHeightForFilterRow+1+len(lines) {
		return nil
	}
	return lines
}

// noticeRows は一覧の上に出す案内の行数。
func (l *Leaf) noticeRows() int { return len(l.noticeLines()) }

// DefaultKeys は既定のキー割り当て（ge の explorerleaf に合わせる）。
func DefaultKeys(km *keychord.RootNode, l *Leaf) {
	l.defs = l.keyDefs()
	l.OnText = ui.LetterFunc(ui.BindDefs(km, l.defs))
}

// BoundKeys はこの窓が割り当てるキー（ge のキーとの衝突の確認用）。
func BoundKeys() []string { return ui.BoundKeys((&Leaf{}).keyDefs()) }

// keyDefs はメールボックスの窓のキーの表（割り当て・キー案内行・全キーの一覧のもと）。
func (l *Leaf) keyDefs() []ui.KeyDef {
	return []ui.KeyDef{
		{Group: "dir.group.ops", Keys: []string{"Enter"}, Label: "dir.key.open", Hint: true, Fn: l.Activate},
		{Keys: []string{"f"}, Label: "key.filter", Hint: true, Fn: l.Filter.Start},
		{Keys: []string{"+", "Right"}, Label: "dir.key.expand", Fn: func() { l.Fold(false) }},
		{Keys: []string{"-", "Left"}, Label: "dir.key.collapse", Fn: func() { l.Fold(true) }},
		{Keys: []string{"Alt+n"}, Label: "key.new", Hint: true, Fn: l.Compose},
		{Keys: []string{"Tab"}, Label: "dir.key.subonly", Hint: true, Fn: l.ToggleSubscribedOnly},
		{Keys: []string{"u"}, Label: "dir.key.unreadonly", Fn: l.ToggleUnreadOnly},
		{Keys: []string{"Alt+c"}, Label: "dir.key.reconnect", Hint: true, Fn: l.ConnectSelected},
		{Keys: []string{"Insert"}, Label: "dir.key.create", Hint: true, Fn: l.CreateMailbox},
		{Keys: []string{"Delete"}, Label: "key.delete", Fn: l.DeleteMailbox},
		{Keys: []string{"F2"}, Label: "dir.key.rename", Fn: l.RenameMailbox},
		{Keys: []string{"m"}, Label: "dir.key.move", Fn: l.MoveMailbox},
		{Keys: []string{"S"}, Label: "dir.key.subscribe", Fn: l.ToggleSubscribed},
		{Keys: []string{"Ctrl+L"}, Label: "key.refresh", Fn: l.Reload},
		{Group: "key.group.cursor", Keys: []string{"Down", "Ctrl+N", "j"}, Label: "key.down", Fn: func() { l.Move(1) }},
		{Keys: []string{"Up", "Ctrl+P", "k"}, Label: "key.up", Fn: func() { l.Move(-1) }},
		{Keys: []string{"PgDn", "Ctrl+V"}, Label: "key.pagedown", Fn: func() { l.Page(1) }},
		{Keys: []string{"PgUp", "Alt+v"}, Label: "key.pageup", Fn: func() { l.Page(-1) }},
		{Keys: []string{"Home", "Esc <"}, Label: "key.top", Fn: func() { l.Move(-1 << 30) }},
		{Keys: []string{"End", "Esc >"}, Label: "key.bottom", Fn: func() { l.Move(1 << 30) }},
		{Group: "key.group.filtering", Keys: []string{"Enter", "Ctrl+G"}, Label: "dir.key.filter.exit"},
		{Keys: []string{"Backspace", "Ctrl+H"}, Label: "key.filter.bs"},
		{Keys: []string{"Ctrl+U"}, Label: "key.filter.clear"},
		{Group: "key.group.other", Keys: []string{"?"}, Label: "key.allkeys", Hint: true, Fn: l.ShowKeys},
		{Keys: []string{"Esc x mail-reload-config"}, Label: "key.reloadconfig"},
		{Keys: []string{"Esc x mail-fix-permissions"}, Label: "key.fixperms"},
	}
}

// hints はキー案内行の項目（絞り込みの入力中は入力のキー）。
func (l *Leaf) hints() []ui.Hint {
	if l.Filter.Editing {
		return ui.FilterHints()
	}
	hs := ui.Hints(l.defs)
	// 開く・たたむは「+/-」とまとめて 2 番目に出す
	if len(hs) > 1 {
		hs = append(hs[:2:2], append([]ui.Hint{{Key: "+/-", Label: i18n.T("dir.hint.fold")}}, hs[2:]...)...)
	}
	if mailenv.Notice() != "" { // 設定が変わったら、読み直しのコマンドを先頭に
		hs = append([]ui.Hint{{Key: "ESC x mail-reload-config", Label: i18n.T("dir.hint.reload")}}, hs...)
	}
	if mailenv.NoticeOf(mailenv.NoticePerms) != "" {
		hs = append([]ui.Hint{{Key: "ESC x mail-fix-permissions", Label: i18n.T("dir.hint.fixperms")}}, hs...)
	}
	return hs
}

// ShowKeys は全キーの一覧を読み取り専用の窓に出す。
func (l *Leaf) ShowKeys() {
	ui.ShowKeys(i18n.T("dir.window"), l.defs)
}

// ---- tree.Leaf ----

// Resume は表示されたとき（作られた直後と、別の Leaf から戻ったとき）に呼ばれる。
func (l *Leaf) Resume() {
	if !l.started {
		l.started = true
		l.Reload()
	}
}

func (l *Leaf) WillClose() {
	if l.subStop != nil {
		l.subStop()
	}
	l.Base.WillClose()
}

func (l *Leaf) Commands() []excommand.ExCommand {
	cmd := func(n, d string, f func()) ui.Command {
		return ui.Command{N: n, D: d, Run: func([]string) error { f(); return nil }}
	}
	return ui.Commands(
		cmd("mail-dir-refresh", "dir.cmd.refresh", l.Reload),
		cmd("mail-create-mailbox", "dir.cmd.create", l.CreateMailbox),
		cmd("mail-delete-mailbox", "dir.cmd.delete", l.DeleteMailbox),
		cmd("mail-rename-mailbox", "dir.cmd.rename", l.RenameMailbox),
		cmd("mail-move-mailbox", "dir.cmd.move", l.MoveMailbox),
		cmd("mail-toggle-subscribe", "dir.cmd.subscribe", l.ToggleSubscribed),
		cmd("mail-toggle-subscribed-only", "dir.cmd.subonly", l.ToggleSubscribedOnly),
		cmd("mail-compose", "dir.cmd.compose", l.Compose),
		cmd("mail-connect", "dir.cmd.connect", l.ConnectSelected),
	)
}

// ---- 読み込み ----

// Reload はアカウントとメールボックスを取り直す。アカウントの一覧を取ったら、メールボックスは
// アカウントごとに別々に読む（応答しないアカウントがあっても、他の表示を止めない）。
func (l *Leaf) Reload() {
	if l.loading {
		l.reloadAgn = true
		return
	}
	if l.subStop == nil && !l.subscribeFirst() {
		return
	}
	l.loading = true
	l.fetchAccounts(func(err error) {
		l.loading = false
		l.loadErr = err
		if err == nil {
			for _, a := range l.accounts {
				l.loadBoxes(a)
			}
		}
		if l.reloadAgn {
			l.reloadAgn = false
			l.Reload()
		}
	})
}

// fetchAccounts はアカウントの一覧（接続状態を含む）を取り、後から頼んだ結果より古くなければ
// 反映して then を呼ぶ（UI ゴルーチン）。状態は Core がメモリに持つので、すぐ返る。
func (l *Leaf) fetchAccounts(then func(err error)) {
	l.acctSeq++
	seq := l.acctSeq
	l.Go(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		var accts []mailcore.Account
		if err == nil {
			accts, err = env.Core.Accounts(ctx)
		}
		n := len(accts)
		if err == nil {
			accts = shownAccounts(accts, env.HiddenAccounts)
		}
		return func() {
			if err == nil && seq > l.acctApplied {
				l.acctApplied = seq
				l.accounts, l.allHidden = accts, n > 0 && len(accts) == 0
				if r, ok := l.current(); ok && l.account(r.account) == nil {
					l.cur.Sel = 0 // 選んでいたアカウントが消えた。同じ行番号の別のメールボックスを開かない
				}
				l.rebuild()
			}
			if then != nil {
				then(err)
			}
		}
	})
}

// shownAccounts は accts から hidden のものを除く（順はそのまま）。
func shownAccounts(accts []mailcore.Account, hidden map[mailcore.AccountID]bool) []mailcore.Account {
	var out []mailcore.Account
	for _, a := range accts {
		if !hidden[a.ID] {
			out = append(out, a)
		}
	}
	return out
}

// loadBoxes は 1 つのアカウントのメールボックスを読む。認証エラーのアカウントは読まない
// （読もうとすると認証をやり直すことになる。前の一覧を残す）。
func (l *Leaf) loadBoxes(a mailcore.Account) {
	if a.State == mailcore.AccountError {
		return
	}
	id := a.ID
	l.boxGen[id]++
	gen := l.boxGen[id]
	l.Go(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		var mbs []mailcore.Mailbox
		if err == nil {
			mbs, err = env.Core.Mailboxes(ctx, id, mailcore.MailboxListOptions{WithStatus: true})
		}
		return func() {
			if gen != l.boxGen[id] {
				return
			}
			l.acctErr[id] = err
			if err == nil || mbs != nil {
				l.boxes[id] = mbs
			}
			l.rebuild()
		}
	})
}

// onAccountState は接続状態の通知を受けて、状態だけを取り直す。つながったアカウントは
// メールボックスを読み直す。
func (l *Leaf) onAccountState(id mailcore.AccountID) {
	var before mailcore.AccountState = -1
	if a := l.account(id); a != nil {
		before = a.State
	}
	l.fetchAccounts(func(err error) {
		if err != nil {
			return
		}
		a := l.account(id)
		if a == nil {
			return
		}
		if a.State == mailcore.AccountOnline && before != mailcore.AccountOnline {
			l.loadBoxes(*a)
		}
	})
}

// subscribeFirst は読み込む前に変更通知を購読する（読み込み中の変化を取りこぼさないため）。
// mailcore の実体がまだ無ければ、作り終わってから Reload し直して false を返す。
func (l *Leaf) subscribeFirst() bool {
	if env := mailenv.Current(); env != nil {
		l.subStop = l.Subscribe(env.Core, mailcore.EventFilter{}, l.onEvent)
		return true
	}
	l.loading = true
	l.Go(func(ctx context.Context) func() {
		_, err := mailenv.Wait(ctx)
		return func() {
			l.loading = false
			if err != nil {
				l.loadErr = err
				return
			}
			l.Reload()
		}
	})
	return false
}

func (l *Leaf) onEvent(ev mailcore.Event) {
	switch ev.Kind {
	case mailcore.EventMailboxStatus:
		if ev.Status == nil {
			return
		}
		if env := mailenv.Current(); env != nil {
			if shown, ok := env.SharedMailboxes[ev.Account]; ok {
				l.onSharedStatus(env.Core, shown, ev.Mailbox)
				return
			}
		}
		for i := range l.boxes[ev.Account] {
			if mb := &l.boxes[ev.Account][i]; mb.ID == ev.Mailbox {
				st := *ev.Status
				mb.Status = &st
			}
		}
		l.rebuild()
	case mailcore.EventMessagesAdded, mailcore.EventMessagesRemoved, mailcore.EventFlagsChanged:
		// 件数は EventMailboxStatus で届く
	case mailcore.EventAccountState:
		l.onAccountState(ev.Account)
	default:
		l.Reload()
	}
}

// onSharedStatus は、隠したアカウント（hide_mailboxes）のメールボックス id の件数が変わったとき、同じ中身を
// 見ている窓のアカウント shown の件数を調べ直す。隠したアカウントで下書きを保存したときなど、shown には
// 見張っていないメールボックスの通知が届かないため。
func (l *Leaf) onSharedStatus(c mailcore.Core, shown mailcore.AccountID, id mailcore.MailboxID) {
	if l.sharedGen == nil {
		l.sharedGen = map[mailcore.MailboxID]int{}
	}
	l.sharedGen[id]++
	gen := l.sharedGen[id]
	boxes := slices.Clone(l.boxes[shown])
	l.Go(func(ctx context.Context) func() {
		src, err := c.Mailbox(ctx, id)
		if err != nil {
			return func() {}
		}
		i := slices.IndexFunc(boxes, func(mb mailcore.Mailbox) bool { return slices.Equal(mb.Path, src.Path) })
		if i < 0 {
			return func() { // まだ一覧に無い
				if a := l.account(shown); a != nil {
					l.loadBoxes(*a)
				}
			}
		}
		st, err := c.Status(ctx, boxes[i].ID)
		return func() {
			if err != nil || gen != l.sharedGen[id] {
				return
			}
			for j := range l.boxes[shown] {
				if mb := &l.boxes[shown][j]; mb.ID == boxes[i].ID {
					mb.Status = &st
				}
			}
			l.rebuild()
		}
	})
}

// rebuild は行を作り直す（選択している行は同じものを保つ）。
func (l *Leaf) rebuild() {
	keep := ""
	if l.cur.Sel < len(l.rows) {
		keep = l.rows[l.cur.Sel].key
	}
	l.rows = l.rows[:0]
	f := strings.ToLower(l.filter)
	l.shown, l.total = 0, 0
	for _, a := range l.accounts {
		boxes := l.visibleBoxes(a.ID)
		l.total += len(boxes)
		label := a.DisplayName
		if label == "" {
			label = string(a.ID)
		}
		l.rows = append(l.rows, row{account: a.ID, key: "a:" + string(a.ID), label: label, hasKids: len(boxes) > 0})
		if l.collapsed["a:"+string(a.ID)] && f == "" {
			continue
		}
		hidden := "" // 折りたたんだ階層の頭
		seen := map[string]bool{}
		for i := range boxes {
			mb := &boxes[i]
			if f != "" && !ui.MatchMailbox(*mb, f) {
				continue
			}
			path := strings.Join(mb.Path, "\x00")
			if hidden != "" && strings.HasPrefix(path, hidden) && f == "" {
				continue
			}
			hidden = ""
			// 中間の階層（LIST に無い親）
			for d := 1; d < len(mb.Path) && f == ""; d++ {
				p := strings.Join(mb.Path[:d], "\x00")
				if seen[p] {
					continue
				}
				seen[p] = true
				key := "p:" + string(a.ID) + ":" + p
				l.rows = append(l.rows, row{account: a.ID, key: key, label: mb.Path[d-1], depth: d, hasKids: true, path: p})
				if l.collapsed[key] {
					hidden = p + "\x00"
					break
				}
			}
			if hidden != "" {
				continue
			}
			seen[path] = true
			depth := len(mb.Path)
			if f != "" {
				depth = 1
			}
			label := ui.MailboxLabel(*mb)
			if f != "" {
				label = ui.MailboxPath(*mb)
			}
			if f != "" {
				l.shown++
			}
			l.rows = append(l.rows, row{account: a.ID, box: mb, key: "m:" + string(mb.ID), label: label, depth: depth,
				hasKids: mb.HasChildren || ui.HasChildAfter(boxes, i), path: path})
			if l.collapsed["m:"+string(mb.ID)] && f == "" {
				hidden = path + "\x00"
			}
		}
	}
	found := false
	if l.pendingSel != "" {
		// アカウントごとに読み終わる順はまちまちなので、戻した選択は読めた時点で選ぶ
		for i, r := range l.rows {
			if r.box != nil && r.box.ID == l.pendingSel {
				l.cur.Sel, found, l.pendingSel = i, true, ""
				break
			}
		}
	}
	for i, r := range l.rows {
		if found {
			break
		}
		if r.key == keep || (keep == "" && r.box != nil && r.box.ID == l.selected) {
			l.cur.Sel = i
			break
		}
	}
	l.cur.Clamp(len(l.rows), l.listHeight())
}

// visibleBoxes は表示順（INBOX、特別な用途、それ以外はパス順）に並べたメールボックス。
func (l *Leaf) visibleBoxes(a mailcore.AccountID) []mailcore.Mailbox {
	var out []mailcore.Mailbox
	for _, mb := range l.boxes[a] {
		if l.subOnly && !mb.Subscribed && !alwaysShown(mb) {
			continue
		}
		if l.unread && unseen(mb) == 0 && !hasDrafts(mb) && l.unreadUnder(a, strings.Join(mb.Path, "\x00")) == 0 {
			continue
		}
		out = append(out, mb)
	}
	ui.SortMailboxes(out)
	return out
}

// alwaysShown は、購読していなくても購読のみの表示に出し、薄くもしないメールボックス（INBOX・下書き・送信済み）なら true。
func alwaysShown(mb mailcore.Mailbox) bool {
	switch mb.Use {
	case mailcore.UseInbox, mailcore.UseDrafts, mailcore.UseSent:
		return true
	}
	return false
}

// hasDrafts は、書きかけのメールがある下書きなら true。下書きは既読として保存され未読の数に出ないので、
// 未読ありのみの表示でも隠さない。
func hasDrafts(mb mailcore.Mailbox) bool {
	return mb.Use == mailcore.UseDrafts && mb.Status != nil && mb.Status.Messages > 0
}

// unseen はメールボックスの未読の数（まだ分からなければ 0）。
func unseen(mb mailcore.Mailbox) int {
	if mb.Status == nil {
		return 0
	}
	return int(mb.Status.Unseen)
}

// unreadUnder はパス prefix の下（子・孫。prefix 自身は含めない）の未読の合計。prefix が "" ならアカウント全体。
// 購読のみ・未読のみの表示にかかわらず、アカウントの全部のメールボックスを数える。
func (l *Leaf) unreadUnder(a mailcore.AccountID, prefix string) int {
	n := 0
	for _, mb := range l.boxes[a] {
		p := strings.Join(mb.Path, "\x00")
		if prefix == "" || strings.HasPrefix(p, prefix+"\x00") {
			n += unseen(mb)
		}
	}
	return n
}

// unreadBadge は行の右に出す未読の数。自分の未読の数と、閉じている階層では下の合計を括弧で
// （「3 (12)」「(12)」）。どちらも 0 なら ""。下書きは自分の未読の代わりにメールの総数を出す
// （既読として保存されるので。上の階層の合計には混ぜない）。unread は未読があるなら true。
func (l *Leaf) unreadBadge(r row) (badge string, unread bool) {
	own := 0
	if r.box != nil {
		own = unseen(*r.box)
	}
	unread = own > 0
	if r.box != nil && hasDrafts(*r.box) {
		own = r.box.Status.Messages
	}
	kids := 0
	if r.hasKids && l.collapsed[r.key] {
		kids = l.unreadUnder(r.account, r.path)
	}
	unread = unread || kids > 0
	switch {
	case own > 0 && kids > 0:
		return fmt.Sprintf("%d (%d)", own, kids), unread
	case own > 0:
		return fmt.Sprintf("%d", own), unread
	case kids > 0:
		return fmt.Sprintf("(%d)", kids), unread
	}
	return "", false
}

// ---- 操作 ----

// listHeight は一覧の行数：窓の高さからモード行と、あればフィルター行を引いたもの。
func (l *Leaf) listHeight() int {
	h := l.Body().Height - 1 - l.noticeRows()
	if l.hasFilterRow() {
		h--
	}
	return max(1, h)
}

// minHeightForFilterRow はフィルター行を出す最小の高さ（一覧 1 行・フィルター行・モード行）。
const minHeightForFilterRow = 3

// hasFilterRow は、モード行の上にフィルター行（絞り込みの入力欄）を出すなら true。
// 低い窓では出さず、これまでどおりモード行に絞り込みを出す。
func (l *Leaf) hasFilterRow() bool { return l.Body().Height >= minHeightForFilterRow }

// Move は選択を動かす。
func (l *Leaf) Move(d int) { l.pendingSel = ""; l.cur.Move(d, len(l.rows), l.listHeight()) }

// Page はページ単位で動かす。
func (l *Leaf) Page(d int) { l.pendingSel = ""; l.cur.Page(d, len(l.rows), l.listHeight()) }

// current は選択している行。
func (l *Leaf) current() (row, bool) {
	if l.cur.Sel < 0 || l.cur.Sel >= len(l.rows) {
		return row{}, false
	}
	return l.rows[l.cur.Sel], true
}

// Selected は選んでいるメールボックス（アカウントの行なら空）。
func (l *Leaf) Selected() (mailcore.AccountID, *mailcore.Mailbox) {
	r, ok := l.current()
	if !ok {
		return "", nil
	}
	return r.account, r.box
}

// followCursor はカーソルの当たったメールボックスを maillistleaf に表示させる（描くたびに呼ぶ。
// 頼むのはカーソルが止まってから）。アカウントや中間の階層の行では何もしない。
func (l *Leaf) followCursor() {
	if !l.IsActive || l.pendingSel != "" { // 作業領域から戻した選択を待っている間は動かさない
		return
	}
	var id mailcore.MailboxID
	if r, ok := l.current(); ok && r.box != nil && r.box.Selectable {
		id = r.box.ID
	}
	l.follow.Update(&l.Run, string(id), func() { l.show(id, true) })
}

// show は maillistleaf に表示させる。follow でなければ一覧の窓に移る。
func (l *Leaf) show(id mailcore.MailboxID, follow bool) {
	l.selected = id
	ui.Dispatch("maillistleaf", "select-mailbox", tree.ActiveOrFirstLeaf, mailcore.ShowMailboxRequest{Mailbox: id, Follow: follow}, func(bool, error) {})
}

// Activate はメールボックスを maillistleaf に表示させ、その窓に移る。アカウントや中間の階層の
// 行では折りたたみを切り替える。
func (l *Leaf) Activate() {
	r, ok := l.current()
	if !ok {
		return
	}
	if r.box == nil || !r.box.Selectable {
		if r.box == nil {
			if acct := l.account(r.account); r.box == nil && r.depth == 0 && acct != nil && needsConnect(*acct) {
				l.connect(r.account)
				return
			}
		}
		l.collapsed[r.key] = !l.collapsed[r.key]
		l.rebuild()
		return
	}
	l.follow.Sent(string(r.box.ID))
	l.show(r.box.ID, false)
}

func (l *Leaf) account(id mailcore.AccountID) *mailcore.Account {
	for i := range l.accounts {
		if l.accounts[i].ID == id {
			return &l.accounts[i]
		}
	}
	return nil
}

// accountName はアカウントの表示名（無ければ ID）。
func (l *Leaf) accountName(id mailcore.AccountID) string {
	if a := l.account(id); a != nil && a.DisplayName != "" {
		return a.DisplayName
	}
	return string(id)
}

// needsConnect は、接続できずにいる（再接続を待っている、認証エラー）アカウントなら true。
func needsConnect(a mailcore.Account) bool {
	return a.State == mailcore.AccountError || (a.State == mailcore.AccountOffline && a.LastError != nil)
}

// ConnectSelected は選んだ行のアカウントに今すぐ接続し直す（再接続の待ちや認証エラーから）。
func (l *Leaf) ConnectSelected() {
	r, ok := l.current()
	if !ok || r.account == "" {
		ui.Echo(i18n.T("dir.choose.account"))
		return
	}
	l.connect(r.account)
}

func (l *Leaf) connect(id mailcore.AccountID) {
	ui.Echo(i18n.T("dir.connecting", "account", l.accountName(id)))
	l.Go(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		if err == nil {
			err = env.Core.Connect(ctx, id)
		}
		return func() {
			if err != nil {
				ui.ShowError(i18n.T("dir.op.connect"), err)
			}
			l.Reload()
		}
	})
}

// Fold は折りたたむ（fold）・開く。
func (l *Leaf) Fold(fold bool) {
	r, ok := l.current()
	if !ok || !r.hasKids {
		return
	}
	l.collapsed[r.key] = fold
	l.rebuild()
}

// command は 1 文字のキー（絞り込みの入力中でないとき）：f 絞り込みの入力、+ - 開く・たたむ、j k 下・上。
// typed は絞り込みの入力中の文字（+ - も文字として入る）。
func (l *Leaf) typed(s string) {
	l.filter += s
	l.cur.Sel = 0
	l.rebuild()
}

// BackspaceFilter は絞り込みの最後の 1 文字を消す。
func (l *Leaf) BackspaceFilter() {
	if l.filter == "" {
		return
	}
	r := []rune(l.filter)
	l.filter = string(r[:len(r)-1])
	l.rebuild()
}

// ClearFilter は絞り込みをやめる。
func (l *Leaf) ClearFilter() {
	l.filter = ""
	l.rebuild()
}

// ToggleSubscribedOnly は購読しているものだけの表示を切り替える。
func (l *Leaf) ToggleSubscribedOnly() {
	l.subOnly = !l.subOnly
	if l.subOnly {
		ui.Echo(i18n.T("dir.subonly.on"))
	} else {
		ui.Echo(i18n.T("dir.subonly.off"))
	}
	l.rebuild()
}

// ToggleUnreadOnly は「未読があるメールボックスだけ」の表示を切り替える（親は子に未読があれば残る）。
func (l *Leaf) ToggleUnreadOnly() {
	l.unread = !l.unread
	if l.unread {
		ui.Echo(i18n.T("dir.unreadonly.on"))
	} else {
		ui.Echo(i18n.T("dir.unreadonly.off"))
	}
	l.rebuild()
}

// change は Core を変える操作を別のゴルーチンで行い、終わったら一覧を取り直す。
func (l *Leaf) change(op string, f func(ctx context.Context, c mailcore.Core) error, okMsg string) {
	l.Go(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		if err == nil {
			err = f(ctx, env.Core)
		}
		return func() {
			if err != nil {
				ui.ShowError(op, err)
			} else if okMsg != "" {
				ui.Echo(okMsg)
			}
			l.Reload()
		}
	})
}

// CreateMailbox は選んだメールボックスの下（アカウントの行なら最上位）に作る。
func (l *Leaf) CreateMailbox() {
	acct, mb := l.Selected()
	if acct == "" {
		return
	}
	var parent mailcore.MailboxID
	where := i18n.T("dir.create.top", "account", l.accountName(acct))
	if mb != nil {
		parent = mb.ID
		where = i18n.T("dir.create.under", "parent", strings.Join(mb.Path, "/"))
	}
	ui.Prompt.Ask(i18n.T("dir.create.prompt", "where", where), "", func(name string) {
		if name == "" {
			return
		}
		l.change(i18n.T("dir.op.create"), func(ctx context.Context, c mailcore.Core) error {
			_, err := c.CreateMailbox(ctx, acct, parent, name)
			return err
		}, i18n.T("dir.created", "name", name))
	})
}

// DeleteMailbox は確かめてから削除する。
func (l *Leaf) DeleteMailbox() {
	_, mb := l.Selected()
	if mb == nil {
		ui.Echo(i18n.T("dir.choose.mailbox"))
		return
	}
	if mb.Use == mailcore.UseInbox {
		ui.Echo(i18n.T("dir.inbox.nodelete"))
		return
	}
	name := strings.Join(mb.Path, "/")
	id := mb.ID
	msg := i18n.T("dir.delete.confirm", "name", name)
	short := i18n.T("dir.delete.confirm.short")
	if mb.Status != nil && mb.Status.Messages > 0 {
		msg = i18n.Tn("dir.delete.confirm.n", int(mb.Status.Messages), "name", name)
		short = i18n.Tn("dir.delete.confirm.short.n", int(mb.Status.Messages))
	}
	ui.ConfirmLong(ui.Confirmation{Full: msg, Short: short, Details: []string{name}, Yes: func() {
		l.change(i18n.T("dir.op.delete"), func(ctx context.Context, c mailcore.Core) error {
			return c.DeleteMailbox(ctx, id)
		}, i18n.T("dir.deleted", "name", name))
	}})
}

// RenameMailbox は名前を変える（同じ親の下）。
func (l *Leaf) RenameMailbox() {
	_, mb := l.Selected()
	if mb == nil {
		ui.Echo(i18n.T("dir.choose.mailbox"))
		return
	}
	if mb.Use == mailcore.UseInbox {
		ui.Echo(i18n.T("dir.inbox.norename"))
		return
	}
	id, old := mb.ID, mb.Name()
	ui.Prompt.Ask(i18n.T("dir.rename.prompt"), old, func(name string) {
		if name == "" || name == old {
			return
		}
		l.change(i18n.T("dir.op.rename"), func(ctx context.Context, c mailcore.Core) error {
			return c.RenameMailbox(ctx, id, name)
		}, i18n.T("dir.renamed", "name", name))
	})
}

// ToggleSubscribed は購読を切り替える。
func (l *Leaf) ToggleSubscribed() {
	_, mb := l.Selected()
	if mb == nil {
		return
	}
	id, sub := mb.ID, !mb.Subscribed
	msg := i18n.T("dir.unsubscribed")
	if sub {
		msg = i18n.T("dir.subscribed")
	}
	acct, name := mb.Account, strings.Join(mb.Path, "/")
	l.Go(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		if err == nil {
			err = env.Core.SetSubscribed(ctx, id, sub)
		}
		return func() {
			if err != nil {
				ui.ShowError(i18n.T("dir.op.subscribe"), err)
			} else {
				ui.Echo(msg + ": " + name)
				l.setSubscribed(acct, id, sub)
			}
			l.Reload()
		}
	})
}

// setSubscribed は手元の一覧の購読の状態を変える。取り直し（全部のメールボックスの件数も調べる）を
// 待たずに印を変えるため。変える前に頼んだ読み込みの結果は捨てる（古い状態に戻さない）。
func (l *Leaf) setSubscribed(acct mailcore.AccountID, id mailcore.MailboxID, sub bool) {
	l.boxGen[acct]++
	for i := range l.boxes[acct] {
		if mb := &l.boxes[acct][i]; mb.ID == id {
			mb.Subscribed = sub
		}
	}
	l.rebuild()
}

// Compose は選んでいるアカウントで新しいメールを作る。
func (l *Leaf) Compose() {
	acct, _ := l.Selected()
	ui.Dispatch("mailcomposeleaf", "compose", tree.ActiveOrFirstLeaf,
		mailcore.ComposeRequest{Account: acct, Kind: mailcore.DraftNew}, func(bool, error) {})
}

// ---- 描画 ----

// subscribedMark は購読しているメールボックスの行の左端に出す印。メールボックスの行は必ず
// 1 段（2 桁）以上字下げしてあるので、名前や開閉の印の位置を動かさずに置ける。
const subscribedMark = "✓"

// Draw は一覧を描く。ctx が取り消されたら true。
func (l *Leaf) Draw(ctx context.Context) bool {
	l.Drain()
	l.Resume() // ge は作業領域を戻すとき、選ばれていない Leaf の Resume を呼ばないので、最初の描画で始める
	l.tick()
	if ctx.Err() != nil {
		return true
	}
	p := l.Painter() // キー案内行の下
	if p.Area.Width <= 0 || p.Area.Height <= 0 {
		return false
	}
	l.DrawHints()
	p.Fill(ui.StyleNormal)
	h := l.listHeight()
	l.cur.Clamp(len(l.rows), h)
	l.followCursor()
	notice := l.noticeLines() // 設定の更新の案内を一覧の上に出す
	top := len(notice)
	for i, n := range notice {
		p.Line(i, 0, " "+n, ui.StyleWarn.Bold(true))
	}
	switch {
	case l.loadErr != nil:
		p.Line(top, 0, ui.ErrorText(i18n.T("key.op.load"), l.loadErr), ui.StyleError)
		p.Line(top+1, 0, i18n.T("key.retry"), ui.StyleDim)
	case len(l.rows) == 0 && l.loading:
		p.Line(top, 0, i18n.T("key.loading"), ui.StyleDim)
	case len(l.rows) == 0 && l.allHidden:
		p.Line(top, 0, i18n.T("dir.allhidden"), ui.StyleDim)
	case len(l.rows) == 0:
		p.Line(top, 0, i18n.T("dir.empty"), ui.StyleDim)
	}
	for row := 0; row < h && l.cur.Top+row < len(l.rows); row++ {
		i := row + top
		idx := l.cur.Top + row
		r := l.rows[idx]
		st := ui.StyleNormal
		if idx == l.cur.Sel {
			st = ui.StyleSelected
		}
		p.Line(i, 0, "", st)
		x := 0
		indent := strings.Repeat("  ", r.depth)
		mark := "  "
		if r.hasKids {
			if l.collapsed[r.key] {
				mark = "▸ "
			} else {
				mark = "▾ "
			}
		}
		x = p.Text(i, x, indent+mark, st)
		if r.box != nil && r.box.Subscribed {
			p.Text(i, 0, subscribedMark, st.Foreground(ui.StyleAccent.GetForeground()))
		}
		name := r.label
		nst := st
		badge := ""
		bst := st.Foreground(ui.StyleDim.GetForeground())
		if r.box == nil && r.depth == 0 {
			nst = st.Bold(true)
			if a := l.account(r.account); a != nil {
				badge, _, bst = accountState(*a, l.acctErr[r.account], Now(), st)
				if w := l.warnings(r.account); badge == "" && len(w) > 0 {
					badge, bst = i18n.Tn("dir.warnings", len(w)), st.Foreground(ui.StyleWarn.GetForeground())
				}
				if b, ok := l.unreadBadge(r); badge == "" && ok {
					badge, bst = b, st.Foreground(ui.StyleAccent.GetForeground()).Bold(true)
				}
				// 状態の文が長いときは名前を少し残して切る（理由はモード行に出す）
				if room := p.Area.Width - x - min(ui.Width(name), 8) - 3; ui.Width(badge) > room {
					badge = ui.Fit(badge, max(0, room))
				}
			}
		} else if r.box != nil {
			if !r.box.Selectable {
				nst = st.Foreground(ui.StyleDim.GetForeground())
			}
			var unread bool
			if badge, unread = l.unreadBadge(r); unread { // 未読の無い下書きの総数は目立たせない
				nst = nst.Bold(true)
				bst = st.Foreground(ui.StyleAccent.GetForeground()).Bold(true)
			}
			if !r.box.Subscribed && !alwaysShown(*r.box) && badge == "" && r.box.Status != nil {
				nst = nst.Foreground(ui.StyleDim.GetForeground()) // 購読していないものは薄く
			}
		} else {
			nst = st.Foreground(ui.StyleDim.GetForeground())
			if b, ok := l.unreadBadge(r); ok { // 閉じている中間の階層：下の合計
				badge, bst = b, st.Foreground(ui.StyleAccent.GetForeground()).Bold(true)
			}
		}
		bw := ui.Width(badge)
		avail := p.Area.Width - x - bw - 2 // 名前と状態の間に 1 桁あける
		p.Text(i, x, ui.Fit(name, max(0, avail)), nst)
		if badge != "" {
			p.Text(i, p.Area.Width-bw-1, badge, bst)
		}
	}
	// モード行
	ml := " " + i18n.T("dir.modeline")
	if r, ok := l.current(); ok {
		if a := l.account(r.account); a != nil {
			if _, d, _ := accountState(*a, l.acctErr[r.account], Now(), ui.StyleNormal); d != "" {
				ml += " " + i18n.T("dir.modeline.state", "account", a.DisplayName, "detail", d)
			} else if w := l.warnings(r.account); len(w) > 0 {
				ml += " " + i18n.T("dir.modeline.warnings", "account", a.DisplayName, "warnings", strings.Join(w, i18n.T("key.sep")))
			}
		}
	}
	if l.subOnly {
		ml += " " + i18n.T("dir.key.subonly")
	}
	if l.unread {
		ml += " " + i18n.T("dir.key.unreadonly")
	}
	// フィルター行があるときは、絞り込みの文字はそこに出してモード行には件数だけ
	cx, cy := -1, -1
	if l.hasFilterRow() {
		cy = p.Area.Height - 2
		cx = p.FilterRow(cy, l.filter, l.Filter.Editing, "f")
	}
	if l.filter != "" || (cy < 0 && l.Filter.Editing) {
		if cy < 0 { // 低い窓：モード行に出す。入力中はカーソルをその末尾に
			ml += ui.FilterPrompt() + l.filter
			if l.Filter.Editing {
				cx, cy = ui.Width(ml), p.Area.Height-1
			}
		}
		ml += fmt.Sprintf("  (%d/%d)", l.shown, l.total)
	}
	if l.loading {
		ml += " " + i18n.T("key.loading")
	}
	p.Line(p.Area.Height-1, 0, ml, ui.ModeLineStyle(l.IsActive))
	if l.IsActive {
		if cy >= 0 && l.Filter.Editing {
			// 入力中だけ、テキストカーソルを絞り込みの末尾に置く（端末は IME の変換中の文字をそこに出す）
			p.S.ShowCursor(p.Area.X+cx, p.Area.Y+cy)
		} else {
			p.S.ShowCursor(-1, -1)
		}
	}
	return false
}

// accountState はアカウントの状態：行の右に出す短い文（状態と次の再接続まで）、モード行に出す
// 理由、その色。
func accountState(a mailcore.Account, listErr error, now time.Time, st ui.Style) (badge, detail string, _ ui.Style) {
	switch a.State {
	case mailcore.AccountOnline:
		if listErr != nil {
			return i18n.T("dir.state.listfail"), ui.ShortReason(listErr), st.Foreground(ui.StyleError.GetForeground())
		}
		return "", "", st
	case mailcore.AccountConnecting:
		return i18n.T("dir.state.connecting"), "", st.Foreground(ui.StyleWarn.GetForeground())
	case mailcore.AccountError:
		return i18n.T("dir.state.autherr"), i18n.T("dir.state.autherr.detail", "reason", ui.ShortReason(a.LastError)), st.Foreground(ui.StyleError.GetForeground())
	}
	badge = i18n.T("dir.state.offline")
	if !a.RetryAt.IsZero() {
		if n := int((a.RetryAt.Sub(now) + time.Second - 1) / time.Second); n > 0 {
			badge += " " + i18n.T("dir.state.retryin", "sec", n)
		} else {
			badge += " " + i18n.T("dir.state.retrying")
		}
	}
	return badge, ui.ShortReason(a.LastError), st.Foreground(ui.StyleWarn.GetForeground())
}

// tick は、再接続を待っているアカウントがあれば 1 秒後に描き直させる（残り秒数を数え直す）。
func (l *Leaf) tick() {
	if l.ticking {
		return
	}
	waiting := false
	for _, a := range l.accounts {
		if a.State == mailcore.AccountOffline && !a.RetryAt.IsZero() {
			waiting = true
		}
	}
	if !waiting {
		return
	}
	l.ticking = true
	l.Go(func(ctx context.Context) func() {
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
		return func() { l.ticking = false }
	})
}

// ---- Workspace の保存と復元（識別子だけを保存する） ----

type workspaceData struct {
	Selected  mailcore.MailboxID `json:"selected,omitempty"`
	Collapsed []string           `json:"collapsed,omitempty"`
	SubOnly   bool               `json:"subscribedOnly,omitempty"`
	Unread    bool               `json:"unreadOnly,omitempty"`
}

// MarshalWorkspaceData は tree.WorkspaceLeafData を実装する。
func (l *Leaf) MarshalWorkspaceData() (json.RawMessage, error) {
	d := workspaceData{Selected: l.selected, SubOnly: l.subOnly, Unread: l.unread}
	if _, mb := l.Selected(); mb != nil {
		d.Selected = mb.ID
	}
	for k, v := range l.collapsed {
		if v {
			d.Collapsed = append(d.Collapsed, k)
		}
	}
	sort.Strings(d.Collapsed)
	return json.Marshal(d)
}

// UnmarshalWorkspaceData は tree.WorkspaceLeafData を実装する。
func (l *Leaf) UnmarshalWorkspaceData(b json.RawMessage) error {
	var d workspaceData
	if err := json.Unmarshal(b, &d); err != nil {
		return err
	}
	l.selected, l.subOnly, l.unread = d.Selected, d.SubOnly, d.Unread
	l.pendingSel = d.Selected
	for _, k := range d.Collapsed {
		l.collapsed[k] = true
	}
	return nil
}

var _ tree.WorkspaceLeafData = (*Leaf)(nil)

// noticeSplit は案内を 2 行に分ける位置：「（」か " (" の位置と、その括弧。無ければ -1。
func noticeSplit(n string) (int, string, string) {
	if i := strings.Index(n, "（"); i > 0 {
		return i, "（", "）"
	}
	if i := strings.Index(n, " ("); i > 0 {
		return i, " (", ")"
	}
	return -1, "", ""
}
