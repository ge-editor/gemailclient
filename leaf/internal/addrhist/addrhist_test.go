package addrhist

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
)

func TestRecord(t *testing.T) {
	d := t.TempDir()
	old := mailenv.StateDir
	mailenv.StateDir = func() (string, error) { return d, nil }
	t.Cleanup(func() { mailenv.StateDir = old })
	clock := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	Now = func() time.Time { clock = clock.Add(time.Minute); return clock }
	t.Cleanup(func() { Now = time.Now })

	Record(true, mailcore.Address{Name: "山田", Address: "yamada@example.jp"}, mailcore.Address{Address: "a@example.jp"})
	Record(false, mailcore.Address{Address: "YAMADA@example.jp"}, mailcore.Address{Address: "not-an-address"})
	Record(false, mailcore.Address{Name: "B", Address: "b@example.jp"})
	es := Entries()
	if len(es) != 3 || es[0].Address != "yamada@example.jp" || es[0].Name != "山田" || es[0].Sent != 1 || es[0].Received != 1 ||
		es[1].Address != "b@example.jp" || es[2].Address != "a@example.jp" {
		t.Fatalf("entries %+v", es)
	}
	if st, err := os.Stat(filepath.Join(d, FileName)); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("file %v %v", st, err)
	}
}

func TestMaxEntries(t *testing.T) {
	d := t.TempDir()
	old := mailenv.StateDir
	mailenv.StateDir = func() (string, error) { return d, nil }
	t.Cleanup(func() { mailenv.StateDir = old })
	clock := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	Now = func() time.Time { clock = clock.Add(time.Second); return clock }
	t.Cleanup(func() { Now = time.Now })
	var addrs []mailcore.Address
	for i := 0; i < MaxEntries+5; i++ {
		addrs = append(addrs, mailcore.Address{Address: "u" + string(rune('a'+i%26)) + itoa(i) + "@example.jp"})
	}
	for _, a := range addrs {
		Record(true, a)
	}
	es := Entries()
	if len(es) != MaxEntries {
		t.Fatalf("%d entries", len(es))
	}
	for _, e := range es {
		if e.Address == addrs[0].Address {
			t.Error("the oldest was kept")
		}
	}
}

func itoa(i int) string {
	s := ""
	for {
		s = string(rune('0'+i%10)) + s
		i /= 10
		if i == 0 {
			return s
		}
	}
}
