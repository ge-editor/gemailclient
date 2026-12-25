package ui

import (
	"reflect"
	"testing"
)

func TestComplete(t *testing.T) {
	tags := []string{"取引先", "営業部", "営業部/1課", "営業部/2課", "Family"}
	for _, tt := range []struct {
		in    string
		multi bool
		want  string
		m     []string
	}{
		{"取", false, "取引先", []string{"取引先"}},
		{"営", false, "営業部", []string{"営業部", "営業部/1課", "営業部/2課"}},
		{"営業部/", false, "営業部/", []string{"営業部/1課", "営業部/2課"}},
		{"fam", false, "Family", []string{"Family"}},
		{"1課", false, "営業部/1課", []string{"営業部/1課"}},
		{"課", false, "課", []string{"営業部/1課", "営業部/2課"}},
		{"x", false, "x", nil},
		{"Family, 取", true, "Family, 取引先", []string{"取引先"}},
		{"Family,取", true, "Family, 取引先", []string{"取引先"}},
	} {
		got, m := Complete(tt.in, tags, tt.multi)
		if got != tt.want || !reflect.DeepEqual(m, tt.m) {
			t.Errorf("Complete(%q) = %q %v, want %q %v", tt.in, got, m, tt.want, tt.m)
		}
	}
}
