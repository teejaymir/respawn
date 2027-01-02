//go:build e2e

package e2e

// Hilfen für die Integrationstests: Clients je Nutzer (wie curl mit eigener
// Cookie-Datei), Anfragen mit und ohne HTMX, Prüfungen im Stil der Bash-Suite
// (s.check vergleicht Texte) und Datenbankabfragen mit Ausgabe wie `psql -tA`.

import (
	"bytes"
	"context"
	"fmt"
	"html"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/app"
	"respawn/internal/config"
	"respawn/internal/discord/discordtest"
	"respawn/internal/paypal/paypaltest"
	"respawn/internal/webpush/webpushtest"
)

// ---------- Gemeinsamer Zustand ----------

// suite ist der gemeinsame Zustand aller Bereiche: Wie in der Bash-Suite bauen
// spätere Bereiche auf früheren auf (angelegte Konten, Sitzungen, IDs).
type suite struct {
	baseURL string        // Adresse des httptest-Servers, z. B. http://127.0.0.1:41234
	db      *pgxpool.Pool // Verbindung zur Test-Datenbank (dieselbe wie die App)
	section string        // aktueller Bereich, erscheint in Fehlermeldungen

	// Laufende App und ihr Logger (schreibt nach appLog) – für Schritte, die sonst
	// der Ticker in cmd/server ausführt (Highscore-Ende)
	application *app.App
	appLogger   *slog.Logger
	// appConfig ist die Konfiguration der laufenden App – Bereich Geheimnisse startet damit
	// eine zweite App mit anderem APP_SECRET_KEY
	appConfig config.Config

	// Fake-Discord, auf den config.DiscordBaseURL zeigt (Bereich Discord)
	discordFake *discordtest.Server
	// Fake-PayPal, auf den config.PayPalBaseURL zeigt (Bereich PayPal)
	paypalFake *paypaltest.Server
	// Fake-Push-Dienst, den config.WebPushTestHosts erlaubt (Bereich Push)
	pushFake *webpushtest.Server

	// Clients je Nutzer – entsprechen den Cookie-Dateien der Bash-Suite ($D/admin …)
	anonymous   *client // ohne Cookies (curl ohne -b/-c)
	adminClient *client // chef@example.org, Ersteinrichtung
	gastClient  *client // gast@example.org, registriert
	orgaClient  *client // lisa@example.org, Sitzung, die beim Sperren endet
	lisaClient  *client // lisa@example.org, zweite Sitzung nach dem Entsperren

	// IDs, die spätere Bereiche brauchen
	orgaRoleID          string
	participantRoleID   string
	administratorRoleID string
	lisaID              string

	// Bilder aus dem Bereich Mediathek ($FOTO, $GRAFIK, $PORTRAIT, $LAND der Bash-Suite);
	// News, Galerie, Artikel, Team, Darstellung und spätere Bereiche binden sie ein
	photoMediaID     string // foto-exif.jpg
	graphicMediaID   string // grafik.png
	portraitMediaID  string // portrait.jpg
	landscapeMediaID string // landschaft.jpg

	// Konten und Events aus den Bereichen Events und Teamplanung ($GAST, $CHEF,
	// $EV, $OLD, $TINY der Bash-Suite); Locations, Teamplanung, Turniere und
	// Übernahme greifen darauf zu
	gastID        string // gast@example.org
	chefID        string // chef@example.org (Administrator)
	eventID       string // „Respawn 2030 XL“ (angelegt als „Respawn 2030“), Mindestalter 18
	minAgeEventID string // „Seniorenparty“ mit Mindestalter 99, Gast als Orga eingetragen
	smallEventID  string // „Miniparty“ mit einem Platz, ohne Teamplanung

	// Zustand des Bereichs Turniere, den die Blöcke nacheinander aufbauen (tournaments_test.go)
	tournament tournamentState
}

// check vergleicht wie check() in der Bash-Suite: Bei Abweichung wird ein Fehler
// gemeldet, der Test läuft aber weiter, damit alle Abweichungen sichtbar werden.
func (s *suite) check(t *testing.T, name, want, got string) {
	t.Helper()
	if want != got {
		t.Errorf("FAIL [%s] %s: erwartet %q, bekommen %q", s.section, name, want, got)
	}
}

// newClient legt einen Client mit eigenem Cookie-Jar an. Weiterleitungen werden
// nicht verfolgt (wie curl ohne -L), damit Status und Ziel geprüft werden können.
func (s *suite) newClient(t *testing.T) *client {
	t.Helper()
	cookieJar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookie-jar anlegen: %v", err)
	}
	return &client{suite: s, httpClient: newHTTPClient(cookieJar)}
}

