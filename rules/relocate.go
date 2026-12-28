package rules

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// Relocated は Relocate の結果（規則の数）。
type Relocated struct {
	Changed int // 移動先を書き換えた
	Shared  int // 移した場所を指すが、ほかのアカウントにも当たるので変えなかった
}

// BackupSuffix は Relocate が書き換える前のファイルを残す名前の末尾（1 つだけ。次の書き換えで上書きする）。
const BackupSuffix = ".bak"

// Relocate は、メールボックス from（階層）を to に移したのに合わせて、path の規則の移動先のうち from と
// その下を指すものを新しい場所に書き換える。accounts は移したメールボックスを使うアカウント（同じ
// メールの置き場所を使うもの全部）で、書き換えるのは account がこの中だけの規則。
//
// 変えるのは move の値だけで、コメント・並び・空白はそのまま残す。書き換えた文を読み直して、move
// だけが思ったとおり変わったことを確かめてから置き換える（そうならなければエラーにして書かない）。
func Relocate(path string, accounts, from, to []string) (Relocated, error) {
	var res Relocated
	if path == "" || path == "off" || len(from) == 0 {
		return res, nil
	}
	if p, err := filepath.EvalSymlinks(path); err == nil {
		path = p // リンクなら、指す先のファイルを書き換える
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return res, nil
	}
	if err != nil {
		return res, err
	}
	out, res, err := relocate(string(b), accounts, from, to)
	if err != nil {
		return Relocated{}, fmt.Errorf("%s: %w", path, err)
	}
	if res.Changed == 0 {
		return res, nil
	}
	if err := replaceFile(path, b, []byte(out)); err != nil {
		return Relocated{}, err
	}
	return res, nil
}

// relocate は規則の文 src を書き換えたものを返す。
func relocate(src string, accounts, from, to []string) (string, Relocated, error) {
	var res Relocated
	var f File
	if _, err := toml.Decode(src, &f); err != nil {
		return "", res, err
	}
	if _, err := Compile(f); err != nil {
		return "", res, err
	}
	moves := map[int]string{} // 規則の番号から、新しい移動先
	for i := range f.Rule {
		r := &f.Rule[i]
		dest, ok := moved(r.Then.Move, from, to)
		if !ok || !slices.ContainsFunc(accounts, r.Account.Has) {
			continue
		}
		if slices.ContainsFunc(r.Account, func(a string) bool { return !slices.Contains(accounts, strings.TrimSpace(a)) }) {
			res.Shared++
			continue
		}
		moves[i] = dest
		r.Then.Move = dest // f は書き換えた後にこうなるはずのもの
		res.Changed++
	}
	if len(moves) == 0 {
		return src, res, nil
	}
	if slices.ContainsFunc(to, func(s string) bool { return strings.Contains(s, "/") }) {
		return "", res, fmt.Errorf("a mailbox name with / cannot be written in move: %q", to)
	}
	s := scanner{src: src, rule: -1}
	if err := s.scan(); err != nil {
		return "", res, err
	}
	var out strings.Builder
	pos := 0
	for _, v := range s.moves {
		dest, ok := moves[v.rule]
		if !ok {
			continue
		}
		out.WriteString(src[pos:v.start])
		out.WriteString(quote(dest))
		pos = v.end
	}
	out.WriteString(src[pos:])
	var got File
	if _, err := toml.Decode(out.String(), &got); err != nil || !reflect.DeepEqual(got, f) {
		return "", res, errors.New("could not find move in the text; edit it by hand")
	}
	return out.String(), res, nil
}

// moved は移動先 move が from かその下なら、to に移した後の移動先。
func moved(move string, from, to []string) (string, bool) {
	segs := strings.Split(strings.Trim(strings.TrimSpace(move), "/"), "/")
	if len(segs) < len(from) {
		return "", false
	}
	for i := range from {
		if segs[i] != from[i] && !(i == 0 && strings.EqualFold(segs[i], "INBOX") && strings.EqualFold(from[i], "INBOX")) {
			return "", false
		}
	}
	return strings.Join(slices.Concat(to, segs[len(from):]), "/"), true
}

// quote は TOML の文字列（"…"）。
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, "\\u%04X", r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// replaceFile は path を old から data に置き換える。前の中身は path+BackupSuffix に残す。
func replaceFile(path string, old, data []byte) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	write := func(to string, b []byte) error {
		f, err := os.CreateTemp(filepath.Dir(path), ".rules-*") // 0600
		if err != nil {
			return err
		}
		defer os.Remove(f.Name()) // 置き換えた後なら何もしない
		_, err = f.Write(b)
		err = errors.Join(err, f.Chmod(fi.Mode().Perm()), f.Sync(), f.Close())
		if err != nil {
			return err
		}
		return os.Rename(f.Name(), to)
	}
	if err := write(path+BackupSuffix, old); err != nil {
		return err
	}
	// 読んでから今までに書き換えられていたら、その内容を消さない
	if now, err := os.ReadFile(path); err != nil {
		return err
	} else if string(now) != string(old) {
		return fmt.Errorf("%s was changed by another program", path)
	}
	return write(path, data)
}

