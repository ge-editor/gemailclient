package mailcomposeleaf

import (
	"context"
	"errors"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ge-editor/editorleaf"
	"github.com/ge-editor/editorleaf/editbuffer"

	"github.com/ge-editor/gemailclient/addressbook"
	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/addrhist"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/compose"
)

// 宛先の補完（案 A）：ge の補完（editorleaf の LanguageService と ge の補完の一覧）に、下書きの
// To・Cc・Bcc・Reply-To の行でだけアドレス帳の候補を返すものを差し込む。それ以外の所と、
// 下書きでないバッファは ge の LSP（inner）にそのまま回す。
//
// 候補は、宛先を書いている所（前の「,」かヘッダの「:」の後からカーソルまで）を含む連絡先の
// アドレス（1 人に複数あればそれぞれ）と、タグ（グループ。選ぶと全員を入れる）。同じヘッダに
// もうあるアドレスは出さない。「,」「@」を打つと自動で出し、F3（ge の補完）と C-c Tab で出せる。
//
// From の行ではアカウントのアドレスを候補にする（fromItems）。差出人は 1 つなので、選ぶと行の中身を
// 置き換える。送るアカウントは From のアドレスで決まる（parseDraft・setAccount）。

// WrapLanguageService は inner（ge の LSP）に宛先の補完を足した LanguageService を返す。
// ge の main パッケージ（cmd/gemail の overlay）が editorleaf.SetLanguageService に渡す。
func WrapLanguageService(inner editorleaf.LanguageService) editorleaf.LanguageService {
	return &addrService{inner: inner}
}

type addrService struct {
	inner editorleaf.LanguageService
}

var errNoService = errors.New("no language service")

// maxAddrItems は候補の数の上限（多すぎると一覧の作成が重い。打てば絞れる）。
const maxAddrItems = 200

func (s *addrService) Hover(eb *editbuffer.EditBuffer, pos editbuffer.RowsPos, done func(string, error)) {
	if s.inner == nil {
		done("", errNoService)
		return
	}
	s.inner.Hover(eb, pos, done)
}

func (s *addrService) Definition(eb *editbuffer.EditBuffer, pos editbuffer.RowsPos, done func([]editorleaf.Location, error)) {
	if s.inner == nil {
		done(nil, errNoService)
		return
	}
	s.inner.Definition(eb, pos, done)
}

func (s *addrService) References(eb *editbuffer.EditBuffer, pos editbuffer.RowsPos, done func([]editorleaf.Location, error)) {
	if s.inner == nil {
		done(nil, errNoService)
		return
	}
	s.inner.References(eb, pos, done)
}

func (s *addrService) DocumentSymbols(eb *editbuffer.EditBuffer, done func([]editorleaf.Symbol, error)) {
	if s.inner == nil {
		done(nil, errNoService)
		return
	}
	s.inner.DocumentSymbols(eb, done)
}

func (s *addrService) WorkspaceSymbols(eb *editbuffer.EditBuffer, query string, done func([]editorleaf.Symbol, error)) {
	if s.inner == nil {
		done(nil, errNoService)
		return
	}
	s.inner.WorkspaceSymbols(eb, query, done)
}

func (s *addrService) CodeActions(eb *editbuffer.EditBuffer, start, end editbuffer.RowsPos, done func([]editorleaf.CodeAction, int, error)) {
	if s.inner == nil {
		done(nil, 0, errNoService)
		return
	}
	s.inner.CodeActions(eb, start, end, done)
}

func (s *addrService) Format(eb *editbuffer.EditBuffer, done func(editorleaf.FormatResult, error)) {
	if s.inner == nil {
		done(editorleaf.FormatResult{}, errNoService)
		return
	}
	s.inner.Format(eb, done)
}

func (s *addrService) Rename(eb *editbuffer.EditBuffer, pos editbuffer.RowsPos, newName string, done func(*editorleaf.WorkspaceEdit, error)) {
	if s.inner == nil {
		done(nil, errNoService)
		return
	}
	s.inner.Rename(eb, pos, newName, done)
}

func (s *addrService) Complete(eb *editbuffer.EditBuffer, pos editbuffer.RowsPos, done func([]editorleaf.CompletionItem, error)) {
	if items, ok := draftCompletion(eb, pos, false); ok {
		done(items, nil)
		return
	}
	if s.inner == nil {
		done(nil, errNoService)
		return
	}
	s.inner.Complete(eb, pos, done)
}

// HasLanguageServer：下書きは LSP を持たない（整形・改名を頼まない）。ほかは inner に聞く。
func (s *addrService) HasLanguageServer(eb *editbuffer.EditBuffer) bool {
	if isDraftBuffer(eb) || s.inner == nil {
		return false
	}
	if c, ok := s.inner.(editorleaf.LanguageServerChecker); ok {
		return c.HasLanguageServer(eb)
	}
	return true
}

