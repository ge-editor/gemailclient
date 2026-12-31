// Package maillistleaf はメール一覧の Leaf（仕様書 6.2）。
//
// mailcore.ShowMailboxRequest（"select-mailbox"）と ShowSearchRequest（"show-search"）を受け、
// 選んだメールの MessageID だけを mailpreviewleaf に送る（"show-message"）。
// 一覧はページ単位（Offset/Limit）で読み、スクロールに合わせて続きを読む。
// 変更通知（EventMessagesAdded など）と KindStale では取り直す。
package maillistleaf

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ge-editor/gecore/excommand"
	"github.com/ge-editor/gecore/tree"
	"github.com/ge-editor/keychord"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/contactui"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/internal/undoui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/undo"
)

// Name は登録名の既定値。
const Name = "maillistleaf"

// PageSize は 1 回に読む件数。
var PageSize = 100

// KeyBinder はキー割り当てを決める関数。
type KeyBinder func(km *keychord.RootNode, l *Leaf)

// NewLeafType は LeafType を作る。bind が nil なら DefaultKeys。
func NewLeafType(bind KeyBinder) tree.LeafType {
	if bind == nil {
		bind = DefaultKeys
	}
	return ui.NewLeafType(Name, "github.com/ge-editor/gemailclient/leaf/maillistleaf",
		func(t *ui.LeafType) tree.Leaf { return New(t, bind) }, handle)
}

func handle(tl tree.Leaf, behavior string, data any) (bool, bool) {
	l, ok := tl.(*Leaf)
	if !ok {
		return false, false
	}
	switch req := data.(type) {
	case mailcore.ShowMailboxRequest:
		if req.Mailbox != l.mailbox || l.search != "" || l.loadErr != nil { // 出しているものは読み直さない
			l.ShowMailbox(req.Mailbox)
		}
		return true, !req.Follow
	case mailcore.ShowSearchRequest:
		l.ShowSearch(req.Search, req.Title)
		return true, false
	}
	ui.Echo(i18n.T("list.unknown.request", "behavior", string(behavior)))
	return false, false
}

var sortNames = []struct {
	key  mailcore.SortKey
	name string
}{
	{mailcore.SortArrival, "list.sort.arrival"},
	{mailcore.SortDate, "list.sort.date"},
	{mailcore.SortFrom, "list.sort.from"},
	{mailcore.SortSubject, "list.sort.subject"},
	{mailcore.SortSize, "list.sort.size"},
}

// Leaf はメール一覧の Leaf。
type Leaf struct {
	ui.Base

	mailbox  mailcore.MailboxID
	search   mailcore.SearchID
	title    string
	sortKey  mailcore.SortKey
	desc     bool
	unread   bool // 未読だけ（メールボックスの一覧のとき。サーバーで絞る）
	items    []mailcore.Summary
	total    int
	use      mailcore.SpecialUse // 表示しているメールボックスの用途（読み込んでから分かる。検索結果では使わない）
	info     boxInfo             // 名前の列の通信相手を決めるもの
	cur      ui.Cursor
	filter   string
	marked   map[mailcore.MessageID]bool
	defs     []ui.KeyDef        // キーの表（DefaultKeys が作る）
	selected mailcore.MessageID // 復元・取り直しで選び直す ID
	follow   ui.Follower        // カーソルの当たったメールを本文の窓に出す
	loads    ui.Latest          // 一覧の読み込み（1 つずつ）

	gen         int // 表示の世代（メールボックスを変えると増える。古い結果を捨てる）
	loading     bool
	loadingMore bool
	reloadAgn   bool
	loadErr     error
	subStop     func()
	started     bool
}

// New は Leaf を作る。
func New(t tree.LeafType, bind KeyBinder) *Leaf {
	l := &Leaf{desc: true, marked: map[mailcore.MessageID]bool{}}
	l.Type = t
	l.Keys = keychord.NewRootNode()
	l.Filter = &ui.FilterInput{Insert: l.typed, Backspace: l.BackspaceFilter, Clear: l.ClearFilter}
	bind(l.Keys, l)
	l.Hints, l.HintMinHeight = l.hints, minHeightForFilterRow+1
	l.Run.OnEnv(l.onEnv)
	return l
}

// onEnv は設定の読み直しを受ける。Core を作り直したら、前の購読と検索結果は使えないので、
// 購読し直して一覧を読み直す（検索結果を出していたら元のメールボックスに戻す）。
func (l *Leaf) onEnv(ev mailenv.EnvEvent) {
	if !ev.Reloaded || !ev.CoreChanged {
		return
	}
	if l.subStop != nil {
		l.subStop()
		l.subStop = nil
	}
	if l.search != "" {
		l.search, l.title = "", ""
		l.reset()
	}
	l.Reload()
}

// DefaultKeys は既定のキー割り当て。
func DefaultKeys(km *keychord.RootNode, l *Leaf) {
	l.defs = l.keyDefs()
	l.OnText = ui.LetterFunc(ui.BindDefs(km, l.defs))
}

// BoundKeys はこの窓が割り当てるキー（ge のキーとの衝突の確認用）。
func BoundKeys() []string { return ui.BoundKeys((&Leaf{}).keyDefs()) }

