// gomaildir: go-maildir と Dovecot の Maildir 互換性を確かめる検証プログラム。
//
//	go run . dump <Maildir>   各メールボックスの uidlist・ファイル・フラグ・キーワードを表示
//	go run . ops  <Maildir>   Dovecot 停止中に go-maildir で追加・フラグ変更・移動・削除を行う
//	go run . deliver-only <Maildir>  go-maildir だけで new/ と cur/ に 1 通ずつ入れる（uidlist は触らない）
//
// 本実装ではない。ops は verify/dovecot の README の手順で作り直した
// 初期状態（INBOX に UID 1〜4、Archive は空）を前提にしている。
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/emersion/go-maildir"
	"github.com/emersion/go-maildir/maildirpp"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: gomaildir dump|ops|deliver-only <Maildir>")
		os.Exit(2)
	}
	root := os.Args[2]
	var err error
	switch os.Args[1] {
	case "dump":
		err = dump(root)
	case "ops":
		err = ops(root)
	case "deliver-only":
		err = deliverOnly(root)
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// mailboxes は Maildir++ のメールボックス（INBOX = ルート、サブフォルダ = ".名前"）を返す。
func mailboxes(root string) ([]string, map[string]string, error) {
	names := []string{"INBOX"}
	dirs := map[string]string{"INBOX": root}
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range ents {
		n := e.Name()
		if !e.IsDir() || !strings.HasPrefix(n, ".") || n == "." || n == ".." {
			continue
		}
		parts, err := maildirpp.Split(n)
		if err != nil {
			continue
		}
		name := strings.Join(parts, ".") // Dovecot の区切り文字も "."
		names = append(names, name)
		dirs[name] = filepath.Join(root, n)
	}
	return names, dirs, nil
}

func flagString(flags []maildir.Flag, kw Keywords) string {
	var std, kws []string
	for _, f := range flags {
		switch f {
		case maildir.FlagSeen:
			std = append(std, `\Seen`)
		case maildir.FlagReplied:
			std = append(std, `\Answered`)
		case maildir.FlagFlagged:
			std = append(std, `\Flagged`)
		case maildir.FlagTrashed:
			std = append(std, `\Deleted`)
		case maildir.FlagDraft:
			std = append(std, `\Draft`)
		case maildir.FlagPassed:
			std = append(std, `$Forwarded(P)`)
		default:
			if f >= 'a' && f <= 'z' {
				if name, ok := kw.Name(rune(f)); ok {
					kws = append(kws, fmt.Sprintf("%s(%c)", name, f))
				} else {
					kws = append(kws, fmt.Sprintf("?(%c 未定義)", f))
				}
			} else {
				std = append(std, fmt.Sprintf("?(%c)", f))
			}
		}
	}
	return strings.Join(append(std, kws...), " ")
}

func dump(root string) error {
	names, dirs, err := mailboxes(root)
	if err != nil {
		return err
	}
	for _, name := range names {
		dir := dirs[name]
		fmt.Printf("== %s (%s)\n", name, dir)
		ul, err := ReadUIDList(dir)
		if errors.Is(err, os.ErrNotExist) {
			fmt.Println("  dovecot-uidlist: なし")
			ul = &UIDList{}
		} else if err != nil {
			return err
		} else {
			fmt.Printf("  uidlist: UIDVALIDITY=%d N=%d G=%s entries=%d\n", ul.UIDValidity, ul.NextUID, ul.GUID, len(ul.Entries))
		}
		kw, err := ReadKeywords(dir)
		if err != nil {
			return err
		}
		fmt.Printf("  keywords: %q\n", []string(kw))

		type row struct {
			uid  uint32
			line string
		}
		var rows []row
		seen := map[string]bool{}
		// cur/ は go-maildir で読む
		msgs, werr := maildir.Dir(dir).Messages()
		for _, m := range msgs {
			uid, ok := ul.ByKey(m.Key())
			seen[m.Key()] = true
			u := "UID ?(uidlist に無い)"
			if ok {
				u = fmt.Sprintf("UID %d", uid)
			}
			rows = append(rows, row{uid, fmt.Sprintf("  cur %-22s %-60s [%s]", u, filepath.Base(m.Filename()), flagString(m.Flags(), kw))})
		}
		if werr != nil {
			fmt.Println("  go-maildir Walk エラー:", werr)
		}
		// new/ は go-maildir に「移動せずに列挙」する API が無いので自前で読む
		news, _ := os.ReadDir(filepath.Join(dir, "new"))
		for _, e := range news {
			key, _, _ := strings.Cut(e.Name(), ":")
			seen[key] = true
			uid, ok := ul.ByKey(key)
			u := "UID ?(uidlist に無い)"
			if ok {
				u = fmt.Sprintf("UID %d", uid)
			}
			rows = append(rows, row{uid, fmt.Sprintf("  new %-22s %-60s [\\Recent 相当]", u, e.Name())})
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].uid < rows[j].uid })
		for _, r := range rows {
			fmt.Println(r.line)
		}
		for _, e := range ul.Entries {
			if !seen[e.Key] {
				fmt.Printf("  uidlist のみ（ファイル無し） UID %d %s\n", e.UID, e.Key)
			}
		}
	}
	return nil
}