// newHTTPClient baut einen HTTP-Client, der Weiterleitungen nicht folgt;
// cookieJar darf nil sein (dann werden keine Cookies gespeichert oder gesendet).
func newHTTPClient(cookieJar http.CookieJar) *http.Client {
	return &http.Client{
		Jar: cookieJar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// ---------- Anfragen ----------

// client sendet Anfragen im Namen eines Nutzers; Cookies bleiben im Jar erhalten
// (entspricht curl -b DATEI -c DATEI).
type client struct {
	suite      *suite
	httpClient *http.Client
}

// response ist die vollständig gelesene Antwort.
type response struct {
	Status  int
	Header  http.Header
	Body    string
	request *http.Request
}

// get sendet eine GET-Anfrage ohne HTMX.
func (c *client) get(t *testing.T, path string) response {
	t.Helper()
	return c.send(t, http.MethodGet, path, nil, false)
}

// getHTMX sendet eine GET-Anfrage mit HX-Request: true.
func (c *client) getHTMX(t *testing.T, path string) response {
	t.Helper()
	return c.send(t, http.MethodGet, path, nil, true)
}

// post sendet Formularwerte wie curl -d (application/x-www-form-urlencoded);
// form darf nil sein (curl -X POST ohne Daten).
func (c *client) post(t *testing.T, path string, form url.Values) response {
	t.Helper()
	return c.send(t, http.MethodPost, path, form, false)
}

// postHTMX sendet Formularwerte mit HX-Request: true.
func (c *client) postHTMX(t *testing.T, path string, form url.Values) response {
	t.Helper()
	return c.send(t, http.MethodPost, path, form, true)
}

// deleteHTMX sendet eine DELETE-Anfrage mit HX-Request: true (wie hx-delete).
func (c *client) deleteHTMX(t *testing.T, path string) response {
	t.Helper()
	return c.send(t, http.MethodDelete, path, nil, true)
}

// send baut und sendet eine Anfrage. Ein Netzwerkfehler bricht den Test ab –
// ohne erreichbaren Server ist jede weitere Prüfung sinnlos.
func (c *client) send(t *testing.T, method, path string, form url.Values, isHTMX bool) response {
	t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	request, err := http.NewRequest(method, c.suite.baseURL+path, body)
	if err != nil {
		t.Fatalf("anfrage %s %s bauen: %v", method, path, err)
	}
	if form != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if isHTMX {
		request.Header.Set("HX-Request", "true")
	}
	if path == "/account/email" {
		// Wie bei der Registrierung: Alle Bereiche zusammen stießen sonst an die Grenze für Adress-Abfragen (30 je Stunde und Netz)
		request.Header.Set("X-Forwarded-For", nextRegistrationAddress())
	}
	return c.do(t, request)
}

// postWithHeader sendet ein Formular per POST mit einem zusätzlichen Header
// (z. B. X-Forwarded-For vom vertrauten Proxy 127.0.0.1).
func (c *client) postWithHeader(t *testing.T, path string, form url.Values, headerName, headerValue string) response {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, c.suite.baseURL+path, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("anfrage POST %s bauen: %v", path, err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set(headerName, headerValue)
	return c.do(t, request)
}

// registrationAddressCounter zählt die Testadressen hoch, von denen registriert wird.
var registrationAddressCounter atomic.Int64

// nextRegistrationAddress liefert eine bisher ungenutzte Adresse (10.77.x.y), damit die vielen
// Registrierungen und Adressänderungen der Suite nie die Grenzen je Anschluss (10 neue Konten und 30 Adress-Abfragen
// je Stunde) erreichen.
func nextRegistrationAddress() string {
	count := registrationAddressCounter.Add(1)
	return fmt.Sprintf("10.77.%d.%d", (count/250)%250, count%250+1)
}

// registrationFormStampPattern findet den Stempel im Registrierungsformular.
var registrationFormStampPattern = regexp.MustCompile(`name="form_stamp" value="([^"]*)"`)

// register legt ein Konto über /register an: holt das Formular samt Stempel und sendet es von einer
// jeweils neuen Testadresse (X-Forwarded-For des vertrauten Proxys 127.0.0.1) ab.
func (c *client) register(t *testing.T, form url.Values) response {
	t.Helper()
	return c.registerFrom(t, nextRegistrationAddress(), form)
}

// registerFrom wie register, aber von der angegebenen Adresse (für die Tests der Grenze).
func (c *client) registerFrom(t *testing.T, address string, form url.Values) response {
	t.Helper()
	shownForm := c.get(t, "/register")
	filled := url.Values{}
	for name, values := range form {
		filled[name] = values
	}
	if match := registrationFormStampPattern.FindStringSubmatch(shownForm.Body); match != nil {
		filled.Set("form_stamp", match[1])
	}
	return c.postWithHeader(t, "/register", filled, "X-Forwarded-For", address)
}

// getWithHeader sendet ein GET mit einem zusätzlichen Header.
func (c *client) getWithHeader(t *testing.T, path, headerName, headerValue string) response {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, c.suite.baseURL+path, nil)
	if err != nil {
		t.Fatalf("anfrage GET %s bauen: %v", path, err)
	}
	request.Header.Set(headerName, headerValue)
	return c.do(t, request)
}

// formVersionPattern findet den Stand des Datensatzes im verborgenen Feld form_version.
var formVersionPattern = regexp.MustCompile(`name="form_version" value="([^"]*)"`)

// formVersionIn liefert den Stand, den ein geladenes Formular mitschickt; "" ohne das Feld.
func formVersionIn(page string) string {
	if match := formVersionPattern.FindStringSubmatch(page); match != nil {
		return match[1]
	}
	return ""
}

// formVersion lädt die Seite mit dem Formular und liefert dessen Stand.
func (c *client) formVersion(t *testing.T, path string) string {
	t.Helper()
	return formVersionIn(c.get(t, path).Body)
}

// saveLoaded speichert einen bestehenden Datensatz wie der Browser: lädt den Editor unter path und
// sendet form samt dessen Stand (HTMX) an dieselbe Adresse.
func (c *client) saveLoaded(t *testing.T, path string, form url.Values) response {
	t.Helper()
	return c.postHTMX(t, path, withValues(form, "form_version", c.formVersion(t, path)))
}

// saveLoadedPage ist saveLoaded ohne HTMX: Bei Erfolg kommt eine Weiterleitung, bei einem Feldfehler die ganze Seite.
func (c *client) saveLoadedPage(t *testing.T, path string, form url.Values) response {
	t.Helper()
	return c.post(t, path, withValues(form, "form_version", c.formVersion(t, path)))
}

// hiddenFieldsIn liefert die verborgenen Felder des Formulars mit der Adresse action, wie die Seite sie mitschickt. Fehlt das
// Formular oder hat es keine solchen Felder, schlägt der Test fehl: Sonst ginge die Anfrage ohne sie hinaus, und eine Ablehnung wegen
// der fehlenden Felder sähe aus wie die, die der Test meint.
func hiddenFieldsIn(t *testing.T, page, action string) url.Values {
	t.Helper()
	fields := url.Values{}
	form := regexp.MustCompile(`(?s)<form [^>]*action="` + regexp.QuoteMeta(action) + `"[^>]*>(.*?)</form>`).FindStringSubmatch(page)
	if form == nil {
		t.Errorf("formular %s fehlt auf der seite", action)
		return fields
	}
	for _, field := range hiddenFieldPattern.FindAllStringSubmatch(form[1], -1) {
		fields.Add(field[1], html.UnescapeString(field[2]))
	}
	if len(fields) == 0 {
		t.Errorf("formular %s schickt keine verborgenen felder mit", action)
	}
	return fields
}

// hiddenFieldPattern findet Name und Wert eines verborgenen Feldes.
var hiddenFieldPattern = regexp.MustCompile(`<input type="hidden" name="([^"]*)" value="([^"]*)">`)

// postMatchForm sendet ein Formular eines Turnierspiels (…/matches/{id}/score, /walkover, /reset, /confirm der Orga, /report der
// Captains) wie der Browser: Es lädt die Seite mit dem Formular (Bestätigen und Melden: Turnierseite, sonst Spielseite) und schickt
// deren verborgene Felder mit (HTMX). Zeigt die Seite das Formular mit Absicht nicht, ist postMatchWithoutPage der richtige Weg.
func (c *client) postMatchForm(t *testing.T, action string, form url.Values) response {
	t.Helper()
	return c.postHTMX(t, action, c.withShownMatch(t, action, form))
}

// postMatchFormPage ist postMatchForm ohne HTMX: Bei Erfolg kommt eine Weiterleitung, bei einem Feldfehler die ganze Seite.
func (c *client) postMatchFormPage(t *testing.T, action string, form url.Values) response {
	t.Helper()
	return c.post(t, action, c.withShownMatch(t, action, form))
}

// postMatchWithoutPage sendet eine Aktion eines Turnierspiels an der Seite vorbei (HTMX), für Fälle ohne Formular: kein Recht, fremdes
// oder geschlossenes Spiel, abgebrochenes Turnier. Die Paarung und bei /confirm die Punkte kommen aus der Datenbank und stimmen also;
// abgelehnt wird die Anfrage dann nur aus dem Grund, den der Test meint.
func (s *suite) postMatchWithoutPage(t *testing.T, sender *client, action string, form url.Values) response {
	t.Helper()
	match := matchActionPattern.FindStringSubmatch(action)
	if match == nil {
		t.Fatalf("keine aktion eines spiels: %s", action)
	}
	stored := strings.Split(s.queryText(t, `SELECT COALESCE(team1_id::text, '') || '|' || COALESCE(team2_id::text, '') || '|' ||
		COALESCE(score1::text, '') || '|' || COALESCE(score2::text, '') FROM tournament_matches WHERE id = $1`, match[1]), "|")
	if len(stored) != 4 {
		t.Fatalf("spiel %s nicht gefunden", match[1])
	}
	form = withValues(form, "team1_id", stored[0], "team2_id", stored[1])
	if match[2] == "confirm" {
		form = withValues(form, "score1", stored[2], "score2", stored[3])
	}
	return sender.postHTMX(t, action, form)
}

// matchActionPattern liest ID und Aktion aus der Adresse eines Turnierspiels.
var matchActionPattern = regexp.MustCompile(`/matches/([0-9]+)/([a-z]+)$`)

// refusals liefert je Antwort den Status und ob sie message enthält ("409 1|409 1"): Der Status allein sagt nicht, warum abgelehnt wurde.
func refusals(message string, answers ...response) string {
	outcomes := make([]string, len(answers))
	for i, answer := range answers {
		outcomes[i] = answer.code() + " " + has(answer.Body, message)
	}
	return strings.Join(outcomes, "|")
}

// withShownMatch ergänzt form um die verborgenen Felder des Formulars action auf der Seite des Spiels oder Turniers.
func (c *client) withShownMatch(t *testing.T, action string, form url.Values) url.Values {
	t.Helper()
	pageURL := action[:strings.LastIndex(action, "/")]
	if strings.HasSuffix(action, "/confirm") || strings.HasSuffix(action, "/report") {
		pageURL = pageURL[:strings.LastIndex(pageURL, "/matches/")]
	}
	return mergeValues(form, hiddenFieldsIn(t, c.get(t, pageURL).Body, action))
}

// postFollowUpPrompt schickt die Rückfrage „Folgespiele zurücksetzen?“ aus der Antwort prompt so ab, wie die Seite sie zeigt (HTMX).
func (c *client) postFollowUpPrompt(t *testing.T, prompt response) response {
	t.Helper()
	action := followUpPromptPattern.FindStringSubmatch(prompt.Body)
	if action == nil {
		t.Fatalf("keine rückfrage in der antwort (status %s)", prompt.code())
	}
	return c.postHTMX(t, action[1], hiddenFieldsIn(t, prompt.Body, action[1]))
}

// followUpPromptPattern findet die Adresse des Formulars der Rückfrage.
var followUpPromptPattern = regexp.MustCompile(`(?s)tournament-match-admin__prompt.*?<form [^>]*action="([^"]*)"`)

// mergeValues liefert die Werte beider Formulare zusammen, ohne sie zu ändern.
func mergeValues(form, additionalValues url.Values) url.Values {
	merged := withValues(form)
	for name, values := range additionalValues {
		merged[name] = append(merged[name], values...)
	}
	return merged
}

// restoreVersion stellt eine Version wie der Browser wieder her: lädt die Vergleichsseite unter
// versionPath und sendet deren Formular samt Stand (HTMX).
func (c *client) restoreVersion(t *testing.T, versionPath string) response {
	t.Helper()
	return c.postHTMX(t, versionPath+"/restore", formValues("form_version", c.formVersion(t, versionPath)))
}

// upload sendet eine Datei aus testdata/ als multipart-Formular (wie curl -F
// "fieldName=@datei"), optional mit weiteren Formularwerten.
func (c *client) upload(t *testing.T, path, fieldName, fileName string, form url.Values) response {
	t.Helper()
	return c.sendFile(t, path, fieldName, fileName, form, false)
}

// uploadHTMX sendet eine Datei aus testdata/ wie upload, aber mit HX-Request: true.
func (c *client) uploadHTMX(t *testing.T, path, fieldName, fileName string, form url.Values) response {
	t.Helper()
	return c.sendFile(t, path, fieldName, fileName, form, true)
}

// uploadMedia lädt eine Datei aus testdata/ ohne HTMX in die Mediathek und liefert
// die ID aus der JSON-Antwort (wie upload() in der Bash-Suite); "" bei Fehler.
func (c *client) uploadMedia(t *testing.T, fileName string) string {
	t.Helper()
	match := mediaIDInJSON.FindStringSubmatch(c.upload(t, "/admin/media", "file", fileName, nil).Body)
	if match == nil {
		return ""
	}
	return match[1]
}

// mediaIDInJSON findet "id":"…" in der Upload-Antwort (wie grep -o '"id":"[^"]*"').
var mediaIDInJSON = regexp.MustCompile(`"id":"([^"]*)"`)

// sendFile baut das multipart-Formular für upload und uploadHTMX und sendet es.
func (c *client) sendFile(t *testing.T, path, fieldName, fileName string, form url.Values, isHTMX bool) response {
	t.Helper()
	fileContent, err := os.ReadFile(filepath.Join("testdata", fileName))
	if err != nil {
		t.Fatalf("testdatei %s lesen: %v", fileName, err)
	}
	var multipartBody bytes.Buffer
	writer := multipart.NewWriter(&multipartBody)
	for key, values := range form {
		for _, value := range values {
			_ = writer.WriteField(key, value)
		}
	}
	filePart, err := writer.CreateFormFile(fieldName, fileName)
	if err != nil {
		t.Fatalf("multipart bauen: %v", err)
	}
	_, _ = filePart.Write(fileContent)
	_ = writer.Close()

	request, err := http.NewRequest(http.MethodPost, c.suite.baseURL+path, &multipartBody)
	if err != nil {
		t.Fatalf("upload %s bauen: %v", path, err)
	}
	request.Header.Set("Content-Type", writer.FormDataContentType())
	if isHTMX {
		request.Header.Set("HX-Request", "true")
	}
	return c.do(t, request)
}

// do sendet die Anfrage und liest die Antwort vollständig.
func (c *client) do(t *testing.T, request *http.Request) response {
	t.Helper()
	httpResponse, err := c.httpClient.Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", request.Method, request.URL.Path, err)
	}
	defer httpResponse.Body.Close()
	responseBody, err := io.ReadAll(httpResponse.Body)
	if err != nil {
		t.Fatalf("antwort von %s lesen: %v", request.URL.Path, err)
	}
	// app.js setzt nur text/html in die Seite ein. Eine HTMX-Antwort mit Inhalt und anderem Typ käme beim
	// Nutzer nie an (Antworten ohne Typ tragen nur Kopfzeilen, Fehler nur den Text der Meldung). Der Sitzplan-Editor
	// speichert ohne htmx über fetch und zeigt die Antwort nur als Meldung.
	contentType := httpResponse.Header.Get("Content-Type")
	isEditorSave := request.Method == http.MethodPost && seatingEditorSavePattern.MatchString(request.URL.Path)
	isHTMX := request.Header.Get("HX-Request") == "true" && !isEditorSave
	if isHTMX && httpResponse.StatusCode < 400 && contentType != "" && !strings.HasPrefix(contentType, "text/html") {
		t.Errorf("%s %s: htmx-antwort %d mit dem typ %q würde der browser verwerfen", request.Method, request.URL.Path, httpResponse.StatusCode, contentType)
	}
	return response{
		Status:  httpResponse.StatusCode,
		Header:  httpResponse.Header,
		Body:    string(responseBody),
		request: request,
	}
}

// seatingEditorSavePattern trifft die Adresse, an die der Sitzplan-Editor speichert.
var seatingEditorSavePattern = regexp.MustCompile(`^/management/locations/\d+/seating-plans/\d+$`)

// ---------- Auswerten der Antwort ----------

// code liefert den Status als Text (wie curl -w '%{http_code}').
func (r response) code() string {
	return strconv.Itoa(r.Status)
}

// redirectURL liefert das Ziel einer Weiterleitung ohne Basis-Adresse – wie
// curl -w '%{redirect_url}' | sed "s|$B||": nur bei 3xx, relativ zur Anfrage aufgelöst.
func (r response) redirectURL() string {
	location := r.Header.Get("Location")
	if r.Status < 300 || r.Status > 399 || location == "" {
		return ""
	}
	target, err := r.request.URL.Parse(location)
	if err != nil {
		return location
	}
	return strings.Replace(target.String(), r.request.URL.Scheme+"://"+r.request.URL.Host, "", 1)
}

// bodyAndCode liefert "TEXT STATUS" (wie curl -s -w ' %{http_code}').
func (r response) bodyAndCode() string {
	return r.Body + " " + r.code()
}

// codeAndRedirect liefert "STATUS ZIEL" (wie curl -w '%{http_code} %{redirect_url}').
func (r response) codeAndRedirect() string {
	return r.code() + " " + r.redirectURL()
}

// header liefert einen Antwort-Header unverändert. HX-Trigger bleibt dabei
// JSON-kodiert (Umlaute als \u00e4 …) – genau wie in der Bash-Suite, deren
// Suchmuster deshalb Umlaute aussparen ("E-Mail-Adresse ge").
func (r response) header(name string) string {
	return r.Header.Get(name)
}

// headerText liefert alle Header als Zeilen "Name: Wert" (wie curl -D -), damit
// countLines darin suchen kann (z. B. nach "immutable" in Cache-Control).
func (r response) headerText() string {
	var headerLines []string
	for name, values := range r.Header {
		for _, value := range values {
			headerLines = append(headerLines, name+": "+value)
		}
	}
	return strings.Join(headerLines, "\n")
}

// has liefert "1", wenn text den Teiltext enthält, sonst "0" (wie has() in Bash).
func has(text, substring string) string {
	if strings.Contains(text, substring) {
		return "1"
	}
	return "0"
}

// appearsBefore liefert "1", wenn text beide Teiltexte enthält und earlier vor later steht – für die
// Reihenfolge von Boxen auf einer Seite.
func appearsBefore(text, earlier, later string) string {
	earlierAt, laterAt := strings.Index(text, earlier), strings.Index(text, later)
	if earlierAt >= 0 && laterAt > earlierAt {
		return "1"
	}
	return "0"
}

// countLines zählt die Zeilen, die mindestens einen der Teiltexte enthalten
// (wie grep -c -e … -e …), als Text.
func countLines(text string, substrings ...string) string {
	matchingLines := 0
	for _, line := range strings.Split(text, "\n") {
		for _, substring := range substrings {
			if strings.Contains(line, substring) {
				matchingLines++
				break
			}
		}
	}
	return strconv.Itoa(matchingLines)
}

// countRegexpLines zählt die Zeilen, auf die der reguläre Ausdruck passt (wie
// grep -c 'Status ge.*: Orga'), als Text.
func countRegexpLines(text, pattern string) string {
	expression := regexp.MustCompile(pattern)
	matchingLines := 0
	for _, line := range strings.Split(text, "\n") {
		if expression.MatchString(line) {
			matchingLines++
		}
	}
	return strconv.Itoa(matchingLines)
}

// hasRegexp liefert "1", wenn der reguläre Ausdruck im Text vorkommt, sonst "0".
func hasRegexp(text, pattern string) string {
	if regexp.MustCompile(pattern).MatchString(text) {
		return "1"
	}
	return "0"
}

// linesAfter liefert die Zeilen mit dem Teiltext und je contextLines Zeilen danach
// (wie grep -A N), damit has/countLines nur in diesem Ausschnitt suchen.
func linesAfter(text, substring string, contextLines int) string {
	var selectedLines []string
	remainingContext := 0
	for _, line := range strings.Split(text, "\n") {
		switch {
		case strings.Contains(line, substring):
			selectedLines = append(selectedLines, line)
			remainingContext = contextLines
		case remainingContext > 0:
			selectedLines = append(selectedLines, line)
			remainingContext--
		}
	}
	return strings.Join(selectedLines, "\n")
}

// submatches liefert die erste Klammergruppe jedes Treffers (wie grep -o … | sed/cut),
// in der Reihenfolge im Text.
func submatches(text, pattern string) []string {
	var groups []string
	for _, match := range regexp.MustCompile(pattern).FindAllStringSubmatch(text, -1) {
		groups = append(groups, match[1])
	}
	return groups
}

// boolText liefert "1" oder "0" (wie grep -c bei genau einer möglichen Zeile).
func boolText(isTrue bool) string {
	if isTrue {
		return "1"
	}
	return "0"
}

// hasStatus liefert "1", wenn die Antwort den Status hat (wie tail -c 4 | grep -c 200
// nach curl -w ' %{http_code}').
func (r response) hasStatus(status int) string {
	return boolText(r.Status == status)
}

// ---------- Datenbank ----------

// queryText führt eine Abfrage aus und liefert das Ergebnis wie `psql -tA`:
// Zeilen durch Zeilenumbruch, Spalten durch "|" getrennt, NULL als leerer Text,
// Booleans als t/f. Ein SQL-Fehler wird gemeldet und ergibt "" (der Check schlägt dann fehl).
func (s *suite) queryText(t *testing.T, sql string, args ...any) string {
	t.Helper()
	rows, err := s.db.Query(context.Background(), sql, args...)
	return s.collectRows(t, sql, rows, err)
}

// queryTextInUTC führt eine Abfrage wie queryText aus, aber mit Zeitzone UTC
// (wie "SET TIME ZONE 'UTC'; SELECT …" in der Bash-Suite). Zeitpunkte, die per
// || zu Text werden, erscheinen dann als "2030-08-09 16:00:00+00". Die Einstellung
// gilt nur für die Verbindung, deshalb läuft alles auf einer reservierten Verbindung.
func (s *suite) queryTextInUTC(t *testing.T, sql string, args ...any) string {
	t.Helper()
	ctx := context.Background()
	connection, err := s.db.Acquire(ctx)
	if err != nil {
		t.Errorf("FAIL [%s] verbindung für %q: %v", s.section, sql, err)
		return ""
	}
	defer connection.Release()
	if _, err := connection.Exec(ctx, "SET TIME ZONE 'UTC'"); err != nil {
		t.Errorf("FAIL [%s] zeitzone setzen: %v", s.section, err)
		return ""
	}
	// Zurücksetzen, bevor die Verbindung in den Pool zurückgeht (defer: vor Release)
	defer func() { _, _ = connection.Exec(ctx, "RESET TIME ZONE") }()
	rows, err := connection.Query(ctx, sql, args...)
	return s.collectRows(t, sql, rows, err)
}

// exec führt eine Anweisung ohne Ergebnis aus (wie psql -c "INSERT …" >/dev/null);
// ein Fehler wird gemeldet, der Test läuft weiter.
func (s *suite) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := s.db.Exec(context.Background(), sql, args...); err != nil {
		t.Errorf("FAIL [%s] SQL %q: %v", s.section, sql, err)
	}
}

