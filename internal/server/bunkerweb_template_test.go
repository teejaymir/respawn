package server

// This file keeps the BunkerWeb template in deploy/bunkerweb in step with the code: what the app
// needs from the proxy in front of it – methods, body sizes, no policy of its own, ModSecurity
// exclusions for the fields that carry code-like text – is compared with the router patterns and
// the limits of the app. It also builds the form of the template for the web interface of BunkerWeb
// from the plugin folder and keeps the checked-in file equal to it. See docs/betrieb/bunkerweb.md.

import (
	"bytes"
	"encoding/json"
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/media"
)

const (
	// bunkerWebPluginDirectory is the folder an operator copies to the plugins of BunkerWeb.
	bunkerWebPluginDirectory = "../../deploy/bunkerweb/respawn"
	// bunkerWebTemplateDirectory holds respawn.json, whose file name is the ID of the template.
	bunkerWebTemplateDirectory = bunkerWebPluginDirectory + "/templates"
	// bunkerWebUITemplatePath is the generated file for the import in the web interface. It lies
	// outside the plugin folder, or BunkerWeb would read it as a second template of the plugin.
	bunkerWebUITemplatePath = "../../deploy/bunkerweb/respawn-ui-template.json"
	// exclusionsConfig is the one custom configuration of the template, as the template names it.
	exclusionsConfig = "modsec-crs/respawn-exclusions.conf"
	// minExclusionRuleID and maxExclusionRuleID are the rule IDs reserved for the exclusions, so
	// that they cannot collide with the rule set or with rules of the operator.
	minExclusionRuleID = 7700000
	maxExclusionRuleID = 7700999
)

// ---------- Plugin and template files ----------

// bunkerWebTemplate is the part of templates/respawn.json that BunkerWeb reads.
type bunkerWebTemplate struct {
	Name     string            `json:"name"`
	Settings map[string]string `json:"settings"`
	Configs  []string          `json:"configs"`
	Steps    []struct {
		Title    string   `json:"title"`
		Subtitle string   `json:"subtitle"`
		Settings []string `json:"settings"`
		Configs  []string `json:"configs"`
	} `json:"steps"`
}

// readStrictJSON decodes a file into target and fails on unknown keys, so that a misspelled key
// (which BunkerWeb would ignore without a word) does not slip through.
func readStrictJSON(t *testing.T, filePath string, target any) {
	t.Helper()
	file, err := os.Open(filePath)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		t.Fatalf("%s: %v", filePath, err)
	}
}

// readBunkerWebTemplate reads templates/respawn.json.
func readBunkerWebTemplate(t *testing.T) bunkerWebTemplate {
	t.Helper()
	var template bunkerWebTemplate
	readStrictJSON(t, bunkerWebTemplateDirectory+"/respawn.json", &template)
	return template
}

// TestBunkerWebPlugin checks plugin.json: a plugin that only ships a template, without settings
// or jobs of its own.
func TestBunkerWebPlugin(t *testing.T) {
	var plugin struct {
		ID          string         `json:"id"`
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Version     string         `json:"version"`
		Stream      string         `json:"stream"`
		Settings    map[string]any `json:"settings"`
	}
	readStrictJSON(t, bunkerWebPluginDirectory+"/plugin.json", &plugin)
	if plugin.ID != filepath.Base(bunkerWebPluginDirectory) {
		t.Errorf("id = %q, want the name of the folder", plugin.ID)
	}
	if plugin.Name == "" || plugin.Description == "" || plugin.Version == "" || plugin.Stream != "no" {
		t.Errorf("plugin.json incomplete: %+v", plugin)
	}
	if plugin.Settings == nil || len(plugin.Settings) != 0 {
		t.Errorf("settings = %v, want an empty object", plugin.Settings)
	}
}

