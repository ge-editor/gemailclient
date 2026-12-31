package gemail

import (
	"path/filepath"

	"github.com/ge-editor/gemailclient/account"
	"github.com/ge-editor/gemailclient/autosort"
	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/leaf/maillistleaf"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/rules"
	"github.com/ge-editor/gemailclient/spam"
)

// rulesPath は振り分けの規則のファイル（accounts.toml と同じディレクトリの rules.toml。
// IMAP Provider の rules_file の既定と同じ場所）。
func rulesPath(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), rules.FileName)
}

// newRulesSource は規則のファイル（読み直したらログに、読めなければログとエコー行に出す）。
func (s *session) newRulesSource() *rules.Source {
	path := rulesPath(s.path)
	return &rules.Source{Path: path, OnLoad: func(r *rules.Rules, err error) {
		if err != nil {
			s.logger.Printf("rules: %v (keeping the previous rules)", err)
			mailenv.Announce(i18n.T("autosort.rules.bad", "error", err.Error()))
			return
		}
		s.logger.Printf("rules: loaded %d rules from %s", r.Len(), path)
	}}
}

// externalAccounts は新着に規則を当てるアカウント（外部 IMAP のもの。Provider のアカウントは
// Provider が POP3 で取り込むときに当てる）。
func externalAccounts(cfg *account.Config) []mailcore.AccountID {
	var out []mailcore.AccountID
	for _, a := range cfg.Accounts {
		if a.Mode == account.ModeExternal {
			out = append(out, mailcore.AccountID(a.ID))
		}
	}
	return out
}

// startSorter は今の Core で新着の振り分けを動かす（s.mu を持って呼ぶ）。
func (s *session) startSorter() {
	if s.rules == nil {
		s.rules = s.newRulesSource()
	}
	s.spam.Close()
	s.spam = spam.New(spam.Options{ConfigPath: filepath.Join(filepath.Dir(s.path), spam.FileName),
		DB: filepath.Join(s.dir, spam.DBName), Contacts: s.contactsPath(), Logf: s.logger.Printf})
	cfg := s.cfg // name が変われば作り直すので、この設定のものでよい
	s.sorter = autosort.Start(autosort.Options{
		Core:     s.built.Core,
		Rules:    s.rules.Get,
		Spam:     s.spam,
		Skip:     mailenv.Moves.Returned,
		Accounts: externalAccounts(s.cfg),
		StateDir: s.dir,
		Logger:   s.logger,
		OnApply: func(a mailcore.AccountID, p autosort.Plan, r autosort.Result) {
			mailenv.Announce(maillistleaf.ResultText(cfg.AccountName(string(a)), p, r, i18n.T("autosort.new")))
		},
	})
}

// contactsPath はアドレス帳の場所（s.mu を持って呼ぶ）。
func (s *session) contactsPath() string {
	p := s.cfg.AddressBook.Path
	if p == "" {
		p, _ = ContactsDefault()
	}
	return p
}

// stopSorter は新着の振り分けを止める（s.mu を持って呼ぶ）。
func (s *session) stopSorter() {
	s.sorter.Close()
	s.sorter = nil
}