// CompletionTriggerCharacters：下書きでは「,」「, 」「@」で宛先の補完を出す（宛先の行でなければ
// 候補が無いので何も出ない）。「, 」は、「,」の後の空白で一覧が閉じても続けて出すため。ほかは inner のもの。
func (s *addrService) CompletionTriggerCharacters(eb *editbuffer.EditBuffer) []string {
	if isDraftBuffer(eb) {
		return []string{",", ", ", "@"}
	}
	if t, ok := s.inner.(editorleaf.CompletionTriggerer); ok {
		return t.CompletionTriggerCharacters(eb)
	}
	return nil
}

func (s *addrService) CompleteTriggered(eb *editbuffer.EditBuffer, pos editbuffer.RowsPos, trigger string, done func([]editorleaf.CompletionItem, error)) {
	if isDraftBuffer(eb) {
		items, _ := draftCompletion(eb, pos, true)
		done(items, nil)
		return
	}
	if t, ok := s.inner.(editorleaf.CompletionTriggerer); ok {
		t.CompleteTriggered(eb, pos, trigger, done)
		return
	}
	done(nil, nil)
}

func isDraftBuffer(eb *editbuffer.EditBuffer) bool {
	return eb != nil && IsDraftFile(eb.GetPath())
}

// draftCompletion は下書きの宛先・差出人の行での候補。ok が false ならそれらの行ではない（inner に回す）。
// auto は文字を打って自動で出すとき。
func draftCompletion(eb *editbuffer.EditBuffer, pos editbuffer.RowsPos, auto bool) ([]editorleaf.CompletionItem, bool) {
	if !isDraftBuffer(eb) {
		return nil, false
	}
	rows := eb.Rows()
	if rows == nil {
		return nil, false
	}
	lines := make([]string, len(*rows))
	for i, r := range *rows {
		lines[i] = string(r)
	}
	if s, ok := senderSite(lines, pos); ok {
		var accts []mailcore.Account
		if env := mailenv.Current(); env != nil && env.Core != nil {
			accts, _ = env.Core.Accounts(context.Background()) // 設定から返すだけで、通信しない
		}
		return fromItems(accts, s, auto), true
	}
	site, ok := addressSite(lines, pos)
	if !ok {
		return nil, false
	}
	book, _ := mailenv.Contacts()
	return addressItems(book, site), true
}

// site は宛先を書いている所。
type site struct {
	header string // 小文字（to・cc・bcc・reply-to）
	row    int
	start  int    // 書きかけの宛先の始まり（バイト）
	end    int    // カーソル
	token  string // [start, end) の文字（前後の空白を除く）
	have   map[string]bool
}

var addressHeaders = map[string]bool{"to": true, "cc": true, "bcc": true, "reply-to": true}

// addressSite は pos が宛先のヘッダ（続きの行を含む）の上なら、その所を返す。
func addressSite(lines []string, pos editbuffer.RowsPos) (site, bool) {
	if pos.RowIndex >= len(lines) {
		return site{}, false
	}
	// ヘッダの部分（最初の空行まで）か
	for i := 0; i <= pos.RowIndex; i++ {
		if strings.TrimSpace(lines[i]) == "" {
			return site{}, false
		}
	}
	first := pos.RowIndex
	for first > 0 && (lines[first][0] == ' ' || lines[first][0] == '\t') {
		first--
	}
	name, _, ok := strings.Cut(lines[first], ":")
	if !ok {
		return site{}, false
	}
	name = strings.ToLower(strings.TrimSpace(name))
	if !addressHeaders[name] {
		return site{}, false
	}
	line := lines[pos.RowIndex]
	col := min(pos.ColIndex, len(line))
	from := 0
	if pos.RowIndex == first {
		from = strings.IndexByte(line, ':') + 1
		if col < from {
			return site{}, false // ヘッダの名前の上
		}
	}
	// 引用符の外の最後の「,」「;」の後から
	start := from
	quoted := false
	for i := from; i < col; i++ {
		switch line[i] {
		case '"':
			quoted = !quoted
		case ',', ';':
			if !quoted {
				start = i + 1
			}
		}
	}
	for start < col && (line[start] == ' ' || line[start] == '\t') {
		start++
	}
	// 同じヘッダにもうあるアドレス（書きかけのものは除く）
	var value strings.Builder
	for i := first; i < len(lines) && (i == first || lines[i] != "" && (lines[i][0] == ' ' || lines[i][0] == '\t')); i++ {
		l := lines[i]
		if i == first {
			l = l[strings.IndexByte(l, ':')+1:]
		}
		if i == pos.RowIndex {
			l = line[:start] + line[col:]
			if i == first {
				l = l[from:]
			}
		}
		value.WriteString(l + ", ")
	}
	have := map[string]bool{}
	for _, a := range compose.ParseAddresses(value.String()) {
		have[strings.ToLower(a.Address)] = true
	}
	return site{header: name, row: pos.RowIndex, start: start, end: col, token: strings.TrimSpace(line[start:col]), have: have}, true
}