// moveValue は規則 rule（0 から）の then.move の値の場所。
type moveValue struct{ rule, start, end int }

// scanner は TOML の文から then.move の値の場所を探す。文は toml.Decode で読めたものに限る（文法は
// 確かめない）。
type scanner struct {
	src   string
	pos   int
	table []string // 今の [表]
	rule  int      // 今の [[rule]] の番号
	moves []moveValue
}

var errScan = errors.New("unexpected end of the text")

func (s *scanner) scan() error {
	for {
		s.space(true)
		if s.pos >= len(s.src) {
			return nil
		}
		if s.src[s.pos] != '[' {
			if err := s.keyValue(s.table); err != nil {
				return err
			}
			continue
		}
		array := strings.HasPrefix(s.src[s.pos:], "[[")
		s.pos++
		if array {
			s.pos++
		}
		key, err := s.key()
		if err != nil {
			return err
		}
		s.pos++ // ]
		if array {
			s.pos++
		}
		s.table = key
		if array && len(key) == 1 && key[0] == "rule" {
			s.rule++
		}
	}
}

// space は空白を飛ばす。lines なら改行とコメントも。
func (s *scanner) space(lines bool) {
	for s.pos < len(s.src) {
		switch c := s.src[s.pos]; {
		case c == ' ' || c == '\t' || c == '\r':
			s.pos++
		case lines && c == '\n':
			s.pos++
		case lines && strings.HasPrefix(s.src[s.pos:], "\ufeff"):
			s.pos += len("\ufeff")
		case lines && c == '#':
			for s.pos < len(s.src) && s.src[s.pos] != '\n' {
				s.pos++
			}
		default:
			return
		}
	}
}

// key は a."b".c の形のキーを読み、続く = か ] の前で止まる。
func (s *scanner) key() ([]string, error) {
	var out []string
	for {
		s.space(false)
		start := s.pos
		if s.pos < len(s.src) && (s.src[s.pos] == '"' || s.src[s.pos] == '\'') {
			if err := s.str(); err != nil {
				return nil, err
			}
			out = append(out, unquoteKey(s.src[start:s.pos]))
		} else {
			for s.pos < len(s.src) && !strings.ContainsRune(".=] \t\r\n", rune(s.src[s.pos])) {
				s.pos++
			}
			out = append(out, s.src[start:s.pos])
		}
		s.space(false)
		if s.pos >= len(s.src) {
			return nil, errScan
		}
		if s.src[s.pos] != '.' {
			return out, nil
		}
		s.pos++
	}
}

func unquoteKey(q string) string {
	var m map[string]int
	if _, err := toml.Decode(q+" = 1", &m); err == nil {
		for k := range m {
			return k
		}
	}
	return q
}

// keyValue は表 in の中の「キー = 値」を読む。
func (s *scanner) keyValue(in []string) error {
	key, err := s.key()
	if err != nil {
		return err
	}
	s.pos++ // =
	s.space(false)
	full := slices.Concat(in, key)
	start := s.pos
	if err := s.value(full); err != nil {
		return err
	}
	if slices.Equal(full, []string{"rule", "then", "move"}) {
		s.moves = append(s.moves, moveValue{s.rule, start, s.pos})
	}
	return nil
}

// value は値を 1 つ読む（full はそのキー）。
func (s *scanner) value(full []string) error {
	if s.pos >= len(s.src) {
		return errScan
	}
	switch s.src[s.pos] {
	case '"', '\'':
		return s.str()
	case '[', '{':
		end, table := byte(']'), s.src[s.pos] == '{'
		if table {
			end = '}'
		}
		s.pos++
		for {
			s.space(true)
			if s.pos >= len(s.src) {
				return errScan
			}
			switch s.src[s.pos] {
			case end:
				s.pos++
				return nil
			case ',':
				s.pos++
				continue
			}
			var err error
			if table {
				err = s.keyValue(full)
			} else {
				err = s.value(append(slices.Clone(full), "[]"))
			}
			if err != nil {
				return err
			}
		}
	}
	start := s.pos
	for s.pos < len(s.src) && !strings.ContainsRune(",]}# \t\r\n", rune(s.src[s.pos])) {
		s.pos++
	}
	if s.pos == start {
		return errScan
	}
	return nil
}

// str は文字列（"…"、'…'、"""…"""、”'…”'）を飛ばす。
func (s *scanner) str() error {
	q := s.src[s.pos]
	rest := s.src[s.pos:]
	if triple := strings.Repeat(string(q), 3); strings.HasPrefix(rest, triple) {
		for i := 3; i < len(rest); i++ {
			if q == '"' && rest[i] == '\\' {
				i++
				continue
			}
			if strings.HasPrefix(rest[i:], triple) {
				i += 3
				for i < len(rest) && rest[i] == q { // 終わりの直前の引用符は中身
					i++
				}
				s.pos += i
				return nil
			}
		}
		return errScan
	}
	for i := 1; i < len(rest); i++ {
		switch {
		case q == '"' && rest[i] == '\\':
			i++
		case rest[i] == q:
			s.pos += i + 1
			return nil
		}
	}
	return errScan
}
