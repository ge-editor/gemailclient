// Command imapprovider は Maildir を IMAP で提供する別プロセス（方式 A）。
//
//	imapprovider -config ~/.config/gemail/imapprovider.toml
//	imapprovider hash-password      # 標準入力の 1 行目を bcrypt にして表示する
//	imapprovider check-permissions [-config …] [--fix]
//	                                # 設定・鍵・パスワード・Maildir のルート・POP3 の対応表の権限を確かめる
//	                                # （--fix でグループ・ほかの利用者の権限を外す）
//
// SIGUSR1 を送ると POP3 アカウントをすぐに取得する（kill -USR1 <pid>）。
//
// 設定ファイルの書き方は imapprovider.Config と docs/imapprovider.md を参照。
package main

import (
	"bufio"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/ge-editor/gemailclient/addressbook"
	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/imapprovider"
	"github.com/ge-editor/gemailclient/permcheck"
	"github.com/ge-editor/gemailclient/rules"
	"github.com/ge-editor/gemailclient/spam"
)

func main() {
	i18n.SetLang(i18n.Detect("")) // 権限の一覧などの言語（LC_ALL・LC_MESSAGES・LANG）
	if len(os.Args) > 1 && os.Args[1] == "hash-password" {
		hashPassword()
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "check-permissions" {
		os.Exit(checkPermissions(os.Args[2:]))
	}
	configPath := flag.String("config", defaultConfig(), "設定ファイル（TOML）")
	flag.Parse()

	logger := log.New(os.Stderr, "imapprovider: ", log.LstdFlags)
	cfg, err := imapprovider.LoadConfig(*configPath)
	if err != nil {
		logger.Fatal(err)
	}
	if cfg.CacheDir == "" {
		cfg.CacheDir = imapprovider.DefaultCacheDir()
	}
	if cfg.RulesFile == "" {
		cfg.RulesFile = filepath.Join(filepath.Dir(*configPath), rules.FileName)
	}
	if cfg.SpamFile == "" {
		cfg.SpamFile = filepath.Join(filepath.Dir(*configPath), spam.FileName)
	}
	// 学習データとアドレス帳は gemail と同じもの：メールの名前は設定のディレクトリの名前（~/.config/<名前>）
	name := "gemail"
	if abs, err := filepath.Abs(*configPath); err == nil {
		name = filepath.Base(filepath.Dir(abs))
	}
	cfg.SpamDB = spam.DefaultDB(name)
	cfg.Contacts, _ = addressbook.DefaultPathFor(name)
	if items := permcheck.Scan(cfg.PermTargets(*configPath)); len(items) > 0 {
		fix, skip := permcheck.Counts(items)
		logger.Printf("warning: %d files or directories are readable by others (%d can be fixed); run: imapprovider check-permissions --fix", fix+skip, fix)
	}
	p, err := imapprovider.New(cfg, logger)
	if err != nil {
		logger.Fatal(err)
	}
	l, err := p.Listen()
	if err != nil {
		logger.Fatal(err)
	}
	logger.Printf("listening on %s", l.Addr())

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM, syscall.SIGUSR1)
	go func() {
		for s := range sig {
			if s == syscall.SIGUSR1 {
				// POP3 の手動取得（kill -USR1 <pid>）
				logger.Printf("SIGUSR1: fetching POP3 now")
				go p.FetchNow()
				continue
			}
			logger.Printf("%v: shutting down", s)
			p.Close()
			return
		}
	}()
	if err := p.Serve(l); err != nil && !strings.Contains(err.Error(), "closed") {
		logger.Fatal(err)
	}
}

func defaultConfig() string {
	if d, err := os.UserConfigDir(); err == nil {
		return d + "/gemail/imapprovider.toml"
	}
	return "imapprovider.toml"
}

func hashPassword() {
	fmt.Fprint(os.Stderr, "password: ")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		log.Fatal(err)
	}
	h, err := imapprovider.HashPassword(strings.TrimRight(line, "\r\n"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(h)
}

// checkPermissions は権限を確かめて一覧を出す。--fix なら直す。緩いものが残れば 1 を返す。
func checkPermissions(args []string) int {
	fs := flag.NewFlagSet("check-permissions", flag.ExitOnError)
	configPath := fs.String("config", defaultConfig(), "設定ファイル（TOML）")
	fix := fs.Bool("fix", false, "グループ・ほかの利用者の権限を外す")
	fs.Parse(args)
	cfg, err := imapprovider.LoadConfig(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	items := permcheck.Scan(cfg.PermTargets(*configPath))
	fmt.Print(permcheck.Report("imapprovider の権限", items))
	if !*fix {
		if len(items) > 0 {
			fmt.Println("\n直すには: imapprovider check-permissions --fix")
			return 1
		}
		return 0
	}
	n, errs := permcheck.Fix(items)
	fmt.Printf("\n%d 件を直しました\n", n)
	for _, e := range errs {
		fmt.Fprintln(os.Stderr, e)
	}
	if _, skip := permcheck.Counts(items); skip > 0 || len(errs) > 0 {
		return 1
	}
	return 0
}
