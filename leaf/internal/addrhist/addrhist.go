// Package addrhist は送受信のアドレスの履歴（送った宛先・受けたメールの差出人）。宛先の補完で、
// アドレス帳の候補の後に「使った回数・新しさ」の順で出す。
//
// 状態ディレクトリの address-history.json（0600）に、アドレスごとの名前・回数・最後に使った時刻を
// 持つ。MaxEntries を超えたら古いもの（最後に使った時刻が前のもの）から捨てる。
package addrhist

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
)

// MaxEntries は覚えておくアドレスの数の上限。
const MaxEntries = 1000

// FileName は状態ディレクトリの中のファイルの名前。
const FileName = "address-history.json"

// Entry はアドレス 1 つの履歴。
type Entry struct {
	Address  string    `json:"address"`
	Name     string    `json:"name,omitempty"`
	Sent     int       `json:"sent,omitempty"`     // 宛先にした回数
	Received int       `json:"received,omitempty"` // 差出人として受けた（読んだ）回数
	Last     time.Time `json:"last"`
}

// Count は使った回数（送った・受けた）。
func (e Entry) Count() int { return e.Sent + e.Received }

var mu sync.Mutex

// Now は時刻（テストで差し替える）。
var Now = time.Now

func path() (string, error) {
	d, err := mailenv.Dir("")
	if err != nil {
		return "", err
	}
	return filepath.Join(d, FileName), nil
}

func load(p string) map[string]Entry {
	m := map[string]Entry{}
	data, err := os.ReadFile(p)
	if err != nil {
		return m
	}
	var list []Entry
	if json.Unmarshal(data, &list) != nil {
		return m
	}
	for _, e := range list {
		m[strings.ToLower(e.Address)] = e
	}
	return m
}

// Record は addrs を送った宛先（sent）か受けた差出人として記録する（別のゴルーチンから呼んでよい）。
func Record(sent bool, addrs ...mailcore.Address) error {
	if len(addrs) == 0 {
		return nil
	}
	p, err := path()
	if err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	m := load(p)
	now := Now()
	for _, a := range addrs {
		addr := strings.TrimSpace(a.Address)
		if addr == "" || !strings.Contains(addr, "@") {
			continue
		}
		k := strings.ToLower(addr)
		e := m[k]
		if e.Address == "" {
			e.Address = addr
		}
		if n := strings.TrimSpace(a.Name); n != "" {
			e.Name = n
		}
		if sent {
			e.Sent++
		} else {
			e.Received++
		}
		e.Last = now
		m[k] = e
	}
	list := sorted(m)
	if len(list) > MaxEntries {
		sort.SliceStable(list, func(i, j int) bool { return list[i].Last.After(list[j].Last) })
		list = sorted(toMap(list[:MaxEntries]))
	}
	data, err := json.MarshalIndent(list, "", " ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".hist-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(0o600)
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), p)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

func toMap(l []Entry) map[string]Entry {
	m := map[string]Entry{}
	for _, e := range l {
		m[strings.ToLower(e.Address)] = e
	}
	return m
}

// sorted は使った回数の多い順、同じなら新しい順。
func sorted(m map[string]Entry) []Entry {
	list := make([]Entry, 0, len(m))
	for _, e := range m {
		list = append(list, e)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Count() != list[j].Count() {
			return list[i].Count() > list[j].Count()
		}
		if !list[i].Last.Equal(list[j].Last) {
			return list[i].Last.After(list[j].Last)
		}
		return list[i].Address < list[j].Address
	})
	return list
}

// Entries は履歴（使った回数の多い順、同じなら新しい順）。
func Entries() []Entry {
	p, err := path()
	if err != nil {
		return nil
	}
	mu.Lock()
	defer mu.Unlock()
	return sorted(load(p))
}
