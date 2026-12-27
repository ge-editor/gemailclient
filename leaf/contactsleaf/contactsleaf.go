// Package contactsleaf はアドレス帳の窓（ESC x mail-contacts）。
//
// メールボックス・一覧の窓と同じ見た目とキーで、連絡先を並べて操作する：f 絞り込み（#タグも）、
// Enter 編集（簡単な形式、form.go）、E vCard をそのまま開く、M-n 新規、d 削除（確認、状態ディレクトリの
// contacts-removed/ に退避）、t タグの付け外し、Space 印、m 印の人（無ければ選んでいる人）に新規メール、
// c アドレスをコピー、? 全キー。
//
// アドレス帳はファイル（vCard）なので Core を通さず、UI ゴルーチンで読む・書く（小さいので待たない）。
package contactsleaf

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/gecore/excommand"
	"github.com/ge-editor/gecore/killbuffer"
	"github.com/ge-editor/gecore/tree"
	"github.com/ge-editor/keychord"

	"github.com/ge-editor/gemailclient/addressbook"
	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/contactui"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/compose"
)

// Name は登録名の既定値。
const Name = "contactsleaf"

// KeyBinder はキー割り当てを決める関数。
type KeyBinder func(km *keychord.RootNode, l *Leaf)

// ShowRequest は窓に出させる要求（DispatchLeafRequest の "show"）。Filter は最初の絞り込み。
type ShowRequest struct{ Filter string }

// NewLeafType は LeafType を作る。bind が nil なら DefaultKeys。
func NewLeafType(bind KeyBinder) tree.LeafType {
	if bind == nil {
		bind = DefaultKeys
	}
	return ui.NewLeafType(Name, "github.com/ge-editor/gemailclient/leaf/contactsleaf",
		func(t *ui.LeafType) tree.Leaf { return New(t, bind) },
		func(tl tree.Leaf, behavior string, data any) (bool, bool) {
			l, ok := tl.(*Leaf)
			if !ok {
				return false, false
			}
			if req, ok := data.(ShowRequest); ok {
				l.filter = req.Filter
				l.Reload()
				return true, true
			}
			return false, false
		})
}

// Changed はアドレス帳を書き換えたことを窓に知らせる（mailenv.ContactsChanged）。
func Changed() { mailenv.ContactsChanged(); ui.Wake() }

// CopyText はアドレスをコピーする（ge のキルバッファとクリップボード）。テストで差し替える。
var CopyText = func(s string) error {
	return killbuffer.KillBuffer.PushKillBuffer([][]byte{[]byte(s)}, []byte("\n"))
}

// Leaf はアドレス帳の窓。
type Leaf struct {
	ui.Base

	book    *addressbook.Book
	loadErr error
	all     []addressbook.Contact
	rows    []addressbook.Contact // 絞り込みに合ったもの
	cur     ui.Cursor
	filter  string
	marked  map[string]bool // UID
	defs    []ui.KeyDef
	seen    uint64 // 読んだときの mailenv.ContactsGen
	started bool
}

// New は Leaf を作る。
func New(t tree.LeafType, bind KeyBinder) *Leaf {
	l := &Leaf{marked: map[string]bool{}}
	l.Type = t
	l.Keys = keychord.NewRootNode()
	l.Filter = &ui.FilterInput{Insert: l.typed, Backspace: l.backspace, Clear: l.clearFilter}
	bind(l.Keys, l)
	l.Hints, l.HintMinHeight = func() []ui.Hint { return ui.Hints(l.defs) }, 4
	return l
}

// DefaultKeys は既定のキー割り当て（一覧の窓に合わせる）。
func DefaultKeys(km *keychord.RootNode, l *Leaf) {
	l.defs = l.keyDefs()
	l.OnText = ui.LetterFunc(ui.BindDefs(km, l.defs))
}

// BoundKeys はこの窓が割り当てるキー（ge のキーとの衝突の確認用）。
func BoundKeys() []string { return ui.BoundKeys((&Leaf{}).keyDefs()) }