// keyDefs は一覧の窓のキーの表（割り当て・キー案内行・全キーの一覧のもと）。案内行には Hint の
// ものを表の順に、入るだけ出す。利用者が決めた表（docs/leaf.md）のとおりで、表に無いキーは割り当てない。
func (l *Leaf) keyDefs() []ui.KeyDef {
	return []ui.KeyDef{
		{Group: "list.group.ops", Keys: []string{"Enter"}, Label: "list.key.open", Hint: true, Fn: l.Open},
		{Keys: []string{"Space", "Ctrl+@"}, Label: "list.key.mark", Hint: true, Fn: l.ToggleMark},
		{Keys: []string{"m"}, Label: "list.key.move", Hint: true, Fn: func() { l.Transfer(false) }},
		{Keys: []string{"d"}, Label: "key.delete", Hint: true, Fn: l.Delete},
		{Keys: []string{"f"}, Label: "key.filter", Hint: true, Fn: l.Filter.Start},
		{Keys: []string{"s", "Ctrl+S"}, Label: "list.key.search", Hint: true, Fn: func() { l.Search(false) }},
		// ESC r などは、Alt を ESC として送る端末（tmux など）で届く形
		{Gap: true, Keys: []string{"Alt+r", "Esc r"}, Label: "key.reply", Hint: true, Fn: func() { l.Compose(mailcore.DraftReply) }},
		{Keys: []string{"Alt+a", "Esc a"}, Label: "key.replyall", Hint: true, Fn: func() { l.Compose(mailcore.DraftReplyAll) }},
		{Keys: []string{"Alt+f", "Esc f"}, Label: "key.forward", Hint: true, Fn: func() { l.Compose(mailcore.DraftForward) }},
		{Keys: []string{"Alt+n", "Esc n"}, Label: "key.new", Hint: true, Fn: func() { l.Compose(mailcore.DraftNew) }},
		{Gap: true, Keys: []string{"u"}, Label: "key.seen", Hint: true, Fn: l.ToggleSeen},
		{Keys: []string{"!"}, Label: "key.flag", Hint: true, Fn: l.ToggleFlagged},
		{Keys: []string{"c"}, Label: "list.key.copy", Fn: func() { l.Transfer(true) }},
		{Keys: []string{"o"}, Label: "list.key.sort", Hint: true, Fn: l.CycleSort},
		{Keys: []string{"O"}, Label: "list.key.order", Fn: l.ToggleOrder},
		{Keys: []string{"U"}, Label: "list.key.unread", Fn: l.ToggleUnread},
		{Keys: []string{"R"}, Label: "list.key.rules", Fn: l.ApplyRules},
		{Keys: []string{"J"}, Label: "list.key.junk", Fn: l.ToggleJunk},
		{Keys: []string{"z", "Ctrl+_"}, Label: "key.undomove", Fn: l.Undo},
		{Keys: []string{"S"}, Label: "list.key.searchall", Fn: func() { l.Search(true) }},
		{Keys: []string{"b"}, Label: "list.key.back", Fn: l.Back}, // 検索結果のときだけ案内の先頭に出す
		{Keys: []string{"Alt+e"}, Label: "list.key.expunge", Fn: l.Expunge},
		{Keys: []string{"Ctrl+C Ctrl+B"}, Label: "preview.key.contact", Fn: l.AddContact},
		{Keys: []string{"Ctrl+L"}, Label: "key.refresh", Fn: l.Reload},
		{Group: "key.group.cursor", Keys: []string{"Down", "Ctrl+N", "j"}, Label: "key.down", Fn: func() { l.Move(1) }},
		{Keys: []string{"Up", "Ctrl+P", "k"}, Label: "key.up", Fn: func() { l.Move(-1) }},
		{Keys: []string{"PgDn", "Ctrl+V"}, Label: "key.pagedown", Fn: func() { l.Page(1) }},
		{Keys: []string{"PgUp", "Alt+v"}, Label: "key.pageup", Fn: func() { l.Page(-1) }},
		{Keys: []string{"Home", "Esc <"}, Label: "key.top", Fn: func() { l.Move(-1 << 30) }},
		{Keys: []string{"End", "Esc >"}, Label: "key.bottom", Fn: func() { l.Move(1 << 30) }},
		{Group: "key.group.filtering", Keys: []string{"Enter", "Ctrl+G"}, Label: "list.key.filter.exit"},
		{Keys: []string{"Backspace", "Ctrl+H"}, Label: "key.filter.bs"},
		{Keys: []string{"Ctrl+U"}, Label: "key.filter.clear"},
		{Group: "key.group.other", Keys: []string{"?"}, Label: "key.allkeys", Hint: true, Fn: l.ShowKeys},
	}
}

// hints はキー案内行の項目（状況で変える）。
func (l *Leaf) hints() []ui.Hint {
	if l.Filter.Editing {
		return ui.FilterHints()
	}
	hs := ui.Hints(l.defs)
	if n := len(l.marked); n > 0 {
		for i := range hs {
			switch hs[i].Key {
			case "m", "d", "u", "!":
				hs[i].Label += i18n.Tn("list.hint.count", n)
			}
		}
	}
	if l.search != "" {
		hs = append([]ui.Hint{{Key: "b", Label: i18n.T("list.key.back")}}, hs...)
	}
	return hs
}

// ShowKeys は全キーの一覧を読み取り専用の窓に出す。
func (l *Leaf) ShowKeys() {
	ui.ShowKeys(i18n.T("list.window"), l.defs)
}

// ---- tree.Leaf ----

func (l *Leaf) Resume() {
	if !l.started {
		l.started = true
		if l.mailbox != "" {
			l.Reload()
		}
	}
}

