---
paths:
  - "internal/**"
  - "cmd/**"
  - "web/**/*.go"
  - "deploy/**"
---

# Architektur

Jedes Paket mit Dateien und Abläufen: [docs/entwicklung/architektur.md](../../docs/entwicklung/architektur.md). Hier steht, wie
ein Bereich aufgebaut ist, wer was importieren darf und was zu einem neuen Feature gehört.

## Schichten: Handler → Service → Store

Alle Bereiche sind so aufgebaut (Umbau #197, abgeschlossen im Dezember 2026), neuer Code folgt dem.

| Datei je Bereich | Aufgabe | Darf nicht |
|---|---|---|
| `<bereich>.go` | Typen, Rechte (`auth.Define`), `Input` mit `Validate()`, Fehlerwerte wie `ErrNotFound` | – |
| `store*.go` | alles SQL; Objektprüfung im `WHERE`; Funktionen `…InTx(ctx, tx, …)`, wenn ein Service mehrere Stores in einer Transaktion braucht | Anfrage und Antwort kennen; andere Bereiche benachrichtigen |
| `service*.go` | alle Anwendungsfälle, auch das Lesen; Regeln zum handelnden Konto; Transaktionen über mehrere Stores (`pgx.BeginFunc`); Nebenwirkungen wie Mediathek, Versionen und Benachrichtigungen | `http.Request`, `http.ResponseWriter`, Rendern, Toast, Flash, Weiterleitung; SQL |
| `handler*.go`, `admin*.go`, `public*.go` | Formular lesen → Service aufrufen → Seite, Fragment oder Weiterleitung | einen Store als Feld halten; SQL; Nebenwirkungen auslösen |

- **Das handelnde Konto kommt als Parameter** in den Service, nie aus dem Kontext: So steht in der Signatur, wer handelt,
  und der Service lässt sich ohne HTTP testen. Einzige Ausnahme ist die Reihenfolge, in der Passwortprüfungen drankommen (`internal/auth/password_lines.go`): Sie liest Netz und Konto aus dem Kontext, weil rund zehn Funktionen
  dazwischen sie sonst nur durchreichten. Sie entscheidet, wann jemand drankommt, nie, was jemand darf.
- **Was zusammengehört, steht in einer Transaktion:** der Datensatz, seine Verwendung in der Mediathek und seine Version.
  Wird erst gespeichert und danach einzeln gemeldet, bleibt nach einem Fehler ein halber Stand zurück. Reihenfolge in der
  Transaktion: Datensatz, `revisions.RecordInTx`, zuletzt `media.SyncUsagesInTx` (Vorlage `internal/news/service.go`). Wartet schon das `UPDATE` auf
  ein Konto, kommt die Version nach dem Sperren und vor dem `UPDATE` (Vorlage `internal/articles/service.go`). Beim Löschen
  kommen die Versionen vor dem Datensatz (`revisions.DeleteAllInTx`).
- **Andere Bereiche benachrichtigen** geschieht nach dem Commit und im Service, nicht im Handler – sonst fehlt die
  Nachricht, sobald ein zweiter Weg (Ticker, anderer Handler) dasselbe tut. Der Service bietet dafür einen Hook an (`internal/hooks`),
  `internal/app/services.go` meldet die Empfänger an. Was eine Antwort braucht oder das Speichern ablehnen darf, ist kein Hook,
  sondern eine Funktion, die der Service beim Bauen oder Verdrahten bekommt. Der Empfänger des Hooks lässt weg, was seit dem Commit gelöscht wurde, statt für
  alle zu scheitern (Vorlage `queueTeamChangeInTx`). Grund: Im Belastungstest gingen 42 Nachrichten verloren, weil je ein Konto, Team oder Turnier schon weg war.
- **Ändert ein Anwendungsfall ein anderes System in zwei Schritten**, sagt der Plan, was geschieht, wenn der zweite abgelehnt wird:
  zurücknehmen, vorher prüfen oder stehen lassen und melden. Grund: Die neue Adresse blieb in Keycloak stehen, obwohl das Passwort abgelehnt war.
- **Ein Eintrag, der immer wieder scheitert, hält eine Warteschlange nicht auf:** Auch der gescheiterte Versuch zählt, danach kommen erst die anderen dran
  (Ausnahmen stehen mit Grund am Code, Vorlage `watchNotCaptured`).
  Bricht ein Durchlauf ab, weil die andere Seite ausgefallen scheint, steht im Code, woran er das erkennt: keine Antwort statt Fehlerstatus
  (`classifySendError`), eine Gegenprobe (`keycloak.OutageCheck`, `hasDiscordFailed`) oder mehrere Ausfälle (`checkFindings`). Grund: In #248 stand eine Zahlung, zu der PayPal
  immer einen Fehler lieferte, in jeder Runde wieder vorn, und alle anderen warteten.
- **Was einen Zugang schließt, überträgt ein Abgleich zuerst und für sich allein.** Was die andere Seite sonst noch ablehnen könnte (Name, Adresse, Gruppen), kommt danach, mit eigener
  Anfrage (Vorlage `updateAccount` in `internal/keycloaksync/accounts.go`). Grund: In #253 kam eine Sperre nicht in Keycloak an, weil der Name in derselben Anfrage oder die Gruppen davor sie aufhielten.
- **Endgültig aufgegeben wird erst nach längerer Zeit und einer Gegenprobe, die gelungen ist.** Ein Fehler beim Token ist nie eine Antwort auf die eigentliche Frage, auch kein 403.
  Grund: In #249 hätte zuerst ein einziger gescheiterter Blick genügt, um eine Zahlung aufzugeben, und ein 403 beim Holen des Tokens galt als Absage von PayPal.
- **Zwischenspeicher des Layouts** (Menü-Links der Artikel, Sponsoren-Leiste) hält `internal/layoutcache`. Der Service lädt ihn nach dem Commit neu;
  ein Fehler dabei steht nur im Log.
- **Ein Bereich ruft den Service eines anderen auf**, nicht dessen Store. Ein Service reicht seinen Store nicht heraus
  (keine Methode `Store()`). Ausnahme sind Paketfunktionen, die in der Transaktion des Aufrufers laufen (`media.SyncUsagesInTx`,
  `revisions.RecordInTx`, die Vorsperren).
- Aus `web` darf der Kern die Fehler- und Formathelfer nutzen (`FieldErrors`, `UserError`, `TruncateRunes`, `Format…`),
  ebenso `http.Client` für ausgehende Anfragen.
- Höchstens **500 Zeilen je Datei** und **80 je Funktion**. Wird es mehr, nach Aufgaben teilen (`store_registration.go`,
  `service_refund.go`), nicht nach Zeilenzahl.

`scripts/check-architecture` (Teil von `make lint`) prüft davon, was sich am Code einer Datei ablesen lässt, ohne Tests und
Fakes (`…test/`):

| Regel | Verstoß |
|---|---|
| `handler-store` | ein `…Handler` hält einen Store oder den Connection-Pool als Feld |
| `handler-store-access` | ein Handler greift über einen anderen Typ auf dessen Store zu (`h.service.store`, `….Store()`) |
| `store-accessor` | eine Methode reicht einen Store heraus |
| `request-in-core` | Store oder Service kennt Anfrage, Antwort, Rendern, Toast, Flash oder Weiterleitung |
| `sql-outside-store` | SQL außerhalb von `store*.go`, `*_store.go`, `internal/database` und `internal/sampledata`; Transaktionen darf auch der Service öffnen |
| `file-length`, `function-length` | über 500 bzw. 80 Zeilen |

Den Rest prüft das Review: handelndes Konto, Transaktionen, Nebenwirkungen, Importgrenzen. Was heute noch gegen die Regeln
verstößt, steht in `scripts/check-architecture/exceptions.txt`. Überflüssige Einträge und zu hohe Grenzen sind Fehler, neue
Einträge entscheidet nur der User. `go run ./scripts/check-architecture -list` zeigt alle gemeldeten Stellen.

## Pakete und ihre Grenzen

`internal/app` baut die Dienste und verdrahtet sie (`services.go`), `internal/server` baut Handler, Routen, Menüs und Middleware
darauf. Jeder Dienst steht genau einmal in `server.Services`. Importe laufen nur in eine Richtung; die Rückrichtung geht über
einen Hook, den `internal/app` verdrahtet. Mehr dazu: [Paketgrenzen](../../docs/entwicklung/architektur.md#paketgrenzen).

| Pakete | Grenze |
|---|---|
| `auth` | Konten, Rollen, Rechte, Sitzungen, Guard; importiert keinen Fachbereich |
| `credentials` | der einzige Weg, Passwort, E-Mail und Konten zu ändern – lokal und in Keycloak zugleich; `auth` und `keycloak` importieren es nicht |
| `userdeletion` | der einzige Weg, ein Konto zu löschen (Keycloak sperren, Discord räumen, lokal löschen, in Keycloak noch einmal sperren; bei Ablehnung zurückrollen); importiert `payments`, `tournaments`, `support`, `news`, `articles`, `revisions`, `circulars` und `events` nur für deren Vorsperren (`locks.go`) |
| `keycloaksync`, `discordsync` | Respawn steuert die andere Seite, nie umgekehrt; sie importieren `auth` und `keycloak` bzw. `discord` |
| `eventaccess` | die eine Regel, wer ein eingeschränktes Event sieht. Alle Adressen unter `/events/{id}` prüft die Sperre `internal/server/event_access.go`, neue Routen dort brauchen nichts Eigenes; wer Events öffentlich oder je Konto auflistet, filtert mit `Condition` |
| `attendance` | Anmelde-Status und ihre Regeln; keine Kopien der Werte anderswo |
| `events` | importiert `payments`, `seats`, `teamplan`, `tournaments`, `locations` und für die Vorsperre beim Löschen `support` – keiner davon importiert `events`, sie lesen Event-Daten selbst per SQL |
| `seats` | `payments` und `events` rufen `seats.ReleaseIfIneligible` auf, wenn jemand den Anspruch auf einen Platz verliert. Platzänderungen der Orga meldet der Hook `SeatChanged` |
| `teamplan` | `events` ruft in der Transaktion des Statuswechsels `teamplan.RemoveMemberInTx` auf, wenn jemand nicht mehr Orga ist |
| `tournaments/competition` | reine Turnierlogik ohne Datenbank, HTTP und Meldungen, nur Standardbibliothek; liefert Fehlerwerte, aus denen `tournaments` Meldungen macht |
| `notifications` | der Kern für alle Kanäle; importiert die Bereiche, über die er berichtet, keiner von ihnen importiert ihn. `circulars` kennt nur die Schnittstelle `MailQueue`, `internal/app` verbindet beide mit `UseQueue` |
| `circulars` | importiert `news` nur für die Regeln, wann eine News öffentlich ist (`PublishedCondition`, `StatusOf`) und wer sie vorher sieht (`CanSeeUnpublished`); `news` importiert `circulars` nicht |
| `discord`, `mail`, `webpush`, `paypal`, `keycloak` | Anbindungen nach außen mit eigenem Fake für Tests (`…test/`); kennen weder Themen noch Events |
| `security` | importiert keines der Pakete, die etwas melden, und umgekehrt |
| `overview`, `dashboard`, `home` | setzen Daten anderer Bereiche zusammen, keine eigenen Tabellen; niemand außer `admin`, `server` und der Verdrahtung in `internal/app` importiert sie |
| `messages` | Oberflächentexte für den Go-Code aus `web/templates/messages/` |
| `internal/server` | Routen je Thema in `areas.go`, Menüs in `menus.go`, Middleware und ihre Reihenfolge in `middleware.go`, Body-Grenzen und CSP in `security.go` |

## Neues Feature – Checkliste

1. **Migration** in `internal/database/migrations/`, siehe `database.md`.
2. **Paket** `internal/<feature>/` mit Store, Service und Handler nach der Tabelle oben. Vorlage für alles
   ist `internal/news`: Rechte, `Input` und `Validate()` in `news.go`, Transaktion über mehrere Stores in `service.go`, Sperren in
   `store_locks.go`, Formular lesen und antworten in `admin.go`. Der Service kommt in `server.Services` und wird in `internal/app/services.go` gebaut.
3. **Rechte** im Paket definieren: `var PermX = auth.Define("feature.aktion", messages.Text("feature.permission_group"), …)`
   (Gruppe, Label, Beschreibung als Meldungen, Vorlage `internal/news/news.go`) – erscheinen automatisch unter
   Admin → Rollen & Rechte. Per Migration der Orga zuweisen, wo sinnvoll.
4. **Routen schützen:** Admin-Routen mit `guard.RequireAdmin(fn, perms...)` (`admin.access` + alle genannten Rechte), Routen
   der Verwaltung (`/management/…`) mit `guard.RequireManagement(fn, perms...)` (`management.access` + alle genannten
   Rechte), sonst `guard.Require(fn, perms...)`; „eines von mehreren“ mit `guard.RequireAny`, Einstellungen mit Folgen für alle
   mit `guard.RequireAdministrator` (siehe `security.md`).
5. **Registrieren** in `internal/server/areas.go` beim passenden Thema; Menüpunkt (Hauptmenü, Admin, Verwaltung) in `internal/server/menus.go` mit
   den Rechten der Route (dazu `IsForAdministrators`, wenn sie `RequireAdministrator` nutzt) und dem Text in `messages/menu.tmpl` – der Renderer filtert die Menüs, die Templates geben nur
   `.MainMenu`, `.AreaMenu`, `.SideMenu` aus; Fußleiste in `web/templates/layouts/base.html`.
6. **Bilder**, die das Feature einbindet, in der Transaktion des Datensatzes an die Mediathek melden:
   `media.SyncUsagesInTx(ctx, tx, "<feature>", id, label, adminURL, media.IDsInMarkdown(body))`, bei höchstens einem Bild
   `media.SyncSingleUsageInTx(…, mediaID)`. So kann das Bild nicht dazwischen gelöscht werden; bei einem Fremdschlüssel auf
   das Bild (Logo, Foto) ist das Pflicht. Den Namen der Quelle legt `media.DefineUsageSource("<feature>", Rechte…)` fest; ohne
   Anmeldung sieht in der Mediathek niemand Titel und Link. Zeigt der Datensatz ohne Fremdschlüssel auf das Bild, hält
   `media.LockInTx` es vorher fest. Gehört die Verwendung zu einem Konto, räumt `auth.OnUserDeletion` sie beim Löschen des Kontos auf
   (Vorlage `internal/team/service.go`).
7. **Umgebungsvariablen** auch in `deploy/compose.example.yaml`, `deploy/.env.example` und
   `docs/betrieb/konfiguration.md` eintragen.
8. **Wiki** unter `docs/` aktualisieren (Bedienung in `docs/orga` bzw. `docs/teilnehmer`, Betrieb in `docs/betrieb`, Entwicklung in
   `docs/entwicklung`, neue Routen in `docs/entwicklung/endpunkte.md`, der Bereich in `docs/entwicklung/funktionsumfang.md`);
   bei sichtbaren Änderungen Screenshots mit `scripts/docs-screenshots.sh` neu erzeugen. `bash scripts/check-docs-links.sh`
   (Teil von `make lint`) prüft die Links.
9. **Integrationstests** im passenden `test/e2e/<bereich>_test.go`, siehe `tests.md`.
10. **Sicherheit** nach `security.md` durchgehen: Objektprüfung im Store, Höchstlängen in `Validate()`, neue Upload-Routen in
    die Body-Grenze eintragen, Negativtests im e2e.
11. **BunkerWeb:** Neue HTTP-Methoden, Upload-Routen, Markdown-Editoren oder Felder mit codeartigem Text, Passwörter und
    Geheimnisse auch in `deploy/bunkerweb` nachziehen (Template und ModSecurity-Ausnahmen; `TestBunkerWeb…` in
    `internal/server` prüft Methoden, Größen, Markdown-Editoren und die Pfade der Ausnahmen). Danach die Datei für die
    Weboberfläche neu erzeugen: `go test ./internal/server -run TestBunkerWebUITemplate -update` – nie von Hand ändern.