// addressItems は site の書きかけに合う連絡先のアドレスとタグ。
func addressItems(book *addressbook.Book, s site) []editorleaf.CompletionItem {
	edit := func(text string) editorleaf.TextEdit {
		return editorleaf.TextEdit{
			Start:   editbuffer.RowsPos{RowIndex: s.row, ColIndex: s.start},
			End:     editbuffer.RowsPos{RowIndex: s.row, ColIndex: s.end},
			NewText: text,
		}
	}
	var contacts []addressbook.Contact
	if book != nil {
		contacts = book.Search(s.token)
	}
	sort.SliceStable(contacts, func(i, j int) bool {
		return strings.ToLower(contacts[i].DisplayName()+contacts[i].Primary()) < strings.ToLower(contacts[j].DisplayName()+contacts[j].Primary())
	})
	var items []editorleaf.CompletionItem
	for _, c := range contacts {
		addrs := []string{c.Primary()}
		for _, e := range c.Emails {
			if e.Address != addrs[0] {
				addrs = append(addrs, e.Address)
			}
		}
		for _, a := range addrs {
			if a == "" || s.have[strings.ToLower(a)] {
				continue
			}
			text := compose.FormatAddress(mailcore.Address{Name: c.DisplayName(), Address: a})
			items = append(items, editorleaf.CompletionItem{
				Label:  text,
				Detail: strings.Join(c.Categories, ", "),
				Filter: strings.Join([]string{c.Name, a, c.Org, strings.Join(c.Categories, " ")}, " "),
				Edit:   edit(text),
			})
			if len(items) >= maxAddrItems {
				return items
			}
		}
	}
	// 送受信の履歴（アドレス帳に無いもの）：使った回数の多い順、同じなら新しい順
	tok := strings.ToLower(s.token)
	var hist []addrhist.Entry
	if !strings.HasPrefix(s.token, "#") { // 「#」はタグだけ
		hist = addrhist.Entries()
	}
	for _, h := range hist {
		if s.have[strings.ToLower(h.Address)] || tok != "" && !strings.Contains(strings.ToLower(h.Name+" "+h.Address), tok) {
			continue
		}
		if book != nil {
			if _, ok := book.Find(h.Address); ok {
				continue
			}
		}
		text := compose.FormatAddress(mailcore.Address{Name: h.Name, Address: h.Address})
		items = append(items, editorleaf.CompletionItem{
			Label:  text,
			Kind:   i18n.T("compose.complete.history"),
			Detail: i18n.T("compose.complete.used", "sent", h.Sent, "received", h.Received),
			Filter: h.Name + " " + h.Address,
			Edit:   edit(text),
		})
		if len(items) >= maxAddrItems {
			return items
		}
	}
	if book == nil {
		return items
	}
	// タグ（グループ）：選ぶと、まだ無いメンバーを全員入れる
	q := strings.ToLower(strings.TrimPrefix(s.token, "#"))
	for _, tag := range book.Tags() {
		if q != "" && !strings.Contains(strings.ToLower(tag), q) {
			continue
		}
		var add []string
		seen := map[string]bool{}
		for _, c := range book.WithTag(tag) {
			p := strings.ToLower(c.Primary())
			if p == "" || s.have[p] || seen[p] {
				continue
			}
			seen[p] = true
			add = append(add, compose.FormatAddress(mailcore.Address{Name: c.DisplayName(), Address: c.Primary()}))
		}
		if len(add) == 0 {
			continue
		}
		items = append(items, editorleaf.CompletionItem{
			Label:  "#" + tag,
			Kind:   i18n.T("compose.complete.group"),
			Detail: i18n.Tn("compose.complete.members", len(add)),
			Filter: "#" + tag + " " + tag,
			Edit:   edit(strings.Join(add, ", ")),
		})
	}
	return items
}

// fromSite は From の行（続きの行を含む）。
type fromSite struct {
	start, end editbuffer.RowsPos // 差出人の書いてある範囲（「:」と空白の後から、最後の行の終わりまで）
	value      string             // 書いてある差出人
	token      string             // その始まりからカーソルまで（前後の空白を除く）
	word       string             // カーソルの直前の単語（ge の補完の一覧の、初めの絞り込み）
	space      bool               // 「:」の後に空白が無い
}