func (l *Leaf) WillClose() {
	if l.subStop != nil {
		l.subStop()
	}
	l.closeSearch()
	l.Base.WillClose()
}

func (l *Leaf) Commands() []excommand.ExCommand {
	cmd := func(n, d string, f func()) ui.Command {
		return ui.Command{N: n, D: d, Run: func([]string) error { f(); return nil }}
	}
	return ui.Commands(
		cmd("mail-list-refresh", "list.cmd.refresh", l.Reload),
		cmd("mail-delete", "list.cmd.delete", l.Delete),
		cmd("mail-toggle-seen", "list.cmd.seen", l.ToggleSeen),
		cmd("mail-toggle-flagged", "list.cmd.flag", l.ToggleFlagged),
		cmd("mail-toggle-mark", "list.cmd.mark", l.ToggleMark),
		cmd("mail-move", "list.cmd.move", func() { l.Transfer(false) }),
		cmd("mail-undo", "cmd.undomove", l.Undo),
		cmd("mail-copy", "list.cmd.copy", func() { l.Transfer(true) }),
		cmd("mail-sort", "list.cmd.sort", l.CycleSort),
		cmd("mail-sort-reverse", "list.cmd.order", l.ToggleOrder),
		cmd("mail-search", "list.cmd.search", func() { l.Search(false) }),
		cmd("mail-search-account", "list.cmd.searchall", func() { l.Search(true) }),
		cmd("mail-list-back", "list.cmd.back", l.Back),
		cmd("mail-compose", "cmd.compose", func() { l.Compose(mailcore.DraftNew) }),
		cmd("mail-reply", "cmd.reply", func() { l.Compose(mailcore.DraftReply) }),
		cmd("mail-reply-all", "cmd.replyall", func() { l.Compose(mailcore.DraftReplyAll) }),
		cmd("mail-forward", "cmd.forward", func() { l.Compose(mailcore.DraftForward) }),
		cmd("mail-contact-add", "preview.cmd.contact", l.AddContact),
		cmd("mail-expunge", "list.cmd.expunge", l.Expunge),
		cmd("mail-apply-rules", "list.cmd.rules", l.ApplyRules),
		cmd("mail-dedupe", "list.cmd.dedupe", l.Dedupe),
		cmd("mail-dedupe-account", "list.cmd.dedupe.account", l.DedupeAccount),
		cmd("mail-mark-copies", "list.cmd.copies", l.MarkCopies),
		cmd("mail-toggle-junk", "list.cmd.junk.toggle", l.ToggleJunk),
		cmd("mail-junk", "list.cmd.junk", func() { l.MarkJunk(true) }),
		cmd("mail-not-junk", "list.cmd.notjunk", func() { l.MarkJunk(false) }),
		cmd("mail-spam-train", "list.cmd.spam.train", l.TrainSpam),
		cmd("mail-spam-why", "list.cmd.spam.why", l.WhySpam),
	)
}

// ---- 表示するものを決める ----

// ShowMailbox はメールボックスの一覧を表示する。
func (l *Leaf) ShowMailbox(id mailcore.MailboxID) {
	if id == "" {
		return
	}
	if id == l.mailbox && l.search == "" {
		l.Reload()
		return
	}
	l.closeSearch()
	l.mailbox, l.title = id, ""
	l.reset()
	l.started = true
	l.subscribe()
	l.Reload()
}

// ShowSearch は検索結果を表示する（元のメールボックスは Back で戻れるよう覚えておく）。
func (l *Leaf) ShowSearch(id mailcore.SearchID, title string) {
	l.closeSearch()
	l.search, l.title = id, title
	l.reset()
	l.started = true
	l.subscribe()
	l.Reload()
}

func (l *Leaf) reset() {
	l.gen++
	l.follow.Cancel()
	l.items, l.total, l.cur, l.filter, l.loadErr = nil, 0, ui.Cursor{}, "", nil
	l.loading, l.loadingMore, l.reloadAgn = false, false, false
	l.marked = map[mailcore.MessageID]bool{}
	l.selected = ""
	l.use, l.info = mailcore.UseNone, boxInfo{}
}

func (l *Leaf) closeSearch() {
	if l.search == "" {
		return
	}
	id := l.search
	l.search = ""
	if env := mailenv.Current(); env != nil {
		env.Core.CloseSearch(id)
	}
}

// Back は検索結果から元のメールボックスに戻る。
func (l *Leaf) Back() {
	if l.search == "" {
		return
	}
	l.closeSearch()
	l.title = ""
	l.reset()
	l.subscribe()
	l.Reload()
}

func (l *Leaf) subscribe() {
	if l.subStop != nil {
		l.subStop()
		l.subStop = nil
	}
	f := mailcore.EventFilter{}
	if l.search == "" && l.mailbox != "" {
		f.Mailboxes = []mailcore.MailboxID{l.mailbox}
	}
	env := mailenv.Current()
	if env == nil {
		// まだ作られていない: Reload が作ったあとで購読する
		return
	}
	gen := l.gen
	l.subStop = l.Subscribe(env.Core, f, func(ev mailcore.Event) {
		if gen == l.gen {
			l.onEvent(ev)
		}
	})
}

// ---- 読み込み ----