// collectRows liest das Ergebnis von queryText und queryTextInUTC im Format von psql -tA.
func (s *suite) collectRows(t *testing.T, sql string, rows pgx.Rows, err error) string {
	t.Helper()
	if err != nil {
		t.Errorf("FAIL [%s] SQL %q: %v", s.section, sql, err)
		return ""
	}
	defer rows.Close()
	var outputLines []string
	for rows.Next() {
		values, err := rows.Values()
		if err != nil {
			t.Errorf("FAIL [%s] SQL %q: %v", s.section, sql, err)
			return ""
		}
		columns := make([]string, len(values))
		for i, value := range values {
			columns[i] = formatPsqlValue(value)
		}
		outputLines = append(outputLines, strings.Join(columns, "|"))
	}
	if err := rows.Err(); err != nil {
		t.Errorf("FAIL [%s] SQL %q: %v", s.section, sql, err)
		return ""
	}
	return strings.Join(outputLines, "\n")
}

// formatPsqlValue gibt einen Wert so aus, wie psql ihn im Textformat zeigt.
func formatPsqlValue(value any) string {
	switch typedValue := value.(type) {
	case nil:
		return ""
	case [16]byte:
		// UUID-Spalten liefert pgx als Bytes; psql zeigt sie in der üblichen Schreibweise
		return fmt.Sprintf("%x-%x-%x-%x-%x", typedValue[0:4], typedValue[4:6], typedValue[6:8], typedValue[8:10], typedValue[10:16])
	case bool:
		if typedValue {
			return "t"
		}
		return "f"
	default:
		return fmt.Sprint(typedValue)
	}
}

