// Unit tests of the Markdown rendering for mails: absolute addresses in the HTML part, the
// safety of the rendering and the plain-text part.

package markdown

import (
	"strings"
	"testing"
)

const testBaseURL = "https://lan.example.org/respawn"

func TestResolveTarget(t *testing.T) {
	cases := map[string]string{
		"/events/1":            testBaseURL + "/events/1",
		"/media/abc?x=1":       testBaseURL + "/media/abc?x=1",
		"events/1":             testBaseURL + "/events/1",
		"#top":                 testBaseURL + "/#top",
		"https://example.org/": "https://example.org/",
		"mailto:a@example.org": "mailto:a@example.org",
		"javascript:alert(1)":  "javascript:alert(1)",
		"//evil.example/x":     "//evil.example/x",
		"":                     "",
	}
	for target, want := range cases {
		if got := resolveTarget(testBaseURL, target); got != want {
			t.Errorf("resolveTarget(%q) = %q, want %q", target, got, want)
		}
	}
	if got := resolveTarget("", "/events/1"); got != "/events/1" {
		t.Errorf("without a base the target stays: %q", got)
	}
}

func TestRenderMailMakesTargetsAbsolute(t *testing.T) {
	rendered := string(RenderMail("[Event](/events/3) und ![Plan](/media/abc)\n\n[extern](https://example.org)\n\n[ref][r]\n\n[r]: /news/1", testBaseURL))
	for _, expected := range []string{
		`href="` + testBaseURL + `/events/3"`,
		`src="` + testBaseURL + `/media/abc"`,
		`style="max-width:100%;height:auto;"`,
		`href="https://example.org"`,
		`href="` + testBaseURL + `/news/1"`,
	} {
		if !strings.Contains(rendered, expected) {
			t.Errorf("missing %q in %s", expected, rendered)
		}
	}
}

func TestRenderMailStaysSafe(t *testing.T) {
	rendered := strings.ToLower(string(RenderMail("<script>alert(1)</script>\n\n[x](javascript:alert(1)) <b>fett</b>", testBaseURL)))
	for _, forbidden := range []string{"<script", "<b>", `="javascript:`} {
		if strings.Contains(rendered, forbidden) {
			t.Errorf("output contains %q: %s", forbidden, rendered)
		}
	}
}

