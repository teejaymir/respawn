// Unit tests for check-architecture: the rules are checked with small source texts, the
// list of exceptions with violations made up for the test, the walk with files in memory.
package main

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// ruleCase is a source text with the violations it should cause, as "rule symbol".
type ruleCase struct {
	name    string
	path    string
	content string
	want    []string
}

// checkRuleCases runs checkFile for each case and compares the violations in their order.
func checkRuleCases(t *testing.T, cases []ruleCase) {
	t.Helper()
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			violations, err := checkFile(testCase.path, testCase.content)
			if err != nil {
				t.Fatalf("source does not parse: %v", err)
			}
			var got []string
			for _, found := range violations {
				got = append(got, strings.TrimSpace(found.rule+" "+found.symbol))
			}
			if !slices.Equal(got, testCase.want) {
				t.Errorf("got %q, want %q", got, testCase.want)
			}
		})
	}
}

// ---------- Layers ----------

// TestHandlerStore checks which fields of which structs count as a store in a handler.
func TestHandlerStore(t *testing.T) {
	checkRuleCases(t, []ruleCase{
		{"own and foreign store", "internal/news/handler.go",
			"package news\ntype Handler struct {\n store *Store\n users, admins *auth.Store\n media *media.MediaStore\n}\n",
			[]string{"handler-store Handler.store", "handler-store Handler.users", "handler-store Handler.admins", "handler-store Handler.media"}},
		{"embedded store", "internal/news/handler.go",
			"package news\ntype LinkHandler struct {\n *Store\n *auth.UserStore\n}\n",
			[]string{"handler-store LinkHandler.Store", "handler-store LinkHandler.UserStore"}},
		{"pool", "internal/news/handler.go",
			"package news\nimport \"github.com/jackc/pgx/v5/pgxpool\"\ntype Handler struct { db *pgxpool.Pool }\n",
			[]string{"handler-store Handler.db"}},
		{"pool with import alias", "internal/news/handler.go",
			"package news\nimport postgres \"github.com/jackc/pgx/v5/pgxpool\"\ntype Handler struct { db *postgres.Pool }\n",
			[]string{"handler-store Handler.db"}},
		{"other pool", "internal/news/handler.go",
			"package news\nimport \"respawn/internal/workers\"\ntype Handler struct { workers *workers.Pool }\n", nil},
		{"service field", "internal/news/handler.go",
			"package news\ntype Handler struct {\n service *Service\n render *web.Renderer\n storeName string\n}\n", nil},
		{"store in a service", "internal/news/service.go",
			"package news\ntype Service struct { store *Store }\n", nil},
		{"outside internal", "web/web.go",
			"package web\ntype Handler struct { store *Store }\n", nil},
	})
}

// TestHandlerStoreAccess checks which ways to the store of another type are found.
func TestHandlerStoreAccess(t *testing.T) {
	checkRuleCases(t, []ruleCase{
		{"fields and calls", "internal/payments/admin.go",
			"package payments\nfunc (h *Handler) list() { load(h.service.store) }\nfunc (h AdminHandler) show() { load(service.db) }\nfunc (h *Handler) pick() { h.library.Store().List(ctx) }\n",
			[]string{"handler-store-access Handler.list", "handler-store-access AdminHandler.show", "handler-store-access Handler.pick"}},
		{"store and its pool in one line", "internal/payments/admin.go",
			"package payments\nfunc (h *Handler) list() { load(h.service.store.db) }\n", []string{"handler-store-access Handler.list"}},
		{"in a closure", "internal/payments/admin.go",
			"package payments\nfunc (h *Handler) list() { run(func() { h.service.store.List(ctx) }) }\n", []string{"handler-store-access Handler.list"}},
		{"own field", "internal/payments/admin.go",
			"package payments\nfunc (h *Handler) list() { h.store.List(ctx); load(h.db) }\n", nil},
		{"other uses of the name", "internal/payments/admin.go",
			"package payments\nfunc (h *Handler) list() { h.counter.Store(1); h.service.List(ctx); h.service.storeName() }\n", nil},
		{"not in a handler", "internal/payments/service.go",
			"package payments\nfunc (s *Service) list() { load(s.other.store); s.library.Store() }\nfunc build() { library.Store() }\n", nil},
	})
}