// keyDefs はアドレス帳の窓のキーの表。
func (l *Leaf) keyDefs() []ui.KeyDef {
	return []ui.KeyDef{
		{Group: "contacts.group.ops", Keys: []string{"Enter"}, Label: "contacts.key.edit", Hint: true, Fn: l.Edit},
		{Keys: []string{"f"}, Label: "key.filter", Hint: true, Fn: l.Filter.Start},
		{Keys: []string{"Space", "Ctrl+@"}, Label: "contacts.key.mark", Hint: true, Fn: l.ToggleMark},
		{Keys: []string{"m"}, Label: "contacts.key.mail", Hint: true, Fn: l.Mail},
		{Keys: []string{"Alt+n"}, Label: "contacts.key.new", Hint: true, Fn: l.New},
		{Keys: []string{"d", "Delete"}, Label: "key.delete", Hint: true, Fn: l.Delete},
		{Keys: []string{"t"}, Label: "contacts.key.tags", Hint: true, Fn: l.Tags},
		{Keys: []string{"c"}, Label: "contacts.key.copy", Fn: l.Copy},
		{Keys: []string{"E"}, Label: "contacts.key.raw", Fn: l.EditRaw},
		{Keys: []string{"Ctrl+L"}, Label: "key.refresh", Fn: l.Reload},
		{Group: "key.group.cursor", Keys: []string{"Down", "Ctrl+N", "j"}, Label: "key.down", Fn: func() { l.Move(1) }},
		{Keys: []string{"Up", "Ctrl+P", "k"}, Label: "key.up", Fn: func() { l.Move(-1) }},
		{Keys: []string{"PgDn", "Ctrl+V"}, Label: "key.pagedown", Fn: func() { l.cur.Page(1, len(l.rows), l.listHeight()) }},
		{Keys: []string{"PgUp", "Alt+v"}, Label: "key.pageup", Fn: func() { l.cur.Page(-1, len(l.rows), l.listHeight()) }},
		{Keys: []string{"Home", "Esc <"}, Label: "key.top", Fn: func() { l.Move(-1 << 30) }},
		{Keys: []string{"End", "Esc >"}, Label: "key.bottom", Fn: func() { l.Move(1 << 30) }},
		{Group: "key.group.filtering", Keys: []string{"Enter", "Ctrl+G"}, Label: "dir.key.filter.exit"},
		{Keys: []string{"Backspace", "Ctrl+H"}, Label: "key.filter.bs"},
		{Keys: []string{"Ctrl+U"}, Label: "key.filter.clear"},
		{Group: "key.group.other", Keys: []string{"?"}, Label: "key.allkeys", Hint: true, Fn: l.ShowKeys},
	}
}

// ShowKeys は全キーの一覧を出す。
func (l *Leaf) ShowKeys() { ui.ShowKeys(i18n.T("contacts.window"), l.defs) }

// Commands は窓の Ex コマンド。
func (l *Leaf) Commands() []excommand.ExCommand {
	cmd := func(n, d string, f func()) ui.Command {
		return ui.Command{N: n, D: d, Run: func([]string) error { f(); return nil }}
	}
	return ui.Commands(
		cmd("mail-contacts-refresh", "contacts.cmd.refresh", l.Reload),
		cmd("mail-contact-new", "contacts.cmd.new", l.New),
		cmd("mail-contact-delete", "contacts.cmd.delete", l.Delete),
	)
}

func (l *Leaf) Resume() {
	if !l.started {
		l.started = true
		l.Reload()
	}
}

// Reload はアドレス帳を読み直す。
func (l *Leaf) Reload() {
	l.started = true
	l.seen = mailenv.ContactsGen()
	book, err := mailenv.Contacts()
	l.book, l.loadErr = book, err
	if book != nil {
		l.all = book.All()
	} else {
		l.all = nil
	}
	if err != nil && book != nil {
		ui.ShowError(i18n.T("contact.op.skipped"), err)
		l.loadErr = nil
	}
	// 無くなった人の印は外す
	have := map[string]bool{}
	for _, c := range l.all {
		have[c.UID] = true
	}
	for uid := range l.marked {
		if !have[uid] {
			delete(l.marked, uid)
		}
	}
	l.rebuild()
}

// rebuild は絞り込みをやり直す（選んでいる人をなるべく保つ）。
func (l *Leaf) rebuild() {
	sel := ""
	if c, ok := l.current(); ok {
		sel = c.UID
	}
	l.rows = filterContacts(l.all, l.filter)
	for i, c := range l.rows {
		if c.UID == sel {
			l.cur.Sel = i
		}
	}
	l.cur.Clamp(len(l.rows), l.listHeight())
	ui.Wake()
}

