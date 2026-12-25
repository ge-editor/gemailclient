package gemail

import (
	"strings"

	"github.com/ge-editor/gemailclient/account"
	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/permcheck"
)

// permTargets は権限を確かめるもの。設定が読めなければ、設定のディレクトリと状態ディレクトリ
// だけ。
func permTargets() []permcheck.Target {
	path := ConfigPath()
	dir, _ := StateDir()
	cfg, err := account.LoadConfig(path)
	if err != nil {
		cfg = &account.Config{}
	}
	contacts := cfg.AddressBook.Path
	if contacts == "" {
		contacts, _ = ContactsDefault()
	}
	return cfg.PermTargets(path, dir, contacts)
}

// permNotice は緩いものの数から、メールボックスの窓に出す案内を決める（無ければ消す）。
func permNotice(items []permcheck.Item) {
	if len(items) == 0 {
		mailenv.SetNoticeFor(mailenv.NoticePerms, "")
		return
	}
	mailenv.SetNoticeFor(mailenv.NoticePerms, i18n.Tn("gemail.perms.notice", len(items)))
}

// checkPerms は読み込みのときに権限を確かめ、緩いものがあればログと案内に出す。
func (s *session) checkPerms() {
	items := permcheck.Scan(permTargets())
	for _, it := range items {
		if it.Skip != "" {
			s.logger.Printf("注意: 権限が緩い %04o %s（%s）", it.Mode, it.Path, it.Skip)
		} else {
			s.logger.Printf("注意: 権限が緩い %04o %s（ESC x mail-fix-permissions で %04o に）", it.Mode, it.Path, it.Want)
		}
	}
	permNotice(items)
}

func registerPermCommand() {
	addGlobal(ui.Command{N: "mail-fix-permissions",
		D: "gemail.cmd.fixperms",
		Run: func([]string) error {
			items := permcheck.Scan(permTargets())
			permNotice(items)
			fix, skip := permcheck.Counts(items)
			if len(items) == 0 {
				ui.Echo(i18n.T("gemail.perms.none"))
				return nil
			}
			text := permcheck.Report(i18n.T("gemail.perms.title"), items) +
				"\n" + i18n.T("gemail.perms.footer") + "\n"
			if err := ui.ShowTextBeside(i18n.T("gemail.perms.list"), text); err != nil {
				return err
			}
			if fix == 0 {
				ui.Echo(i18n.T("gemail.perms.nofix", "skip", skip))
				return nil
			}
			ui.Prompt.Confirm(i18n.Tn("gemail.perms.confirm", fix), func() {
				n, errs := permcheck.Fix(items)
				permNotice(permcheck.Scan(permTargets()))
				msg := i18n.Tn("gemail.perms.fixed", n)
				if skip > 0 {
					msg += i18n.T("gemail.perms.skipped", "skip", skip)
				}
				if len(errs) > 0 {
					var es []string
					for _, e := range errs {
						es = append(es, e.Error())
					}
					msg += i18n.T("gemail.perms.failed", "errors", strings.Join(es, i18n.T("key.sep")))
				}
				ui.Echo(msg)
			})
			return nil
		}})
}
