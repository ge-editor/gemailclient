// Package gemail はメール Leaf を ge に登録する。
//
// ge の main パッケージ（init.go が tree.LeafTypes を作った後）から Init を 1 回呼ぶ。
// ge-dev を変えずに組み込むには、cmd/gemail の build.sh が go build -overlay で
// ge の main パッケージにこの呼び出しのファイルを足してビルドする。
//
// 設定:
//
//	GEMAIL_NAME       メールの名前（既定 gemail）。設定・状態・アドレス帳・画面の場所を決める（name.go）
//	GEMAIL_CONFIG     アカウント設定（既定 ~/.config/<名前>/accounts.toml）
//	GEMAIL_STATE_DIR  状態ディレクトリ（既定 ~/.local/state/<名前>。実行ファイル名に依らない）
//
// 接続は最初にメール Leaf が開かれたときに始める（ge の起動は遅らせない）。
package gemail

import (
	"context"
	"errors"
	"log"
	"math"
	"os"
	"path/filepath"
	"sync"

	"github.com/ge-editor/editorleaf"
	"github.com/ge-editor/gecore/excommand"
	"github.com/ge-editor/gecore/tree"
	"github.com/ge-editor/gecore/workspace"
	"github.com/ge-editor/gelog"

	"github.com/ge-editor/gemailclient/account"
	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/contactsleaf"
	"github.com/ge-editor/gemailclient/leaf/internal/mailedit"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailcomposeleaf"
	"github.com/ge-editor/gemailclient/leaf/maildirleaf"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/leaf/maillistleaf"
	"github.com/ge-editor/gemailclient/leaf/mailmode"
	"github.com/ge-editor/gemailclient/leaf/mailpreviewleaf"
	"github.com/ge-editor/gemailclient/mailcore"
)

// Options は登録の設定。nil の Binder は各 Leaf の DefaultKeys。
type Options struct {
	Dir     maildirleaf.KeyBinder
	List    maillistleaf.KeyBinder
	Preview mailpreviewleaf.KeyBinder
	Compose mailcomposeleaf.KeyBinder
	// Contacts はアドレス帳の窓のキー。
	Contacts contactsleaf.KeyBinder
	// Loader は mailcore の実体の作り方（nil なら DefaultLoader）。
	Loader mailenv.Loader
	// Priority は LeafType の優先度の始まり（ge の editorleaf は 0、explorerleaf は 10）。
	Priority int
	// EditorKeys は ge の editorleaf のキー割り当て（ge の main パッケージの
	// KeysetEditorleaf）。本文・作成の窓は editorleaf を包んだもので、このキーに
	// メール用のキーを足す。nil ならメール用のキーだけ。
	EditorKeys editorleaf.EditorKeymapBinder
}

// Init は既定の設定で Register する（ge の editorleaf のキーなし）。
func Init() { Register(Options{}) }

// InitWithEditorKeys は ge の editorleaf のキー割り当てを渡して Register する
// （cmd/gemail/zz_gemail.go.in が ge の KeysetEditorleaf を渡す）。
func InitWithEditorKeys(keys editorleaf.EditorKeymapBinder) { Register(Options{EditorKeys: keys}) }

// Register は 4 つの Leaf とグローバルな Ex コマンド（mail、mail-new、mail-send など）を登録する。
func Register(o Options) {
	if tree.LeafTypes == nil {
		gelog.Error("gemail: tree.LeafTypes is not initialized; call gemail.Register after ge's init")
		return
	}
	if o.Priority == 0 {
		o.Priority = 100
	}
	loader := o.Loader
	if loader == nil {
		loader = DefaultLoader
	}
	mailenv.SetLoader(loader)
	mailenv.StateDir = StateDir
	mailenv.DefaultContacts = ContactsDefault
	mailedit.EditorKeys = o.EditorKeys
	earlyLanguage()
	mailmode.Register()
	registerTypes(o)
	registerCommands()
}

// globalCmds は gemail が登録したグローバルな Ex コマンド（docs/keys.md の一覧をテストで確かめる）。
var globalCmds []excommand.ExCommand

// addGlobal はグローバルな Ex コマンドを登録し、globalCmds に記録する。
func addGlobal(c excommand.ExCommand) {
	globalCmds = append(globalCmds, c)
	excommand.RegisterGlobal(c)
}

