// Package rules は自動振り分けの規則（rules.toml）の読み込みと評価。
//
// 同じ規則を、imapprovider（POP3 で取り込んだとき）と gemail（外部 IMAP の新着・一括適用）の両方が使う。
// このパッケージは規則を読み、1 通のメール（Message）にどの動作（Actions）をするかを決めるだけで、
// メールを動かすのは呼ぶ側。
//
// 形式（~/.config/<メールの名前>/rules.toml）：
//
//	[[rule]]
//	name = "請求書"                       # 表示とログ用（省略可）
//	account = "home"                     # 当てるアカウント（必須。["home", "work"] と並べるか、"*" ですべて）
//	match = "all"                        # if の条件を全部（all、既定）か、どれか 1 つ（any）
//	stop = true                          # 合ったら後の規則を見ない
//	[rule.if]
//	from = ["*@billing.example.jp"]       # 項目の中の値はどれか 1 つに合えばよい
//	subject = ["請求", "invoice"]
//	body = ["ご請求金額"]
//	[[rule.if.header]]
//	name = "List-Id"
//	value = "*<dev.lists.example.jp>"
//	[rule.unless]                        # どれか 1 つに合えば、この規則は合わない
//	subject = ["re:^(Re|Fwd):"]
//	[rule.then]
//	move = "仕事/請求"                    # 移動先（階層は / で区切る）
//	seen = true                          # 既読にする（false で未読のまま、省略で変えない）
//	flagged = true                       # フラグ
//	keywords = ["$billing"]              # キーワード
//
// 値の書き方：`re:` で始まれば正規表現（大文字小文字を区別しない）、`*` か `?` を含めばワイルドカード
// （値全体に合わせる）、それ以外は部分一致（大文字小文字を区別しない）。from・to・cc はアドレスと表示名の
// それぞれに合わせ、どちらかに合えばよい。body も 1 つの条件で、ほかの項目と同じく match に従う。
package rules

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
)

// FileName は規則のファイル名。
const FileName = "rules.toml"

// DefaultPath は既定の場所（<UserConfigDir>/<name>/rules.toml）。name はメールの名前（既定 gemail）。
func DefaultPath(name string) (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	if name == "" {
		name = "gemail"
	}
	return filepath.Join(dir, name, FileName), nil
}

// File は rules.toml の中身（読んだまま）。
type File struct {
	Rule []RuleConfig `toml:"rule"`
}

// RuleConfig は [[rule]] 1 つ。
type RuleConfig struct {
	Name    string     `toml:"name"`
	Account Accounts   `toml:"account"` // 必須
	Match   string     `toml:"match"`   // all（既定）/ any
	Stop    bool       `toml:"stop"`
	If      Conditions `toml:"if"`
	Unless  Conditions `toml:"unless"`
	Then    Then       `toml:"then"`
}

// AllAccounts は、すべてのアカウントに当てる規則の account。
const AllAccounts = "*"

// Accounts は規則を当てるアカウント（文字列 1 つでも配列でも書ける）。
type Accounts []string

// UnmarshalTOML は toml.Unmarshaler を実装する。
func (a *Accounts) UnmarshalTOML(v any) error {
	l, err := strings1(v)
	if err != nil {
		return fmt.Errorf("account: %w", err)
	}
	*a = l
	return nil
}

// Has は id のアカウントに当てるなら true。
func (a Accounts) Has(id string) bool {
	return slices.ContainsFunc(a, func(x string) bool { x = strings.TrimSpace(x); return x == AllAccounts || x == id })
}

// Conditions は条件。項目ごとの値はどれか 1 つに合えばよい。
type Conditions struct {
	From    []string     `toml:"from"`
	To      []string     `toml:"to"`
	Cc      []string     `toml:"cc"`
	ToOrCc  []string     `toml:"to_or_cc"`
	Subject []string     `toml:"subject"`
	Body    []string     `toml:"body"`
	Header  []HeaderCond `toml:"header"`
}

// HeaderCond は任意のヘッダの条件。Value が空なら、そのヘッダがあれば合う。
type HeaderCond struct {
	Name  string   `toml:"name"`
	Value []string `toml:"value"`
}