func (l *Leaf) query(offset, limit int) mailcore.ListQuery {
	q := mailcore.ListQuery{Sort: l.sortKey, Descending: l.desc, Offset: offset, Limit: limit}
	if l.unread {
		seen := false
		q.Filter = &mailcore.Criteria{Seen: &seen}
	}
	if l.search == "" {
		q = forUse(q, l.use)
	}
	return q
}

// Reload は一覧を取り直す（読んである件数分。選んでいるメールは ID で選び直す）。
func (l *Leaf) Reload() {
	if l.mailbox == "" && l.search == "" {
		return
	}
	if l.loading {
		l.reloadAgn = true
		return
	}
	if l.subStop == nil {
		if mailenv.Current() == nil {
			// mailcore の実体を作り終えてから購読し、読み込む（読み込み中の変化を取りこぼさない）
			l.loading = true
			gen := l.gen
			l.Go(func(ctx context.Context) func() {
				_, err := mailenv.Wait(ctx)
				return func() {
					if gen != l.gen {
						return
					}
					l.loading = false
					l.loadErr = err
					if err == nil {
						l.Reload()
					}
				}
			})
			return
		}
		l.subscribe()
	}
	if r, ok := l.current(); ok {
		l.selected = r.ID
	}
	l.loading = true
	gen := l.gen
	box, search := l.mailbox, l.search
	q := l.query(0, max(PageSize, len(l.items)))
	l.loads.Go(&l.Run, func(ctx context.Context, stale func() bool) func() {
		var page mailcore.MessagePage
		var title string
		var use mailcore.SpecialUse
		var info boxInfo
		env, err := mailenv.Wait(ctx)
		if err == nil {
			if search != "" {
				page, err = env.Core.SearchResults(ctx, search, q)
			} else {
				// 用途によって並べ方と絞り方が変わるので、先に調べる（失敗したら List の誤りを出す）
				if mb, e := env.Core.Mailbox(ctx, box); e == nil {
					title = mailenv.AccountName(ctx, env.Core, mb.Account) + ": " + ui.MailboxPath(mb)
					use = mb.Use
				}
				page, err = env.Core.List(ctx, box, forUse(q, use))
			}
			if err == nil && !stale() {
				info = loadBoxInfo(ctx, env.Core, page.Items)
			}
		}
		return func() {
			if gen != l.gen {
				return
			}
			if search == "" && errors.Is(err, mailcore.ErrNoAccount) {
				l.forgetMailbox()
				return
			}
			l.loading = false
			l.loadErr = err
			if err == nil {
				l.items, l.total = page.Items, page.Total
				l.use, l.info = use, info
				if title != "" && l.search == "" {
					l.title = title
				}
				l.reselect()
			} else if mailcore.KindOf(err) == mailcore.KindNotFound && search == "" {
				l.items, l.total = nil, 0
			}
			if l.reloadAgn {
				l.reloadAgn = false
				l.Reload()
			}
		}
	})
}

// forgetMailbox は表示するメールボックスを無しに戻す（「メールボックスを選んでください」を出す）。
// 前回の画面の記録や設定の読み直しで、今の設定に無いアカウントのメールボックスを指していたときに使う。
func (l *Leaf) forgetMailbox() {
	l.mailbox, l.title = "", ""
	l.reset()
	l.subscribe()
}

// reselect は selected の ID の行を選ぶ。
func (l *Leaf) reselect() {
	if l.selected != "" {
		for i, it := range l.visible() {
			if it.ID == l.selected {
				l.cur.Sel = i
				break
			}
		}
	}
	for id := range l.marked {
		found := false
		for _, it := range l.items {
			if it.ID == id {
				found = true
			}
		}
		if !found {
			delete(l.marked, id)
		}
	}
	l.cur.Clamp(len(l.visible()), l.listHeight())
}

// loadMore は続きのページを読む。
func (l *Leaf) loadMore() {
	if l.loading || l.loadingMore || len(l.items) >= l.total || l.filter != "" {
		return
	}
	l.loadingMore = true
	gen := l.gen
	box, search := l.mailbox, l.search
	q := l.query(len(l.items), PageSize)
	l.Go(func(ctx context.Context) func() {
		var page mailcore.MessagePage
		var info boxInfo
		env, err := mailenv.Wait(ctx)
		if err == nil {
			if search != "" {
				page, err = env.Core.SearchResults(ctx, search, q)
			} else {
				page, err = env.Core.List(ctx, box, q)
			}
			if err == nil {
				info = loadBoxInfo(ctx, env.Core, page.Items)
			}
		}
		return func() {
			if gen != l.gen {
				return
			}
			l.loadingMore = false
			if err != nil {
				l.handleErr(i18n.T("list.op.load"), err)
				return
			}
			if q.Offset != len(l.items) {
				return // 途中で取り直した
			}
			l.items = append(l.items, page.Items...)
			l.info.add(info)
			l.total = page.Total
		}
	})
}

func (l *Leaf) onEvent(ev mailcore.Event) {
	switch ev.Kind {
	case mailcore.EventFlagsChanged:
		l.refreshRows(ev.Messages)
	case mailcore.EventMailboxStatus, mailcore.EventAccountState, mailcore.EventMailboxesChanged:
		// 一覧そのものは変わらない
	case mailcore.EventMailboxRenamed:
		if l.search == "" {
			l.Reload() // 見出しを取り直す
		}
	default: // 追加・削除・無効化・取りこぼし
		l.Reload()
	}
}