// profileForm liefert alle Pflichtangaben des Profils als Formularwerte, inkl.
// Wiederholung der E-Mail (wie profile() in der Bash-Suite).
func profileForm(nickname, email string) url.Values {
	return url.Values{
		"nickname":      {nickname},
		"email":         {email},
		"email_confirm": {email},
		"first_name":    {"Max"},
		"last_name":     {"Muster"},
		"street":        {"Hauptstrasse 1"},
		"postal_code":   {"49074"},
		"city":          {"Osnabrueck"},
		"birth_date":    {"1995-04-12"},
	}
}

// withValues ergänzt Formularwerte als Kopie; Paare aus Schlüssel und Wert,
// gleiche Schlüssel mehrfach erlaubt (wie permissions=a&permissions=b).
func withValues(form url.Values, keyValuePairs ...string) url.Values {
	combined := url.Values{}
	for key, values := range form {
		combined[key] = append([]string(nil), values...)
	}
	for i := 0; i+1 < len(keyValuePairs); i += 2 {
		combined.Add(keyValuePairs[i], keyValuePairs[i+1])
	}
	return combined
}

// curlForm liest Formularwerte in der Schreibweise von curl -d ("a=1&b=2") –
// dekodiert so, wie der Server sie liest. So bleiben lange Bash-Formulare lesbar.
func curlForm(t *testing.T, encoded string) url.Values {
	t.Helper()
	values, err := url.ParseQuery(encoded)
	if err != nil {
		t.Fatalf("formular %q lesen: %v", encoded, err)
	}
	return values
}