// filterContacts は q の語（空白区切り）をすべて含む連絡先（名前・アドレス・組織・タグ・メモ、大文字・
// 小文字を区別しない）。「#語」はタグに語を含むもの（打っている途中の「#営」でも絞れる）。
func filterContacts(all []addressbook.Contact, q string) []addressbook.Contact {
	words := strings.Fields(strings.ToLower(q))
	var out []addressbook.Contact
next:
	for _, c := range all {
		tags := strings.ToLower(strings.Join(c.Categories, "\n"))
		hay := strings.ToLower(strings.Join([]string{c.Name, c.Org, c.Note, tags}, "\n"))
		for _, e := range c.Emails {
			hay += "\n" + strings.ToLower(e.Address)
		}
		for _, w := range words {
			if t, ok := strings.CutPrefix(w, "#"); ok {
				if !strings.Contains(tags, t) {
					continue next
				}
			} else if !strings.Contains(hay, w) {
				continue next
			}
		}
		out = append(out, c)
	}
	return out
}

func (l *Leaf) typed(s string) { l.filter += s; l.cur.Sel = 0; l.rebuild() }

func (l *Leaf) backspace() {
	if r := []rune(l.filter); len(r) > 0 {
		l.filter = string(r[:len(r)-1])
		l.rebuild()
	}
}

func (l *Leaf) clearFilter() { l.filter = ""; l.rebuild() }

// listHeight は一覧の行数（見出し・フィルター行・モード行を除く）。
func (l *Leaf) listHeight() int { return max(1, l.Body().Height-3) }

// Move は選択を動かす。
func (l *Leaf) Move(d int) { l.cur.Move(d, len(l.rows), l.listHeight()) }

func (l *Leaf) current() (addressbook.Contact, bool) {
	if l.cur.Sel < 0 || l.cur.Sel >= len(l.rows) {
		return addressbook.Contact{}, false
	}
	return l.rows[l.cur.Sel], true
}

// targets は操作の対象（印があれば印の人、無ければ選んでいる人）。
func (l *Leaf) targets() []addressbook.Contact {
	var out []addressbook.Contact
	if len(l.marked) > 0 {
		for _, c := range l.all {
			if l.marked[c.UID] {
				out = append(out, c)
			}
		}
		return out
	}
	if c, ok := l.current(); ok {
		out = append(out, c)
	}
	return out
}

// ToggleMark は選んでいる人に印を付ける・外し、次の行に進む。
func (l *Leaf) ToggleMark() {
	c, ok := l.current()
	if !ok {
		return
	}
	if l.marked[c.UID] {
		delete(l.marked, c.UID)
	} else {
		l.marked[c.UID] = true
	}
	l.Move(1)
}

func label(c addressbook.Contact) string {
	return compose.FormatAddress(mailcore.Address{Name: c.DisplayName(), Address: c.Primary()})
}

func labels(ts []addressbook.Contact) []string {
	out := make([]string, len(ts))
	for i, c := range ts {
		out[i] = label(c)
	}
	return out
}

// Mail は印の人（無ければ選んでいる人）を宛先にして新しいメールを作る。
func (l *Leaf) Mail() {
	var to []mailcore.Address
	for _, c := range l.targets() {
		if p := c.Primary(); p != "" {
			to = append(to, mailcore.Address{Name: c.DisplayName(), Address: p})
		}
	}
	if len(to) == 0 {
		ui.Echo(i18n.T("contacts.none"))
		return
	}
	ui.Dispatch("mailcomposeleaf", "compose", tree.ActiveOrFirstLeaf, mailcore.ComposeRequest{Kind: mailcore.DraftNew, To: to}, func(bool, error) {})
	l.marked = map[string]bool{}
}

// Copy は印の人（無ければ選んでいる人）の「名前 <アドレス>」を , でつないでコピーする。
func (l *Leaf) Copy() {
	var s []string
	for _, c := range l.targets() {
		s = append(s, label(c))
	}
	if len(s) == 0 {
		ui.Echo(i18n.T("contacts.none"))
		return
	}
	text := strings.Join(s, ", ")
	if err := CopyText(text); err != nil {
		ui.Echo(i18n.T("contacts.copied.noclip", "text", text))
		return
	}
	ui.Echo(i18n.T("contacts.copied", "text", text))
}