// refreshRows はフラグの変わった行だけ取り直す。
func (l *Leaf) refreshRows(ids []mailcore.MessageID) {
	var mine []mailcore.MessageID
	for _, id := range ids {
		for _, it := range l.items {
			if it.ID == id {
				mine = append(mine, id)
			}
		}
	}
	if len(mine) == 0 {
		if len(ids) == 0 {
			l.Reload()
		}
		return
	}
	gen := l.gen
	l.Go(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		var sums []mailcore.Summary
		if err == nil {
			sums, err = env.Core.Summaries(ctx, mine)
		}
		return func() {
			if gen != l.gen || err != nil {
				return
			}
			for _, s := range sums {
				for i := range l.items {
					if l.items[i].ID == s.ID {
						l.items[i] = s
					}
				}
			}
		}
	})
}

// handleErr はエラーを表示し、ID が古ければ取り直す。
func (l *Leaf) handleErr(op string, err error) {
	ui.ShowError(op, err)
	var me *mailcore.Error
	if mailcore.KindOf(err) == mailcore.KindStale || (errors.As(err, &me) && me.Partial != nil) {
		l.Reload()
	}
}

// ---- 選択と絞り込み ----

// visible は絞り込みに合う行。
func (l *Leaf) visible() []mailcore.Summary {
	if l.filter == "" {
		return l.items
	}
	f := strings.ToLower(l.filter)
	var out []mailcore.Summary
	for _, it := range l.items {
		if strings.Contains(strings.ToLower(it.Envelope.Subject), f) || strings.Contains(strings.ToLower(l.info.partyText(it)), f) {
			out = append(out, it)
		}
	}
	return out
}

// listHeight は一覧の行数：窓の高さから見出し・モード行と、あればフィルター行を引いたもの。
// ページ送り（Page）と続きの読み込みもこの行数で決める。
func (l *Leaf) listHeight() int {
	h := l.Body().Height - 2
	if l.hasFilterRow() {
		h--
	}
	return max(1, h)
}

// minHeightForFilterRow はフィルター行を出す最小の高さ（見出し・一覧 1 行・フィルター行・モード行）。
const minHeightForFilterRow = 4

// hasFilterRow は、モード行の上にフィルター行（絞り込みの入力欄）を出すなら true。
// 低い窓では出さず、これまでどおりモード行に絞り込みを出す。
func (l *Leaf) hasFilterRow() bool { return l.Body().Height >= minHeightForFilterRow }

func (l *Leaf) current() (mailcore.Summary, bool) {
	v := l.visible()
	if l.cur.Sel < 0 || l.cur.Sel >= len(v) {
		return mailcore.Summary{}, false
	}
	return v[l.cur.Sel], true
}

// Current は選んでいるメールの ID（無ければ空）。
func (l *Leaf) Current() mailcore.MessageID {
	s, _ := l.current()
	return s.ID
}

// Move は選択を動かす。終わりに近づいたら続きを読む。
func (l *Leaf) Move(d int) {
	n := len(l.visible())
	l.cur.Move(d, n, l.listHeight())
	if l.cur.Sel >= n-l.listHeight() {
		l.loadMore()
	}
}

// Page はページ単位で動かす。
func (l *Leaf) Page(d int) {
	n := len(l.visible())
	l.cur.Page(d, n, l.listHeight())
	if l.cur.Sel >= n-l.listHeight() {
		l.loadMore()
	}
}

func (l *Leaf) typed(s string) {
	l.filter += s
	l.cur = ui.Cursor{}
}

// BackspaceFilter は絞り込みの最後の 1 文字を消す。
func (l *Leaf) BackspaceFilter() {
	if l.filter == "" {
		return
	}
	r := []rune(l.filter)
	l.filter = string(r[:len(r)-1])
	l.cur.Clamp(len(l.visible()), l.listHeight())
}

// ClearFilter は絞り込みをやめる。
func (l *Leaf) ClearFilter() {
	l.filter = ""
	l.cur.Clamp(len(l.visible()), l.listHeight())
}

// ToggleMark は選んでいるメールに印を付ける・外し、次の行に進む。
func (l *Leaf) ToggleMark() {
	s, ok := l.current()
	if !ok {
		return
	}
	if l.marked[s.ID] {
		delete(l.marked, s.ID)
	} else {
		l.marked[s.ID] = true
	}
	l.Move(1)
}

// targets は操作の対象（印があれば印を付けたもの、無ければ選んでいるもの）。
func (l *Leaf) targets() []mailcore.Summary {
	var out []mailcore.Summary
	if len(l.marked) > 0 {
		for _, it := range l.items {
			if l.marked[it.ID] {
				out = append(out, it)
			}
		}
		return out
	}
	if s, ok := l.current(); ok {
		out = append(out, s)
	}
	return out
}

func ids(l []mailcore.Summary) []mailcore.MessageID {
	out := make([]mailcore.MessageID, len(l))
	for i, s := range l {
		out[i] = s.ID
	}
	return out
}

// ---- 操作 ----

// followCursor はカーソルの当たったメールを mailpreviewleaf に表示させる（描くたびに呼ぶ。頼むのは
// カーソルが止まってから）。この窓にいるときだけ。既読にはせず、下書きも本文として見せるだけ。
func (l *Leaf) followCursor() {
	if !l.IsActive {
		return
	}
	id := l.Current()
	l.follow.Update(&l.Run, string(id), func() { l.show(id, true) })
}