// formValues baut Formularwerte aus Paaren von Schlüssel und Wert.
func formValues(keyValuePairs ...string) url.Values {
	return withValues(nil, keyValuePairs...)
}

// ---------- Konten, Anmeldungen und IDs ----------

// trailingNumber liefert die Ziffern am Ende des Textes (wie grep -o '[0-9]*$'),
// z. B. die ID aus einer Weiterleitung auf /management/events/7/tournaments/12.
func trailingNumber(text string) string {
	return trailingDigits.FindString(text)
}

// trailingDigits findet die Ziffern am Textende für trailingNumber.
var trailingDigits = regexp.MustCompile(`[0-9]+$`)

// requireID bricht den Bereich ab, wenn value keine Zahl ist – wie die Zeilen
// „Setup kaputt“ der Bash-Suite: Ohne die ID wären alle folgenden Checks sinnlos.
func requireID(t *testing.T, description, value string) {
	t.Helper()
	if !isNumber.MatchString(value) {
		t.Fatalf("setup kaputt: %s=%q", description, value)
	}
}

// isNumber prüft für requireID auf eine nicht leere Ziffernfolge.
var isNumber = regexp.MustCompile(`^[0-9]+$`)

// startDumpApp startet eine zweite App auf derselben Datenbank, deren Templates nur ihre Daten ausgeben ({{dump .}}, siehe
// dumpOverrides). onDumpApp liefert zu einem Client einen mit derselben Sitzung auf dieser App, log ihr Protokoll.
func (s *suite) startDumpApp(t *testing.T) (onDumpApp func(*client) *client, log *lockedBuffer) {
	t.Helper()
	dumpConfig := s.appConfig
	dumpConfig.TemplateOverrides = dumpOverrides(t)
	return s.startSecondApp(t, dumpConfig)
}