// TestStoreAccessor checks which methods count as handing out the store.
func TestStoreAccessor(t *testing.T) {
	checkRuleCases(t, []ruleCase{
		{"service", "internal/support/service.go",
			"package support\nfunc (s *Service) Store() *Store { return s.store }\n", []string{"store-accessor Service.Store"}},
		{"other receiver and package", "internal/media/library.go",
			"package media\nfunc (library Library) Store() *files.FileStore { return nil }\n", []string{"store-accessor Library.Store"}},
		{"other name, parameter, several results", "internal/media/library.go",
			"package media\nfunc (library *Library) Files(name string) (*Store, error) { return nil, nil }\nfunc (library *Library) files() *Store { return nil }\n",
			[]string{"store-accessor Library.Files", "store-accessor Library.files"}},
		{"other result", "internal/media/library.go",
			"package media\nfunc (library *Library) Store() error { return nil }\nfunc (library *Library) save() {}\n", nil},
		{"function", "internal/media/library.go",
			"package media\nfunc Store() *FileStore { return nil }\n", nil},
	})
}

// TestRequestInCore checks where the request is forbidden and what stays allowed.
func TestRequestInCore(t *testing.T) {
	const imports = "import (\n \"net/http\"\n \"respawn/web\"\n)\n"
	checkRuleCases(t, []ruleCase{
		{"service file", "internal/news/service.go",
			"package news\n" + imports + "func (s *Service) Save(r *http.Request) {}\nfunc helper() {\n web.Toast(nil, \"\", \"\")\n}\ntype page struct { data web.PageData }\nvar handler http.HandlerFunc\n",
			[]string{"request-in-core Service.Save", "request-in-core helper", "request-in-core page", "request-in-core handler"}},
		{"file name ending", "internal/events/check_in_store.go",
			"package events\n" + imports + "func load(w http.ResponseWriter) {}\n", []string{"request-in-core load"}},
		{"store method in another file", "internal/media/picker.go",
			"package media\n" + imports + "func (s *Store) Load(r *http.Request) {}\nfunc (h *Handler) show(r *http.Request) {}\nfunc show(r *http.Request) {}\n",
			[]string{"request-in-core Store.Load"}},
		{"import alias", "internal/news/store.go",
			"package news\nimport nethttp \"net/http\"\nfunc load(r *nethttp.Request) {}\n", []string{"request-in-core load"}},
		{"same name from another package", "internal/news/store.go",
			"package news\nimport http \"respawn/internal/fakehttp\"\nfunc load(r *http.Request) {}\n", nil},
		{"allowed names", "internal/paypal/service.go",
			"package paypal\n" + imports + "type Service struct { client *http.Client }\nfunc (s *Service) Pay() error {\n _ = web.TruncateRunes(\"\", 1)\n _ = web.FieldErrors{}\n return &web.UserError{Status: http.StatusNotFound}\n}\n", nil},
		{"handler file", "internal/news/handler.go",
			"package news\n" + imports + "func (h *Handler) show(w http.ResponseWriter, r *http.Request) { web.Redirect(w, r, \"/\") }\n", nil},
	})
}