// Delete は印の人（無ければ選んでいる人）を、確かめてからアドレス帳から除く。vCard は状態
// ディレクトリの contacts-removed/ に残す。
func (l *Leaf) Delete() {
	ts := l.targets()
	if len(ts) == 0 || l.book == nil {
		ui.Echo(i18n.T("contacts.none"))
		return
	}
	prompt := i18n.T("contacts.delete.confirm", "who", label(ts[0]))
	if len(ts) > 1 {
		prompt = i18n.Tn("contacts.delete.confirm.n", len(ts))
	}
	ui.ConfirmLong(ui.Confirmation{Full: prompt, Short: i18n.Tn("contacts.delete.confirm.short", len(ts)), Details: labels(ts), Yes: func() {
		dir, err := mailenv.Dir("contacts-removed")
		if err != nil {
			ui.ShowError(i18n.T("contact.op"), err)
			return
		}
		n := 0
		for _, c := range ts {
			if _, err := l.book.Remove(c, dir); err != nil {
				ui.ShowError(i18n.T("contact.op"), err)
				break
			}
			delete(l.marked, c.UID)
			n++
		}
		Changed()
		l.Reload()
		if n > 0 {
			ui.Echo(i18n.Tn("contacts.deleted", n, "dir", dir))
		}
	}})
}

// Tags はタグを付け外しする：「営業部, -取引先」のように , で区切り、- で始めたものを外す。
// 対象は印の人（無ければ選んでいる人）。
func (l *Leaf) Tags() {
	ts := l.targets()
	if len(ts) == 0 || l.book == nil {
		ui.Echo(i18n.T("contacts.none"))
		return
	}
	var choices []string
	for _, t := range l.book.Tags() {
		choices = append(choices, t, "-"+t)
	}
	prompt := i18n.T("contacts.tags.prompt", "who", label(ts[0]), "tags", strings.Join(ts[0].Categories, ", "))
	if len(ts) > 1 {
		prompt = i18n.Tn("contacts.tags.prompt.n", len(ts))
	}
	ui.AskChoice(prompt, "", choices, true, func(s string) {
		var add, del []string
		for _, t := range contactui.SplitTags(s) {
			if r, ok := strings.CutPrefix(t, "-"); ok {
				if r = strings.Trim(strings.TrimSpace(r), "/"); r != "" {
					del = append(del, r)
				}
			} else {
				add = append(add, t)
			}
		}
		if len(add) == 0 && len(del) == 0 {
			return
		}
		n := 0
		for _, c := range ts {
			if !retag(&c, add, del) {
				continue
			}
			if err := l.book.Save(c); err != nil {
				ui.ShowError(i18n.T("contact.op"), err)
				break
			}
			n++
		}
		Changed()
		l.Reload()
		ui.Echo(i18n.Tn("contacts.tagged", n))
	})
}

// retag は c に add を足し、del（とその下のタグ）を外す。変えたら true。
func retag(c *addressbook.Contact, add, del []string) bool {
	changed := false
	if len(del) > 0 {
		var keep []string
		for _, t := range c.Categories {
			drop := false
			for _, d := range del {
				if strings.EqualFold(t, d) || strings.HasPrefix(strings.ToLower(t), strings.ToLower(d)+"/") {
					drop = true
				}
			}
			if drop {
				changed = true
			} else {
				keep = append(keep, t)
			}
		}
		c.Categories = keep
	}
	if c.AddTags(add...) {
		changed = true
	}
	return changed
}

// ---- 編集 ----

// Edit は選んでいる人を簡単な形式で開く（保存するとアドレス帳に書き戻す）。
func (l *Leaf) Edit() {
	c, ok := l.current()
	if !ok {
		ui.Echo(i18n.T("contacts.none"))
		return
	}
	EditForm(c)
}

// New は新しい連絡先を簡単な形式で開く。
func (l *Leaf) New() {
	EditForm(addressbook.Contact{UID: addressbook.NewUID()})
}

// EditRaw は選んでいる人の vCard のファイルをそのまま開く。
func (l *Leaf) EditRaw() {
	c, ok := l.current()
	if !ok {
		ui.Echo(i18n.T("contacts.none"))
		return
	}
	OpenVCard(c)
}

