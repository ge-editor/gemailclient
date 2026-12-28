// Command tb2maildir は Thunderbird の 1 アカウントのメールを、フォルダの階層を保って新しい Maildir に変換する。
//
//	tb2maildir -n ~/.thunderbird/<プロファイル>/Mail/<サーバー>                 # 数えて一覧を出すだけ
//	tb2maildir    ~/.thunderbird/<プロファイル>/Mail/<サーバー> <新しい Maildir>
//
// 元のデータは読むだけ。変換先がすでにあれば何もしない。詳しくは docs/thunderbird.md を参照。
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ge-editor/gemailclient/tbimport"
)

func main() {
	dry := flag.Bool("n", false, "変換せずに、フォルダと通数の一覧だけを出す")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "使い方: tb2maildir -n <アカウントのディレクトリ>\n        tb2maildir <アカウントのディレクトリ> <新しい Maildir>\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *dry && flag.NArg() != 1 || !*dry && flag.NArg() != 2 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*dry, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "tb2maildir:", err)
		os.Exit(1)
	}
}

func run(dry bool, args []string) error {
	account, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	var total tbimport.Count
	if dry {
		folders, err := tbimport.Folders(account)
		if err != nil {
			return err
		}
		for _, f := range folders {
			c, err := f.Scan()
			if err != nil {
				return err
			}
			total.Add(c)
			show(f, c)
		}
	} else {
		dst, err := filepath.Abs(args[1])
		if err != nil {
			return err
		}
		if total, err = tbimport.Convert(account, dst, show); err != nil {
			return err
		}
	}
	fmt.Printf("合計: %s\n", line(total))
	return nil
}

func show(f tbimport.Folder, c tbimport.Count) {
	fmt.Printf("%s: %s\n", f.Name, line(c))
	for _, n := range f.Notes {
		fmt.Printf("    %s\n", n)
	}
}

func line(c tbimport.Count) string {
	s := fmt.Sprintf("%d 通（未読 %d、スター %d、返信済み %d）、%.1f MiB、削除済みで移さない %d 通",
		c.Messages, c.Unread, c.Flagged, c.Replied, float64(c.Bytes)/(1<<20), c.Expunged)
	if c.NoStatus > 0 {
		s += fmt.Sprintf("、状態の記録なし %d 通", c.NoStatus)
	}
	if c.Escaped > 0 {
		s += fmt.Sprintf("、本文の「>From 」%d 行", c.Escaped)
	}
	return s
}