// TestRequestNames checks every forbidden name on its own, so that none gets lost.
func TestRequestNames(t *testing.T) {
	namesByPackage := map[string][]string{
		"net/http": {"Request", "ResponseWriter", "Handler", "HandlerFunc", "ServeMux", "Cookie"},
		"respawn/web": {"Renderer", "PageData", "Toast", "SetFlash", "Redirect", "IsHTMX", "IsPartial",
			"SelectPartial", "PathID", "PageNumber"},
	}
	for importPath, names := range namesByPackage {
		if len(requestNames[importPath]) != len(names) {
			t.Errorf("%s: the rule has %d names, the test %d", importPath, len(requestNames[importPath]), len(names))
		}
		for _, name := range names {
			checkRuleCases(t, []ruleCase{{importPath + "." + name, "internal/news/store.go",
				"package news\nimport known \"" + importPath + "\"\nfunc load() { use(known." + name + ") }\n",
				[]string{"request-in-core load"}}})
		}
	}
}

// TestRepeatedReports checks that the same message for the same line appears once, but
// different messages and different lines stay apart.
func TestRepeatedReports(t *testing.T) {
	checkRuleCases(t, []ruleCase{
		{"same type twice in a line", "internal/news/store.go",
			"package news\nimport \"net/http\"\nfunc load(first *http.Request, second *http.Request) {}\n",
			[]string{"request-in-core load"}},
		{"two types in a line", "internal/news/store.go",
			"package news\nimport \"net/http\"\nfunc load(w http.ResponseWriter, r *http.Request) {}\n",
			[]string{"request-in-core load", "request-in-core load"}},
		{"same type in two lines", "internal/news/store.go",
			"package news\nimport \"net/http\"\nfunc load(first *http.Request,\n second *http.Request) {}\n",
			[]string{"request-in-core load", "request-in-core load"}},
	})
}

// TestSQLOutsideStore checks which calls count as SQL and where they are allowed.
func TestSQLOutsideStore(t *testing.T) {
	const transaction = "import \"github.com/jackc/pgx/v5\"\nfunc (%s) save() {\n pgx.BeginFunc(ctx, db, nil)\n db.Begin(ctx)\n db.BeginTx(ctx, options)\n}\n"
	transactionOf := func(receiver string) string { return strings.Replace(transaction, "%s", receiver, 1) }
	threeTimes := func(symbol string) []string {
		return []string{"sql-outside-store " + symbol, "sql-outside-store " + symbol, "sql-outside-store " + symbol}
	}
	checkRuleCases(t, []ruleCase{
		{"running SQL", "internal/news/admin.go",
			"package news\nfunc (h *Handler) list() {\n h.db.Query(ctx, \"\")\n}\nfunc count() {\n db.QueryRow(ctx, \"\")\n}\nfunc change() {\n tx.Exec(ctx, \"\")\n}\nfunc fill() {\n tx.SendBatch(ctx, batch)\n}\nfunc copyRows() {\n tx.CopyFrom(ctx, table, columns, rows)\n}\n",
			[]string{"sql-outside-store Handler.list", "sql-outside-store count", "sql-outside-store change", "sql-outside-store fill", "sql-outside-store copyRows"}},
		{"in a service", "internal/news/service.go",
			"package news\nfunc (s *Service) list() { s.db.Query(ctx, \"\") }\n", []string{"sql-outside-store Service.list"}},
		{"same names with fewer arguments", "internal/news/admin.go",
			"package news\nfunc show() {\n _ = r.URL.Query().Get(\"q\")\n command.Exec(ctx)\n buffer.CopyFrom(reader, 1)\n}\n", nil},
		{"store file", "internal/news/store_posts.go", "package news\nfunc load() { db.Query(ctx, \"\"); db.Begin(ctx) }\n", nil},
		{"file name ending with store", "internal/events/check_in_store.go", "package events\nfunc load() { db.Query(ctx, \"\"); db.Begin(ctx) }\n", nil},
		{"file name that only contains store", "internal/revisions/restore.go",
			"package revisions\nfunc restore() { db.Exec(ctx, \"\") }\n", []string{"sql-outside-store restore"}},
		{"file name ending with service", "internal/events/check_in_service.go",
			"package events\nfunc save() {\n db.Begin(ctx)\n db.Exec(ctx, \"\")\n}\n", []string{"sql-outside-store save"}},
		{"database package", "internal/database/migrate.go", "package database\nfunc run() { db.Exec(ctx, \"\") }\n", nil},
		{"sample data", "internal/sampledata/news.go", "package sampledata\nfunc run() { db.Exec(ctx, \"\") }\n", nil},
		{"transaction in a handler", "internal/news/admin.go", "package news\n" + transactionOf("h *Handler"), threeTimes("Handler.save")},
		{"transaction in a service file", "internal/news/service.go", "package news\n" + transactionOf("helper"), nil},
		{"transaction in a service method", "internal/news/publish.go", "package news\n" + transactionOf("s *Service"), nil},
		{"transaction with import alias", "internal/news/admin.go",
			"package news\nimport postgres \"github.com/jackc/pgx/v5\"\nfunc save() { postgres.BeginTxFunc(ctx, db, options, nil) }\n",
			[]string{"sql-outside-store save"}},
		{"other function of this name", "internal/news/admin.go",
			"package news\nimport \"respawn/internal/span\"\nfunc save() { span.BeginFunc(ctx, db, nil); span.Begin() }\n", nil},
	})
}