// show は mailpreviewleaf に表示させる。follow でなければ本文の窓に移る（既読になる）。
func (l *Leaf) show(id mailcore.MessageID, follow bool) {
	ui.Dispatch("mailpreviewleaf", "show-message", tree.ActiveOrFirstLeaf, mailcore.ShowMessageRequest{Message: id, Follow: follow}, func(bool, error) {})
}

// Open は選んだメールを mailpreviewleaf に表示させてその窓に移る（下書きなら mailcomposeleaf で
// 開く）。渡すのは MessageID だけ。
func (l *Leaf) Open() {
	s, ok := l.current()
	if !ok {
		return
	}
	l.selected = s.ID
	l.follow.Sent(string(s.ID))
	if s.Has(mailcore.FlagDraft) {
		ui.Dispatch("mailcomposeleaf", "compose", tree.ActiveOrFirstLeaf, mailcore.ComposeRequest{Kind: mailcore.DraftNew, Draft: s.ID}, func(bool, error) {})
		return
	}
	l.show(s.ID, false)
}

// change は Core を変える操作を別のゴルーチンで行う。画面は変更通知で直る。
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
				l.handleErr(op, err)
				return
			}
			if okMsg != "" {
				ui.Echo(okMsg)
			}
		}
	})
}

// Undo は最後にメールを動かした操作（移動・削除・迷惑メールの指定と解除・振り分けの実行）を元に戻す。
func (l *Leaf) Undo() { undoui.Undo(l.Go) }

// Delete は削除する（アカウントの設定に従う。既定はゴミ箱へ移動）。複数なら確かめる。
func (l *Leaf) Delete() {
	t := l.targets()
	if len(t) == 0 {
		return
	}
	do := func() {
		list := ids(t)
		l.marked = map[mailcore.MessageID]bool{}
		l.changeMoving(i18n.T("op.delete"), func(ctx context.Context, c mailcore.Core) error {
			_, err := c.Delete(ctx, list)
			return err
		},
			i18n.Tn("list.deleted", len(list)))
	}
	if len(t) == 1 {
		do()
		return
	}
	ui.Prompt.Confirm(i18n.Tn("list.delete.confirm", len(t)), do)
}

func (l *Leaf) toggle(f mailcore.Flag, onMsg, offMsg string) {
	t := l.targets()
	if len(t) == 0 {
		return
	}
	// 1 通目に付いていれば外す、無ければ付ける
	ch := mailcore.FlagChange{Add: []mailcore.Flag{f}}
	msg := onMsg
	if t[0].Has(f) {
		ch = mailcore.FlagChange{Remove: []mailcore.Flag{f}}
		msg = offMsg
	}
	list := ids(t)
	l.change(i18n.T("list.op.flags"), func(ctx context.Context, c mailcore.Core) error { return c.SetFlags(ctx, list, ch) },
		i18n.Tn(msg, len(list)))
}

// ToggleSeen は既読・未読を切り替える。
func (l *Leaf) ToggleSeen() {
	l.toggle(mailcore.FlagSeen, "list.seen.on", "list.seen.off")
}

// ToggleFlagged はフラグを切り替える。
func (l *Leaf) ToggleFlagged() {
	l.toggle(mailcore.FlagFlagged, "list.flag.on", "list.flag.off")
}

// CycleSort は並べ方を順に変える。
func (l *Leaf) CycleSort() {
	for i, s := range sortNames {
		if s.key == l.sortKey {
			l.sortKey = sortNames[(i+1)%len(sortNames)].key
			break
		}
	}
	ui.Echo(i18n.T("list.sort.echo", "sort", l.sortName()))
	l.items = nil
	l.Reload()
}

// ToggleOrder は並び順を逆にする。
func (l *Leaf) ToggleOrder() {
	l.desc = !l.desc
	ui.Echo(i18n.T("list.sort.echo", "sort", l.sortName()))
	l.items = nil
	l.Reload()
}

// ToggleUnread は「未読だけ」を切り替えて一覧を取り直す（メールボックスの一覧のとき。検索結果では使わない）。
// 読んだメールは、取り直すまで一覧に残る。下書きは既読として保存されるので絞らず、切り替えもしない。
func (l *Leaf) ToggleUnread() {
	if l.search != "" {
		ui.Echo(i18n.T("list.unread.search"))
		return
	}
	if l.use == mailcore.UseDrafts {
		ui.Echo(i18n.T("list.unread.drafts"))
		return
	}
	l.unread = !l.unread
	if l.unread {
		ui.Echo(i18n.T("list.unread.on"))
	} else {
		ui.Echo(i18n.T("list.unread.off"))
	}
	l.items = nil
	l.Reload()
}

func (l *Leaf) sortName() string {
	n := ""
	for _, s := range sortNames {
		if s.key == l.sortKey {
			n = i18n.T(s.name)
		}
	}
	if l.sortKey == mailcore.SortFrom && l.search == "" && byRecipient(l.use) {
		n = i18n.T("list.sort.to")
	}
	if l.desc {
		return i18n.T("list.sort.desc", "sort", n)
	}
	return n
}