// TestBunkerWebTemplateSteps checks that every setting and every configuration belongs to exactly
// one step of the wizard – BunkerWeb silently drops whatever belongs to none – and that the files of
// the configurations exist.
func TestBunkerWebTemplateSteps(t *testing.T) {
	template := readBunkerWebTemplate(t)

	// 1. Every entry of a step is declared, and no entry belongs to two steps
	settingSteps, configSteps := map[string]int{}, map[string]int{}
	for _, step := range template.Steps {
		if step.Title == "" || step.Subtitle == "" {
			t.Errorf("step without title or subtitle: %+v", step)
		}
		for _, setting := range step.Settings {
			settingSteps[setting]++
			if _, isDeclared := template.Settings[setting]; !isDeclared {
				t.Errorf("step %q lists %s, which is not in settings", step.Title, setting)
			}
		}
		for _, config := range step.Configs {
			configSteps[config]++
			if !slices.Contains(template.Configs, config) {
				t.Errorf("step %q lists %s, which is not in configs", step.Title, config)
			}
		}
	}

	// 2. Every declared entry is in one step
	for setting := range template.Settings {
		if settingSteps[setting] != 1 {
			t.Errorf("setting %s is in %d steps, want 1", setting, settingSteps[setting])
		}
	}
	for _, config := range template.Configs {
		if configSteps[config] != 1 {
			t.Errorf("config %s is in %d steps, want 1", config, configSteps[config])
		}
		if _, err := os.Stat(bunkerWebTemplateDirectory + "/respawn/configs/" + config); err != nil {
			t.Errorf("config %s: %v", config, err)
		}
	}

	// 3. No configuration file that the template does not name
	configDirectory := os.DirFS(bunkerWebTemplateDirectory + "/respawn/configs")
	err := fs.WalkDir(configDirectory, ".", func(filePath string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && !slices.Contains(template.Configs, filePath) {
			t.Errorf("%s is not listed in configs", filePath)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// ---------- Settings against the app ----------

// parseBunkerWebSize turns a size of BunkerWeb ("512m", "2m", "131072") into bytes.
func parseBunkerWebSize(t *testing.T, size string) int64 {
	t.Helper()
	factor := int64(1)
	switch {
	case strings.HasSuffix(size, "k"):
		factor = 1 << 10
	case strings.HasSuffix(size, "m"):
		factor = 1 << 20
	case strings.HasSuffix(size, "g"):
		factor = 1 << 30
	}
	number, err := strconv.ParseInt(strings.TrimRight(size, "kmg"), 10, 64)
	if err != nil {
		t.Fatalf("size %q: %v", size, err)
	}
	return number * factor
}

// TestBunkerWebTemplateSettings checks the settings the app depends on.
func TestBunkerWebTemplateSettings(t *testing.T) {
	template := readBunkerWebTemplate(t)

	// 1. Fixed values: one policy (the app's), the app's headers and error pages, no caching or
	//    challenge by the proxy, the app at "/"
	fixedValues := map[string]string{
		"REVERSE_PROXY_URL":              "/",
		"REVERSE_PROXY_INTERCEPT_ERRORS": "no",
		"CONTENT_SECURITY_POLICY":        "",
		"KEEP_UPSTREAM_HEADERS":          "*",
		"USE_CLIENT_CACHE":               "no",
		"USE_ANTIBOT":                    "no",
		"USE_MODSECURITY":                "yes",
		"USE_MODSECURITY_CRS":            "yes",
		// ModSecurity holds what it reads in memory several times over: uploads pass after the first
		// part instead of being read whole or refused
		"MODSECURITY_SEC_REQUEST_BODY_LIMIT_ACTION": "ProcessPartial",
		// The audit log stays on for the login as well, so it takes no headers (cookies) and no bodies
		"MODSECURITY_SEC_AUDIT_LOG_PARTS": "H",
	}
	for setting, want := range fixedValues {
		got, isSet := template.Settings[setting]
		if !isSet || got != want {
			t.Errorf("%s = %q (set: %t), want %q", setting, got, isSet, want)
		}
	}

	// 2. Sizes: the proxy lets through what the app accepts
	if got := parseBunkerWebSize(t, template.Settings["MAX_CLIENT_SIZE"]); got < media.MaxUploadRequestBytes {
		t.Errorf("MAX_CLIENT_SIZE = %d bytes, uploads need %d", got, int64(media.MaxUploadRequestBytes))
	}
	if got := parseBunkerWebSize(t, template.Settings["MODSECURITY_REQ_BODY_NO_FILES_LIMIT"]); got < maxRequestBodyBytes {
		t.Errorf("MODSECURITY_REQ_BODY_NO_FILES_LIMIT = %d bytes, forms need %d", got, maxRequestBodyBytes)
	}

	// ModSecurity reads exactly as much of a body as the app accepts outside its upload routes: every
	// form the app takes is inspected whole, and what lies beyond is refused by the app
	if got := parseBunkerWebSize(t, template.Settings["MODSECURITY_SEC_REQUEST_BODY_LIMIT"]); got != maxRequestBodyBytes {
		t.Errorf("MODSECURITY_SEC_REQUEST_BODY_LIMIT = %d bytes, want %d", got, maxRequestBodyBytes)
	}

	// 3. Methods: exactly those of the router, plus HEAD (a GET pattern answers it)
	wantMethods := []string{"HEAD"}
	for _, route := range collectRegisteredRoutes(t) {
		if route.method != "" && !slices.Contains(wantMethods, route.method) {
			wantMethods = append(wantMethods, route.method)
		}
	}
	gotMethods := strings.Split(template.Settings["ALLOWED_METHODS"], "|")
	slices.Sort(wantMethods)
	slices.Sort(gotMethods)
	if !slices.Equal(gotMethods, wantMethods) {
		t.Errorf("ALLOWED_METHODS = %v, the router needs %v", gotMethods, wantMethods)
	}
}

// TestBunkerWebTemplateRateLimits checks the rate limits: every rate is given per second and belongs to
// a pattern; every pattern has a rate, matches a route that exists and overlaps with no other one
// (BunkerWeb applies the first match of an unordered list).
func TestBunkerWebTemplateRateLimits(t *testing.T) {
	template := readBunkerWebTemplate(t)
	routes := collectRegisteredRoutes(t)

	// 1. Rates: only requests per second. BunkerWeb knows longer windows as well, but with one unit the
	//    values of the template and of the wiki compare at a glance, and a client that hits a limit is
	//    free again after a moment instead of waiting for the rest of a minute.
	perSecondRate := regexp.MustCompile(`^[1-9]\d*r/s$`)
	for setting, rate := range template.Settings {
		suffix, isRate := strings.CutPrefix(setting, "LIMIT_REQ_RATE")
		if !isRate {
			continue
		}
		if !perSecondRate.MatchString(rate) {
			t.Errorf("%s = %q, want requests per second (like 5r/s)", setting, rate)
		}
		if _, hasPattern := template.Settings["LIMIT_REQ_URL"+suffix]; !hasPattern {
			t.Errorf("%s has no LIMIT_REQ_URL%s", setting, suffix)
		}
	}

	// 2. Patterns: each has a rate, matches a route and overlaps with no other one
	var patterns []*regexp.Regexp
	for setting, pattern := range template.Settings {
		suffix, isRateLimit := strings.CutPrefix(setting, "LIMIT_REQ_URL")
		if !isRateLimit {
			continue
		}
		if _, hasRate := template.Settings["LIMIT_REQ_RATE"+suffix]; !hasRate {
			t.Errorf("%s has no LIMIT_REQ_RATE%s", setting, suffix)
		}
		if pattern == "/" { // the fallback for every other path
			continue
		}
		if !strings.HasPrefix(pattern, "^") || !strings.HasSuffix(pattern, "$") {
			t.Errorf("%s = %q, want a pattern anchored with ^ and $", setting, pattern)
		}
		patterns = append(patterns, regexp.MustCompile(pattern))
	}

	hasMatched := make([]bool, len(patterns))
	for _, route := range routes {
		matchCount := 0
		for i, pattern := range patterns {
			if pattern.MatchString(route.samplePath()) {
				matchCount++
				hasMatched[i] = true
			}
		}
		if matchCount > 1 {
			t.Errorf("%s matches %d rate limit patterns", route.samplePath(), matchCount)
		}
	}
	for i, pattern := range patterns {
		if !hasMatched[i] {
			t.Errorf("rate limit pattern %q matches no route", pattern)
		}
	}
}

// ---------- ModSecurity exclusions ----------

// exclusionRule is one rule of respawn-exclusions.conf: on the paths it matches, the named fields
// are taken out of the inspection.
type exclusionRule struct {
	id             int
	path           *regexp.Regexp
	fields         []string // taken out of every rule of the rule set
	partialFields  []string // "tag:field": taken out of the rules of one kind of attack only
	removesRawBody bool     // REQUEST_BODY is taken out of every rule as well
	removedRuleID  string   // set by ctl:ruleRemoveById, only for the content type of CSP reports
}

// responseInspectionOff is the one directive of the file besides its rules.
const responseInspectionOff = "SecResponseBodyAccess Off"

// readExclusionRules parses respawn-exclusions.conf. Only the one form of rule the file uses is
// accepted: anything else could act on the whole service.
func readExclusionRules(t *testing.T) []exclusionRule {
	t.Helper()
	content, err := os.ReadFile(bunkerWebTemplateDirectory + "/respawn/configs/" + exclusionsConfig)
	if err != nil {
		t.Fatal(err)
	}
	joinedContent := regexp.MustCompile(`\\\n\s*`).ReplaceAllString(string(content), "")
	ruleSyntax := regexp.MustCompile(`^SecRule REQUEST_FILENAME "@(streq|rx) ([^"]+)" "([^"]+)"$`)
	removedTargetSyntax := regexp.MustCompile(`^ctl:ruleRemoveTargetByTag=(OWASP_CRS|attack-[a-z]+);ARGS:([a-z0-9_]+)$`)

	var rules []exclusionRule
	for _, line := range strings.Split(joinedContent, "\n") {
		if line == "" || strings.HasPrefix(line, "#") || line == responseInspectionOff {
			continue
		}
		parts := ruleSyntax.FindStringSubmatch(line)
		if parts == nil {
			t.Fatalf("not a rule on REQUEST_FILENAME: %s", line)
		}
		expression := parts[2]
		if parts[1] == "streq" {
			expression = "^" + regexp.QuoteMeta(expression) + "$"
		} else if !strings.HasPrefix(expression, "^") || !strings.HasSuffix(expression, "$") {
			t.Errorf("pattern %q is not anchored with ^ and $", expression)
		}
		rule := exclusionRule{path: regexp.MustCompile(expression)}
		for _, action := range strings.Split(parts[3], ",") {
			switch {
			case action == "phase:1" || action == "pass" || action == "nolog":
			case strings.HasPrefix(action, "id:"):
				rule.id, err = strconv.Atoi(strings.TrimPrefix(action, "id:"))
				if err != nil {
					t.Fatalf("id: %v", err)
				}
			case action == "ctl:ruleRemoveTargetByTag=OWASP_CRS;REQUEST_BODY":
				rule.removesRawBody = true
			case removedTargetSyntax.MatchString(action):
				target := removedTargetSyntax.FindStringSubmatch(action)
				if target[1] == "OWASP_CRS" {
					rule.fields = append(rule.fields, target[2])
				} else {
					rule.partialFields = append(rule.partialFields, target[1]+":"+target[2])
				}
			case strings.HasPrefix(action, "ctl:ruleRemoveById=") && parts[1] == "streq":
				rule.removedRuleID = strings.TrimPrefix(action, "ctl:ruleRemoveById=")
			default:
				t.Errorf("rule %s: action %q is not allowed", parts[2], action)
			}
		}
		// Some rules read the raw body and would find an excluded field there; without an excluded
		// field there is no reason to take the body out
		if rule.removesRawBody != (len(rule.fields) > 0) {
			t.Errorf("rule %s: REQUEST_BODY is excluded exactly where fields are excluded", parts[2])
		}
		rules = append(rules, rule)
	}
	return rules
}

// isFieldExcluded reports whether some rule takes the field out of the inspection on the path.
func isFieldExcluded(rules []exclusionRule, requestPath, field string) bool {
	return slices.ContainsFunc(rules, func(rule exclusionRule) bool {
		return rule.path.MatchString(requestPath) && slices.Contains(rule.fields, field)
	})
}

// TestBunkerWebExclusionRules checks the rule IDs and that every path of a rule still exists in the
// router – a moved route would silently lose its exclusion.
func TestBunkerWebExclusionRules(t *testing.T) {
	rules := readExclusionRules(t)
	routes := collectRegisteredRoutes(t)
	usedIDs := map[int]bool{}
	for _, rule := range rules {
		if rule.id < minExclusionRuleID || rule.id > maxExclusionRuleID || usedIDs[rule.id] {
			t.Errorf("rule ID %d is used twice or outside %d-%d", rule.id, minExclusionRuleID, maxExclusionRuleID)
		}
		usedIDs[rule.id] = true
		if !slices.ContainsFunc(routes, func(route registeredRoute) bool { return rule.path.MatchString(route.samplePath()) }) {
			t.Errorf("rule %d: no route matches %s", rule.id, rule.path)
		}
		if rule.removedRuleID != "" && rule.removedRuleID != "920420" {
			t.Errorf("rule %d removes rule %s; only 920420 (content type of CSP reports) may be removed", rule.id, rule.removedRuleID)
		}
	}
}

// TestBunkerWebResponsesPass checks that the rule set does not read responses: pages show text of
// users, and a stack trace or an SQL message in it would cut the page off in the middle.
func TestBunkerWebResponsesPass(t *testing.T) {
	content, err := os.ReadFile(bunkerWebTemplateDirectory + "/respawn/configs/" + exclusionsConfig)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(strings.Split(string(content), "\n"), responseInspectionOff) {
		t.Errorf("%s lacks the line %q", exclusionsConfig, responseInspectionOff)
	}
}

// TestBunkerWebExclusionsCoverMarkdown checks that every Markdown editor – found by its preview
// route – is excluded on the preview and on the routes that save it. A new editor fails here until
// respawn-exclusions.conf lists it.
func TestBunkerWebExclusionsCoverMarkdown(t *testing.T) {
	rules := readExclusionRules(t)
	routes := collectRegisteredRoutes(t)
	previewCount := 0
	for _, route := range routes {
		if route.markdownField == "" {
			continue
		}
		previewCount++
		savePath := strings.TrimSuffix(route.path, "/preview")
		for _, requestPath := range []string{route.path, savePath, savePath + "/1"} {
			if !isFieldExcluded(rules, requestPath, route.markdownField) {
				t.Errorf("Markdown field %q is inspected on %s", route.markdownField, requestPath)
			}
		}
	}
	if previewCount < 4 {
		t.Errorf("found %d Markdown preview routes, want at least 4", previewCount)
	}
}

// TestBunkerWebExclusionsOfFields pins what is excluded and what has to stay inspected.
func TestBunkerWebExclusionsOfFields(t *testing.T) {
	rules := readExclusionRules(t)
	excluded := map[string][]string{
		"/support/new":                                     {"body"},
		"/support/7/replies":                               {"body"},
		"/management/support/7/replies":                    {"body"},
		"/management/support/7/notes":                      {"body"},
		"/management/sponsors/7":                           {"info", "internal_notes"},
		"/management/circulars/7":                          {"body"},
		"/admin/users/7/internal-note":                     {"internal_note"},
		"/management/check-in/1/attendees/7/internal-note": {"internal_note"},
		"/management/locations/3/seating-plans/4":          {"cells", "groups"},
		"/login":                  {"password", "code", "login_step"},
		"/setup":                  {"setup_code", "password", "password_confirm"},
		"/register":               {"password", "password_confirm"},
		"/account/email":          {"current_password"},
		"/account/password":       {"current_password", "password", "password_confirm"},
		"/account/reset-password": {"token", "password", "password_confirm"},
		"/account/confirm-email":  {"token"},
		"/admin/users":            {"password"},
		"/admin/users/7":          {"password"},
		"/events/1/tournaments/2/teams/3/members": {"team_password"},
		"/admin/settings/discord/bot":             {"bot_token"},
		"/admin/settings/discord/login":           {"client_secret"},
		"/admin/settings/keycloak":                {"client_secret"},
		"/admin/settings/paypal":                  {"client_secret"},
		"/admin/settings/mail":                    {"password"},
		"/events/1/payment/return":                {"token"},
		"/account/discord/callback":               {"code", "state"},
	}
	for requestPath, fields := range excluded {
		for _, field := range fields {
			if !isFieldExcluded(rules, requestPath, field) {
				t.Errorf("%s: field %q is inspected", requestPath, field)
			}
		}
	}

	// An own Keycloak may have an IP address
	for _, wanted := range []string{"attack-rfi:issuer_url", "attack-ssrf:issuer_url", "attack-rfi:internal_url", "attack-ssrf:internal_url"} {
		if !slices.ContainsFunc(rules, func(rule exclusionRule) bool {
			return rule.path.MatchString("/admin/settings/keycloak") && slices.Contains(rule.partialFields, wanted)
		}) {
			t.Errorf("/admin/settings/keycloak: %s is not excluded", wanted)
		}
	}

	// Public search, plain text fields and addresses stay inspected
	inspected := map[string][]string{
		"/news": {"q"}, "/support/new": {"subject"}, "/management/news": {"title"},
		"/management/circulars": {"subject"}, "/management/circular-groups": {"name"},
		"/register": {"nickname", "email"}, "/login": {"email", "return_to"}, "/admin/users": {"nickname"},
		"/account/push/subscriptions": {"endpoint"}, "/admin/settings/keycloak": {"issuer_url", "internal_url"},
	}
	for requestPath, fields := range inspected {
		for _, field := range fields {
			if isFieldExcluded(rules, requestPath, field) {
				t.Errorf("%s: field %q must stay inspected", requestPath, field)
			}
		}
	}
}

// ---------- Import in the web interface ----------

// updateBunkerWebUITemplate rewrites the file for the web interface instead of comparing it.
var updateBunkerWebUITemplate = flag.Bool("update", false, "rewrite "+bunkerWebUITemplatePath)

// bunkerWebUITemplate is the form the template editor of BunkerWeb imports in its raw mode. Unlike
// the plugin form it carries its ID itself and the contents of its configurations.
type bunkerWebUITemplate struct {
	ID       string                      `json:"id"`
	Name     string                      `json:"name"`
	Settings map[string]string           `json:"settings"`
	Steps    []bunkerWebUITemplateStep   `json:"steps"`
	Configs  []bunkerWebUITemplateConfig `json:"configs"`
}

// bunkerWebUITemplateStep is one step of the wizard; its configs are named as "type/name.conf".
type bunkerWebUITemplateStep struct {
	Title    string   `json:"title"`
	Subtitle string   `json:"subtitle"`
	Settings []string `json:"settings"`
	Configs  []string `json:"configs"`
}

// bunkerWebUITemplateConfig is a custom configuration with its contents.
type bunkerWebUITemplateConfig struct {
	Type string `json:"type"`
	Name string `json:"name"`
	Data string `json:"data"`
}

// splitConfigReference turns a configuration as the plugin names it ("modsec-crs/x.conf") into the
// type and name of the web interface ("modsec_crs", "x") and fails on a type that BunkerWeb does not
// allow for a single service.
func splitConfigReference(t *testing.T, reference string) (configType, configName string) {
	t.Helper()
	directory, fileName, hasDirectory := strings.Cut(reference, "/")
	configType = strings.ReplaceAll(strings.ToLower(directory), "-", "_")
	configName, isConfigFile := strings.CutSuffix(fileName, ".conf")
	serviceConfigTypes := []string{"server_http", "modsec_crs", "modsec", "server_stream", "crs_plugins_before", "crs_plugins_after"}
	if !hasDirectory || !isConfigFile || configName == "" || !slices.Contains(serviceConfigTypes, configType) {
		t.Fatalf("%q is not a configuration of a service in the form type/name.conf", reference)
	}
	return configType, configName
}

// buildBunkerWebUITemplate builds the file for the web interface from the plugin folder, which
// stays the only place where the template is edited.
func buildBunkerWebUITemplate(t *testing.T) []byte {
	t.Helper()
	pluginTemplate := readBunkerWebTemplate(t)
	uiTemplate := bunkerWebUITemplate{
		// The same ID the plugin gives the template (its file name), so that USE_TEMPLATE works
		// the same for both ways of installing it
		ID:       "respawn",
		Name:     pluginTemplate.Name,
		Settings: pluginTemplate.Settings,
	}

	// 1. Configurations with the contents of their files
	for _, reference := range pluginTemplate.Configs {
		content, err := os.ReadFile(bunkerWebTemplateDirectory + "/respawn/configs/" + reference)
		if err != nil {
			t.Fatal(err)
		}
		configType, configName := splitConfigReference(t, reference)
		uiTemplate.Configs = append(uiTemplate.Configs, bunkerWebUITemplateConfig{Type: configType, Name: configName, Data: string(content)})
	}

	// 2. Steps, with the configurations named by their type in the web interface. Empty lists stay
	// lists: the editor expects them
	for _, step := range pluginTemplate.Steps {
		uiStep := bunkerWebUITemplateStep{Title: step.Title, Subtitle: step.Subtitle, Settings: step.Settings, Configs: []string{}}
		for _, reference := range step.Configs {
			configType, configName := splitConfigReference(t, reference)
			uiStep.Configs = append(uiStep.Configs, configType+"/"+configName+".conf")
		}
		uiTemplate.Steps = append(uiTemplate.Steps, uiStep)
	}

	// 3. Indented like the raw editor of BunkerWeb, with "<", ">" and "&" readable
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(uiTemplate); err != nil {
		t.Fatal(err)
	}
	return encoded.Bytes()
}

// TestBunkerWebUITemplate checks that the file for the import in the web interface matches the
// plugin folder; with -update it writes the file.
func TestBunkerWebUITemplate(t *testing.T) {
	wanted := buildBunkerWebUITemplate(t)
	if *updateBunkerWebUITemplate {
		if err := os.WriteFile(bunkerWebUITemplatePath, wanted, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stored, err := os.ReadFile(bunkerWebUITemplatePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stored, wanted) {
		t.Errorf("%s does not match the plugin folder; rewrite it with: go test ./internal/server -run TestBunkerWebUITemplate -update", bunkerWebUITemplatePath)
	}
}

// ---------- Router patterns from the sources ----------

// registeredRoute is one pattern the app hands to its router.
type registeredRoute struct {
	method        string // empty for the catch-all, which takes every method
	path          string // empty when it is built from variables
	markdownField string // field of web.MarkdownPreview, if that is the handler
}

// samplePath is the path of the route with "1" for every wildcard.
func (route registeredRoute) samplePath() string {
	return regexp.MustCompile(`\{[^}]*\}`).ReplaceAllString(route.path, "1")
}

// sourceFile is one parsed file of internal/ with the directories of the packages it imports.
type sourceFile struct {
	directory string
	syntax    *ast.File
	imports   map[string]string // name in the file -> directory of the package under internal/
}

// constantDeclaration is a package-level constant and the file that declares it.
type constantDeclaration struct {
	value ast.Expr
	file  *sourceFile
}

// collectRegisteredRoutes reads the router patterns from the sources under internal/: the router
// cannot list its patterns, and building it needs a database. Patterns made of string constants are
// put together; of the few built from variables (versions, old addresses, pages shared by several
// areas) only the method is known, where it is written out.
func collectRegisteredRoutes(t *testing.T) []registeredRoute {
	t.Helper()

	// 1. Parse every source file except tests and the fake servers (…test packages)
	var files []*sourceFile
	constants := map[string]constantDeclaration{} // directory + "." + name
	err := filepath.WalkDir("..", func(filePath string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && filePath != ".." && strings.HasSuffix(entry.Name(), "test") {
			return filepath.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(filePath, ".go") || strings.HasSuffix(filePath, "_test.go") {
			return nil
		}
		syntax, err := parser.ParseFile(token.NewFileSet(), filePath, nil, 0)
		if err != nil {
			return err
		}
		file := &sourceFile{directory: filepath.Dir(filePath), syntax: syntax, imports: map[string]string{}}
		for _, imported := range syntax.Imports {
			importPath, err := strconv.Unquote(imported.Path.Value)
			if err != nil {
				return err
			}
			if subdirectory, isInternal := strings.CutPrefix(importPath, "respawn/internal/"); isInternal {
				name := filepath.Base(subdirectory)
				if imported.Name != nil {
					name = imported.Name.Name
				}
				file.imports[name] = filepath.Join("..", subdirectory)
			}
		}
		for _, declaration := range syntax.Decls {
			general, isGeneral := declaration.(*ast.GenDecl)
			if !isGeneral || general.Tok != token.CONST {
				continue
			}
			for _, specification := range general.Specs {
				values := specification.(*ast.ValueSpec)
				for i, name := range values.Names {
					if i < len(values.Values) {
						constants[file.directory+"."+name.Name] = constantDeclaration{value: values.Values[i], file: file}
					}
				}
			}
		}
		files = append(files, file)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// 2. evaluate puts a constant string expression together
	var evaluate func(file *sourceFile, expression ast.Expr) (string, bool)
	evaluate = func(file *sourceFile, expression ast.Expr) (string, bool) {
		lookUp := func(key string) (string, bool) {
			declaration, isConstant := constants[key]
			if !isConstant {
				return "", false
			}
			return evaluate(declaration.file, declaration.value)
		}
		switch typed := expression.(type) {
		case *ast.BasicLit:
			text, err := strconv.Unquote(typed.Value)
			return text, err == nil && typed.Kind == token.STRING
		case *ast.Ident:
			return lookUp(file.directory + "." + typed.Name)
		case *ast.SelectorExpr:
			if packageName, isName := typed.X.(*ast.Ident); isName {
				return lookUp(file.imports[packageName.Name] + "." + typed.Sel.Name)
			}
		case *ast.BinaryExpr:
			left, isLeftKnown := evaluate(file, typed.X)
			right, isRightKnown := evaluate(file, typed.Y)
			return left + right, isLeftKnown && isRightKnown && typed.Op == token.ADD
		}
		return "", false
	}

	// 3. Every mux.Handle and mux.HandleFunc call
	var routes []registeredRoute
	methodPrefix := regexp.MustCompile(`^([A-Z]+) `)
	resolvedPathCount := 0
	for _, file := range files {
		ast.Inspect(file.syntax, func(node ast.Node) bool {
			call, isCall := node.(*ast.CallExpr)
			if !isCall || len(call.Args) != 2 || !isSelectorOf(call.Fun, "mux", "Handle", "HandleFunc") {
				return true
			}
			var route registeredRoute
			pattern, isResolved := evaluate(file, call.Args[0])
			if !isResolved {
				// Only the leading literal, e.g. "DELETE " + variable
				leftmost := call.Args[0]
				for binary, isBinary := leftmost.(*ast.BinaryExpr); isBinary; binary, isBinary = leftmost.(*ast.BinaryExpr) {
					leftmost = binary.X
				}
				pattern, _ = evaluate(file, leftmost)
			}
			if parts := methodPrefix.FindStringSubmatch(pattern); parts != nil {
				route.method = parts[1]
			}
			if isResolved {
				route.path = pattern[len(methodPrefix.FindString(pattern)):]
				resolvedPathCount++
			}
			ast.Inspect(call.Args[1], func(inner ast.Node) bool {
				preview, isCall := inner.(*ast.CallExpr)
				if isCall && len(preview.Args) == 1 && isSelectorOf(preview.Fun, "web", "MarkdownPreview") {
					route.markdownField, _ = evaluate(file, preview.Args[0])
				}
				return true
			})
			routes = append(routes, route)
			return true
		})
	}

	// 4. Guard against the search going blind (a renamed router variable, say)
	if resolvedPathCount < 250 {
		t.Fatalf("only %d router patterns found in the sources", resolvedPathCount)
	}
	return routes
}

// isSelectorOf reports whether expression is receiver.name for one of the names.
func isSelectorOf(expression ast.Expr, receiver string, names ...string) bool {
	selector, isSelector := expression.(*ast.SelectorExpr)
	if !isSelector {
		return false
	}
	identifier, isIdentifier := selector.X.(*ast.Ident)
	return isIdentifier && identifier.Name == receiver && slices.Contains(names, selector.Sel.Name)
}