// TestSymbolOfGenericReceiver checks that type parameters do not appear in the symbol.
func TestSymbolOfGenericReceiver(t *testing.T) {
	checkRuleCases(t, []ruleCase{
		{"one and two parameters", "internal/hooks/hooks.go",
			"package hooks\nfunc (h *Hook[T]) save() { db.Exec(ctx, \"\") }\nfunc (p Pair[A, B]) save() { db.Exec(ctx, \"\") }\n",
			[]string{"sql-outside-store Hook.save", "sql-outside-store Pair.save"}},
	})
}

// ---------- Lengths ----------

// TestLengths checks both limits at their edges, and that comments above a function do not
// count for the function.
func TestLengths(t *testing.T) {
	functionOf := func(lines int) string {
		return "package web\n// Comment.\n// Comment.\nfunc (r *Renderer) long() {\n" + strings.Repeat("\n", lines-2) + "}\n"
	}
	fileOf := func(lines int) string { return "package web\n" + strings.Repeat("\n", lines-1) }
	checkRuleCases(t, []ruleCase{
		{"function at the limit", "web/web.go", functionOf(80), nil},
		{"function above the limit", "web/web.go", functionOf(81), []string{"function-length Renderer.long"}},
		{"file at the limit", "cmd/server/main.go", fileOf(500), nil},
		{"file above the limit", "cmd/server/main.go", fileOf(501), []string{"file-length"}},
		{"last line without line break", "cmd/server/main.go", fileOf(500) + "// end", []string{"file-length"}},
	})

	violations, err := checkFile("web/web.go", functionOf(95))
	if err != nil || len(violations) != 1 || violations[0].lines != 95 || violations[0].line != 4 {
		t.Errorf("want one violation with 95 lines in line 4, got %+v (%v)", violations, err)
	}
}

// ---------- Walk ----------

// TestCollectViolations checks which files are read and that a broken file is an error.
func TestCollectViolations(t *testing.T) {
	const broken = "package x\nfunc run() { db.Exec(ctx, \"\") }\n"
	projectFiles := fstest.MapFS{
		"internal/news/admin.go":              {Data: []byte(broken)},
		"internal/news/admin_test.go":         {Data: []byte(broken)},
		"internal/news/page.html":             {Data: []byte("<p>")},
		"internal/discord/discordtest/api.go": {Data: []byte(broken)},
		"internal/.hidden/admin.go":           {Data: []byte(broken)},
		"web/web.go":                          {Data: []byte("package web\n")},
		"cmd/server/main.go":                  {Data: []byte("package main\n")},
		"scripts/tool/main.go":                {Data: []byte(broken)},
	}
	violations, err := collectViolations(projectFiles)
	if err != nil {
		t.Fatal(err)
	}
	if len(violations) != 1 || violations[0].path != "internal/news/admin.go" || violations[0].line != 2 {
		t.Errorf("want only internal/news/admin.go:2, got %+v", violations)
	}

	projectFiles["web/broken.go"] = &fstest.MapFile{Data: []byte("package web\nfunc {")}
	if _, err := collectViolations(projectFiles); err == nil || !strings.Contains(err.Error(), "web/broken.go") {
		t.Errorf("want a parser error for web/broken.go, got %v", err)
	}
	if _, err := collectViolations(fstest.MapFS{}); err == nil {
		t.Error("want an error for missing folders")
	}
}