// Search は検索する。all ならアカウントのすべてのメールボックス。
func (l *Leaf) Search(all bool) {
	box := l.mailbox
	if box == "" {
		ui.Echo(i18n.T("list.choose.mailbox.first"))
		return
	}
	where := i18n.T("list.where.box")
	if all {
		where = i18n.T("list.where.account")
	}
	prompt := i18n.T("list.search.prompt", "where", where)
	if l.search != "" {
		prompt = i18n.T("list.search.prompt.again", "where", where)
	}
	ui.Prompt.Ask(prompt, "", func(text string) {
		if text == "" {
			l.Back() // 検索結果を出しているなら解除する
			return
		}
		l.Go(func(ctx context.Context) func() {
			env, err := mailenv.Wait(ctx)
			var id mailcore.SearchID
			if err == nil {
				var mb mailcore.Mailbox
				mb, err = env.Core.Mailbox(ctx, box)
				if err == nil {
					scope := mailcore.SearchScope{Account: mb.Account}
					if !all {
						scope.Mailboxes = []mailcore.MailboxID{box}
					}
					id, err = env.Core.Search(ctx, scope, mailcore.Criteria{Text: text})
				}
			}
			return func() {
				if err != nil {
					ui.ShowError(i18n.T("list.op.search"), err)
					return
				}
				l.ShowSearch(id, i18n.T("list.search.title", "text", text))
				ui.Echo(i18n.T("list.search.shown"))
			}
		})
	})
}

// Compose は新規・返信・転送のメールを作らせる（mailcomposeleaf に識別子だけを送る）。
func (l *Leaf) Compose(kind mailcore.DraftKind) {
	req := mailcore.ComposeRequest{Kind: kind}
	if kind != mailcore.DraftNew {
		s, ok := l.current()
		if !ok {
			ui.Echo(i18n.T("list.choose.message"))
			return
		}
		req.Source = s.ID
	} else if l.mailbox != "" {
		// アカウントは ID の中身から取らず、mailcomposeleaf が Core に聞く
		req.Source = ""
	}
	l.composeAccount(req)
}

func (l *Leaf) composeAccount(req mailcore.ComposeRequest) {
	if req.Kind != mailcore.DraftNew || l.mailbox == "" {
		ui.Dispatch("mailcomposeleaf", "compose", tree.ActiveOrFirstLeaf, req, func(bool, error) {})
		return
	}
	box := l.mailbox
	l.Go(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		if err == nil {
			var mb mailcore.Mailbox
			if mb, err = env.Core.Mailbox(ctx, box); err == nil {
				req.Account = mb.Account
			}
		}
		return func() {
			ui.Dispatch("mailcomposeleaf", "compose", tree.ActiveOrFirstLeaf, req, func(bool, error) {})
		}
	})
}

// Expunge は \Deleted の付いたメールを消去する（確かめる）。
func (l *Leaf) Expunge() {
	if l.mailbox == "" || l.search != "" {
		return
	}
	box := l.mailbox
	ui.Prompt.Confirm(i18n.T("list.expunge.confirm"), func() {
		l.change(i18n.T("list.op.expunge"), func(ctx context.Context, c mailcore.Core) error { return c.Expunge(ctx, box, nil) }, i18n.T("list.expunged"))
	})
}

// ---- 描画 ----

// fromText は From の先頭の名前（無ければアドレス）。
func fromText(s mailcore.Summary) string {
	if len(s.Envelope.From) == 0 {
		return ""
	}
	a := s.Envelope.From[0]
	if a.Name != "" {
		return a.Name
	}
	return a.Address
}

func dateText(t time.Time, now time.Time) string {
	return i18n.ShortDate(t, now)
}

// Now は日付の表示に使う現在時刻（テストで固定する）。
var Now = time.Now

