package templaterules

import (
	"strings"
	"testing"
	"text/template/parse"
)

// TestCheckMarkup covers what every way through the branches may write.
func TestCheckMarkup(t *testing.T) {
	cases := map[string]struct {
		source  string
		wantErr string // part of the message; empty = allowed
	}{
		"link that loads":         {`<a hx-get="/news" hx-target="#x" data-hx-swap="innerHTML">x</a>`, ""},
		"conditional attributes":  {`<a{{""}} href="/"{{if .A}} hidden{{else}} rel="next"{{end}} title="x">x</a>`, ""},
		"list":                    {`{{range .A}}<li>{{.}}</li>{{else}}none{{end}}`, ""},
		"text":                    {`<p>performance = good, shipping = free</p>`, ""},
		"without a value":         {`<body hx-disable>`, `"hx-disable"`},
		"many spaces":             {`<b hx-vals` + strings.Repeat(" ", 70) + `{{if .A}}{{else}}z{{end}}="x">`, `"hx-vals"`},
		"form and many spaces":    {`<b form` + strings.Repeat(" ", 70) + `{{if .A}}{{else}}z{{end}}="x">`, `form`},
		"bogus comment":           {`<?x a="><b>">`, `"<?"`},
		"nested loops":            {`<a hx-{{range .A}}{{if .A}}b{{else}}> hx-c{{end}}{{range .A}}{{if .A}}d{{else}}> hx-e{{end}}{{range .A}}{{if .A}}f{{else}}> hx-g{{end}}{{end}}{{end}}{{end}}`, `"hx-`},
		"plural":                  {`{{range .A}}team{{if .B}}s{{end}}{{end}}`, ""},
		"word that ends like one": {`{{if .A}}plat{{else}}uni{{end}}form = <b title="platform{{if .A}}s{{end}} = 1">x</b>`, ""},
		"two words in a loop":     {`{{range .A}}{{if .B}}h{{else}}post{{end}}{{if .C}}form{{end}}{{end}}`, ""},
		"inherited values":        {`<body hx-vals='{}'>`, `"hx-vals"`},
		"inherited headers":       {"<body HX-Headers\n= '{}'>", `"hx-headers"`},
		"confirmation":            {`<div hx-confirm="x">`, `"hx-confirm"`},
		"event handler":           {`<div hx-on:click="x">`, `"hx-on:click"`},
		"branch in the word":      {`<div hx-p{{if .A}}{{else}}z{{end}}ost="x">`, `"hx-p`},
		"form in the word":        {`<b f{{if .A}}{{else}}z{{end}}orm="x">`, `form=`},
		"closing tag":             {`x<{{if .A}}/{{end}}form>`, `form`},
		"continue in a loop":      {`<b {{range .A}}{{if .B}}hx-{{continue}}{{end}}vals{{end}}="x">`, "too many branches"},
		"endless word":            {`<b hx-{{range .A}}{{if .B}}a{{else}}b{{end}}{{end}}>`, "too many branches"},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			trees, err := parse.Parse("block", testCase.source, "", "")
			if err != nil {
				t.Fatal(err)
			}
			err = CheckMarkup(trees["block"].Root, AllowLoading)
			switch {
			case testCase.wantErr == "" && err != nil:
				t.Errorf("refused: %v", err)
			case testCase.wantErr != "" && (err == nil || !strings.Contains(err.Error(), testCase.wantErr)):
				t.Errorf("error = %v, want one with %s", err, testCase.wantErr)
			}
		})
	}
}
