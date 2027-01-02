# Tests

Diese Seite beschreibt Unit-Tests, Integrationstests und die statische Analyse.

## Inhalt

- [Überblick](#überblick)
- [Unit-Tests](#unit-tests)
- [Integrationstests](#integrationstests)
- [Integrationstests ergänzen](#integrationstests-ergänzen)
- [Statische Analyse: make lint](#statische-analyse-make-lint)
- [Schwachstellen: make vulncheck](#schwachstellen-make-vulncheck)

## Überblick

| Befehl | Zweck |
|---|---|
| `make test` (`go test ./...`) | Unit-Tests, ohne Datenbank, in Sekunden |
| `make vet` / `go vet -tags e2e ./...` | statische Prüfung, mit `-tags e2e` inklusive Integrationstests |
| `make e2e` | Integrationstests der ganzen App gegen eine Wegwerf-Datenbank (rund 10 Minuten, bricht nach 20 ab) |
| `make lint` | staticcheck, deadcode, ungenutzte CSS-Klassen, Links und Namen im Wiki, deutscher Text außerhalb von `web/templates/`, Schichten und Längen, Lizenztexte, Prüfsummen der Basis-Images und Actions |
| `make vulncheck` | bekannte Schwachstellen in Abhängigkeiten und Standardbibliothek (govulncheck, braucht Internet) |
| `scripts/publish_test.go`, `scripts/check_published_test.go` | Skripte, die ein Release veröffentlichen: gegen Wegwerf-Repositorys und ein nachgebautes Container-Programm, ohne Netz, siehe [Quellcode veröffentlichen](quellcode-veroeffentlichen.md) |
| `scripts/schema-fingerprint.sql` | Schemas zweier Datenbanken vergleichen, siehe [Datenbank](datenbank.md#schema-fingerabdruck) |

Vor jedem Abschluss: `gofmt -l .`, `go vet ./...`, `go vet -tags e2e ./...`, `go test ./...`,
`make lint`, `make vulncheck` und `make e2e` – solange es keine CI gibt, ersetzt das die grüne CI (siehe
[Branching und Releases](branching.md#besonderheiten-im-projekt)).

## Unit-Tests

Unit-Tests liegen neben dem Code (`*_test.go`) und brauchen nichts außer Go. Die reine Turnierlogik in
`internal/tournaments/competition` ist vollständig unit-getestet.

### Fuzz-Tests

Die Fuzz-Tests prüfen nur, dass beliebige Eingaben nie zu einem Panic führen (Fehler sind erwünscht):
`FuzzStripMetadata` und `FuzzExifOrientation` (`internal/media/exif_fuzz_test.go`) für die Bild-Metadaten,
`FuzzParseCells` (`internal/locations/locations_fuzz_test.go`) für die Sitzplan-Eingabe. Ohne `-fuzz` laufen
nur die Startfälle (Seed-Corpus) als normale Tests mit `go test`. Zum echten Fuzzen einzeln starten:

```sh
go test -run='^$' -fuzz=FuzzStripMetadata -fuzztime=30s ./internal/media
go test -run='^$' -fuzz=FuzzExifOrientation -fuzztime=30s ./internal/media
go test -run='^$' -fuzz=FuzzParseCells -fuzztime=30s ./internal/locations
```

Findet ein Lauf einen Absturz, schreibt Go die Eingabe nach `testdata/fuzz/<FuzzName>/` im Paket. Diese Datei
gehört in den Commit und bleibt als Regressionstest liegen, bis der Fehler behoben ist.

## Integrationstests

Die Integrationstests (`test/e2e/`, Build-Tag `e2e`, damit `go test ./...` schnell bleibt) prüfen alle
Bereiche von außen über HTTP und per SQL. `make e2e`

1. startet eine eigene Wegwerf-Postgres `respawn-e2e-go` auf Port **25433** (`podman run --rm`, wird
   danach immer gestoppt – auch bei Fehlschlag; die Dev-Datenbank bleibt unberührt),
2. `TestMain` legt darin eine frische Datenbank mit eindeutigem Namen an, baut die App **im Prozess**
   über `internal/app` (dieselbe Verdrahtung wie `cmd/server`, Medien in einem temporären Verzeichnis)
   und startet sie mit `httptest` – kein Binary, kein fester Port,
3. `TestRegression` führt die Bereiche in **fester Reihenfolge** aus (`regression_test.go`: Start,
   Setup & Login, Konto, Nutzer, Mediathek … Highscore, Turnier-Zeitplan, Turnier-Auslosung, Sponsoren, Übernahme, Geheimnisse (zweite App mit anderem `APP_SECRET_KEY` auf derselben Datenbank), Sicherheit: Header, CSP-Bericht, Größengrenze, Verzeichnislisten, Routen-Matrix, zuletzt Template-Daten: zweite App, deren
   Templates nur `{{dump .}}` ausgeben, Crawl als Gast, Teilnehmer, Kapitän und Orga, Suche nach markierten
   Geheimnissen); spätere Bereiche bauen
   auf Konten, Sitzungen und IDs der früheren auf (gemeinsamer Zustand `suite` in `helpers_test.go`),
4. am Ende darf das App-Log keine Zeile mit `level=ERROR` enthalten.

Zwei Läufe gleichzeitig (etwa in zwei Worktrees) brauchen einen eigenen Container und Port:
`make e2e E2E_CONTAINER=respawn-e2e-b E2E_PORT=25434`.

Testdateien (Bilder mit EXIF usw.) liegen in `test/e2e/testdata/`. Den Highscore-Ticker ruft der Test
direkt auf (`App.FinishExpiredHighscoreTournaments`), statt eine Minute zu warten.

**Sperrfolgen:** Der Bereich `test/e2e/lock_order_test.go` prüft, dass sich gleichzeitige Vorgänge nicht verklemmen. `crossLocks` hält
eine Zeile fest, startet nacheinander beide Vorgänge und wartet über `pg_stat_activity`, bis beide auf eine Sperre warten. Dann
gibt es die Zeile frei. Danach darf PostgreSQL keine neue Verklemmung gezählt haben (`pg_stat_database`), auch keine, die eine
Wiederholung in der App verdeckt hat. `duringDeletion` löscht eine Zeile, während ein Vorgang sie gerade braucht, und liefert, was er
dann meldet: „gibt es nicht“ statt eines Fehlers der Datenbank. `duringChange` tut dasselbe mit einer beliebigen Änderung.
`lock_order_late_rows_test.go` legt eine Zeile erst an, wenn das Löschen eines Kontos oder Events seine Vorsperren schon hat; `waitRestarted` prüft,
dass das Löschen von vorn begonnen hat.
`deletedAfterCommit` und `deletedBeforeRead` löschen den Datensatz erst nach dem Speichern: Der Store muss ihn trotzdem liefern, eine
Seite, die ihn für die Antwort neu lädt, muss 404 melden. Welche Reihenfolge gilt: [Sperren und Reihenfolge](datenbank.md#sperren-und-reihenfolge).

**Plätze zum Hashen:** `auth.HoldPasswordChecks` belegt alle, `waitForPasswordChecks` wartet, bis genau so viele Anfragen anstehen, wie der Test erwartet, und nennt ihre Reihen (Anschluss, Netz, Konto).
Damit prüft `test/e2e/password_lines_test.go` für jeden Weg zu einem Passwort, in welcher Reihe er wartet. Wer dann wann drankommt, prüfen die Unit-Tests in `internal/auth/password_limiter_test.go`
ohne Rechenarbeit: ein gehaltener Platz, Ankunft in fester Reihenfolge, dann einzeln freigeben.

**Routen-Matrix:** Der Bereich `test/e2e/route_matrix_test.go` ruft **jede** registrierte Route auf. `internal/server` merkt sich
dafür beim Registrieren jedes Muster (`routes.go`, `App.RoutePatterns`). Geprüft wird:

| Wer | Erwartung |
|---|---|
| ohne Anmeldung | Weiterleitung zur Anmeldung, 401 oder 403; öffentliche Routen unter `/admin` leiten nur weiter (301) |
| Teilnehmer ohne Rechte | überall in Admin und Verwaltung 403 |
| nur `admin.access` oder nur `management.access` | 403 bis auf die Einstiegsseite |
| alle Rechte außer dem Zugang zum Bereich | 403 im ganzen Bereich |
| alle Rechte ohne Administrator-Rolle | 403 mit eigener Meldung bei den Routen nur für Administratoren |
| angemeldet, aber fremdes Objekt, verborgenes Event oder unbekannte ID | 404, sonst mit Grund; die Daten der Besitzer bleiben gleich |

Als Administrator trägt außerdem jede GET-Route ohne Platzhalter `no-store` (`testNoStore`); Ausnahmen stehen mit Grund in
`storableRoutes` (`test/e2e/no_store_test.go`).

Als Gegenprobe hat der Besitzer mit denselben Werten Erfolg. Die Listen mit den Gründen stehen in `route_matrix_rules_test.go`,
der Dateikopf sagt, wohin eine neue Route gehört. Fehlt sie dort, schlägt `make e2e` fehl. Nicht geprüft wird, ob eine Admin-Route das
fachlich richtige Recht verlangt und wie sie mit fremden Objekten umgeht – das bleibt Sache des Tests im jeweiligen Bereich.

**Fake-Discord:** Discord wird nie echt angesprochen. `internal/discord/discordtest` ist ein Fake mit den
Teilen der REST-API, die Respawn nutzt (Bot, Anwendung, Server, Rollen, Mitglieder, Kanäle, Nachrichten,
OAuth2 für „Mit Discord verknüpfen“, Rate-Limits und Discords Fehlercodes) und mit dem Gateway als
Websocket. Er ist ein normales Paket (wie `keycloaktest`), damit Unit- und Integrationstests ihn nutzen
können, und zeichnet Anfragen und gesendete Nachrichten zum Prüfen auf. `TestMain` startet ihn vor der App
und setzt `config.Config.DiscordBaseURL` auf seine Adresse – das Feld wird nicht aus der Umgebung gelesen,
der Produktionsserver spricht also immer mit `https://discord.com`. Die Bereiche **Discord** (Einrichtung,
Prüfliste, Rechte), **Discord-Verknüpfung** (OAuth2 mit `state`, Beitritt, Lösen, Übernahme),
**Discord-Rollen** (Zuordnung, „In Discord anlegen“), **Discord-Rollenabgleich** (Einzelabgleich, voller
Lauf, Nicknames), **Discord-Gateway** (Verbindung, Ereignisse, Schließcodes) und **Discord-Nachrichten**
(Ankündigungen, Warteschlange, Versand) bauen in dieser Reihenfolge aufeinander auf. Die Discord-Ticker
ruft der Test direkt auf (`App.RunNotificationTasks`, `App.SynchronizeDiscordMembers`).

**Einzelne Fehler:** Beide Fakes können gezielt nur einen Teil ablehnen: `keycloaktest.Server.FailAdminRequests` je Methode und Pfad (ein Konto, eine Gruppe),
`discordtest.Server.FailMemberChanges` je Mitglied und Rolle. So zeigt ein Test, dass alles Übrige trotzdem abgeglichen wird
(`test/e2e/keycloak_refused_account_test.go`, `test/e2e/discord_failing_member_test.go`). Der Fake von Keycloak lehnt Namen mit denselben Zeichen ab wie Keycloak 26.8.1
und antwortet auf einen Namen und ein zu kurzes Passwort mit denselben Feldern (nachgemessen mit 26.0.0 und 26.8.1; `test/e2e/keycloak_refusals_test.go`).

**Codes aus Keycloak:** Der Fake nimmt mit `SetUpCode` Einmal-Codes für ein Konto an und lässt jeden genau einmal gelten, gemessen an Keycloak 26.8.1. `SetAsksCodeOnlyInBrowser` und `SetMethodsClaim` stellen
Ablauf und Claim `amr` um, `LoginCodes` nennt den Code jeder Anmeldung und `FailedLogins` die dort gezählten Fehlversuche. Damit prüft `test/e2e/keycloak_code_test.go` je Fall, wie oft gefragt wurde und
was es dort kostet.

**Eigene Codes** (`test/e2e/second_factor_*_test.go`): Kein Test wartet auf den nächsten Code. `codeOwner` rechnet ihn mit `internal/totp` aus dem Schlüssel der Seite, und `freshCode` setzt vorher `last_used_step` zurück. Verknüpfte
Konten prüft `second_factor_keycloak_test.go` im Bereich „Keycloak“. Bei gleichzeitigen Änderungen hält der Test das Konto mit `FOR NO KEY UPDATE`: Darauf wartet kein Fremdschlüssel, also nur, wer das Konto wirklich selbst sperrt. Am Ende
sucht der Bereich alle Schlüssel, Ersatzcodes und Codes, die er gesehen hat, im Log.

**Anmelden mit eigenem Code** (`test/e2e/second_factor_login_*_test.go`): `giveCode` richtet einen Code direkt in der Datenbank ein, auch wo die Seite es nicht zuließe. `logIn` schickt Adresse, Passwort und Code in einer Anfrage und liefert Status, gezeigte Seite (`loginPage`), Zahl der Hashes (`countHashes`) und **alles, was sich am Konto
geändert hat** (`changesSince`), `logInThere` dazu, was Keycloak bekam und zählte. So fällt auch auf, wenn vor dem Code schon etwas geschehen ist. `countedFailures` und `countedCodes` messen, wie viele Versuche an den beiden Grenzen gezählt haben.
Den Weg über beide Seiten, das verschlüsselte Feld und was sich dazwischen ändern kann, prüft `second_factor_login_step_test.go` (`logInBySteps`).
Wann ein Code als von Keycloak geprüft gilt, prüft `second_factor_login_proof_test.go`; `methodQuestions` zählt dabei die Nachfragen, was dort eingerichtet ist.

**Passwortmanager und Code-Felder:** Ob ein Passwortmanager ein Feld erkennt, sieht kein Integrationstest. `web/code_fields_test.go` hält nur fest, was ein Versuch mit Firefox 162 und der echten Erweiterung von Bitwarden (2026.11.3) gezeigt hat:
In Firefox ist `input.autocomplete` für `one-time-code` leer, und Bitwarden liest genau das. Es erkennt das Feld dort nur an bekannten Namen, zum Beispiel in `id`, `name`, `class` oder der Beschriftung. Ändert sich eine Seite mit Code-Feld, wiederhole den Versuch:
Firefox mit leerem Profil über `geckodriver`, die Erweiterung, ein Wegwerf-Vaultwarden mit TLS und einem Eintrag samt Schlüssel, dazu eine schlichte Seite mit `name="totp"` als Gegenprobe. Erst wenn Bitwarden dort den Code anbietet, sagt
der Versuch etwas aus. Scroll das Feld vor dem Klick in die Mitte, denn Scrollen schließt den Vorschlag. Andere Passwortmanager sind nicht geprüft.

**Pflicht zum zweiten Faktor** (`test/e2e/second_factor_required*_test.go`, `second_factor_requirement_page_test.go`): `requirementSwitch` stellt die Schalter über die Seite und nach jedem Testteil wieder aus, auch nach `t.Fatal`, denn spätere Bereiche brauchen
Admin und Verwaltung ohne Code. `testRequiredRoutes` nimmt alle Routen aus der Routen-Matrix und ruft sie je Schalter auf: ohne Beleg, nur mit den Zugangsrechten, als Teilnehmer, ohne Anmeldung und mit Beleg. Als Administrator mit Beleg ruft es nur `GET` auf, denn ein leeres
Formular würde Einstellungen leeren; dass Schreiben dann geht, prüft `testRequirementRule`. Konten mit Codes aus Keycloak und die Zahlen prüft `testRequiredWithKeycloak` im Bereich „Keycloak“: Je Zustand kommt ein Konto dazu, und der Test misst, welche Zahl sich dadurch ändert. Die Reihenfolge der Prüfungen im Wächter steht als Unit-Test in
`internal/auth/guard_second_factor_test.go`.

**Fake-PayPal:** Auch PayPal wird nie echt angesprochen. `internal/paypal/paypaltest` ist ein Fake im Prozess
(`httptest`) mit den Teilen der REST-API, die Respawn nutzt – Token (Basic Auth), Orders v2 (anlegen, lesen,
abbuchen), Captures (lesen, erstatten) – und der Checkout-Seite `/checkoutnow?token=…`, die die Order bestätigt
und wie PayPal per 303 auf die `return_url` zurückleitet. Er prüft Basic Auth und Bearer-Token, beantwortet
eine wiederholte `PayPal-Request-Id` mit der ersten Antwort und zeichnet Orders, Captures und Refunds auf.
Tests steuern ihn: `Approve` (bestätigen ohne Checkout-Seite), `SetCaptureOutcome`/`SetRefundOutcome`
(abgeschlossen, in Prüfung, abgelehnt, nicht erreichbar), `CompletePendingCapture`, `SetCaptureStatus`, `SetUnavailable`
(die ganze API), `SetTokenStatus` (nur die Token-Adresse, mit beliebigem Status), `SetOrderUnavailable` (nur eine Order), `SetCaptureUnavailable` (nur eine Abbuchung), `SetOrderRejected`
(PayPal weist eine Order ab), `SetCaptureForgotten` (PayPal kennt eine Abbuchung nicht), `ExpireTokens`, `RefundOutside` (die Orga erstattet im PayPal-Konto) und
`SetRefundStatus` (eine Erstattung läuft noch oder scheitert). `OutcomeAnswerLost` bei `SetRefundOutcome` erstattet, liefert aber einen Fehler: So ging nur die Antwort verloren. Die Order
nennt ihre Erstattungen, und die Abbuchung wird `PARTIALLY_REFUNDED` oder `REFUNDED`, wie in der Sandbox gemessen (Dezember 2026). Eine Abbuchung, die in die Zeitüberschreitung lief
und bei PayPal trotzdem gelingt: erst `OutcomeUnavailable`, später `FinishLateCapture` – so wartet der Test keine 20 Sekunden. Zugangsdaten sind `paypaltest.ClientID`/`ClientSecret`. `TestMain` setzt
`config.Config.PayPalBaseURL` auf seine Adresse; damit zeigen auch die Bezahl-Links auf den Fake. Das Feld
wird nicht aus der Umgebung gelesen. Die Bereiche **PayPal** (Admin → PayPal, Secret nie im HTML,
Verbindungsprüfung, CSP) und **Zahlungen** (Bezahlen mit Rückweg, Ticker, Platz weg, Orga setzt zwischendurch
„bezahlt“, abgelehnt, in Prüfung, nicht erreichbar, doppelter Rückweg, Grenzen, Erstatten, Zahlungsliste,
Löschschutz, Mails, Zahlung für mehrere Personen mit Teil-Erstattung und „bezahlt von“-Hinweisen) laufen in dieser Reihenfolge, danach **In PayPal erstattet** (Eintragen,
„Erstatten“ bei schon erstattetem Geld, gleichzeitige Klicks; `test/e2e/payments_paypal_refund_test.go` und zwei weitere Dateien). Der letzte Bereich schaltet PayPal selbst ein und wieder aus; den Zahlungs-Ticker ruft der Test direkt auf
(`App.RunPaymentTasks`).

**Fake-Push-Dienst:** Auch Web-Push spricht nie mit Google, Mozilla oder Apple. `internal/webpush/webpushtest`
ist ein Push-Dienst im Prozess: Er legt Geräte mit eigenem Schlüsselpaar an (`NewDevice` – Adresse und Schlüssel,
wie sie ein Browser meldet), prüft bei jeder Nachricht die VAPID-Signatur und entschlüsselt sie mit einer
**eigenen**, vom Code der App unabhängigen Umsetzung von RFC 8291 – ein Fehler in einer der beiden Seiten kann sich
so nicht verstecken. Er kann mit `SetStatus` 410 (Gerät weg), 429/500 (später) oder 403 (abgelehnt) liefern und
mit `ExpectPublicKey` jeden anderen VAPID-Schlüssel ablehnen. `TestMain` setzt `config.Config.WebPushTestHosts`
auf seinen Host und auf `*.push.invalid` (erfundene Geräte: Namen unter `.invalid` gibt es nie); das Feld ersetzt die Liste der erlaubten Push-Dienste und erlaubt http auf jedem Port, wird nicht
aus der Umgebung gelesen. Der Bereich **Push** deckt Einrichtung, Geräte (alle Negativproben), Zustellung und
die Antworten des Push-Dienstes ab. Dazu prüft ein Unit-Test die Verschlüsselung gegen das Beispiel aus
RFC 8291, Anhang A, Byte für Byte.

Auch die Doku-Screenshots nutzen die Fakes: `scripts/docs-screenshots/server` startet die App wie
`cmd/server`, aber gegen `discordtest`, `mailtest` und `paypaltest` (siehe
[Dokumentation](dokumentation.md#screenshots-neu-erzeugen)).

## Integrationstests ergänzen

1. In der passenden Datei `test/e2e/<bereich>_test.go` (oder einer neuen) eine Methode
   `func (s *suite) testX(t *testing.T)` schreiben.
2. Jede Prüfung als `s.check(t, "Name", erwartet, bekommen)` formulieren, mit den Hilfen aus
   `helpers_test.go`: Clients je Nutzer wie `s.orgaClient`, `get`/`postHTMX`/`deleteHTMX`, `has`,
   `queryText` …
3. Neue Bereiche in `regression_test.go` an der richtigen Stelle eintragen – nach den Bereichen, deren
   Konten und Daten sie brauchen.
4. Neue Testdateien unter `test/e2e/testdata/` ablegen.

## Statische Analyse: make lint

`make lint` führt nacheinander aus:

- **staticcheck** (`honnef.co/go/tools`, fest versioniert per `go run …@<version>`, nicht in `go.mod`) –
  statische Analyse, u. a. ungenutzter Code (U1000), mit `-tags e2e`.
- **deadcode** (`golang.org/x/tools/cmd/deadcode`, ebenso per `go run`) – unerreichbare Funktionen,
  mit `-test -tags e2e`.
- **`scripts/unused-css.sh`** – CSS-Klassen, die weder in Templates, JavaScript noch Go-Code vorkommen
  (nur ein Hinweis, kein Beweis: zusammengesetzte Klassen wie `tag--{{.Kind}}` gelten über ihr Präfix als
  genutzt).
- **`scripts/check-docs-links.sh`** – relative Links, Bilder und Anker in README, Wiki und den Regeln für Claude Code, siehe
  [Dokumentation](dokumentation.md#link-prüfung).
- **`scripts/check-docs-names`** – Namen von Funktionen und Typen in Backticks im Wiki und in den Regeln für Claude Code
  gibt es im Code. Geprüft werden nur Namen mit einem Großbuchstaben im Inneren (`loadMember`). Beispiele und Namen von
  außen stehen mit Grund in `scripts/check-docs-names/exceptions.txt`; überflüssige Einträge sind ebenfalls Fehler.
- **`scripts/check-language`** (`go run ./scripts/check-language`) – deutscher Text außerhalb von
  `web/templates/`: Kommentare überall (zitierte Oberflächentexte, Menüpfade wie „Admin → Rollen & Rechte“
  und Dateipfade sind erlaubt), Strings in Go, JavaScript (auch Template-Literale), CSS-`content` sowie
  Strings in Shell- und Python-Skripten (echo-Texte, Fehlermeldungen). Ausgenommen sind `test/e2e`, die
  Strings in Unit-Tests, `internal/sampledata` und `scripts/docs-screenshots.sh`, die Startinhalte der
  Migrationen und das Wiki. Erkannt wird an Umlauten, deutschen Anführungszeichen, typischen deutschen
  Wörtern (auch kleingeschriebenen wie „lesen“ oder „vergeben“), Abkürzungen wie „z. B.“, Endungen wie
  „-ung“ und „-keit“ und – bei Strings in Go und JavaScript – an Wortgruppen mit großem
  Anfangsbuchstaben. Die Erkennung prüft `scripts/check-language/main_test.go`.

- **`scripts/check-architecture`** (`go run ./scripts/check-architecture`) – die Schichten Handler → Service → Store und die
  Größe von Dateien und Funktionen: kein Store und kein SQL im Handler (auch nicht über `h.service.store`), keine
  HTTP-Anfrage und kein Rendern in Service und Store, SQL nur in Store-Dateien, höchstens 500 Zeilen je Datei und 80 je
  Funktion. Die Regeln einzeln: [architecture.md](../../.claude/rules/architecture.md). Die einzige
  Ausnahme (die Turnierlogik in `bracket_engine.go`) steht in `scripts/check-architecture/exceptions.txt`. Ein Eintrag, dessen Verstoß behoben ist, und eine zu hohe
  Längen-Grenze lassen die Prüfung fehlschlagen, bis sie angepasst sind. Neue Einträge entscheidet der
  Projektverantwortliche. `-list` zeigt alle gemeldeten Stellen.
- **`scripts/check-licenses`** (`go run ./scripts/check-licenses`) – `THIRD_PARTY_LICENSES.txt` enthält die Lizenztexte von
  allem, was im Programm steckt: gelinkte Go-Module, Go selbst, htmx und die Schrift Archivo. Die Lizenzen verlangen, dass
  ihr Text mitgeliefert wird. Nach einer neuen, aktualisierten oder entfernten Abhängigkeit schreibt `make licenses` die Datei
  neu. Ein Modul ohne Lizenztext ist ein Fehler. Ob die Lizenz zur AGPL-3.0 passt, prüft das Programm nicht.
- **`scripts/check-pins`** (`go run ./scripts/check-pins`) – jedes Basis-Image im `Dockerfile` hat einen Digest, jede Action in den Workflows einen vollen Commit
  und ihre Version als Kommentar. Ob sie noch aktuell sind, prüft es nicht, das übernimmt `make pins` vor jedem Release ([Feste Prüfsummen](container-image.md#feste-prüfsummen)).

Dazu gehört der Unit-Test `TestMessageKeys` (`internal/messages`): Jeder Schlüssel, den der Go-Code mit
`messages.Text`/`TextWith` nutzt, steht als String-Literal im Code und ist in
`web/templates/messages/*.tmpl` definiert; jede definierte Meldung wird genutzt.

Die Versionen der Werkzeuge stehen im README-Abschnitt „Abhängigkeiten“.

[Zurück zur Übersicht](../README.md)

## Schwachstellen: make vulncheck

`make vulncheck` ruft [govulncheck](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck) auf (fest
versioniert per `go run …@<version>`, nicht in `go.mod`). Es gleicht die Abhängigkeiten und die
Standardbibliothek mit der Go-Schwachstellendatenbank ab und meldet nur Schwachstellen, deren verwundbare
Funktionen unser Code tatsächlich erreicht – mit dem Aufrufpfad in der Ausgabe. Weitere Treffer in
Modulen, die wir zwar laden, aber nicht an dieser Stelle aufrufen, nennt es nur als Zahl (`-show verbose`
zeigt sie). Für den Abgleich lädt es die Datenbank aus dem Internet; deshalb ist es nicht Teil von
`make lint`, gehört aber zur Prüfkette vor jedem Abschluss.

Gemeldete Schwachstellen werden sofort durch ein Update behoben: `go get <modul>@latest`, `go mod tidy`,
die README-Tabelle „Abhängigkeiten“ nachziehen und die Prüfkette laufen lassen. Für htmx (nicht in
`go.mod`) gilt dasselbe von Hand: Release-Datei aus zwei Quellen (unpkg, jsDelivr) laden, Prüfsummen
vergleichen, nach `web/static/js/htmx.min.js` kopieren und die Version in der README eintragen.