// Draw は一覧を描く。
func (l *Leaf) Draw(ctx context.Context) bool {
	l.Drain()
	l.Resume() // ge は作業領域を戻すとき、選ばれていない Leaf の Resume を呼ばないので、最初の描画で始める
	if ctx.Err() != nil {
		return true
	}
	p := l.Painter() // キー案内行の下
	if p.Area.Width <= 0 || p.Area.Height <= 0 {
		return false
	}
	l.DrawHints()
	p.Fill(ui.StyleNormal)
	v := l.visible()
	h := l.listHeight()
	l.cur.Clamp(len(v), h)
	l.followCursor()

	// 見出し
	head := l.title
	if head == "" && l.mailbox == "" && l.search == "" {
		head = i18n.T("list.choose.mailbox")
	}
	p.Line(0, 0, " "+head, ui.StyleHeader.Bold(true))

	switch {
	case l.loadErr != nil:
		p.Line(1, 0, ui.ErrorText(i18n.T("list.op.list"), l.loadErr), ui.StyleError)
		p.Line(2, 0, i18n.T("key.retry"), ui.StyleDim)
	case len(v) == 0 && l.loading:
		p.Line(1, 0, i18n.T("key.loading"), ui.StyleDim)
	case len(v) == 0 && (l.mailbox != "" || l.search != ""):
		p.Line(1, 0, i18n.T("list.empty"), ui.StyleDim)
	}

	w := p.Area.Width
	dateW := i18n.ShortDateWidth()
	sizeW := 6
	fromW := min(20, max(8, w/4))
	now := Now()
	for i := 0; i < h && l.cur.Top+i < len(v); i++ {
		idx := l.cur.Top + i
		s := v[idx]
		st := ui.StyleNormal
		if idx == l.cur.Sel {
			st = ui.StyleSelected
		}
		y := i + 1
		p.Line(y, 0, "", st)
		unread := !s.Has(mailcore.FlagSeen)
		mark := " "
		if l.marked[s.ID] {
			mark = "*"
		}
		flags := []rune("     ")
		if unread {
			flags[0] = 'N'
		} else if s.Has(mailcore.FlagAnswered) {
			flags[0] = 'r'
		}
		if s.Has(mailcore.FlagFlagged) {
			flags[1] = '!'
		}
		if s.HasAttachments {
			flags[2] = '@'
		}
		if s.HasHTML {
			flags[3] = 'H' // HTML だけ
			if s.HasText {
				flags[3] = 'h' // テキスト版もある
			}
		}
		if s.Has(mailcore.FlagDeleted) {
			flags[4] = 'D'
		} else if s.Has(mailcore.FlagDraft) {
			flags[4] = 'd'
		} else if s.Has(mailcore.KeywordAutoJunk) {
			flags[4] = 'J' // 手元のフィルタが迷惑と判定した
		} else if s.Has(mailcore.KeywordMaybeJunk) {
			flags[4] = '?' // どちらとも言えない
		}
		tst := st
		if unread {
			tst = st.Bold(true)
		}
		x := p.Text(y, 0, mark, st.Foreground(ui.StyleAccent.GetForeground()))
		fst := st.Foreground(ui.StyleAccent.GetForeground())
		if s.Has(mailcore.FlagFlagged) {
			fst = st.Foreground(ui.StyleFlag.GetForeground())
		}
		x = p.Text(y, x, string(flags), fst)
		date := s.Envelope.Date
		if date.IsZero() {
			date = s.InternalDate
		}
		x = p.Text(y, x, ui.Fit(dateText(date, now), dateW)+" ", st.Foreground(ui.StyleDim.GetForeground()))
		x = p.Text(y, x, l.info.partyCell(s, fromW)+" ", tst)
		subjW := w - x - sizeW - 1
		subj := s.Envelope.Subject
		if subj == "" {
			subj = i18n.T("mail.nosubject")
		}
		x = p.Text(y, x, ui.Fit(subj, max(0, subjW)), tst)
		p.Text(y, w-sizeW, ui.FitLeft(ui.Size(s.Size), sizeW), st.Foreground(ui.StyleDim.GetForeground()))
	}

	// モード行
	ml := " " + i18n.T("list.modeline", "sort", l.sortName())
	if l.unread && l.search == "" && l.use != mailcore.UseDrafts {
		ml += " " + i18n.T("list.unread.tag")
	}
	if l.search != "" {
		ml = " " + i18n.T("list.modeline.search", "sort", l.sortName())
	}
	if l.total > 0 {
		ml += fmt.Sprintf("  %d/%d", min(l.cur.Sel+1, len(v)), l.total)
	}
	if len(l.items) < l.total {
		ml += i18n.T("list.modeline.loaded", "count", len(l.items))
	}
	if n := len(l.marked); n > 0 {
		ml += "  " + i18n.T("list.modeline.marked", "count", n)
	}
	// フィルター行があるときは、絞り込みの文字はそこに出してモード行には件数だけ
	cx, cy := -1, -1
	if l.hasFilterRow() {
		cy = p.Area.Height - 2
		cx = p.FilterRow(cy, l.filter, l.Filter.Editing, "f")
	}
	if l.filter != "" || (cy < 0 && l.Filter.Editing) {
		if cy < 0 { // 低い窓：モード行に出す。入力中はカーソルをその末尾に
			ml += " " + ui.FilterPrompt() + l.filter
			if l.Filter.Editing {
				cx, cy = ui.Width(ml), p.Area.Height-1
			}
		}
		ml += fmt.Sprintf("  (%d/%d)", len(v), len(l.items)) // 合ったもの／読み込んだもの
	}
	if l.loading || l.loadingMore {
		ml += "  " + i18n.T("key.loading")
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

// ---- Workspace の保存と復元 ----

type workspaceData struct {
	Mailbox  mailcore.MailboxID `json:"mailbox,omitempty"`
	Sort     mailcore.SortKey   `json:"sort,omitempty"`
	Asc      bool               `json:"ascending,omitempty"`
	Selected mailcore.MessageID `json:"selected,omitempty"`
	Unread   bool               `json:"unreadOnly,omitempty"`
}

// MarshalWorkspaceData は識別子だけを保存する（検索結果は保存しない）。
func (l *Leaf) MarshalWorkspaceData() (json.RawMessage, error) {
	d := workspaceData{Mailbox: l.mailbox, Sort: l.sortKey, Asc: !l.desc, Selected: l.selected, Unread: l.unread}
	if l.search == "" {
		if s, ok := l.current(); ok {
			d.Selected = s.ID
		}
	}
	return json.Marshal(d)
}

// UnmarshalWorkspaceData は保存したものを戻す。一覧は Resume で読む。
func (l *Leaf) UnmarshalWorkspaceData(b json.RawMessage) error {
	var d workspaceData
	if err := json.Unmarshal(b, &d); err != nil {
		return err
	}
	l.mailbox, l.sortKey, l.desc, l.selected, l.unread = d.Mailbox, d.Sort, !d.Asc, d.Selected, d.Unread
	return nil
}

var _ tree.WorkspaceLeafData = (*Leaf)(nil)

// AddContact（C-c C-b、mail-contact-add）は、選んだメールの差出人・宛先をアドレス帳に登録する
// （本文の窓の C-c C-b と同じ。contactui.Add）。
func (l *Leaf) AddContact() {
	s, ok := l.current()
	if !ok {
		ui.Echo(i18n.T("list.choose.message"))
		return
	}
	contactui.Add(s.Envelope)
}
