// Package addressbook はローカルの vCard（RFC 6350、4.0。3.0 も読める）のアドレス帳。
//
// 置き場所はディレクトリ（1 連絡先 1 ファイル、<UID>.vcf）か 1 つの .vcf ファイル（複数の連絡先）。
// グループと部署などの絞り込みはタグ（CATEGORIES）で表す。「営業部/1課」のように / で区切ると、
// 「営業部」で絞り込んだときに下のタグも含む。サーバーとの同期はしない。
//
// 知らないプロパティ（TEL 以外の ADR・PHOTO など）は読んだまま書き戻す。
package addressbook

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// Email はメールアドレス 1 つ。
type Email struct {
	Address string
	Type    string // "work"、"home" など（無ければ ""）
	Pref    int    // 1〜100、小さいほど優先。0 は指定なし
}

// Contact は連絡先 1 つ。
type Contact struct {
	UID        string
	Name       string // FN
	Emails     []Email
	Org        string
	Tel        []string
	Categories []string // タグ
	Note       string
	// Extra は知らないプロパティの行（折り返しを戻したもの）。そのまま書き戻す。
	Extra []string

	file string // 読んだ・書いたファイル
}

// File は連絡先のファイル（1 ファイルのアドレス帳ではその .vcf）。新しく作ったものは保存するまで ""。
func (c Contact) File() string { return c.file }

// DisplayName は宛先に書く名前（FN がアドレスそのものなら ""）。
func (c Contact) DisplayName() string {
	if c.HasAddress(c.Name) {
		return ""
	}
	return c.Name
}

// Primary は優先するアドレス（PREF が最も小さいもの、無ければ最初）。無ければ ""。
func (c Contact) Primary() string {
	best := -1
	for i, e := range c.Emails {
		if best < 0 || (e.Pref != 0 && (c.Emails[best].Pref == 0 || e.Pref < c.Emails[best].Pref)) {
			best = i
		}
	}
	if best < 0 {
		return ""
	}
	return c.Emails[best].Address
}

// HasAddress は addr（大文字小文字を区別しない）を持っていれば true。
func (c Contact) HasAddress(addr string) bool {
	for _, e := range c.Emails {
		if strings.EqualFold(e.Address, addr) {
			return true
		}
	}
	return false
}

// HasTag は tag を持つか、tag の下のタグ（tag/…）を持てば true（大文字小文字を区別しない）。
func (c Contact) HasTag(tag string) bool {
	tag = strings.ToLower(strings.Trim(strings.TrimSpace(tag), "/"))
	if tag == "" {
		return false
	}
	for _, t := range c.Categories {
		t = strings.ToLower(t)
		if t == tag || strings.HasPrefix(t, tag+"/") {
			return true
		}
	}
	return false
}

// AddTags はタグを足す（同じものは足さない）。足したら true。
func (c *Contact) AddTags(tags ...string) bool {
	changed := false
	for _, t := range tags {
		t = strings.Trim(strings.TrimSpace(t), "/")
		if t == "" {
			continue
		}
		dup := false
		for _, have := range c.Categories {
			if strings.EqualFold(have, t) {
				dup = true
				break
			}
		}
		if !dup {
			c.Categories = append(c.Categories, t)
			changed = true
		}
	}
	return changed
}

// ---- 読む ----

// Parse は vCard を読む（複数でもよい）。
func Parse(r io.Reader) ([]Contact, error) {
	lines, err := unfold(r)
	if err != nil {
		return nil, err
	}
	var out []Contact
	var cur *Contact
	for n, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		name, params, value, ok := splitProperty(line)
		if !ok {
			return nil, fmt.Errorf("line %d: not a vCard property: %q", n+1, line)
		}
		switch {
		case name == "BEGIN" && strings.EqualFold(value, "VCARD"):
			if cur != nil {
				return nil, fmt.Errorf("line %d: BEGIN:VCARD inside a vCard", n+1)
			}
			cur = &Contact{}
			continue
		case name == "END" && strings.EqualFold(value, "VCARD"):
			if cur == nil {
				return nil, fmt.Errorf("line %d: END:VCARD without BEGIN", n+1)
			}
			out = append(out, *cur)
			cur = nil
			continue
		}
		if cur == nil {
			return nil, fmt.Errorf("line %d: property outside a vCard", n+1)
		}
		switch name {
		case "VERSION", "PRODID", "REV":
			// 書くときに作り直す
		case "UID":
			cur.UID = value
		case "FN":
			cur.Name = unescape(value)
		case "EMAIL":
			e := Email{Address: strings.TrimSpace(unescape(value))}
			for _, t := range params["TYPE"] {
				switch lt := strings.ToLower(t); lt {
				case "internet", "x400":
				case "pref": // 3.0
					if e.Pref == 0 {
						e.Pref = 1
					}
				default:
					if e.Type == "" {
						e.Type = lt
					}
				}
			}
			if p, err := strconv.Atoi(first(params["PREF"])); err == nil && p > 0 {
				e.Pref = p
			}
			if e.Address != "" {
				cur.Emails = append(cur.Emails, e)
			}
		case "ORG":
			cur.Org = strings.Join(splitEscaped(value, ';'), " ")
		case "TEL":
			cur.Tel = append(cur.Tel, unescape(value))
		case "CATEGORIES":
			cur.AddTags(splitEscaped(value, ',')...)
		case "NOTE":
			cur.Note = unescape(value)
		default:
			cur.Extra = append(cur.Extra, line)
		}
	}
	if cur != nil {
		return nil, fmt.Errorf("vCard without END:VCARD")
	}
	return out, nil
}

