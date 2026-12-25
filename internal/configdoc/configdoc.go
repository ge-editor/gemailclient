// Package configdoc は、設定ファイルのテンプレート（contrib/config）と docs/configuration の
// キーの一覧が、設定の構造体（TOML のタグ）と食い違っていないかをテストで確かめるためのもの。
package configdoc

import (
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
)

// StructKeys は v（構造体）の TOML のキーのうち、値を持つもの（表でないもの）の名前を集める。
// 埋め込みの構造体はその中のキーを、構造体・構造体のスライス・構造体へのポインタは中を見る。
func StructKeys(v any) []string {
	set := map[string]bool{}
	walk(reflect.TypeOf(v), set)
	return sorted(set)
}

func walk(t reflect.Type, set map[string]bool) {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
		t = t.Elem()
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.Anonymous {
			walk(f.Type, set)
			continue
		}
		name := strings.Split(f.Tag.Get("toml"), ",")[0]
		if name == "" || name == "-" {
			continue
		}
		ft := f.Type
		for ft.Kind() == reflect.Pointer || ft.Kind() == reflect.Slice {
			ft = ft.Elem()
		}
		if ft.Kind() == reflect.Struct && !isValue(ft) {
			walk(ft, set)
			continue
		}
		set[name] = true
	}
}

// isValue は構造体でも 1 つの値として書く型（"10s" と書く Duration など）なら true。
func isValue(t reflect.Type) bool {
	_, ok := reflect.New(t).Interface().(interface{ UnmarshalText([]byte) error })
	return ok
}

var templateKey = regexp.MustCompile(`^#?\s*([a-z][a-z0-9_]*)\s*=`)

// TemplateKeys はテンプレートに書いてあるキー（「# キー = 値」のように省略して書いたものも）。
func TemplateKeys(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, line := range strings.Split(string(b), "\n") {
		if m := templateKey.FindStringSubmatch(line); m != nil {
			set[m[1]] = true
		}
	}
	return sorted(set), nil
}

var (
	docSection = regexp.MustCompile(`(?m)^## \d+\. `)
	backticked = regexp.MustCompile("`([a-z][a-z0-9_]*)`")
)

// DocKeys は docs/configuration（.md・.en.md）の「## N. <heading>」の節の表の 1 列目に書いたキー。
func DocKeys(path, heading string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s := string(b)
	locs := docSection.FindAllStringIndex(s, -1)
	set := map[string]bool{}
	for i, l := range locs {
		end := len(s)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		sec := s[l[0]:end]
		first, _, _ := strings.Cut(sec, "\n")
		if strings.TrimSpace(first[l[1]-l[0]:]) != heading {
			continue
		}
		for _, line := range strings.Split(sec, "\n") {
			if !strings.HasPrefix(line, "| `") {
				continue
			}
			cell := strings.Split(line, "|")[1]
			for _, m := range backticked.FindAllStringSubmatch(cell, -1) {
				set[m[1]] = true
			}
		}
	}
	return sorted(set), nil
}

func sorted(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Diff は a にだけあるもの・b にだけあるもの。
func Diff(a, b []string) (onlyA, onlyB []string) {
	in := func(xs []string) map[string]bool {
		m := map[string]bool{}
		for _, x := range xs {
			m[x] = true
		}
		return m
	}
	ma, mb := in(a), in(b)
	for _, x := range a {
		if !mb[x] {
			onlyA = append(onlyA, x)
		}
	}
	for _, x := range b {
		if !ma[x] {
			onlyB = append(onlyB, x)
		}
	}
	return
}
