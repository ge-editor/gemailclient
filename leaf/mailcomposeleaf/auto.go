package mailcomposeleaf

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/ge-editor/editorleaf/editbuffer"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/compose"
)

// 自動で入れるもの（[compose]・[account.compose]）と署名。
//
// 新しいメール・返信・転送を作るとき、アカウントの Cc・Bcc・重要度・開封通知・署名を下書きの
// テキストに書き込む（見えるので、1 通ごとに直したり消したりできる）。何を入れたかは meta の Auto に
// 覚えておき、From を書き換えてアカウントが変わったら、入れたままのものだけを新しいアカウントの
// ものに替える。手で直した・消したものと、手で足したものはそのまま。Drafts から開いた下書きには
// 記録が無いので、何も替えない。

// autoState は下書きに自動で入れたもの。
type autoState struct {
	Account mailcore.AccountID `json:"account"` // このアカウントの値を入れた
	// Cc・Bcc は入れたアドレス（元からあったものは含まない）。
	Cc         []string            `json:"cc,omitempty"`
	Bcc        []string            `json:"bcc,omitempty"`
	Importance mailcore.Importance `json:"importance,omitempty"`
	Receipt    string              `json:"receipt,omitempty"`   // Disposition-Notification-To の値
	Signature  string              `json:"signature,omitempty"` // 入れた署名（"-- " の行から）
	// Quote は返信の引用・転送の元のメールの始まりの行。署名はこの前に入れる（無ければ本文の最後）。
	Quote string `json:"quote,omitempty"`
	// Chosen は署名を手で選んだ（アカウントが変わっても替えない）。
	Chosen bool `json:"chosen,omitempty"`
}

// applyDefaults は下書きの text の、old で入れたものを acct のものに替える。署名が読めなければ、
// 署名のほかを替えて、そのエラーも返す。text のヘッダに誤りがあれば何も替えず nil を返す。
func applyDefaults(env *mailenv.Env, text string, old autoState, acct mailcore.AccountID) (string, *autoState, error) {
	def := env.Compose[acct]
	sig := ""
	var err error
	if def.Signature != "" && !old.Chosen {
		sig, err = signatureBlock(env, def.Signature)
	}
	e, ok := newDraftText(text)
	if !ok {
		return text, nil, err
	}
	st := &autoState{Account: acct, Chosen: old.Chosen, Quote: old.Quote}
	if old.Account == "" { // 作ったばかり：本文にあるのは引用か、元のメールだけ
		first, _, _ := strings.Cut(strings.TrimLeft(e.body, "\n"), "\n")
		st.Quote = first
	}

	// 宛先：入れたままのものを外してから、まだどこにも無いものを足す。手で消したものは足さない
	declined := map[string]bool{}
	drop := func(name string, was []string, now []mailcore.Address) (kept []string) {
		have, want := e.addresses(name), addressKeys(now)
		for _, k := range was {
			switch {
			case !slices.Contains(have, k):
				declined[k] = true
			case slices.Contains(want, k):
				kept = append(kept, k)
			default:
				e.removeAddress(name, k)
			}
		}
		return kept
	}
	st.Cc = drop("cc", old.Cc, def.Cc)
	st.Bcc = drop("bcc", old.Bcc, def.Bcc)
	present := map[string]bool{}
	for _, n := range []string{"to", "cc", "bcc"} {
		for _, k := range e.addresses(n) {
			present[k] = true
		}
	}
	add := func(name string, now []mailcore.Address, in *[]string) {
		for _, a := range now {
			k := compose.AddressKey(a.Address)
			if present[k] || declined[k] {
				continue
			}
			present[k] = true
			e.addAddress(name, a)
			*in = append(*in, k)
		}
	}
	add("cc", def.Cc, &st.Cc)
	add("bcc", def.Bcc, &st.Bcc)

	// 1 つだけのヘッダ：入れたまま（入れていなければ、無いまま）なら替える
	receipt := ""
	if def.ReadReceipt {
		if as := compose.ParseAddresses(e.value("from")); len(as) == 1 {
			receipt = compose.FormatAddress(as[0])
		}
	}
	st.Importance, st.Receipt = old.Importance, old.Receipt
	if e.value("importance") == string(old.Importance) {
		st.Importance = def.Importance
		e.set("importance", string(def.Importance))
	}
	if e.value("disposition-notification-to") == old.Receipt {
		st.Receipt = receipt
		e.set("disposition-notification-to", receipt)
	}

	st.Signature = old.Signature
	if !old.Chosen && err == nil {
		lines := strings.Split(e.body, "\n")
		a, b := signatureLines(e.body, old.Signature)
		switch {
		case old.Signature == sig:
		case old.Signature == "":
			// アカウントを替えたとき、手で書いた署名があれば足さない
			if old.Account == "" || !hasSignature(e.body) {
				e.body, st.Signature = defaultSignature(lines, st.Quote, sig), sig
			}
		case a >= 0 && (b == len(lines) || blank(lines[b])): // すぐ下に書き足してあれば、直したもの
			e.body, st.Signature = replaceSignature(lines, a, b, sig), sig
		}
	}
	return e.String(), st, err
}