func first(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

// unfold は行を読み、折り返し（次の行が空白で始まる）を戻す。
func unfold(r io.Reader) ([]string, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	var lines []string
	for sc.Scan() {
		l := strings.TrimSuffix(sc.Text(), "\r")
		if len(lines) == 0 {
			l = strings.TrimPrefix(l, "\ufeff")
		}
		if (strings.HasPrefix(l, " ") || strings.HasPrefix(l, "\t")) && len(lines) > 0 {
			lines[len(lines)-1] += l[1:]
			continue
		}
		lines = append(lines, l)
	}
	return lines, sc.Err()
}

// splitProperty は「group.NAME;P=a,b;Q=c:value」を分ける。名前と引数名は大文字にする。
func splitProperty(line string) (name string, params map[string][]string, value string, ok bool) {
	// 値の前の「:」を探す（引用符の中の : は飛ばす）
	inQ := false
	colon := -1
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '"':
			inQ = !inQ
		case ':':
			if !inQ {
				colon = i
			}
		}
		if colon >= 0 {
			break
		}
	}
	if colon <= 0 {
		return "", nil, "", false
	}
	head, value := line[:colon], line[colon+1:]
	parts := splitQuoted(head, ';')
	name = strings.ToUpper(parts[0])
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		name = name[i+1:]
	}
	params = map[string][]string{}
	for _, p := range parts[1:] {
		k, v, has := strings.Cut(p, "=")
		k = strings.ToUpper(strings.TrimSpace(k))
		if !has { // 3.0 の「;WORK」
			params["TYPE"] = append(params["TYPE"], k)
			continue
		}
		for _, x := range splitQuoted(v, ',') {
			params[k] = append(params[k], strings.Trim(x, `"`))
		}
	}
	return name, params, value, name != ""
}

func splitQuoted(s string, sep byte) []string {
	var out []string
	inQ := false
	start := 0
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '"':
			inQ = !inQ
		case s[i] == sep && !inQ:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// splitEscaped は「\,」「\;」を区切りとみなさずに分け、それぞれの文字の逃がしを戻す。
func splitEscaped(s string, sep byte) []string {
	var out []string
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && i+1 < len(s):
			b.WriteByte('\\')
			b.WriteByte(s[i+1])
			i++
		case s[i] == sep:
			out = append(out, strings.TrimSpace(unescape(b.String())))
			b.Reset()
		default:
			b.WriteByte(s[i])
		}
	}
	return append(out, strings.TrimSpace(unescape(b.String())))
}

func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 'n', 'N':
				b.WriteByte('\n')
			default:
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func escape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, "\r\n", `\n`, "\n", `\n`, ",", `\,`, ";", `\;`)
	return r.Replace(s)
}

// ---- 書く ----

// Format は vCard 4.0 にする（CRLF、75 バイトで折り返す）。
func Format(cs ...Contact) []byte {
	var b bytes.Buffer
	for _, c := range cs {
		w := func(s string) { fold(&b, s) }
		w("BEGIN:VCARD")
		w("VERSION:4.0")
		if c.UID != "" {
			w("UID:" + c.UID)
		}
		w("FN:" + escape(c.Name))
		for _, e := range c.Emails {
			p := ""
			if e.Type != "" {
				p += ";TYPE=" + e.Type
			}
			if e.Pref > 0 {
				p += ";PREF=" + strconv.Itoa(e.Pref)
			}
			w("EMAIL" + p + ":" + e.Address)
		}
		if c.Org != "" {
			w("ORG:" + escape(c.Org))
		}
		for _, t := range c.Tel {
			w("TEL:" + escape(t))
		}
		if len(c.Categories) > 0 {
			cats := make([]string, len(c.Categories))
			for i, t := range c.Categories {
				cats[i] = escape(t)
			}
			w("CATEGORIES:" + strings.Join(cats, ","))
		}
		if c.Note != "" {
			w("NOTE:" + escape(c.Note))
		}
		for _, x := range c.Extra {
			w(x)
		}
		w("END:VCARD")
	}
	return b.Bytes()
}

// fold は 1 行を 75 バイトごとに折り返して書く（UTF-8 の文字の途中では切らない）。
func fold(b *bytes.Buffer, s string) {
	const max = 75
	lim := max
	for len(s) > lim {
		cut := lim
		for cut > 0 && !utf8Start(s[cut]) {
			cut--
		}
		b.WriteString(s[:cut])
		b.WriteString("\r\n ")
		s = s[cut:]
		lim = max - 1
	}
	b.WriteString(s)
	b.WriteString("\r\n")
}

func utf8Start(c byte) bool { return c&0xC0 != 0x80 }

// sortContacts は名前（無ければアドレス）の順に並べる。
func sortContacts(cs []Contact) {
	key := func(c Contact) string {
		if c.Name != "" {
			return strings.ToLower(c.Name)
		}
		return strings.ToLower(c.Primary())
	}
	sort.SliceStable(cs, func(i, j int) bool { return key(cs[i]) < key(cs[j]) })
}
