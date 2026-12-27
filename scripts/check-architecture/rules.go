// The rules: each one looks at the syntax tree of a single file and reports violations.
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Names of the rules as they appear in messages and in exceptions.txt.
const (
	ruleHandlerStore       = "handler-store"
	ruleHandlerStoreAccess = "handler-store-access"
	ruleStoreAccessor      = "store-accessor"
	ruleRequestInCore      = "request-in-core"
	ruleSQLOutsideStore    = "sql-outside-store"
	ruleFileLength         = "file-length"
	ruleFunctionLength     = "function-length"
)

// layerRules only apply to internal/, lengthRules to all checked code. Together they are
// all rules, in the order of exceptions.txt.
var (
	layerRules  = []string{ruleHandlerStore, ruleHandlerStoreAccess, ruleStoreAccessor, ruleRequestInCore, ruleSQLOutsideStore}
	lengthRules = []string{ruleFileLength, ruleFunctionLength}
)

// Limits of the length rules.
const (
	maxFileLines     = 500
	maxFunctionLines = 80
)

// Steps for the limits in exceptions.txt: a limit is the length rounded up to the next
// multiple. That leaves room for a small fix without letting the code grow further.
const (
	fileLimitStep     = 50
	functionLimitStep = 10
)

// Import paths whose names the rules look for.
const (
	httpPackage = "net/http"
	webPackage  = "respawn/web"
	pgxPackage  = "github.com/jackc/pgx/v5"
	poolPackage = "github.com/jackc/pgx/v5/pgxpool"
)

// requestNames are the names per package that belong to the request or to the answer, and
// therefore to handlers. Everything else stays allowed in stores and services, such as
// http.Client, http.StatusNotFound, web.FieldErrors, web.UserError and the formatters.
var requestNames = map[string]map[string]bool{
	httpPackage: nameSet("Request", "ResponseWriter", "Handler", "HandlerFunc", "ServeMux", "Cookie"),
	webPackage: nameSet("Renderer", "PageData", "Toast", "SetFlash", "Redirect", "IsHTMX", "IsPartial",
		"SelectPartial", "PathID", "PageNumber"),
}

// minSQLArguments are the methods of pgx that run SQL, with the number of arguments they
// take at least. The number keeps methods of the same name out, such as Query() of a URL.
var minSQLArguments = map[string]int{"Query": 2, "QueryRow": 2, "Exec": 2, "SendBatch": 2, "CopyFrom": 3}

// violation is one place that breaks a rule.
type violation struct {
	rule   string
	path   string
	symbol string // empty for file-length
	line   int
	lines  int // measured length, only for the length rules
	advice string
}

// nameSet returns the names as a set.
func nameSet(names ...string) map[string]bool {
	set := map[string]bool{}
	for _, name := range names {
		set[name] = true
	}
	return set
}

// sourceFile is a parsed file with what the rules need to know about it.
type sourceFile struct {
	path       string
	syntax     *ast.File
	positions  *token.FileSet
	imports    map[string]string // name in the file → import path
	violations []violation
}