// mailImageCases are images of a circular mail with what must become of them. An image of another server
// would tell it who opens the mail and when.
var mailImageCases = []struct{ name, source, baseURL, wantHTML, wantText string }{
	{"foreign image", "![Plan](https://evil.tld/a.png)", testBaseURL,
		`<p><a href="https://evil.tld/a.png">Plan</a></p>`, "Plan (https://evil.tld/a.png)"},
	{"foreign image without encryption", "![Plan](http://evil.tld/a.png)", testBaseURL,
		`<p><a href="http://evil.tld/a.png">Plan</a></p>`, "Plan (http://evil.tld/a.png)"},
	{"no alternative text", "![](https://evil.tld/a.png?x=1&y=2)", testBaseURL,
		`<p><a href="https://evil.tld/a.png?x=1&amp;y=2">https://evil.tld/a.png?x=1&amp;y=2</a></p>`, "https://evil.tld/a.png?x=1&y=2"},
	{"without scheme", "![Plan](//evil.tld/a.png)", testBaseURL,
		`<p><a href="//evil.tld/a.png">Plan</a></p>`, "Plan (//evil.tld/a.png)"},
	{"reference", "![Plan][p]\n\n[p]: https://evil.tld/a.png", testBaseURL,
		`<p><a href="https://evil.tld/a.png">Plan</a></p>`, "Plan (https://evil.tld/a.png)"},
	{"title stays plain text", `![Plan](https://evil.tld/a.png "![b](https://evil.tld/b.png)")`, testBaseURL,
		`<p><a href="https://evil.tld/a.png" title="![b](https://evil.tld/b.png)">Plan</a></p>`, "Plan (https://evil.tld/a.png)"},
	{"inside a link", "[![Logo](https://evil.tld/a.png)](/events/3)", testBaseURL,
		`<p><a href="` + testBaseURL + `/events/3">Logo</a></p>`, "Logo (" + testBaseURL + "/events/3)"},
	{"inside a link without any text", "[![](https://evil.tld/a.png)![](https://evil.tld/b.png)](/events/3)", testBaseURL,
		`<p><a href="` + testBaseURL + `/events/3">` + testBaseURL + `/events/3</a></p>`, testBaseURL + "/events/3"},
	{"inside a link with only spaces and formatting", "[ **![](https://evil.tld/a.png)** ](/events/3)", testBaseURL,
		`<p><a href="` + testBaseURL + `/events/3">` + testBaseURL + `/events/3</a></p>`, testBaseURL + "/events/3"},
	{"own and foreign image inside a link", "[![](/media/abc)![](https://evil.tld/a.png)](/events/3)", testBaseURL,
		`<p><a href="` + testBaseURL + `/events/3"><img src="` + testBaseURL + `/media/abc" alt="" style="max-width:100%;height:auto;"></a></p>`,
		testBaseURL + "/media/abc (" + testBaseURL + "/events/3)"},
	{"own image, relative", "![Plan](/media/abc)", testBaseURL,
		`<p><img src="` + testBaseURL + `/media/abc" alt="Plan" style="max-width:100%;height:auto;"></p>`, "Plan (" + testBaseURL + "/media/abc)"},
	{"own image, full address", "![Plan](" + testBaseURL + "/media/abc?a=1&b=2)", testBaseURL,
		`<p><img src="` + testBaseURL + `/media/abc?a=1&amp;b=2" alt="Plan" style="max-width:100%;height:auto;"></p>`,
		"Plan (" + testBaseURL + "/media/abc?a=1&b=2)"},
	{"own image inside a link", "[![Plan](/media/abc)](/events/3)", testBaseURL,
		`<p><a href="` + testBaseURL + `/events/3"><img src="` + testBaseURL + `/media/abc" alt="Plan" style="max-width:100%;height:auto;"></a></p>`,
		"Plan (" + testBaseURL + "/media/abc) (" + testBaseURL + "/events/3)"},
	{"image in the alternative text of another", "![a ![b](https://evil.tld/2)](https://evil.tld/1)", testBaseURL,
		`<p><a href="https://evil.tld/1">a b</a></p>`, "a b (https://evil.tld/1)"},
	{"foreign image in the alternative text of an own one", "![a ![b](https://evil.tld/2)](/media/abc)", testBaseURL,
		`<p><img src="` + testBaseURL + `/media/abc" alt="a b" style="max-width:100%;height:auto;"></p>`,
		"a b (https://evil.tld/2) (" + testBaseURL + "/media/abc)"},
	{"two in one paragraph, then a link", "![a](https://evil.tld/1) ![b](https://evil.tld/2) [c](/events/3)", testBaseURL,
		`<p><a href="https://evil.tld/1">a</a> <a href="https://evil.tld/2">b</a> <a href="` + testBaseURL + `/events/3">c</a></p>`,
		"a (https://evil.tld/1) b (https://evil.tld/2) c (" + testBaseURL + "/events/3)"},
	{"javascript", "![a](javascript:alert(1)) b", testBaseURL, "<p>a b</p>", "a b"},
	{"embedded data", "![a](data:image/png;base64,AAAA) b", testBaseURL, "<p>a b</p>", "a b"},
	{"another scheme", "![a](ftp://evil.tld/a.png) b", testBaseURL, "<p>a b</p>", "a b"},
	{"empty address", "![a]() b", testBaseURL, "<p>a b</p>", "a b"},
	{"formatted alternative text", "![**fett** `code` https://evil.tld](https://evil.tld/a.png)", testBaseURL,
		`<p><a href="https://evil.tld/a.png">fett code https://evil.tld</a></p>`, "fett code https://evil.tld (https://evil.tld/a.png)"},
	{"markup in the alternative text", `![\<script>alert(1)&lt;/script&gt;](https://evil.tld/a.png)`, testBaseURL,
		`<p><a href="https://evil.tld/a.png">&lt;script&gt;alert(1)&lt;/script&gt;</a></p>`, "<script>alert(1)</script> (https://evil.tld/a.png)"},
	{"without a public address, foreign", "![Plan](https://evil.tld/a.png)", "",
		`<p><a href="https://evil.tld/a.png">Plan</a></p>`, "Plan (https://evil.tld/a.png)"},
	{"without a public address, relative", "![Plan](/media/abc)", "", "<p>Plan</p>", "Plan"},
}

// TestMailImages checks that only images below the public address stay images, in both parts of a mail.
func TestMailImages(t *testing.T) {
	for _, testCase := range mailImageCases {
		if got := strings.TrimSpace(string(RenderMail(testCase.source, testCase.baseURL))); got != testCase.wantHTML {
			t.Errorf("%s: RenderMail(%q)\n got %s\nwant %s", testCase.name, testCase.source, got, testCase.wantHTML)
		}
		if got := MailText(testCase.source, testCase.baseURL); got != testCase.wantText {
			t.Errorf("%s: MailText(%q)\n got %s\nwant %s", testCase.name, testCase.source, got, testCase.wantText)
		}
	}
}