// UnmarshalTOML は value を文字列 1 つでも配列でも書けるようにする。
func (h *HeaderCond) UnmarshalTOML(v any) error {
	m, ok := v.(map[string]any)
	if !ok {
		return errors.New("header: must be a table with name and value")
	}
	for k, x := range m {
		switch k {
		case "name":
			s, ok := x.(string)
			if !ok {
				return errors.New("header: name must be a string")
			}
			h.Name = s
		case "value":
			vs, err := strings1(x)
			if err != nil {
				return fmt.Errorf("header: value: %w", err)
			}
			h.Value = vs
		default:
			return fmt.Errorf("header: unknown key %q", k)
		}
	}
	return nil
}

func strings1(x any) ([]string, error) {
	switch v := x.(type) {
	case string:
		return []string{v}, nil
	case []any:
		out := make([]string, 0, len(v))
		for _, e := range v {
			s, ok := e.(string)
			if !ok {
				return nil, errors.New("must be strings")
			}
			out = append(out, s)
		}
		return out, nil
	}
	return nil, errors.New("must be a string or an array of strings")
}

// Then は合ったときの動作。
type Then struct {
	Move     string   `toml:"move"`
	Seen     *bool    `toml:"seen"`
	Flagged  *bool    `toml:"flagged"`
	Keywords []string `toml:"keywords"`
}

// Rules は検証済みの規則。ゼロ値は規則なし。
type Rules struct {
	list []*rule
}

// Len は規則の数。
func (r *Rules) Len() int {
	if r == nil {
		return 0
	}
	return len(r.list)
}

type rule struct {
	name    string
	account Accounts
	any     bool
	stop    bool
	cond    []cond // if
	unless  []cond
	then    Then
}