// checkFile checks one file against all rules that apply to its path. The path decides
// about the layer, so it is the path inside the project with slashes.
func checkFile(filePath, content string) ([]violation, error) {
	positions := token.NewFileSet()
	syntax, err := parser.ParseFile(positions, filePath, content, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	file := &sourceFile{path: filePath, syntax: syntax, positions: positions, imports: resolveImports(syntax)}
	if strings.HasPrefix(filePath, "internal/") {
		file.checkHandlerStores()
		file.checkHandlerStoreAccess()
		file.checkStoreAccessors()
		file.checkRequestInCore()
		file.checkSQLOutsideStore()
	}
	file.checkLengths(content)
	return file.violations, nil
}

// report adds a violation at a position. The same advice for the same line counts once,
// for example two parameters of the same forbidden type.
func (file *sourceFile) report(rule, symbol string, position token.Pos, advice string) {
	found := violation{rule: rule, path: file.path, symbol: symbol, line: file.positions.Position(position).Line, advice: advice}
	if count := len(file.violations); count > 0 && file.violations[count-1] == found {
		return
	}
	file.violations = append(file.violations, found)
}

// ---------- Layers ----------

// checkHandlerStores reports fields of …Handler structs that hold a store or the pool.
func (file *sourceFile) checkHandlerStores() {
	ast.Inspect(file.syntax, func(node ast.Node) bool {
		typeSpec, isType := node.(*ast.TypeSpec)
		if !isType || !strings.HasSuffix(typeSpec.Name.Name, "Handler") {
			return true
		}
		structType, isStruct := typeSpec.Type.(*ast.StructType)
		if !isStruct {
			return true
		}
		for _, field := range structType.Fields.List {
			if !isStorePointer(field.Type) && !file.isPoolPointer(field.Type) {
				continue
			}
			names := field.Names
			if len(names) == 0 {
				// An embedded field is named after its type.
				names = []*ast.Ident{{Name: typeName(field.Type), NamePos: field.Pos()}}
			}
			for _, name := range names {
				file.report(ruleHandlerStore, typeSpec.Name.Name+"."+name.Name, name.Pos(),
					"a handler holds no store and no connection pool; call a method of the service instead")
			}
		}
		return true
	})
}

// checkHandlerStoreAccess reports methods of handlers that reach for the store of another
// type: the fields store and db of anything but the handler itself ("h.service.store"), and
// calls of Store(). A store held by the handler itself is left to checkHandlerStores.
func (file *sourceFile) checkHandlerStoreAccess() {
	const advice = "a handler does not reach for the store of another type; call a method of its service instead"
	for _, declaration := range file.syntax.Decls {
		if !strings.HasSuffix(receiverName(declaration), "Handler") {
			continue
		}
		receiverVariable := ""
		if names := declaration.(*ast.FuncDecl).Recv.List[0].Names; len(names) > 0 {
			receiverVariable = names[0].Name
		}
		file.inspectWithSymbol(declaration, func(node ast.Node, symbol string) {
			switch node := node.(type) {
			case *ast.SelectorExpr:
				owner, isVariable := node.X.(*ast.Ident)
				isOwnField := isVariable && owner.Name == receiverVariable
				if (node.Sel.Name == "store" || node.Sel.Name == "db") && !isOwnField {
					file.report(ruleHandlerStoreAccess, symbol, node.Sel.Pos(), advice)
				}
			case *ast.CallExpr:
				selector, isSelector := ast.Unparen(node.Fun).(*ast.SelectorExpr)
				if isSelector && selector.Sel.Name == "Store" && len(node.Args) == 0 {
					file.report(ruleHandlerStoreAccess, symbol, selector.Sel.Pos(), advice)
				}
			}
		})
	}
}

// checkStoreAccessors reports methods that hand out a store, whatever their name is:
// through them handlers would get around the service.
func (file *sourceFile) checkStoreAccessors() {
	for _, declaration := range file.syntax.Decls {
		function, isFunction := declaration.(*ast.FuncDecl)
		if !isFunction || function.Recv == nil || function.Type.Results == nil {
			continue
		}
		for _, result := range function.Type.Results.List {
			if isStorePointer(result.Type) {
				file.report(ruleStoreAccessor, functionSymbol(function), function.Pos(),
					"do not hand out the store; give the service a method for what the caller needs")
				break
			}
		}
	}
}

// checkRequestInCore reports the request and the answer helpers in stores and services: in
// their files completely, in other files in the methods of Store and Service.
func (file *sourceFile) checkRequestInCore() {
	isCoreFile := coreFilePattern.MatchString(path.Base(file.path))
	for _, declaration := range file.syntax.Decls {
		if !isCoreFile {
			if receiver := receiverName(declaration); receiver != "Store" && receiver != "Service" {
				continue
			}
		}
		file.inspectWithSymbol(declaration, func(node ast.Node, symbol string) {
			selector, isSelector := node.(*ast.SelectorExpr)
			if !isSelector {
				return
			}
			importPath := file.importPathOf(selector.X)
			if requestNames[importPath][selector.Sel.Name] {
				file.report(ruleRequestInCore, symbol, selector.Pos(), fmt.Sprintf(
					"%s.%s belongs in a handler; read the request there and pass plain values to the service",
					path.Base(importPath), selector.Sel.Name))
			}
		})
	}
}

// coreFilePattern matches the names of store and service files.
var coreFilePattern = regexp.MustCompile(`^(store|service).*\.go$|_(store|service)\.go$`)

// storeFilePattern matches the names of store files. "restore.go" is none.
var storeFilePattern = regexp.MustCompile(`^store.*\.go$|_store\.go$`)

// serviceFilePattern matches the names of service files.
var serviceFilePattern = regexp.MustCompile(`^service.*\.go$|_service\.go$`)

// checkSQLOutsideStore reports SQL and transactions outside of store files. Services may
// open transactions, because they lead one through several stores.
func (file *sourceFile) checkSQLOutsideStore() {
	fileName := path.Base(file.path)
	if storeFilePattern.MatchString(fileName) || strings.HasPrefix(file.path, "internal/database/") ||
		strings.HasPrefix(file.path, "internal/sampledata/") {
		return
	}
	for _, declaration := range file.syntax.Decls {
		mayBegin := serviceFilePattern.MatchString(fileName) || receiverName(declaration) == "Service"
		file.inspectWithSymbol(declaration, func(node ast.Node, symbol string) {
			call, isCall := node.(*ast.CallExpr)
			if !isCall {
				return
			}
			selector, isSelector := ast.Unparen(call.Fun).(*ast.SelectorExpr)
			if !isSelector {
				return
			}
			name := selector.Sel.Name
			if minArguments, runsSQL := minSQLArguments[name]; runsSQL && len(call.Args) >= minArguments {
				file.report(ruleSQLOutsideStore, symbol, selector.Sel.Pos(),
					fmt.Sprintf("%s runs SQL outside of a store; move it to a method in store*.go", name))
			}
			if !mayBegin && file.isTransactionStart(selector, len(call.Args)) {
				file.report(ruleSQLOutsideStore, symbol, selector.Sel.Pos(),
					fmt.Sprintf("%s opens a transaction outside of a store or service; move it there", name))
			}
		})
	}
}

// isTransactionStart reports whether a call opens a transaction: pgx.BeginFunc and
// pgx.BeginTxFunc, or the methods Begin and BeginTx, which take at least a context.
func (file *sourceFile) isTransactionStart(selector *ast.SelectorExpr, argumentCount int) bool {
	switch selector.Sel.Name {
	case "BeginFunc", "BeginTxFunc":
		return file.importPathOf(selector.X) == pgxPackage
	case "Begin", "BeginTx":
		return argumentCount > 0
	}
	return false
}

// ---------- Lengths ----------

// checkLengths reports a file and functions that are too long. A function counts from
// "func" to its closing brace, without the comment above it.
func (file *sourceFile) checkLengths(content string) {
	fileLines := strings.Count(content, "\n")
	if !strings.HasSuffix(content, "\n") {
		fileLines++
	}
	if fileLines > maxFileLines {
		file.violations = append(file.violations, violation{rule: ruleFileLength, path: file.path, line: 1, lines: fileLines,
			advice: "split the file by topic"})
	}
	for _, declaration := range file.syntax.Decls {
		function, isFunction := declaration.(*ast.FuncDecl)
		if !isFunction {
			continue
		}
		firstLine := file.positions.Position(function.Pos()).Line
		functionLines := file.positions.Position(function.End()).Line - firstLine + 1
		if functionLines > maxFunctionLines {
			file.violations = append(file.violations, violation{rule: ruleFunctionLength, path: file.path,
				symbol: functionSymbol(function), line: firstLine, lines: functionLines,
				advice: "move its sections to functions of their own"})
		}
	}
}

// ---------- Syntax helpers ----------

// versionPattern matches the last element of an import path with a major version ("v5").
var versionPattern = regexp.MustCompile(`^v[0-9]+$`)

// resolveImports returns the import path for every package name used in the file. Without
// an alias the name is the last element of the path, or the one before a major version.
func resolveImports(syntax *ast.File) map[string]string {
	imports := map[string]string{}
	for _, spec := range syntax.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue // the parser has already rejected such a path
		}
		name := path.Base(importPath)
		if versionPattern.MatchString(name) {
			name = path.Base(path.Dir(importPath))
		}
		if spec.Name != nil {
			name = spec.Name.Name
		}
		imports[name] = importPath
	}
	return imports
}