// ---------- Exceptions ----------

// TestParseExceptions checks comments, the three forms of an entry and all kinds of
// entries that are refused.
func TestParseExceptions(t *testing.T) {
	exceptions, problems := parseExceptions("# Header\n\nhandler-store a.go Handler.store # reason\n" +
		"file-length b.go 1100\nfunction-length c.go Service.Run 210\n")
	want := []exception{
		{violationKey{ruleHandlerStore, "a.go", "Handler.store"}, 0, 3},
		{violationKey{ruleFileLength, "b.go", ""}, 1100, 4},
		{violationKey{ruleFunctionLength, "c.go", "Service.Run"}, 210, 5},
	}
	if len(problems) > 0 || !slices.Equal(exceptions, want) {
		t.Errorf("got %+v and problems %q, want %+v", exceptions, problems, want)
	}

	for _, entry := range []string{
		"unknown-rule a.go x", "handler-store a.go", "handler-store a.go Handler.store 5",
		"file-length a.go", "file-length a.go many", "file-length a.go -5", "function-length a.go 90",
	} {
		exceptions, problems := parseExceptions(entry + "\n")
		if len(exceptions) != 0 || len(problems) != 1 || !strings.Contains(problems[0], ":1: unreadable entry") {
			t.Errorf("%q: got %+v and problems %q", entry, exceptions, problems)
		}
	}

	exceptions, problems = parseExceptions("file-length a.go 600\nfile-length a.go 700\n")
	if len(exceptions) != 1 || len(problems) != 1 || !strings.Contains(problems[0], ":2: duplicate of line 1") {
		t.Errorf("duplicate: got %+v and problems %q", exceptions, problems)
	}
}

// TestCompareWithExceptions checks which violations and entries are reported.
func TestCompareWithExceptions(t *testing.T) {
	storeField := violation{rule: ruleHandlerStore, path: "a.go", symbol: "Handler.store", line: 7, advice: "call the service"}
	longFile := violation{rule: ruleFileLength, path: "a.go", line: 1, lines: 1100, advice: "split it"}
	longFunction := violation{rule: ruleFunctionLength, path: "a.go", symbol: "Service.Run", line: 9, lines: 95, advice: "split it"}
	cases := []struct {
		name       string
		violations []violation
		list       string
		want       []string // parts of the messages, one per message
	}{
		{"covered", []violation{storeField, storeField, longFile, longFunction},
			"handler-store a.go Handler.store\nfile-length a.go 1100\nfunction-length a.go Service.Run 100\n", nil},
		{"no entry", []violation{storeField, longFile, longFunction}, "", []string{
			"a.go:7: handler-store: Handler.store: call the service",
			"a.go:1: file-length: file has 1100 lines, the limit is 500; split it",
			"a.go:9: function-length: Service.Run has 95 lines, the limit is 80; split it"}},
		{"limit exceeded", []violation{longFile, longFunction}, "file-length a.go 1050\nfunction-length a.go Service.Run 90\n",
			[]string{"has 1100 lines, its exception allows 1050", "has 95 lines, its exception allows 90"}},
		{"unused entries", nil, "handler-store a.go Handler.store\nfile-length a.go 600\nfunction-length a.go Service.Run 90\n",
			[]string{"exceptions.txt:1: unused entry (the violation is gone), remove it: handler-store a.go Handler.store",
				"within the limit of 500 lines again), remove it: file-length a.go",
				"within the limit of 80 lines again), remove it: function-length a.go Service.Run"}},
		{"entry for another symbol", []violation{storeField}, "handler-store a.go Handler.users\n",
			[]string{"a.go:7: handler-store", "unused entry"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			exceptions, problems := parseExceptions(testCase.list)
			if len(problems) > 0 {
				t.Fatalf("list does not parse: %q", problems)
			}
			got := compareWithExceptions(testCase.violations, exceptions)
			if len(got) != len(testCase.want) {
				t.Fatalf("got %q, want %q", got, testCase.want)
			}
			for index, part := range testCase.want {
				if !strings.Contains(got[index], part) {
					t.Errorf("got %q, want %q in it", got[index], part)
				}
			}
		})
	}
}

