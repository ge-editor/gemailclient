package account

import (
	"errors"
	"fmt"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/compose"
	"github.com/ge-editor/gemailclient/mailcore/idn"
)

// Compose は新しいメール・返信・転送に自動で入れるもの。[account.compose] では書いたキーだけが
// 全体の [compose] に勝つ（cc = [] や signature = "" で、そのアカウントでは入れないようにできる）。
type Compose struct {
	Cc  []string `toml:"cc"` // 「アドレス」か「名前 <アドレス>」
	Bcc []string `toml:"bcc"`
	// Priority は重要度：high / normal / low / none（ヘッダを付けない）。
	Priority *string `toml:"priority"`
	// ReadReceipt が true なら、開封通知（MDN）を差出人のアドレスに求める。
	ReadReceipt *bool `toml:"read_receipt"`
	// Signature は初めから入れる署名（[[signature]] の id。空なら入れない）。
	Signature *string `toml:"signature"`
}

// Signature は署名 1 つ。Text と File のどちらか 1 つ。
type Signature struct {
	ID   string `toml:"id"`   // [compose] の signature が指す（空なら Name。id が無かった頃の設定）
	Name string `toml:"name"` // 表示用（空なら ID）
	Text string `toml:"text"`
	File string `toml:"file"` // UTF-8 のテキスト。使うたびに読む
}

// Template は定型文 1 つ。Text と File のどちらか 1 つ。
type Template struct {
	Name    string `toml:"name"`    // 選ぶときに見せる名前
	Subject string `toml:"subject"` // 一緒に入れる件名（空なら件名に触れない）
	Text    string `toml:"text"`
	File    string `toml:"file"` // UTF-8 のテキスト。使うたびに読む
}

func (c *Config) normalizeCompose() error {
	ids := map[string]bool{}
	for i := range c.Signatures {
		s := &c.Signatures[i]
		s.ID = strings.TrimSpace(s.ID)
		if strings.TrimSpace(s.Name) == "" {
			s.Name = s.ID
		}
		if err := normalizeText("signature", i, &s.Name, s.Text, &s.File); err != nil {
			return err
		}
		if s.ID == "" {
			s.ID = s.Name
		}
		if strings.ContainsFunc(s.ID, unicode.IsControl) {
			return fmt.Errorf("signature %d: id must be one line", i+1)
		}
		if ids[s.ID] {
			return fmt.Errorf("signature %q: duplicate id (id defaults to name)", s.ID)
		}
		ids[s.ID] = true
	}
	for i := range c.Templates {
		t := &c.Templates[i]
		if err := normalizeText("template", i, &t.Name, t.Text, &t.File); err != nil {
			return err
		}
		t.Subject = strings.TrimSpace(t.Subject)
		if strings.ContainsFunc(t.Subject, unicode.IsControl) {
			return fmt.Errorf("template %q: subject must be one line", t.Name)
		}
	}
	if err := c.Compose.check(ids); err != nil {
		return fmt.Errorf("compose: %w", err)
	}
	for i := range c.Accounts {
		if err := c.Accounts[i].Compose.check(ids); err != nil {
			return fmt.Errorf("account %s: compose: %w", c.Accounts[i].ID, err)
		}
	}
	return nil
}

// normalizeText は署名・定型文（kind）の i 番目の name・text・file を確かめて整える。
func normalizeText(kind string, i int, name *string, text string, file *string) error {
	*name = strings.TrimSpace(*name)
	if *name == "" || strings.ContainsAny(*name, "\r\n\t") {
		return fmt.Errorf("%s %d: name is required (one line)", kind, i+1)
	}
	*file = expandHome(strings.TrimSpace(*file))
	if (strings.TrimSpace(text) != "") == (*file != "") {
		return fmt.Errorf("%s %q: needs exactly one of text and file", kind, *name)
	}
	if *file != "" && !filepath.IsAbs(*file) {
		return fmt.Errorf("%s %q: file must be absolute or start with ~/: %q", kind, *name, *file)
	}
	return nil
}

func (p Compose) check(signatures map[string]bool) error {
	if _, err := parseAddresses("cc", p.Cc); err != nil {
		return err
	}
	if _, err := parseAddresses("bcc", p.Bcc); err != nil {
		return err
	}
	if p.Priority != nil {
		if _, err := parsePriority(*p.Priority); err != nil {
			return err
		}
	}
	if p.Signature != nil && *p.Signature != "" && !signatures[*p.Signature] {
		return fmt.Errorf("signature: there is no [[signature]] with id %q", *p.Signature)
	}
	return nil
}