// senderSite は pos が From のヘッダ（続きの行を含む）の上なら、その所を返す。差出人は 1 つだけで
// 行ごと置き換えるので、カーソルは行のどこ（ヘッダの名前の上）でもよい。
func senderSite(lines []string, pos editbuffer.RowsPos) (fromSite, bool) {
	if pos.RowIndex >= len(lines) {
		return fromSite{}, false
	}
	for i := 0; i <= pos.RowIndex; i++ {
		if strings.TrimSpace(lines[i]) == "" {
			return fromSite{}, false // 本文
		}
	}
	continued := func(i int) bool {
		return i < len(lines) && strings.TrimSpace(lines[i]) != "" && (lines[i][0] == ' ' || lines[i][0] == '\t')
	}
	first := pos.RowIndex
	for first > 0 && continued(first) {
		first--
	}
	name, _, ok := strings.Cut(lines[first], ":")
	if !ok || !strings.EqualFold(strings.TrimSpace(name), "from") {
		return fromSite{}, false
	}
	last := first
	for continued(last + 1) {
		last++
	}
	col := len(name) + 1
	start := col
	for start < len(lines[first]) && (lines[first][start] == ' ' || lines[first][start] == '\t') {
		start++
	}
	cur := min(pos.ColIndex, len(lines[pos.RowIndex]))
	var value, token []string
	for i := first; i <= last; i++ {
		from := 0
		if i == first {
			from = start
		}
		value = append(value, strings.TrimSpace(lines[i][from:]))
		switch {
		case i < pos.RowIndex:
			token = append(token, strings.TrimSpace(lines[i][from:]))
		case i == pos.RowIndex && cur > from:
			token = append(token, strings.TrimSpace(lines[i][from:cur]))
		}
	}
	head := lines[pos.RowIndex][:cur]
	w := len(head)
	for w > 0 {
		r, n := utf8.DecodeLastRuneInString(head[:w])
		if r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			break
		}
		w -= n
	}
	return fromSite{
		start: editbuffer.RowsPos{RowIndex: first, ColIndex: start},
		end:   editbuffer.RowsPos{RowIndex: last, ColIndex: len(lines[last])},
		value: strings.TrimSpace(strings.Join(value, " ")), token: strings.TrimSpace(strings.Join(token, " ")),
		word: head[w:], space: start == col,
	}, true
}

// fromItems は差出人にできるアカウントのアドレス。書きかけに合うものを出す。書きかけでない（もう
// アカウントのアドレスがある）か、合うものが無ければ全部を出す（自動で出すときは合うものだけ）。
// 今の差出人は出さないので、アカウントが 2 つなら、ge の補完はもう一方をそのまま入れる。
func fromItems(accts []mailcore.Account, s fromSite, auto bool) []editorleaf.CompletionItem {
	var cur mailcore.Account
	known := false
	if as := compose.ParseAddresses(s.value); len(as) == 1 {
		cur, known = compose.AccountByAddress(accts, as[0].Address, "")
	}
	items := func(token string) []editorleaf.CompletionItem {
		var out []editorleaf.CompletionItem
		seen := map[mailcore.AccountID]bool{}
		for _, a := range accts {
			// 同じアドレスのアカウントは From では選び分けられないので、1 つだけ出す
			u, ok := compose.AccountByAddress(accts, a.Address.Address, "")
			if !ok || seen[u.ID] || known && u.ID == cur.ID {
				continue
			}
			text := compose.FormatAddress(a.Address)
			filter := strings.Join([]string{text, a.DisplayName, string(a.ID)}, " ")
			if !strings.Contains(strings.ToLower(filter), strings.ToLower(token)) {
				continue
			}
			seen[u.ID] = true
			if token == "" && s.word != "" {
				filter += " " + s.word // 一覧はカーソルの前の単語で絞られるので、残るようにする
			}
			detail := a.DisplayName
			if detail == "" {
				detail = string(a.ID)
			}
			ins := text
			if s.space {
				ins = " " + text
			}
			out = append(out, editorleaf.CompletionItem{Label: text, Kind: i18n.T("compose.complete.account"), Detail: detail,
				Filter: filter, Edit: editorleaf.TextEdit{Start: s.start, End: s.end, NewText: ins}})
		}
		return out
	}
	if auto {
		if known {
			return nil
		}
		return items(s.token)
	}
	if !known && s.token != "" {
		if out := items(s.token); len(out) > 0 {
			return out
		}
	}
	return items("")
}