// OpenVCard は c の vCard のファイルを ge のエディタの窓で開く（1 ファイルのアドレス帳ではその
// 連絡先の行へ）。
func OpenVCard(c addressbook.Contact) {
	line := 0
	if b, err := os.ReadFile(c.File()); err == nil && c.UID != "" {
		for i, ln := range strings.Split(string(b), "\n") {
			if strings.TrimSpace(ln) == "UID:"+c.UID {
				line = i // UID の行の前の BEGIN:VCARD あたり
				break
			}
		}
	}
	if err := ui.OpenFileBeside(c.File(), max(line-1, 0), false); err != nil {
		ui.ShowError(i18n.T("gemail.contactedit.op"), err)
		return
	}
	ui.Echo(i18n.T("gemail.contactedit.help"))
}

// formDir は簡単な形式のファイルを置く所（状態ディレクトリの contact-edit/）。
const formDir = "contact-edit"

// EditForm は c を簡単な形式のファイル（状態ディレクトリの contact-edit/ に 0600）に書いて ge の
// エディタの窓で開く。保存（C-x C-s）するたびに読んで、アドレス帳に書き戻す。
func EditForm(c addressbook.Contact) {
	dir, err := mailenv.Dir(formDir)
	if err != nil {
		ui.ShowError(i18n.T("contact.op"), err)
		return
	}
	sweepForms(dir)
	name := strings.TrimSuffix(filepath.Base(strings.TrimPrefix(c.UID, "urn:uuid:")), ".vcf")
	f, err := os.CreateTemp(dir, sanitize(name)+"-*.txt")
	if err != nil {
		ui.ShowError(i18n.T("contact.op"), err)
		return
	}
	_, err = f.WriteString(FormatForm(c))
	if err == nil {
		err = f.Chmod(0o600)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		ui.ShowError(i18n.T("contact.op"), err)
		return
	}
	e, err := ui.OpenFileBesideEditor(f.Name(), 0, false)
	if err != nil {
		ui.ShowError(i18n.T("contact.op"), err)
		return
	}
	// 最初の項目（名前）の値の所へ
	if eb := e.EditBuffer(); eb != nil {
		watchForm(eb, f.Name(), c)
		lines := strings.Split(FormatForm(c), "\n")
		for i, ln := range lines {
			if !strings.HasPrefix(ln, "#") {
				_, v, _ := strings.Cut(ln, ":")
				e.SetRowsPos(editbuffer.RowsPos{RowIndex: i, ColIndex: len(ln) - len(v) + min(1, len(v))})
				break
			}
		}
	}
	ui.Echo(i18n.T("contacts.form.opened"))
}

// watchForm は保存のたびに path を読んでアドレス帳に書き戻す。
func watchForm(eb *editbuffer.EditBuffer, path string, base addressbook.Contact) {
	eb.AddSaveListener(func() {
		removeBackups(path) // ge のバックアップ（権限が元と違う）を残さない
		data, err := os.ReadFile(path)
		if err != nil {
			ui.ShowError(i18n.T("contact.op"), err)
			return
		}
		c, err := ParseForm(string(data), base)
		if err != nil {
			ui.ShowError(i18n.T("contacts.form.op"), err)
			return
		}
		book, err := mailenv.Contacts()
		if book == nil {
			ui.ShowError(i18n.T("contact.op"), err)
			return
		}
		// ほかの人がもう使っているアドレスは、同じ人とみなさないよう知らせるだけ
		for _, e := range c.Emails {
			if o, ok := book.Find(e.Address); ok && o.UID != c.UID {
				ui.Echo(i18n.T("contacts.form.dup", "address", e.Address, "who", o.Name))
			}
		}
		if err := book.Save(c); err != nil {
			ui.ShowError(i18n.T("contact.op"), err)
			return
		}
		base = c
		if saved, ok := book.Find(c.Primary()); ok && saved.UID == c.UID {
			base = saved // 書いたファイル（次の保存で同じファイルを置き換える）
		}
		Changed()
		ui.Echo(i18n.T("contacts.form.saved", "who", label(c)))
	})
}

// removeBackups は ge が保存の前に作るバックアップ（<path>.~日時-番号~、権限は元のファイルと
// 違う）を消す。連絡先の中身を状態ディレクトリに残さないため。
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

func sanitize(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			return r
		}
		return '_'
	}, s)
	if len(s) > 40 {
		s = s[:40]
	}
	return s
}