// ---- ops ----

type box struct {
	dir string
	ul  *UIDList
	kw  Keywords
}

func openBox(dir string) (*box, error) {
	if err := maildir.Dir(dir).Init(); err != nil {
		return nil, err
	}
	ul, err := ReadUIDList(dir)
	if errors.Is(err, os.ErrNotExist) {
		ul = NewUIDList()
	} else if err != nil {
		return nil, err
	}
	kw, err := ReadKeywords(dir)
	if err != nil {
		return nil, err
	}
	return &box{dir, ul, kw}, nil
}

func (b *box) save() error {
	if err := b.ul.Write(b.dir); err != nil {
		return err
	}
	if len(b.kw) > 0 {
		return b.kw.Write(b.dir)
	}
	return nil
}

func (b *box) msgByUID(uid uint32) (*maildir.Message, error) {
	for _, e := range b.ul.Entries {
		if e.UID == uid {
			return maildir.Dir(b.dir).MessageByKey(e.Key)
		}
	}
	return nil, fmt.Errorf("UID %d not in uidlist", uid)
}

// setFlags は標準フラグとキーワード名を指定してフラグを置き換える。
func (b *box) setFlags(m *maildir.Message, std string, keywords ...string) error {
	flags := []maildir.Flag(std)
	for _, k := range keywords {
		l, _, err := b.kw.Letter(k)
		if err != nil {
			return err
		}
		flags = append(flags, maildir.Flag(l))
	}
	return m.SetFlags(flags)
}

func deliver(b *box, subject string) (string, uint32, error) {
	d, err := maildir.NewDelivery(b.dir)
	if err != nil {
		return "", 0, err
	}
	msg := fmt.Sprintf("From: gomaildir <gomaildir@example.com>\r\nTo: testuser@example.com\r\n"+
		"Subject: %s\r\nDate: %s\r\nMessage-ID: <%d@gomaildir.example>\r\n\r\nDelivered by go-maildir.\r\n",
		subject, time.Now().Format(time.RFC1123Z), time.Now().UnixNano())
	// Maildir 内は LF 改行が慣例（Dovecot も LF で保存する）
	if _, err := d.Write([]byte(strings.ReplaceAll(msg, "\r\n", "\n"))); err != nil {
		d.Abort()
		return "", 0, err
	}
	if err := d.Close(); err != nil {
		return "", 0, err
	}
	// go-maildir の Delivery はキーを公開しないので new/ の差分から探す代わりに、
	// 一番新しいファイルを採る（検証用の割り切り）
	ents, err := os.ReadDir(filepath.Join(b.dir, "new"))
	if err != nil {
		return "", 0, err
	}
	var newest string
	var t time.Time
	for _, e := range ents {
		if _, ok := b.ul.ByKey(e.Name()); ok {
			continue
		}
		fi, _ := e.Info()
		if newest == "" || fi.ModTime().After(t) {
			newest, t = e.Name(), fi.ModTime()
		}
	}
	uid := b.ul.Add(newest)
	return newest, uid, nil
}