// startSecondApp startet eine zweite App mit einer anderen Konfiguration auf derselben Datenbank. onSecondApp liefert zu einem Client einen mit
// derselben Sitzung auf dieser App, log ihr Protokoll.
func (s *suite) startSecondApp(t *testing.T, appConfig config.Config) (onSecondApp func(*client) *client, log *lockedBuffer) {
	t.Helper()
	log = &lockedBuffer{}
	application, err := app.New(context.Background(), appConfig, slog.New(slog.NewTextHandler(log, nil)))
	if err != nil {
		t.Fatalf("zweite app starten: %v", err)
	}
	t.Cleanup(application.Close)
	server := httptest.NewServer(application.Handler)
	t.Cleanup(server.Close)
	secondSuite := *s
	secondSuite.baseURL, secondSuite.application = server.URL, application
	return func(normal *client) *client { return &client{suite: &secondSuite, httpClient: normal.httpClient} }, log
}

// registerPlayer registriert ein Konto mit dem Passwort passwort123 (wie die
// Schleifen über Spieler, Teamer, Steuerer in der Bash-Suite).
func (s *suite) registerPlayer(t *testing.T, nickname, email string) {
	t.Helper()
	s.anonymous.register(t,
		withValues(profileForm(nickname, email), "password", "passwort123", "password_confirm", "passwort123"))
}