// sweepForms は 1 日より古い簡単な形式のファイルを消す（開いたまま 1 日たったものは、保存すれば
// また作られる）。
func sweepForms(dir string) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.txt*"))
	for _, f := range files {
		if st, err := os.Stat(f); err == nil && time.Since(st.ModTime()) > 24*time.Hour {
			os.Remove(f)
		}
	}
}

// ---- 描く ----

func (l *Leaf) Draw(ctx context.Context) bool {
	l.Drain()
	l.Resume()
	if mailenv.ContactsGen() != l.seen {
		l.Reload()
	}
	if ctx.Err() != nil {
		return true
	}
	p := l.Painter()
	if p.Area.Width <= 0 || p.Area.Height <= 0 {
		return false
	}
	l.DrawHints()
	p.Fill(ui.StyleNormal)
	h := l.listHeight()
	l.cur.Clamp(len(l.rows), h)
	w := p.Area.Width
	// 列の幅：名前、アドレス、組織、タグ（残り）
	nameW := min(24, max(8, w/4))
	addrW := min(34, max(12, w/3))
	orgW := min(16, max(0, (w-nameW-addrW-6)/3))
	head := " " + ui.Pad(i18n.T("contacts.col.name"), nameW) + " " + ui.Pad(i18n.T("contacts.col.address"), addrW) + " "
	if orgW > 0 {
		head += ui.Pad(i18n.T("contacts.col.org"), orgW) + " "
	}
	head += i18n.T("contacts.col.tags")
	p.Line(0, 0, head, ui.StyleHeader.Bold(true))
	switch {
	case l.loadErr != nil:
		p.Line(1, 0, ui.ErrorText(i18n.T("key.op.load"), l.loadErr), ui.StyleError)
	case len(l.rows) == 0 && l.filter != "":
		p.Line(1, 0, " "+i18n.T("contacts.nomatch"), ui.StyleDim)
	case len(l.rows) == 0:
		p.Line(1, 0, " "+i18n.T("contacts.empty"), ui.StyleDim)
	}
	for row := 0; row < h && l.cur.Top+row < len(l.rows); row++ {
		idx := l.cur.Top + row
		c := l.rows[idx]
		st := ui.StyleNormal
		if idx == l.cur.Sel {
			st = ui.StyleSelected
		}
		y := row + 1
		p.Line(y, 0, "", st)
		mark := " "
		if l.marked[c.UID] {
			mark = "*"
		}
		x := p.Text(y, 0, mark, st.Foreground(ui.StyleFlag.GetForeground()).Bold(true))
		name := c.DisplayName()
		if name == "" {
			name = c.Name
		}
		x = p.Text(y, x, ui.Pad(ui.Fit(name, nameW), nameW)+" ", st.Bold(true))
		addr := c.Primary()
		if n := len(c.Emails) - 1; n > 0 {
			addr += " " + i18n.Tn("contacts.more", n)
		}
		x = p.Text(y, x, ui.Pad(ui.Fit(addr, addrW), addrW)+" ", st)
		if orgW > 0 {
			x = p.Text(y, x, ui.Pad(ui.Fit(c.Org, orgW), orgW)+" ", st.Foreground(ui.StyleDim.GetForeground()))
		}
		if len(c.Categories) > 0 {
			p.Text(y, x, ui.Fit("#"+strings.Join(c.Categories, " #"), max(0, w-x-1)), st.Foreground(ui.StyleAccent.GetForeground()))
		}
	}
	// フィルター行とモード行
	cy := p.Area.Height - 2
	cx := p.FilterRow(cy, l.filter, l.Filter.Editing, "f")
	ml := " " + i18n.T("contacts.modeline", "count", len(l.all))
	if l.filter != "" {
		ml += "  (" + i18n.T("contacts.modeline.shown", "shown", len(l.rows), "total", len(l.all)) + ")"
	}
	if n := len(l.marked); n > 0 {
		ml += "  " + i18n.Tn("contacts.modeline.marked", n)
	}
	if l.book != nil {
		ml += "  " + l.book.Path()
	}
	p.Line(p.Area.Height-1, 0, ui.Fit(ml, w), ui.ModeLineStyle(l.IsActive))
	if l.IsActive {
		if l.Filter.Editing {
			p.S.ShowCursor(p.Area.X+cx, p.Area.Y+cy)
		} else {
			p.S.ShowCursor(-1, -1)
		}
	}
	return false
}