// importPathOf returns the import path if the expression is the name of an imported
// package, otherwise an empty string.
func (file *sourceFile) importPathOf(expression ast.Expr) string {
	if identifier, isIdentifier := expression.(*ast.Ident); isIdentifier {
		return file.imports[identifier.Name]
	}
	return ""
}

// inspectWithSymbol visits all nodes of a declaration and passes the symbol they belong
// to: the function, or the type, variable or constant of a group.
func (file *sourceFile) inspectWithSymbol(declaration ast.Decl, visit func(node ast.Node, symbol string)) {
	inspect := func(root ast.Node, symbol string) {
		ast.Inspect(root, func(node ast.Node) bool {
			visit(node, symbol)
			return true
		})
	}
	switch declaration := declaration.(type) {
	case *ast.FuncDecl:
		inspect(declaration, functionSymbol(declaration))
	case *ast.GenDecl:
		for _, spec := range declaration.Specs {
			switch spec := spec.(type) {
			case *ast.TypeSpec:
				inspect(spec, spec.Name.Name)
			case *ast.ValueSpec:
				inspect(spec, spec.Names[0].Name)
			}
		}
	}
}

// functionSymbol returns the name of a function, for methods with the receiver in front
// ("Store.LoadPost").
func functionSymbol(function *ast.FuncDecl) string {
	if receiver := receiverName(function); receiver != "" {
		return receiver + "." + function.Name.Name
	}
	return function.Name.Name
}