// TestDeceptiveMailImages checks addresses that only look like the own site, or that a browser reads
// differently than they are written: none of them may stay an image.
func TestDeceptiveMailImages(t *testing.T) {
	const siteURL = "https://example.org"
	for _, address := range []string{
		"https://example.org.evil.tld/x",
		"https://example.org@evil.tld/x",
		"https://example.org",
		"https://example.organisation/x",
		"http://example.org/x",
		"HTTPS://EXAMPLE.ORG.evil.tld/x",
		"HttpS://evil.tld/x",
		`https://example.org\\.evil.tld/x`,
		`\/\/evil.tld/x`,
		"&#47;&#47;evil.tld/x",
		"&sol;/evil.tld/x",
		"https&colon;//evil.tld/x",
		"&#104;ttps://evil.tld/x",
		"///evil.tld/x",
		"</ /../../x>",
		"/../x",
		"/media/%2e%2E/x",
		"/media/..%2fx",
		`/media/..\\x`,
		"https://example.org/../x",
		"<https://evil.tld/x y>",
		"< https://evil.tld/x>",
		"&#9;https://evil.tld/x",
		"&#1;https://evil.tld/x",
		"ht&#10;tps://evil.tld/x",
		"https:evil.tld/x",
		"https:/evil.tld/x",
	} {
		source := "![Plan](" + address + ")"
		if rendered := string(RenderMail(source, siteURL)); strings.Contains(rendered, "<img") || !strings.Contains(rendered, "Plan") {
			t.Errorf("RenderMail(%q) = %s, want no image", source, rendered)
		}
	}
	// These look strange, but what the mail contains is below the own address
	for source, want := range map[string]string{
		`![x](/\\evil.tld/x)`:       `src="https://example.org/%5Cevil.tld/x"`,
		"![x](/&#47;evil.tld/x)":    `<a href="//evil.tld/x"`,
		"![x](/a?to=../x&amp;lt;b)": `src="https://example.org/a?to=../x&amp;lt;b"`,
	} {
		if rendered := string(RenderMail(source, siteURL)); !strings.Contains(rendered, want) {
			t.Errorf("RenderMail(%q) = %s, want %s", source, rendered, want)
		}
	}
}

// The rendering for the website must not change its targets.
func TestRenderKeepsRelativeTargets(t *testing.T) {
	if rendered := string(Render("[Event](/events/3)")); !strings.Contains(rendered, `href="/events/3"`) {
		t.Errorf("website rendering changed: %s", rendered)
	}
	if rendered := string(Render("![Plan](https://evil.tld/a.png)")); !strings.Contains(rendered, `<img src="https://evil.tld/a.png" alt="Plan">`) {
		t.Errorf("website rendering changed: %s", rendered)
	}
}

func TestMailText(t *testing.T) {
	cases := []struct{ name, source, want string }{
		{"headings", "# Einlass\n\n## Zeiten\n\n### Mehr", "Einlass\n=======\n\nZeiten\n------\n\nMehr"},
		{"formatting stripped", "**fett**, _kursiv_, ~~weg~~ und `code *x*`", "fett, kursiv, weg und code *x*"},
		{"line breaks", "Zeile 1\nZeile 2\n\nAbsatz", "Zeile 1\nZeile 2\n\nAbsatz"},
		{"link", "[Zum Event](/events/3)", "Zum Event (" + testBaseURL + "/events/3)"},
		{"link equals address", "[https://example.org](https://example.org)", "https://example.org"},
		{"autolink", "siehe <https://example.org/a> und https://example.org/b", "siehe https://example.org/a und https://example.org/b"},
		{"image", "![Sitzplan](/media/abc)", "Sitzplan (" + testBaseURL + "/media/abc)"},
		{"image without alt", "![](/media/abc)", testBaseURL + "/media/abc"},
		{"dangerous link", "[klick](javascript:alert(1))", "klick"},
		{"bullet list", "- eins\n- zwei", "- eins\n- zwei"},
		{"numbered list", "3. drei\n4. vier", "3. drei\n4. vier"},
		{"nested list", "- eins\n    - innen\n- zwei", "- eins\n  - innen\n- zwei"},
		{"task list", "- [x] fertig\n- [ ] offen", "- [x] fertig\n- [ ] offen"},
		{"quote", "> erste\n> zweite", "> erste\n> zweite"},
		{"code block", "```\na  b\n\nc\n```", "    a  b\n\n    c"},
		{"rule", "oben\n\n---\n\nunten", "oben\n\n----------\n\nunten"},
		{"raw html dropped", "Hallo <b>du</b>\n\n<script>alert(1)</script>", "Hallo du"},
		{"entities and escapes", `Tisch &amp; Stuhl \*kein kursiv\* &auml;`, "Tisch & Stuhl *kein kursiv* ä"},
		{"table", "| Tag | Zeit |\n|---|---|\n| Fr | 18 Uhr |", "Tag | Zeit\n----|-------\nFr  | 18 Uhr"},
		{"empty", "", ""},
	}
	for _, testCase := range cases {
		if got := MailText(testCase.source, testBaseURL); got != testCase.want {
			t.Errorf("%s: MailText(%q) = %q, want %q", testCase.name, testCase.source, got, testCase.want)
		}
	}
}
