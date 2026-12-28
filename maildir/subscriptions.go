package maildir

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ge-editor/gemailclient/internal/mutf7"
)

// SubscriptionsName は購読一覧のファイル名（Maildir のルートに 1 つ）。
const SubscriptionsName = "subscriptions"

// Dovecot 2.3 の subscriptions（バージョン 2）:
//
//	V<TAB>2
//	<空行>
//	Archive
//	Archive<TAB>2026
//	&TtVOyw-<TAB>&MFMwjDBv-
//
// 名前は修正 UTF-7 のまま、階層の区切りはタブ（verify/dovecot で確認）。
// 先頭が "V\t" で始まらないファイルはバージョン 1（1 行 1 名、区切りは Separator）として読む。

// ParseSubscriptions は subscriptions を読み、UTF-8 の名前（区切り Separator）を返す。
// 修正 UTF-7 として読めない名前は、そのままの文字列で返す（消さない）。
func ParseSubscriptions(r io.Reader) ([]string, error) {
	sc := bufio.NewScanner(r)
	var lines []string
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	hierSep := string(Separator)
	if len(lines) > 0 && strings.HasPrefix(lines[0], "V\t") {
		lines = lines[1:]
		hierSep = "\t"
	}
	var names []string
	for _, line := range lines {
		if line == "" {
			continue
		}
		segs := strings.Split(line, hierSep)
		for i, s := range segs {
			if d, err := mutf7.Decode(s); err == nil {
				segs[i] = d
			}
		}
		names = append(names, strings.Join(segs, string(Separator)))
	}
	return names, nil
}

// ReadSubscriptions は root の subscriptions を読む。無ければ空。
func ReadSubscriptions(root string) ([]string, error) {
	f, err := os.Open(filepath.Join(root, SubscriptionsName))
	if os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseSubscriptions(f)
}

// SubscriptionsBytes は名前（UTF-8、区切り Separator）をバージョン 2 の形式にする。
// 重複は除き、並びは入力順を保つ。
func SubscriptionsBytes(names []string) []byte {
	var b bytes.Buffer
	b.WriteString("V\t2\n\n")
	seen := map[string]bool{}
	for _, n := range names {
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		segs := strings.Split(n, string(Separator))
		for i, s := range segs {
			segs[i] = mutf7.Encode(s)
		}
		b.WriteString(strings.Join(segs, "\t"))
		b.WriteByte('\n')
	}
	return b.Bytes()
}

// SetSubscribed は name の購読を on / off にする（ドットロックで書き換える）。
func SetSubscribed(root, name string, on bool) error {
	target := filepath.Join(root, SubscriptionsName)
	l, err := acquireLock(target)
	if err != nil {
		return err
	}
	defer l.release()
	names, err := ReadSubscriptions(root)
	if err != nil {
		return err
	}
	out := names[:0]
	found := false
	for _, n := range names {
		if n == name {
			found = true
			if !on {
				continue
			}
		}
		out = append(out, n)
	}
	if on && !found {
		out = append(out, name)
	}
	return l.commit(SubscriptionsBytes(out))
}

// RenameSubscriptions は購読している名前を renamed の返す新しい名前に替える（false なら変えない）。
// 替えるものが無ければ書かない。メールボックスを子ごと改名したときに、1 回の書き換えで済ませる。
func RenameSubscriptions(root string, renamed func(name string) (string, bool)) error {
	target := filepath.Join(root, SubscriptionsName)
	l, err := acquireLock(target)
	if err != nil {
		return err
	}
	defer l.release()
	names, err := ReadSubscriptions(root)
	if err != nil {
		return err
	}
	changed := false
	for i, n := range names {
		if nn, ok := renamed(n); ok {
			names[i], changed = nn, true
		}
	}
	if !changed {
		return nil
	}
	return l.commit(SubscriptionsBytes(names))
}