// TestLimitsShrink checks that a limit has to follow when the code gets shorter. One step
// above the rounded length is still fine, and the longest function of a name decides.
func TestLimitsShrink(t *testing.T) {
	file := violation{rule: ruleFileLength, path: "a.go", line: 1, lines: 701}
	function := violation{rule: ruleFunctionLength, path: "a.go", symbol: "init", line: 9, lines: 91}
	shorterFunction := violation{rule: ruleFunctionLength, path: "a.go", symbol: "init", line: 200, lines: 81}
	cases := []struct {
		name, entry string
		want        string // part of the only message, empty for none
	}{
		{"file one step above", "file-length a.go 800", ""},
		{"file more than one step above", "file-length a.go 801", ":1: limit 801 is too high for 701 lines, lower it to 750: file-length a.go"},
		{"function one step above", "function-length a.go init 110", ""},
		{"function two steps above", "function-length a.go init 120", ":1: limit 120 is too high for 91 lines, lower it to 100: function-length a.go init"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			violations := []violation{file}
			if strings.HasPrefix(testCase.entry, ruleFunctionLength) {
				violations = []violation{function, shorterFunction}
			}
			exceptions, _ := parseExceptions(testCase.entry)
			problems := compareWithExceptions(violations, exceptions)
			if testCase.want == "" {
				if len(problems) > 0 {
					t.Errorf("unexpected problems %q", problems)
				}
				return
			}
			if len(problems) != 1 || !strings.Contains(problems[0], testCase.want) {
				t.Errorf("got %q, want %q in it", problems, testCase.want)
			}
		})
	}
}

// TestFormatAsExceptions checks grouping, sorting, merging and rounding, and that the
// result covers the violations it was made from.
func TestFormatAsExceptions(t *testing.T) {
	violations := []violation{
		{rule: ruleFunctionLength, path: "a.go", symbol: "run", lines: 90},
		{rule: ruleFunctionLength, path: "a.go", symbol: "init", lines: 83},
		{rule: ruleFunctionLength, path: "a.go", symbol: "init", lines: 101},
		{rule: ruleFileLength, path: "a.go", lines: 501},
		{rule: ruleHandlerStore, path: "b.go", symbol: "Handler.store"},
		{rule: ruleHandlerStore, path: "a.go", symbol: "Handler.store"},
		{rule: ruleHandlerStore, path: "b.go", symbol: "Handler.store"},
	}
	want := "handler-store a.go Handler.store\nhandler-store b.go Handler.store\n\n" +
		"file-length a.go 550\n\nfunction-length a.go init 110\nfunction-length a.go run 90\n"
	got := formatAsExceptions(violations)
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	exceptions, problems := parseExceptions(got)
	if problems = append(problems, compareWithExceptions(violations, exceptions)...); len(problems) > 0 {
		t.Errorf("the list does not cover its own violations: %q", problems)
	}
	if summary := summarize(exceptions); !strings.Contains(summary, "5 exception(s) left: handler-store 2, handler-store-access 0") {
		t.Errorf("unexpected summary %q", summary)
	}
}