// loginPlayer meldet ein Konto mit dem Passwort passwort123 in einem neuen
// Client an (wie curl -c $D/u<ID> -d 'email=…' /login) und liefert den Client.
func (s *suite) loginPlayer(t *testing.T, email string) *client {
	t.Helper()
	playerClient := s.newClient(t)
	playerClient.post(t, "/login", formValues("email", email, "password", "passwort123"))
	return playerClient
}

// listIDs liefert die IDs einer Abfrage mit einer Spalte als Liste (wie
// ($(psql -c "SELECT id …")) in Bash); leeres Ergebnis ergibt eine leere Liste.
func (s *suite) listIDs(t *testing.T, sql string, args ...any) []string {
	t.Helper()
	ids := s.queryText(t, sql, args...)
	if ids == "" {
		return nil
	}
	return strings.Split(ids, "\n")
}

// addAttendee trägt userID mit dem Status (registered, paid, orga) ins Event ein – auch wenn
// das Konto schon angemeldet ist, dann gilt danach der neue Status.
func (s *suite) addAttendee(t *testing.T, eventID, userID, status string) {
	t.Helper()
	s.exec(t, "INSERT INTO event_attendees (event_id, user_id, status) VALUES ($1, $2, $3) "+
		"ON CONFLICT (event_id, user_id) DO UPDATE SET status = EXCLUDED.status", eventID, userID, status)
}

// backdateTicket schiebt ein Support-Ticket samt Beiträgen um zwei Tage in die Vergangenheit,
// damit es nicht mehr auf die Grenzen je Konto (Tickets je Stunde/Tag, Antworten je Stunde) zählt.
func (s *suite) backdateTicket(t *testing.T, ticketID string) {
	t.Helper()
	s.exec(t, "UPDATE support_tickets SET created_at = created_at - interval '2 days' WHERE id=$1", ticketID)
	s.exec(t, "UPDATE support_ticket_posts SET created_at = created_at - interval '2 days' WHERE ticket_id=$1", ticketID)
}