func addressKeys(l []mailcore.Address) []string {
	var out []string
	for _, a := range l {
		out = append(out, compose.AddressKey(a.Address))
	}
	return out
}

// ---- 下書きのテキストの書き換え ----

// draftText はヘッダと本文に分けた下書きのテキスト。触らないヘッダの書き方（続きの行など）は変えない。
type draftText struct {
	heads []headText
	body  string // 空行の次から
}

type headText struct {
	name string // 小文字
	text string // 続きの行を含む、書いたままの行
}

func newDraftText(text string) (*draftText, bool) {
	hs, body, bodyLine, herr := splitDraft(text)
	if herr != nil {
		return nil, false
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	end := bodyLine
	if bodyLine > 0 && bodyLine <= len(lines) && strings.TrimSpace(lines[bodyLine-1]) == "" {
		end = bodyLine - 1
	}
	e := &draftText{body: body}
	for i, h := range hs {
		last := end
		if i+1 < len(hs) {
			last = hs[i+1].line
		}
		e.heads = append(e.heads, headText{h.name, strings.Join(lines[h.line:last], "\n")})
	}
	return e, true
}

func (e *draftText) String() string {
	var b strings.Builder
	for _, h := range e.heads {
		b.WriteString(h.text + "\n")
	}
	return b.String() + "\n" + e.body
}

func (h headText) value() string {
	_, v, _ := strings.Cut(h.text, ":")
	return strings.TrimSpace(strings.Join(strings.Fields(v), " "))
}

// value は最初の name の値（無ければ空）。
func (e *draftText) value(name string) string {
	for _, h := range e.heads {
		if h.name == name {
			return h.value()
		}
	}
	return ""
}

func (e *draftText) addresses(name string) []string {
	var out []string
	for _, h := range e.heads {
		if h.name == name {
			out = append(out, addressKeys(compose.ParseAddresses(h.value()))...)
		}
	}
	return out
}

func (e *draftText) removeAddress(name, key string) {
	for i, h := range e.heads {
		if h.name != name {
			continue
		}
		as := compose.ParseAddresses(h.value())
		kept := slices.DeleteFunc(slices.Clone(as), func(a mailcore.Address) bool { return compose.AddressKey(a.Address) == key })
		if len(kept) != len(as) {
			e.heads[i].text = headerNames[name] + ": " + compose.FormatAddresses(kept)
		}
	}
}

func (e *draftText) addAddress(name string, a mailcore.Address) {
	s := compose.FormatAddress(a)
	for i, h := range e.heads {
		if h.name != name {
			continue
		}
		v := strings.TrimRight(h.text, " \t,;")
		if h.value() == "" {
			v = headerNames[name] + ":"
			s = " " + s
		} else {
			s = ", " + s
		}
		e.heads[i].text = v + s
		return
	}
	e.insert(name, s)
}

// set は 1 つだけのヘッダを value にする（空なら行を消す）。
func (e *draftText) set(name, value string) {
	if e.value(name) == value {
		return
	}
	e.heads = slices.DeleteFunc(e.heads, func(h headText) bool { return h.name == name })
	if value != "" {
		e.insert(name, value)
	}
}

// headOrder は足すヘッダの位置（formatDraft の並び）。
var headOrder = []string{"from", "to", "cc", "bcc", "reply-to", "subject", "importance", "disposition-notification-to", "attach"}

func (e *draftText) insert(name, value string) {
	rank := slices.Index(headOrder, name)
	at := 0
	for i, h := range e.heads {
		if slices.Index(headOrder, h.name) <= rank {
			at = i + 1
		}
	}
	e.heads = slices.Insert(e.heads, at, headText{name, headerNames[name] + ": " + value})
}

// ---- 署名 ----

// signatureBlock は名前の署名を、入れる形（"-- " の行から。最後の改行は無し）にする。区切りの "-- " は
// RFC 3676 4.3 の慣習で、受け手のメーラーと Mail モード・添付の書き忘れの注意が署名を見分けるのに使う。
func signatureBlock(env *mailenv.Env, name string) (string, error) {
	for _, s := range env.Signatures {
		if s.Name != name {
			continue
		}
		t, err := s.Text()
		if err != nil {
			return "", err
		}
		t = strings.Trim(strings.ReplaceAll(t, "\r\n", "\n"), "\n")
		if first, rest, _ := strings.Cut(t, "\n"); strings.TrimRight(first, " ") == "--" {
			t = rest
		}
		return "-- \n" + strings.TrimRight(t, " \t\n"), nil
	}
	return "", fmt.Errorf("%s", i18n.T("compose.signature.missing", "name", name))
}

// findSignature は body の中の block（行の単位で同じもの）の最後の位置（無ければ -1）。
func findSignature(body, block string) int {
	if block == "" {
		return -1
	}
	for end := len(body); ; {
		i := strings.LastIndex(body[:end], block)
		if i < 0 {
			return -1
		}
		rest := body[i+len(block):]
		if (i == 0 || body[i-1] == '\n') && (rest == "" || rest[0] == '\n') {
			return i
		}
		end = i + len(block) - 1
	}
}

// hasSignature は本文に署名の区切りの行があれば true（引用の中のものは "> " が付くので当たらない）。
func hasSignature(body string) bool {
	return slices.Contains(strings.Split(body, "\n"), "-- ")
}

// signatureLines は findSignature の行の範囲 [a, b)（無ければ a は -1）。
func signatureLines(body, block string) (a, b int) {
	at := findSignature(body, block)
	if at < 0 {
		return -1, -1
	}
	a = strings.Count(body[:at], "\n")
	return a, a + strings.Count(block, "\n") + 1
}

func blank(line string) bool { return strings.TrimSpace(line) == "" }

func trimBlankEnd(lines []string) []string {
	for len(lines) > 0 && blank(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// joinSignature は head と tail の間に block を、前後に空行を空けて置く（空なら head と tail をつなぐ）。
// head に何も書いていなければ、書く行と空行を残す。
func joinSignature(head []string, block string, tail []string) string {
	out := slices.Clone(head)
	if len(trimBlankEnd(out)) == 0 {
		for len(out) < 2 {
			out = append(out, "")
		}
	} else if !blank(out[len(out)-1]) {
		out = append(out, "")
	}
	for len(tail) > 0 && blank(tail[0]) {
		tail = tail[1:]
	}
	if block != "" {
		out = append(out, strings.Split(block, "\n")...)
		if len(tail) > 0 {
			out = append(out, "")
		}
	} else if len(tail) == 0 {
		out = trimBlankEnd(out)
	}
	if len(tail) == 0 {
		return strings.Join(out, "\n") + "\n"
	}
	return strings.Join(append(out, tail...), "\n")
}

// defaultSignature は block を、引用・転送の元のメール（quote の行から）の前に入れる。無ければ本文の最後。
func defaultSignature(lines []string, quote, block string) string {
	at := len(lines)
	if i := slices.Index(lines, quote); quote != "" && i >= 0 {
		at = i
	}
	return joinSignature(trimBlankEnd(lines[:at]), block, lines[at:])
}

// replaceSignature は [a, b) の署名をその場所で block に替える（空なら外す）。
func replaceSignature(lines []string, a, b int, block string) string {
	if block == "" {
		return joinSignature(trimBlankEnd(lines[:a]), "", lines[b:])
	}
	return strings.Join(slices.Concat(lines[:a], strings.Split(block, "\n"), lines[b:]), "\n")
}

// signatureAt は block をカーソルの所（本文の row 行目の col）に入れ、本文と、カーソルを置く行を返す。
// 文の途中では切らず、その行の下に入れる（行の頭なら、その行の上）。前の署名 [a, b) は外す（a が -1 なら
// 無い）。カーソルが前の署名の中なら、その場所で替える。
func signatureAt(lines []string, row, col, a, b int, block string) (string, int) {
	row = min(row, len(lines)-1)
	if a >= 0 {
		if row >= a && row < b {
			return replaceSignature(lines, a, b, block), a
		}
		lines = slices.Concat(lines[:a], lines[b:])
		if row >= b {
			row -= b - a
		}
		if a > 0 && a < len(lines) && blank(lines[a-1]) && blank(lines[a]) { // 前後に空けた空行を 1 つにする
			lines = slices.Delete(lines, a, a+1)
			if row >= a {
				row--
			}
		}
	}
	if col == 0 && !blank(lines[row]) {
		below := len(lines) - row
		s := joinSignature(lines[:row], block, lines[row:])
		return s, strings.Count(s, "\n") + 1 - below
	}
	return joinSignature(lines[:row+1], block, lines[row+1:]), row
}

// ---- 作成の窓 ----

// setText はバッファを text にして（元に戻す 1 回分）、カーソルを同じ所に置く。
func (l *Leaf) setText(text string) error {
	old := l.Text()
	if text == old {
		return nil
	}
	pos := l.GetRowsPos()
	row := mapRow(old, text, pos.RowIndex)
	if err := l.ReplaceAllBytes([]byte(text)); err != nil {
		return err
	}
	lines := strings.Split(text, "\n")
	row = max(0, min(row, len(lines)-1))
	l.SetRowsPos(editbuffer.RowsPos{RowIndex: row, ColIndex: min(pos.ColIndex, len(lines[row]))})
	return nil
}

// mapRow は old の row 行目が text の何行目か（本文は本文の先頭から、ヘッダは同じ名前の行）。
func mapRow(old, text string, row int) int {
	hs, _, b0, _ := splitDraft(old)
	_, _, b1, _ := splitDraft(text)
	if row >= b0-1 {
		return row - b0 + b1
	}
	for i := len(hs) - 1; i >= 0; i-- {
		if hs[i].line <= row {
			return headerLine(text, hs[i].name) + row - hs[i].line
		}
	}
	return row
}

// saveMeta は meta を書き直す。
func (l *Leaf) saveMeta() {
	if err := writeMeta(l.path, l.meta); err != nil {
		ui.ShowError(i18n.T("compose.op.create"), err)
	}
}

// followFrom は、From を書き換えてアカウントが変わっていれば、自動で入れたものを替える。描く前に
// 毎回呼ぶので、From の値が前に見たときと同じなら何もしない。どのアカウントにも無いアドレス
// （書きかけ）の間も替えない。
func (l *Leaf) followFrom() {
	if !l.ready || l.sent || l.sending || l.saving || l.discarded || l.meta.Auto == nil {
		return
	}
	eb := l.draftBuffer()
	if eb == nil || eb.Rows() == nil {
		return
	}
	from := ""
	for _, r := range *eb.Rows() {
		line := strings.TrimRight(string(r), "\r\n")
		if strings.TrimSpace(line) == "" {
			break
		}
		if name, v, ok := strings.Cut(line, ":"); ok && strings.EqualFold(strings.TrimSpace(name), "from") {
			from = strings.TrimSpace(v)
			break
		}
	}
	if from == l.fromSeen {
		return
	}
	env := mailenv.Current()
	if env == nil || env.Core == nil {
		return // 設定を読み直している。次に描くときに
	}
	accts, err := env.Core.Accounts(context.Background()) // 設定から返すだけで、通信しない
	if err != nil {
		return
	}
	l.fromSeen = from
	as := compose.ParseAddresses(from)
	if len(as) != 1 {
		return
	}
	a, ok := compose.AccountByAddress(accts, as[0].Address, l.meta.Auto.Account)
	if !ok || a.ID == l.meta.Auto.Account {
		return
	}
	old := l.Text()
	text, st, err := applyDefaults(env, old, *l.meta.Auto, a.ID)
	if st == nil {
		l.fromSeen = "" // ヘッダに誤りがある。直ってから
		return
	}
	if serr := l.setText(text); serr != nil {
		ui.ShowError(i18n.T("compose.op.create"), serr)
		return
	}
	l.meta.Auto = st
	l.saveMeta()
	switch {
	case err != nil:
		ui.ShowError(i18n.T("compose.op.signature"), err)
	case text != old:
		name := a.DisplayName
		if name == "" {
			name = string(a.ID)
		}
		ui.Echo(i18n.T("compose.auto.switched", "account", name))
	}
}

// signatureChoice は選ぶ署名（block が空なら署名なし）。
type signatureChoice struct{ name, block string }

// InsertSignature（C-c C-w）は署名を選んで、カーソルの所に入れる。設定の署名がもう入っていれば外す
// （署名は 1 つだけ）。カーソルがヘッダにあれば、入っている署名の場所か、初めから入れる署名と同じ場所に
// 入れる。手で書いた署名には触れない。
func (l *Leaf) InsertSignature() {
	if !l.ownsBuffer() || !l.editable() {
		return
	}
	env := mailenv.Current()
	if env == nil || len(env.Signatures) == 0 {
		ui.Echo(i18n.T("compose.signature.unset"))
		return
	}
	var blocks []string
	items := []ui.PickItem{}
	for _, s := range env.Signatures {
		b, err := signatureBlock(env, s.Name)
		if err != nil {
			items = append(items, ui.PickItem{Label: s.Name, Disabled: err.Error()})
			continue
		}
		blocks = append(blocks, b)
		_, text, _ := strings.Cut(b, "\n")
		items = append(items, ui.PickItem{Label: s.Name + firstLine(text), Value: signatureChoice{s.Name, b}})
	}
	if l.meta.Auto != nil {
		blocks = append(blocks, l.meta.Auto.Signature)
	}
	items = append(items, ui.PickItem{Label: i18n.T("compose.signature.none"), Value: signatureChoice{}})
	gen := l.gen
	ui.Pick.Pick(ui.PickRequest{
		Prompt: i18n.T("compose.signature.prompt"),
		Items:  filterItems(items),
		Done: func(it ui.PickItem) {
			if c, ok := it.Value.(signatureChoice); ok && gen == l.gen && l.ownsBuffer() && l.editable() {
				l.putSignature(c, blocks)
			}
		},
	})
}

// firstLine は、飾りの行（=== など）でない最初の行を、一覧の名前の後に見せる形で返す。
func firstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if t := strings.TrimSpace(line); strings.Trim(t, "-=_*+~#・─━＝－") != "" {
			return "  " + t
		}
	}
	return ""
}

// filterItems は、打った文字を含む項目に絞る（大文字・小文字は区別しない）。
func filterItems(items []ui.PickItem) func(string) []ui.PickItem {
	return func(f string) []ui.PickItem {
		f = strings.ToLower(strings.TrimSpace(f))
		var out []ui.PickItem
		for _, it := range items {
			if strings.Contains(strings.ToLower(it.Label), f) {
				out = append(out, it)
			}
		}
		return out
	}
}

func (l *Leaf) putSignature(c signatureChoice, known []string) {
	e, ok := newDraftText(l.Text())
	if !ok {
		l.parse(false) // 誤りの行に移して知らせる
		return
	}
	a, b := -1, -1
	for _, k := range known { // 一方が他方の始まりなら、長いほう
		if x, y := signatureLines(e.body, k); x > a || x >= 0 && x == a && y > b {
			a, b = x, y
		}
	}
	text := l.Text()
	_, _, bodyLine, _ := splitDraft(text)
	pos := l.GetRowsPos()
	row := pos.RowIndex - bodyLine
	lines := strings.Split(e.body, "\n")
	switch {
	case c.block == "" && a < 0: // 外すものが無い
	case a >= 0 && (row < 0 || c.block == ""):
		e.body = replaceSignature(lines, a, b, c.block)
	case row < 0:
		quote := ""
		if l.meta.Auto != nil {
			quote = l.meta.Auto.Quote
		}
		e.body = defaultSignature(lines, quote, c.block)
	default:
		e.body, row = signatureAt(lines, row, pos.ColIndex, a, b, c.block)
	}
	if err := l.setText(e.String()); err != nil {
		ui.ShowError(i18n.T("compose.op.signature"), err)
		return
	}
	if row >= 0 && c.block != "" {
		all := strings.Split(l.Text(), "\n")
		r := min(row+bodyLine, len(all)-1)
		l.SetRowsPos(editbuffer.RowsPos{RowIndex: r, ColIndex: min(pos.ColIndex, len(all[r]))})
	}
	if l.meta.Auto != nil {
		st := *l.meta.Auto
		st.Signature, st.Chosen = c.block, true
		l.meta.Auto = &st
		if !l.saving { // 保存中なら、終わったときに書く
			l.saveMeta()
		}
	}
	if c.block == "" {
		ui.Echo(i18n.T("compose.signature.removed"))
		return
	}
	ui.Echo(i18n.T("compose.signature.inserted", "name", c.name))
}
