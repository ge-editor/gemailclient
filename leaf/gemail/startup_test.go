package gemail

import "testing"

func TestShouldRestoreMail(t *testing.T) {
	for _, tt := range []struct {
		name string
		a    StartupArgs
		env  string
		exe  string
		want bool
	}{
		{"no args", StartupArgs{}, "", "gemail", true},
		{"ge (plain editor)", StartupArgs{}, "", "ge", false},
		{"other name", StartupArgs{}, "", "my-ge", false},
		{"opt out", StartupArgs{}, "1", "gemail", false},
		{"file", StartupArgs{Files: []string{"a.txt"}}, "", "gemail", false},
		{"directory", StartupArgs{WorkSpaces: []string{"."}}, "", "gemail", false},
		{"--work", StartupArgs{WorkFiles: []string{"x.ge-workspace"}}, "", "gemail", false},
		{"--default-work", StartupArgs{DefaultWork: true}, "", "gemail", false},
		{"stdin", StartupArgs{StdinRead: true}, "", "gemail", false},
		{"--remote", StartupArgs{Remote: true}, "", "gemail", false},
		{"--version", StartupArgs{ShowVersion: true}, "", "gemail", false},
	} {
		if got := ShouldRestoreMail(tt.a, tt.env, tt.exe); got != tt.want {
			t.Errorf("%s: got %v want %v", tt.name, got, tt.want)
		}
	}
}
