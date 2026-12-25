package gemail

import (
	"os"

	"github.com/ge-editor/gecore"
	"github.com/ge-editor/utils"
)

// RestoreEnv が "1" なら、引数なしの起動でも前回のメールの画面を戻さない（新しい画面で始める）。
const RestoreEnv = "GEMAIL_NO_RESTORE"

// MailExeName は、引数なしの起動で前回のメールの画面を戻す実行ファイル名（ge の --exe-name を含む）。
// ほかの名前（ge など）では、素の ge と同じく何も戻さない。
const MailExeName = "gemail"

// StartupArgs は起動時の引数のうち、前回の画面を戻すかどうかに関わるもの（gecore の変数の写し）。
type StartupArgs struct {
	Files, WorkSpaces, WorkFiles []string
	DefaultWork, StdinRead       bool
	Remote, ShowVersion          bool
}

// currentArgs は gecore が init で読んだ引数（gecore の init は gemail より先に走る）。
func currentArgs() StartupArgs {
	return StartupArgs{Files: gecore.Files, WorkSpaces: gecore.WorkSpaces, WorkFiles: gecore.WorkFiles,
		DefaultWork: gecore.DefaultWork, StdinRead: gecore.StdinRead,
		Remote: gecore.Remote.Enabled, ShowVersion: gecore.ShowVersion}
}

// ShouldRestoreMail は、実行ファイル名が gemail で、ファイル・ディレクトリ・ワークスペース（--work /
// --default-work）・標準入力のどれも渡されていない起動なら true。--version や ge-remote の起動、
// GEMAIL_NO_RESTORE=1 では false。
func ShouldRestoreMail(a StartupArgs, noRestore, exeName string) bool {
	if exeName != MailExeName || noRestore == "1" || a.ShowVersion || a.Remote || a.DefaultWork || a.StdinRead {
		return false
	}
	return len(a.Files) == 0 && len(a.WorkSpaces) == 0 && len(a.WorkFiles) == 0
}

// RestoreMailWhenNoArgs は、bin/gemail（または ge --exe-name gemail）の引数なしの起動なら、今のメールの
// 名前（GEMAIL_NAME、既定 gemail）のワークスペース N.ge-workspace を ge の --work と同じに読み込ませる
// （gecore.WorkFiles に足す）。ほかの gemail がそのファイルを使っている（ロックを取れない）とき・
// ファイルが無いときは何もしない。gemail の main パッケージの init（zz_gemail.go）
// から、ge の main が引数を使う前に呼ぶ。
func RestoreMailWhenNoArgs() {
	if !ShouldRestoreMail(currentArgs(), os.Getenv(RestoreEnv), utils.GetExecutableBaseName()) {
		return
	}
	path, err := MailWorkspacePath()
	if err != nil {
		return
	}
	if _, err := os.Stat(path); err != nil {
		return
	}
	if !lockMailWorkspace(path) {
		return
	}
	gecore.WorkFiles = append(gecore.WorkFiles, path)
}
