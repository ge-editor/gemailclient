package smtp

import (
	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/mailcore"
)

// Stage は送信のどの段階で失敗したか。値は ID で、表示は String（i18n の smtp.stage.<ID>）。
type Stage string

const (
	StageConnect  Stage = "connect"
	StageTLS      Stage = "tls"
	StageStartTLS Stage = "starttls"
	StageGreeting Stage = "greeting"
	StageAuth     Stage = "auth"
	StageMail     Stage = "mail"
	StageRcpt     Stage = "rcpt"
	StageData     Stage = "data"
	StageSave     Stage = "save"
)

// Stages は全部の段階（カタログのテスト用）。
var Stages = []Stage{StageConnect, StageTLS, StageStartTLS, StageGreeting, StageAuth, StageMail, StageRcpt, StageData, StageSave}

// String は今の言語での段階の名前（「接続」「認証」など）。
func (s Stage) String() string { return i18n.T("smtp.stage." + string(s)) }

// Error は送信の失敗。どのアカウントの、どのサーバーへの、どの段階かを持つ（パスワードは持たない）。
type Error struct {
	Account     mailcore.AccountID
	AccountName string
	Server      string // SMTP の host:port（StageSave では使わない）
	Stage       Stage
	Err         error
}

func (e *Error) Error() string {
	// 種類を付けるための mailcore.Error（認証の失敗など）は、中身の文だけを出す
	reason := e.Err
	if me, ok := reason.(*mailcore.Error); ok && me.Op == "" && me.Err != nil {
		reason = me.Err
	}
	acct := string(e.Account)
	if e.AccountName != "" && e.AccountName != acct {
		acct = i18n.T("smtp.err.account_named", "id", acct, "name", e.AccountName)
	}
	if e.Stage == StageSave {
		return i18n.T("smtp.err.save", "account", acct, "stage", e.Stage.String(), "reason", reason)
	}
	return i18n.T("smtp.err.send", "account", acct, "server", e.Server, "stage", e.Stage.String(), "reason", reason)
}

func (e *Error) Unwrap() error { return e.Err }

func (s *Sender) stageErr(st Stage, err error) error {
	return &Error{Account: s.cfg.Account, AccountName: s.cfg.AccountName, Server: s.cfg.Server, Stage: st, Err: err}
}
