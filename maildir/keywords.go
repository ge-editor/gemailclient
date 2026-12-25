package maildir

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// KeywordsName はキーワード対応表のファイル名（メールボックスごと）。
const KeywordsName = "dovecot-keywords"

// MaxKeywords はファイル名で表せるキーワードの数（a〜z）。
const MaxKeywords = 26

// ErrTooManyKeywords はメールボックスのキーワードが 26 個を超える。
var ErrTooManyKeywords = errors.New("maildir: too many keywords (max 26 per mailbox)")

// Keywords は dovecot-keywords の内容。添字 i の名前がファイル名の文字 'a'+i に対応する。
// 空文字列は欠番。
//
//	0 $Important
//	1 gemail_todo
type Keywords []string

// ParseKeywords は dovecot-keywords を読む。範囲外の番号や壊れた行は無視する（Dovecot と同じ）。
func ParseKeywords(r io.Reader) (Keywords, error) {
	var kw Keywords
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		n, name, ok := strings.Cut(sc.Text(), " ")
		if !ok || name == "" {
			continue
		}
		i, err := strconv.Atoi(n)
		if err != nil || i < 0 || i >= MaxKeywords {
			continue
		}
		for len(kw) <= i {
			kw = append(kw, "")
		}
		kw[i] = name
	}
	return kw, sc.Err()
}

// ReadKeywords は dir の dovecot-keywords を読む。無ければ空（エラーではない）。
func ReadKeywords(dir string) (Keywords, error) {
	f, err := os.Open(filepath.Join(dir, KeywordsName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseKeywords(f)
}

// Bytes は dovecot-keywords の内容を返す。
func (kw Keywords) Bytes() []byte {
	var b bytes.Buffer
	for i, n := range kw {
		if n != "" {
			fmt.Fprintf(&b, "%d %s\n", i, n)
		}
	}
	return b.Bytes()
}

// WriteKeywords は dir の dovecot-keywords をドットロックで書き換える。
func WriteKeywords(dir string, kw Keywords) error {
	l, err := acquireLock(filepath.Join(dir, KeywordsName))
	if err != nil {
		return err
	}
	defer l.release()
	return l.commit(kw.Bytes())
}

// Letter はキーワード名の文字を返す。名前の比較は大文字小文字を区別しない（IMAP と同じ）。
func (kw Keywords) Letter(name string) (byte, bool) {
	for i, n := range kw {
		if n != "" && strings.EqualFold(n, name) {
			return byte('a' + i), true
		}
	}
	return 0, false
}

// Add はキーワード名の文字を返す。無ければ空き番号に追加する（変わったら added が true）。
func (kw *Keywords) Add(name string) (letter byte, added bool, err error) {
	if !validKeyword(name) {
		return 0, false, fmt.Errorf("maildir: invalid keyword %q", name)
	}
	if c, ok := kw.Letter(name); ok {
		return c, false, nil
	}
	for i, n := range *kw {
		if n == "" {
			(*kw)[i] = name
			return byte('a' + i), true, nil
		}
	}
	if len(*kw) >= MaxKeywords {
		return 0, false, ErrTooManyKeywords
	}
	*kw = append(*kw, name)
	return byte('a' + len(*kw) - 1), true, nil
}

// validKeyword は IMAP の flag-keyword（atom）として使える名前か。
func validKeyword(s string) bool {
	if s == "" || s[0] == '\\' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= ' ' || c >= 0x7f || strings.IndexByte(`(){%*"\]`, c) >= 0 {
			return false
		}
	}
	return true
}

// Name は文字のキーワード名を返す。
func (kw Keywords) Name(letter byte) (string, bool) {
	i := int(letter) - 'a'
	if i < 0 || i >= len(kw) || kw[i] == "" {
		return "", false
	}
	return kw[i], true
}

// Names は文字列中のキーワード文字を名前にする。対応の無い文字は無視する。
func (kw Keywords) Names(letters string) []string {
	var out []string
	for i := 0; i < len(letters); i++ {
		if n, ok := kw.Name(letters[i]); ok {
			out = append(out, n)
		}
	}
	return out
}

// Remap は from の対応で書かれたキーワード文字を、to の対応の文字に付け替える。
// to に無い名前は追加する（to が変わったら changed が true。呼び出し側で WriteKeywords する）。
// from に対応の無い文字は落とす（意味が分からないので移動先に持ち込まない）。
func Remap(letters string, from Keywords, to *Keywords) (out string, changed bool, err error) {
	var b []byte
	for i := 0; i < len(letters); i++ {
		name, ok := from.Name(letters[i])
		if !ok {
			continue
		}
		c, added, err := to.Add(name)
		if err != nil {
			return "", changed, err
		}
		changed = changed || added
		b = append(b, c)
	}
	return string(b), changed, nil
}
