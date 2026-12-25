package pop3

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// StateDirName は Maildir の直下に置く対応表のディレクトリ。"." で始めないので
// Maildir++ のフォルダとは見なされない（Dovecot も無視する）。
const StateDirName = "gemail-pop3"

// 対応表の 1 行の状態。
const (
	// entryDelivering は「この名前（Key）で配送する」と決めて記録したところ。
	// tmp/ に書き終えているが new/ にはまだ無いかもしれない。
	entryDelivering = "delivering"
	// entryDelivered は new/ に置き終えた（ディレクトリも fsync 済み）。DELE してよい。
	entryDelivered = "delivered"
)

// stateEntry は UIDL 1 つ分。
type stateEntry struct {
	Key     string    `json:"key"`     // Maildir のファイル名の Base（maildir.Filename.Base）
	State   string    `json:"state"`   // entryDelivering / entryDelivered
	Fetched time.Time `json:"fetched"` // 取得した時刻（after_days の基準）
	// 振り分けの規則で決めた配送先（空なら INBOX）・フラグの文字・キーワード。delivering の行を
	// 直すとき、同じところへ同じフラグで置くために記録する。
	Mailbox  string   `json:"mailbox,omitempty"`
	Flags    string   `json:"flags,omitempty"`
	Keywords []string `json:"keywords,omitempty"`
}

// state はアカウント 1 つの「UIDL ⇔ Maildir のキー」の対応表。
type state struct {
	Version  int                    `json:"version"`
	Server   string                 `json:"server"`
	Username string                 `json:"username"`
	Messages map[string]*stateEntry `json:"messages"`

	path string
}

func statePath(maildirRoot, account string) string {
	return filepath.Join(maildirRoot, StateDirName, account+".json")
}

func loadState(path, server, username string) (*state, error) {
	st := &state{Version: 1, Server: server, Username: username, Messages: map[string]*stateEntry{}, path: path}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, st); err != nil {
		return nil, fmt.Errorf("pop3: %s: %w", path, err)
	}
	if st.Version != 1 {
		return nil, fmt.Errorf("pop3: %s: unknown version %d", path, st.Version)
	}
	// サーバーや利用者が変わったのに古い対応表を使うと、取りこぼしや誤った DELE になる
	if st.Server != server || st.Username != username {
		return nil, fmt.Errorf("pop3: %s belongs to %s@%s, not %s@%s; move it away to start over",
			path, st.Username, st.Server, username, server)
	}
	if st.Messages == nil {
		st.Messages = map[string]*stateEntry{}
	}
	st.path = path
	return st, nil
}

// save は対応表を原子的に書く（一時ファイルに書いて fsync、rename、ディレクトリを fsync）。
func (st *state) save() error {
	b, err := json.MarshalIndent(st, "", "\t")
	if err != nil {
		return err
	}
	dir := filepath.Dir(st.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(append(b, '\n'))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, st.path)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