// registerCommands はグローバルな Ex コマンド（mail、mail-new、mail-send など）を登録する。
func registerCommands() {
	addGlobal(ui.Command{N: "mail", D: "gemail.cmd.mail",
		Run: func(args []string) error { return OpenMailNamed(commandArg(args, "mail")) }})
	addGlobal(ui.Command{N: "mail-switch", D: "gemail.cmd.switch",
		Run: func([]string) error { AskMailName(); return nil }})
	addGlobal(ui.Command{N: "mail-new", D: "gemail.cmd.new",
		Run: func([]string) error {
			if err := OpenMail(); err != nil {
				return err
			}
			ui.Dispatch(mailcomposeleaf.Name, "compose", tree.ActiveOrFirstLeaf, mailcore.ComposeRequest{Kind: mailcore.DraftNew}, func(bool, error) {})
			return nil
		}})
	for _, c := range mailcomposeleaf.GlobalCommands() {
		addGlobal(c)
	}
	for _, c := range mailpreviewleaf.GlobalCommands() {
		addGlobal(c)
	}
	registerContactCommands()
	registerKeyHintCommand()
	registerReloadCommand()
	registerPermCommand()
}

// registerTypes は 5 つの LeafType（アドレス帳の窓を含む） を tree.LeafTypes に登録する。
func registerTypes(o Options) {
	types := []struct {
		name string
		f    func() tree.LeafType
	}{
		{maildirleaf.Name, func() tree.LeafType { return maildirleaf.NewLeafType(o.Dir) }},
		{maillistleaf.Name, func() tree.LeafType { return maillistleaf.NewLeafType(o.List) }},
		{mailpreviewleaf.Name, func() tree.LeafType {
			t := mailpreviewleaf.NewLeafType(o.Preview)
			if u, ok := t.(*ui.LeafType); ok {
				u.Place = mailcomposeleaf.YieldPreview // 作成に入れ替えた本文の窓を戻して使う
			}
			return t
		}},
		{mailcomposeleaf.Name, func() tree.LeafType { return mailcomposeleaf.NewLeafType(o.Compose) }},
		{contactsleaf.Name, func() tree.LeafType { return contactsleaf.NewLeafType(o.Contacts) }},
	}
	for i, t := range types {
		if err := tree.LeafTypes.Register(t.f, o.Priority+i, t.name); err != nil {
			gelog.Error("gemail: LeafType already registered", "err", err)
		}
	}
}

// RootTreeName はメールの画面の RootTree の名前。
const RootTreeName = "mail"

// OpenMail はメール専用のワークスペース（状態ディレクトリの mail.ge-workspace）の RootTree "mail" に
// 切り替える。ワークスペースが開いていなければ読み、無ければ作る。RootTree が無ければ作り、メール
// ボックス・一覧・本文の窓を並べる。あっても一覧の窓が無ければ（閉じた後など）、今の窓に並べ直す。
// エディタとしての ge の既定のワークスペースには足さない（mailws.go）。元の画面には ge の C-x p
// （ワークスペース・RootTree の切り替え）で戻る。ワークスペースが無いとき（ge の外）は、今の窓を
// 分割する（OpenLayout）。
func OpenMail() error {
	if workspace.Current() == nil {
		return OpenLayout()
	}
	lt, ok := tree.LeafTypes.GetLeafTypeByReginsterName(maildirleaf.Name)
	if !ok {
		return errors.New("mail: maildirleaf is not registered")
	}
	if s := takeNameNotice(); s != "" {
		ui.Echo(s)
	}
	w, err := mailWorkspace()
	if err != nil {
		return err
	}
	rt, err := mailRootTree(w, lt)
	if err != nil {
		return err
	}
	if tree.CurrentRootTree() != rt {
		if err := workspace.Switch(workspace.Entry{Workspace: w, RootTree: rt}); err != nil {
			return err
		}
	}
	if hasLeaf(rt, maillistleaf.Name) {
		return nil
	}
	return OpenLayout()
}

// hasLeaf は rt に name の Leaf があれば true。
func hasLeaf(rt *tree.RootTreeStruct, name string) bool {
	found := false
	if rt.Root != nil {
		rt.Root.ForEachLeaf(func(l tree.Leaf) bool {
			if lt := l.LeafType(); lt != nil && lt.Name() == name {
				found = true
				return false
			}
			return true
		})
	}
	return found
}

// 初めてのメールの画面の分割（左から メールボックス | 一覧 | 本文 の 3 列）。比率は、利用者が使い
// やすく直した画面（~/.local/state/gemail/gemail.ge-workspace）に合わせた。
const (
	layoutDirsRatio = 0.1865 // 全体のうちメールボックスの窓
	layoutListRatio = 0.4781 // 残りのうち一覧の窓（残りが本文）
)