// Load はファイルを読んで検証する。ファイルが無ければ規則なし（エラーにしない）。知らないキーはエラー。
func Load(path string) (*Rules, error) {
	var f File
	md, err := toml.DecodeFile(path, &f)
	if errors.Is(err, os.ErrNotExist) {
		return &Rules{}, nil
	}
	if err != nil {
		return nil, err
	}
	if und := md.Undecoded(); len(und) > 0 {
		return nil, fmt.Errorf("%s: unknown keys %v", path, und)
	}
	r, err := Compile(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return r, nil
}

// Parse は文字列から読む（テストと設定の確認用）。
func Parse(s string) (*Rules, error) {
	var f File
	md, err := toml.Decode(s, &f)
	if err != nil {
		return nil, err
	}
	if und := md.Undecoded(); len(und) > 0 {
		return nil, fmt.Errorf("unknown keys %v", und)
	}
	return Compile(f)
}

var keywordRe = regexp.MustCompile(`^\$?[A-Za-z0-9_.-]+$`)

// Compile は読んだ規則を検証して、評価できる形にする。
func Compile(f File) (*Rules, error) {
	out := &Rules{}
	for i, rc := range f.Rule {
		where := fmt.Sprintf("rule %d", i+1)
		if rc.Name != "" {
			where += fmt.Sprintf(" (%s)", rc.Name)
		}
		r := &rule{name: rc.Name, account: rc.Account, stop: rc.Stop, then: rc.Then}
		if len(rc.Account) == 0 || slices.ContainsFunc(rc.Account, func(a string) bool { return strings.TrimSpace(a) == "" }) {
			return nil, fmt.Errorf(`%s: account is required (an account id, a list of ids, or "*" for all)`, where)
		}
		switch strings.ToLower(strings.TrimSpace(rc.Match)) {
		case "", "all":
		case "any":
			r.any = true
		default:
			return nil, fmt.Errorf("%s: match must be all or any: %q", where, rc.Match)
		}
		var err error
		if r.cond, err = compileConds(rc.If); err != nil {
			return nil, fmt.Errorf("%s: if: %w", where, err)
		}
		if r.unless, err = compileConds(rc.Unless); err != nil {
			return nil, fmt.Errorf("%s: unless: %w", where, err)
		}
		if len(r.cond) == 0 {
			return nil, fmt.Errorf("%s: no condition in [rule.if]", where)
		}
		t := &r.then
		t.Move = strings.Trim(strings.TrimSpace(t.Move), "/")
		if strings.Contains(t.Move, "//") {
			return nil, fmt.Errorf("%s: move: empty level in %q", where, t.Move)
		}
		for _, k := range t.Keywords {
			if !keywordRe.MatchString(k) {
				return nil, fmt.Errorf("%s: keywords: not a keyword name: %q", where, k)
			}
		}
		if t.Move == "" && t.Seen == nil && t.Flagged == nil && len(t.Keywords) == 0 {
			return nil, fmt.Errorf("%s: no action in [rule.then]", where)
		}
		out.list = append(out.list, r)
	}
	return out, nil
}

// cond は条件 1 つ（項目と、どれかに合えばよい値）。
type cond struct {
	field  string // from / to / cc / to_or_cc / subject / header / body
	header string // field が header のときのヘッダ名
	pats   []pattern
}

func compileConds(c Conditions) ([]cond, error) {
	var out []cond
	add := func(field string, vals []string) error {
		if len(vals) == 0 {
			return nil
		}
		ps, err := compilePatterns(vals)
		if err != nil {
			return fmt.Errorf("%s: %w", field, err)
		}
		out = append(out, cond{field: field, pats: ps})
		return nil
	}
	for _, x := range []struct {
		f string
		v []string
	}{{"from", c.From}, {"to", c.To}, {"cc", c.Cc}, {"to_or_cc", c.ToOrCc}, {"subject", c.Subject}} {
		if err := add(x.f, x.v); err != nil {
			return nil, err
		}
	}
	for _, h := range c.Header {
		name := strings.TrimSpace(h.Name)
		if name == "" || strings.ContainsAny(name, ": \t") {
			return nil, fmt.Errorf("header: bad name %q", h.Name)
		}
		ps, err := compilePatterns(h.Value)
		if err != nil {
			return nil, fmt.Errorf("header %s: %w", name, err)
		}
		out = append(out, cond{field: "header", header: name, pats: ps})
	}
	// 本文は最後に見る：ほかの条件で結果が決まっていれば読まずに済む（順番で結果は変わらない）
	if err := add("body", c.Body); err != nil {
		return nil, err
	}
	return out, nil
}

// pattern は値 1 つ。
type pattern struct {
	re     *regexp.Regexp // 正規表現・ワイルドカード
	substr string         // 部分一致（小文字にしたもの）
}

func compilePatterns(vals []string) ([]pattern, error) {
	var out []pattern
	for _, v := range vals {
		switch {
		case strings.HasPrefix(v, "re:"):
			re, err := regexp.Compile("(?i)" + v[3:])
			if err != nil {
				return nil, fmt.Errorf("bad regular expression %q: %w", v, err)
			}
			out = append(out, pattern{re: re})
		case strings.ContainsAny(v, "*?"):
			var b strings.Builder
			b.WriteString("(?is)^")
			for _, r := range v {
				switch r {
				case '*':
					b.WriteString(".*")
				case '?':
					b.WriteString(".")
				default:
					b.WriteString(regexp.QuoteMeta(string(r)))
				}
			}
			b.WriteString("$")
			out = append(out, pattern{re: regexp.MustCompile(b.String())})
		case v == "":
			return nil, errors.New("empty value")
		default:
			out = append(out, pattern{substr: strings.ToLower(v)})
		}
	}
	return out, nil
}

func (p pattern) match(s string) bool {
	if p.re != nil {
		return p.re.MatchString(s)
	}
	return strings.Contains(strings.ToLower(s), p.substr)
}

// Address はアドレス 1 つ（表示名とアドレス）。
type Address struct {
	Name    string
	Address string
}

// Message は規則を当てるメール 1 通の情報。Subject と表示名は復号した UTF-8。
type Message struct {
	Account string // アカウント ID（規則の account と比べる）
	From    []Address
	To      []Address
	Cc      []Address
	Subject string
	// Header は名前（大文字小文字を区別しない）でヘッダの値を返す（無ければ nil）。nil なら header の条件は合わない。
	Header func(name string) []string
	// Body は本文の文字（text/plain のもの、HTML のタグを除いたもの）を返す。body の条件の結果が要るときに
	// 1 通につき 1 度だけ呼ぶ。nil なら body の条件は合わない。
	Body func() []string
}

// body は本文を 1 度だけ読んで覚える。
type body struct {
	read   func() []string
	loaded bool
	texts  []string
	lower  []string // 部分一致用：小文字にしたものと、行の折り返しをつないだもの
}

func (b *body) load() {
	if b.loaded {
		return
	}
	b.loaded = true
	if b.read == nil {
		return
	}
	b.texts = b.read()
	for _, t := range b.texts {
		l := strings.ToLower(t)
		b.lower = append(b.lower, l, unfold(l))
	}
}

func (b *body) matches(ps []pattern) bool {
	b.load()
	for _, p := range ps {
		if p.re != nil {
			if slices.ContainsFunc(b.texts, p.re.MatchString) {
				return true
			}
			continue
		}
		if slices.ContainsFunc(b.lower, func(t string) bool { return strings.Contains(t, p.substr) }) {
			return true
		}
	}
	return false
}

// unfold は行をつなぐ。折り返しで分かれた語にも合うように、日本語どうしは詰め、ほかは空白 1 つにする。
// 空行（段落の切れ目）はつながない。
func unfold(s string) string {
	var out strings.Builder
	var last rune // 前の行の最後の文字（空行の後は 0）
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			last = 0
			continue
		}
		first, _ := utf8.DecodeRuneInString(line)
		switch {
		case out.Len() == 0:
		case last == 0:
			out.WriteString("\n\n")
		case last < utf8.RuneSelf || first < utf8.RuneSelf:
			out.WriteByte(' ')
		}
		out.WriteString(line)
		last, _ = utf8.DecodeLastRuneInString(line)
	}
	return out.String()
}