func ops(root string) error {
	inbox, err := openBox(root)
	if err != nil {
		return err
	}
	archDir := filepath.Join(root, ".Archive")
	arch, err := openBox(archDir)
	if err != nil {
		return err
	}
	logf := func(f string, a ...any) { fmt.Printf(f+"\n", a...) }
	logf("INBOX uidlist: V%d N%d entries=%d / Archive: V%d N%d",
		inbox.ul.UIDValidity, inbox.ul.NextUID, len(inbox.ul.Entries), arch.ul.UIDValidity, arch.ul.NextUID)

	// 1. 新規メール 3 通を new/ へ配送し、uidlist の N から UID を割り当てる
	var keys []string
	for i := 1; i <= 3; i++ {
		k, uid, err := deliver(inbox, fmt.Sprintf("go-maildir delivery %d", i))
		if err != nil {
			return err
		}
		keys = append(keys, k)
		logf("deliver: UID %d -> new/%s", uid, k)
		time.Sleep(10 * time.Millisecond)
	}

	// 2. フラグ変更（cur/ のメールは go-maildir の SetFlags）
	m1, err := inbox.msgByUID(1)
	if err != nil {
		return err
	}
	if err := inbox.setFlags(m1, "S"); err != nil {
		return err
	}
	logf("UID 1: +\\Seen -> %s", filepath.Base(m1.Filename()))

	m2, err := inbox.msgByUID(2)
	if err != nil {
		return err
	}
	if err := inbox.setFlags(m2, "FR"); err != nil {
		return err
	}
	logf("UID 2: +\\Flagged +\\Answered -> %s", filepath.Base(m2.Filename()))

	m3, err := inbox.msgByUID(3)
	if err != nil {
		return err
	}
	if err := inbox.setFlags(m3, "S", "gemail_todo", "$Important"); err != nil {
		return err
	}
	logf("UID 3: +\\Seen gemail_todo $Important -> %s", filepath.Base(m3.Filename()))

	m4, err := inbox.msgByUID(4)
	if err != nil {
		return err
	}
	if err := inbox.setFlags(m4, "S", "$Important"); err != nil {
		return err
	}
	logf("UID 4: +\\Seen $Important -> %s", filepath.Base(m4.Filename()))

	// 3. new/ にあるメールの既読化：go-maildir には 1 通だけ new→cur する API が無い
	//    （Unseen() は new/ の全件を移す）ので自前で rename する
	k5 := keys[0]
	if err := os.Rename(filepath.Join(root, "new", k5), filepath.Join(root, "cur", k5+":2,S")); err != nil {
		return err
	}
	logf("UID 5: new/ -> cur/%s:2,S（自前 rename）", k5)

	// 4. 削除：new/ の 3 通目（UID 7）を消して uidlist からも外す。N は戻さない
	if err := os.Remove(filepath.Join(root, "new", keys[2])); err != nil {
		return err
	}
	inbox.ul.Remove(keys[2])
	logf("UID 7: 削除（new/ のファイル削除 + uidlist から除去）")

	// 5. 移動：UID 4 を .Archive へ。go-maildir の MoveTo はファイル名をそのまま持っていくので
	//    キーワード文字を移動先の dovecot-keywords に合わせて付け替える必要がある
	var std []maildir.Flag
	var kwNames []string
	for _, f := range m4.Flags() {
		if f >= 'a' && f <= 'z' {
			n, _ := inbox.kw.Name(rune(f))
			kwNames = append(kwNames, n)
		} else {
			std = append(std, f)
		}
	}
	if err := m4.MoveTo(maildir.Dir(archDir)); err != nil {
		return err
	}
	if err := arch.setFlags(m4, string(std), kwNames...); err != nil {
		return err
	}
	inbox.ul.Remove(m4.Key())
	auid := arch.ul.Add(m4.Key())
	logf("UID 4 -> Archive UID %d: %s（キーワードは移動先の番号で付け直し）", auid, filepath.Base(m4.Filename()))

	if err := inbox.save(); err != nil {
		return err
	}
	if err := arch.save(); err != nil {
		return err
	}
	logf("INBOX uidlist: N%d / Archive uidlist: N%d", inbox.ul.NextUID, arch.ul.NextUID)
	logf("UID 6 は new/ に残したまま（未読・\\Recent 相当）")
	return nil
}

// deliverOnly は uidlist を更新せずに go-maildir だけでメールを入れる。
// Dovecot が自分で UID を振るかを確かめるため。
func deliverOnly(root string) error {
	body := "From: gomaildir <gomaildir@example.com>\nTo: testuser@example.com\nSubject: %s\nMessage-ID: <%d@gomaildir.example>\n\nno uidlist update\n"
	d, err := maildir.NewDelivery(root)
	if err != nil {
		return err
	}
	fmt.Fprintf(d, body, "deliver-only new/", time.Now().UnixNano())
	if err := d.Close(); err != nil {
		return err
	}
	_, w, err := maildir.Dir(root).Create([]maildir.Flag{maildir.FlagSeen})
	if err != nil {
		return err
	}
	fmt.Fprintf(w, body, "deliver-only cur/ (Create, Seen)", time.Now().UnixNano())
	return w.Close()
}