// receiverName returns the type a method belongs to, without pointer and type parameters;
// empty for everything that is no method.
func receiverName(declaration ast.Decl) string {
	function, isFunction := declaration.(*ast.FuncDecl)
	if !isFunction || function.Recv.NumFields() == 0 {
		return ""
	}
	return typeName(function.Recv.List[0].Type)
}

// typeName returns the bare name of a type: "Store" for Store, *Store, *auth.Store and
// *Store[T]; empty for types without a name.
func typeName(expression ast.Expr) string {
	switch expression := expression.(type) {
	case *ast.Ident:
		return expression.Name
	case *ast.SelectorExpr:
		return expression.Sel.Name
	case *ast.StarExpr:
		return typeName(expression.X)
	case *ast.ParenExpr:
		return typeName(expression.X)
	case *ast.IndexExpr:
		return typeName(expression.X)
	case *ast.IndexListExpr:
		return typeName(expression.X)
	}
	return ""
}

// isStorePointer reports whether a type is a pointer to a type named …Store.
func isStorePointer(expression ast.Expr) bool {
	pointer, isPointer := ast.Unparen(expression).(*ast.StarExpr)
	return isPointer && strings.HasSuffix(typeName(pointer.X), "Store")
}

// isPoolPointer reports whether a type is *pgxpool.Pool.
func (file *sourceFile) isPoolPointer(expression ast.Expr) bool {
	pointer, isPointer := ast.Unparen(expression).(*ast.StarExpr)
	if !isPointer {
		return false
	}
	selector, isSelector := pointer.X.(*ast.SelectorExpr)
	return isSelector && selector.Sel.Name == "Pool" && file.importPathOf(selector.X) == poolPackage
}