// OpenLayout は今の窓を メールボックス | 一覧 | 本文 の 3 列に分け、一覧の窓を選ぶ。
func OpenLayout() error {
	a := tree.GetActiveTree()
	if a == nil {
		return errors.New("mail: there is no active window")
	}
	if err := a.SelectLeaf(maildirleaf.Name); err != nil {
		return err
	}
	a.SplitHorizontally() // a は分割の節になり、左が今の窓
	left := tree.GetActiveTree()
	right := left.Sibling()
	if right == nil {
		return errors.New("mail: split failed")
	}
	if err := right.SelectLeaf(maillistleaf.Name); err != nil {
		return err
	}
	setSplitRatio(a, layoutDirsRatio)
	tree.SetActiveTree(right)
	right.SplitHorizontally()
	list := tree.GetActiveTree()
	preview := list.Sibling()
	if preview == nil {
		return errors.New("mail: split failed")
	}
	if err := preview.SelectLeaf(mailpreviewleaf.Name); err != nil {
		return err
	}
	setSplitRatio(right, layoutListRatio)
	tree.SetActiveTree(list)
	return nil
}

// setSplitRatio は分けたばかり（比率 0.5）の左右の分割 t の左の幅を、全体の r にする（1 桁以上）。
func setSplitRatio(t *tree.Tree, r float64) {
	w := t.Width - 1 // 仕切りの 1 桁を除いた幅（tree.Tree の計算と同じ）
	if w <= 2 {
		return
	}
	want := min(max(int(math.Round(r*float64(w))), 1), w-1)
	t.StepResize(want - int(float32(w)*0.5))
}

// ConfigPath はアカウント設定の場所。
func ConfigPath() string { return configPathFor(Name()) }

// StateDir は今のメールの名前の状態ディレクトリ（メールボックスの対応表、送信ジョブ、作成中の下書き・
// 添付、画面のワークスペース）。name.go 参照。
func StateDir() (string, error) { return stateDirFor(Name()) }

// DefaultLoader はアカウント設定から Core・Composer・Sender を組み立てる。
// earlyLanguage は窓を作る前に画面の言語を決める（設定の [ui] language、無ければ LANG など）。
// 設定の読み込み（DefaultLoader）は後で非同期に行うので、ここで先に読んでおかないと、
// 起動時に作る窓の最初の文が環境と違う言語になる。読めなければ環境変数だけで決める。
func earlyLanguage() {
	lang := ""
	if cfg, err := account.LoadConfig(ConfigPath()); err == nil {
		lang = cfg.UI.Language
	}
	i18n.SetLang(i18n.Detect(lang))
}

func DefaultLoader(ctx context.Context) (*mailenv.Env, error) {
	path := ConfigPath()
	stamp := stampOf(path)
	cfg, err := account.LoadConfig(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errors.New(i18n.T("gemail.noconfig", "path", path))
		}
		return nil, err
	}
	dir, err := StateDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	// ge は端末を全画面で使うので、ログは標準エラーではなくファイルに書く
	lf, err := os.OpenFile(filepath.Join(dir, "gemail.log"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
	if err != nil {
		return nil, err
	}
	logger := log.New(lf, "gemail: ", log.LstdFlags)
	b, err := account.Build(cfg, account.BuildOptions{StateDir: dir, Logger: logger})
	if err != nil {
		lf.Close()
		return nil, err
	}
	ui.SetKeyHints(cfg.UI.ShowKeyHints())
	i18n.SetLang(i18n.Detect(cfg.UI.Language))
	ui.SpecialNames.Store(cfg.UI.ShowSpecialNames())
	ui.SetLimits(cfg.UI.Limits())
	s := &session{path: path, dir: dir, cfg: cfg, stamp: stamp, built: b, lf: lf, logger: logger}
	s.logWarnings()
	s.mu.Lock()
	s.startSorter()
	s.mu.Unlock()
	oldListsOnce.Do(func() { removeOldLists(dir) })
	s.checkPerms()
	s.watch()
	e := s.env()
	register(e, s, nil)
	return e, nil
}

// oldLists は前の版がファイルに書いていた一覧のディレクトリ（今はメモリ上に出す）。
var oldLists = []string{"keys", "reports", "contacts-list"}

var oldListsOnce sync.Once

// removeOldLists は状態ディレクトリの下の、前の版の一覧のディレクトリを消す（起動して最初の
// 読み込みで 1 度だけ。ほかのディレクトリには触れない）。
func removeOldLists(dir string) {
	for _, sub := range oldLists {
		p := filepath.Join(dir, sub)
		if st, err := os.Lstat(p); err != nil || !st.IsDir() {
			continue
		}
		_ = os.RemoveAll(p)
	}
}