// Actions は当てた結果。
type Actions struct {
	Move     string   // 移動先（空なら移動しない）。最初に合った move を使う
	Seen     *bool    // 後に合った規則が上書きする
	Flagged  *bool    // 同上
	Keywords []string // 合った規則の全部（重複なし）
	Matched  []string // 合った規則の名前（名前が無ければ "rule N"）
}

// Empty は何もしないなら true。
func (a Actions) Empty() bool {
	return a.Move == "" && a.Seen == nil && a.Flagged == nil && len(a.Keywords) == 0
}

// Apply は規則を上から順に当てる。stop の規則に合ったら、そこで止める。
func (r *Rules) Apply(m Message) Actions {
	var a Actions
	if r == nil {
		return a
	}
	b := &body{read: m.Body}
	for i, ru := range r.list {
		if !ru.account.Has(m.Account) {
			continue
		}
		if !ru.matches(m, b) {
			continue
		}
		name := ru.name
		if name == "" {
			name = fmt.Sprintf("rule %d", i+1)
		}
		a.Matched = append(a.Matched, name)
		t := ru.then
		if a.Move == "" {
			a.Move = t.Move
		}
		if t.Seen != nil {
			v := *t.Seen
			a.Seen = &v
		}
		if t.Flagged != nil {
			v := *t.Flagged
			a.Flagged = &v
		}
		for _, k := range t.Keywords {
			if !contains(a.Keywords, k) {
				a.Keywords = append(a.Keywords, k)
			}
		}
		if ru.stop {
			break
		}
	}
	return a
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// matches は規則が合うか：if の条件が match のとおり（全部か、どれか 1 つ）で、unless のどれにも合わない。
// unless の本文の条件だけは最後に見る（読まずに決まることがあるため。順番で結果は変わらない）。
func (ru *rule) matches(m Message, b *body) bool {
	unless := func(isBody bool) bool {
		return slices.ContainsFunc(ru.unless, func(c cond) bool { return (c.field == "body") == isBody && c.matches(m, b) })
	}
	return !unless(false) && ru.condMatches(m, b) && !unless(true)
}

func (ru *rule) condMatches(m Message, b *body) bool {
	match := func(c cond) bool { return c.matches(m, b) }
	if ru.any {
		return slices.ContainsFunc(ru.cond, match)
	}
	return !slices.ContainsFunc(ru.cond, func(c cond) bool { return !match(c) })
}

func (c cond) matches(m Message, b *body) bool {
	switch c.field {
	case "from":
		return matchAddrs(c.pats, m.From)
	case "to":
		return matchAddrs(c.pats, m.To)
	case "cc":
		return matchAddrs(c.pats, m.Cc)
	case "to_or_cc":
		return matchAddrs(c.pats, m.To) || matchAddrs(c.pats, m.Cc)
	case "subject":
		return matchAny(c.pats, m.Subject)
	case "body":
		return b.matches(c.pats)
	case "header":
		if m.Header == nil {
			return false
		}
		vals := m.Header(c.header)
		if len(c.pats) == 0 {
			return len(vals) > 0
		}
		for _, v := range vals {
			if matchAny(c.pats, v) {
				return true
			}
		}
	}
	return false
}

func matchAny(ps []pattern, s string) bool {
	for _, p := range ps {
		if p.match(s) {
			return true
		}
	}
	return false
}

func matchAddrs(ps []pattern, as []Address) bool {
	for _, a := range as {
		if matchAny(ps, a.Address) || (a.Name != "" && matchAny(ps, a.Name)) {
			return true
		}
	}
	return false
}