func parsePriority(s string) (mailcore.Importance, error) {
	if strings.EqualFold(strings.TrimSpace(s), "none") {
		return mailcore.ImportanceNone, nil
	}
	v, ok := mailcore.ParseImportance(s)
	if !ok {
		return "", fmt.Errorf("priority must be high, normal, low or none, not %q", s)
	}
	return v, nil
}

func parseAddresses(key string, list []string) ([]mailcore.Address, error) {
	var out []mailcore.Address
	for _, s := range list {
		as := compose.ParseAddresses(s)
		if len(as) == 0 {
			return nil, fmt.Errorf("%s: empty address", key)
		}
		for _, a := range as {
			ascii, err := idn.ASCII(a.Address)
			if err == nil {
				var p *mail.Address
				if p, err = mail.ParseAddress(ascii); err == nil && (p.Address != ascii || p.Name != "") {
					err = errors.New("not an address")
				}
			}
			if err != nil || strings.ContainsAny(a.Name, "\r\n\x00") {
				return nil, fmt.Errorf("%s: invalid address %q", key, s)
			}
			out = append(out, a)
		}
	}
	return out, nil
}

// ComposeDefaults は、全体の [compose] に各アカウントの上書きを重ねたもの（Normalize の後に呼ぶ）。
func (c *Config) ComposeDefaults() map[mailcore.AccountID]mailcore.ComposeDefaults {
	out := map[mailcore.AccountID]mailcore.ComposeDefaults{}
	for i := range c.Accounts {
		p, o := c.Compose, c.Accounts[i].Compose
		if o.Cc != nil {
			p.Cc = o.Cc
		}
		if o.Bcc != nil {
			p.Bcc = o.Bcc
		}
		if o.Priority != nil {
			p.Priority = o.Priority
		}
		if o.ReadReceipt != nil {
			p.ReadReceipt = o.ReadReceipt
		}
		if o.Signature != nil {
			p.Signature = o.Signature
		}
		var d mailcore.ComposeDefaults
		d.Cc, _ = parseAddresses("cc", p.Cc) // Normalize で確かめてある
		d.Bcc, _ = parseAddresses("bcc", p.Bcc)
		if p.Priority != nil {
			d.Importance, _ = parsePriority(*p.Priority)
		}
		d.ReadReceipt = p.ReadReceipt != nil && *p.ReadReceipt
		if p.Signature != nil {
			d.Signature = *p.Signature
		}
		out[mailcore.AccountID(c.Accounts[i].ID)] = d
	}
	return out
}

// SignatureList は署名の一覧（設定の順）。
func (c *Config) SignatureList() []mailcore.Signature {
	var out []mailcore.Signature
	for _, s := range c.Signatures {
		out = append(out, mailcore.Signature{ID: s.ID, Name: s.Name, Text: textReader("signature", s.Name, s.Text, s.File)})
	}
	return out
}

// TemplateList は定型文の一覧（設定の順）。
func (c *Config) TemplateList() []mailcore.Template {
	var out []mailcore.Template
	for _, t := range c.Templates {
		out = append(out, mailcore.Template{Name: t.Name, Subject: t.Subject, Text: textReader("template", t.Name, t.Text, t.File)})
	}
	return out
}

// maxText は署名・定型文のファイルの大きさの上限（違うファイルを指したときに、全部を読み込まない）。
const maxText = 64 << 10

// textReader は署名・定型文（kind）の本文を読む関数。file が空なら text。
func textReader(kind, name, text, file string) func() (string, error) {
	return func() (string, error) {
		if file == "" {
			return text, nil
		}
		fi, err := os.Stat(file)
		if err != nil {
			return "", fmt.Errorf("%s %q: %w", kind, name, err)
		}
		if !fi.Mode().IsRegular() || fi.Size() > maxText {
			return "", fmt.Errorf("%s %q: %s is not a text file of up to 64 KiB", kind, name, file)
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("%s %q: %w", kind, name, err)
		}
		if !utf8.Valid(b) {
			return "", fmt.Errorf("%s %q: %s is not UTF-8", kind, name, file)
		}
		if strings.TrimSpace(string(b)) == "" {
			return "", fmt.Errorf("%s %q: %s is empty", kind, name, file)
		}
		return string(b), nil
	}
}
