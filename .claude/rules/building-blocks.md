---
paths:
  - "internal/**"
  - "cmd/**"
  - "web/**"
---

# Gemeinsame Bausteine – nicht nachbauen

Vor jedem neuen Helfer hier nachsehen. Kommt ein Muster zum zweiten Mal vor, wird im selben Schritt ein Baustein
daraus und steht danach hier. Beispiele dazu: [Architektur](../../docs/entwicklung/architektur.md#gemeinsame-bausteine).

- Oberflächentexte im Go-Code (Feldfehler, `UserError`, Toasts, Flash, Seitentitel, Labels, Rechte):
  `messages.Text("feature.schluessel")` bzw. `messages.TextWith("feature.schluessel", daten)` (ein Wert
  als `.`, Map oder Struct); die Texte stehen als `{{define "feature.schluessel"}}…{{end}}` in
  `web/templates/messages/<feature>.tmpl`, gemeinsame in `common.tmpl` (`common.changes_saved`,
  `common.event_not_found` …). Schlüssel immer als String-Literal – `TestMessageKeys` prüft, dass es
  jeden gibt und jede Meldung genutzt wird. Die Logik (welcher Fall) bleibt in Go, das Template wählt
  nur die Wörter. `internal/tournaments/competition` importiert keine Meldungen, sondern liefert
  Sentinel-Fehler. Datum und Uhrzeit vorher mit `web.FormatDateTime` & Co. formatieren.
- Fehler: `render.Fail(w, r, err)` – `*web.UserError{Status, Message}` erscheint als Meldung (Status 0 = 422),
  alles andere wird protokolliert und als 500 beantwortet. Für gemeinsame Meldungen gibt es fertige Werte:
  `web.ErrEventNotFound`, `web.ErrAccountNotFound` (404).
- Fehler der Stores: Jeder Bereich wickelt die gemeinsamen Werte ein (`ErrNotFound = fmt.Errorf("news post: %w", database.ErrNotFound)`, ebenso
  `database.ErrChanged` für „inzwischen geändert“). Der Handler übersetzt beide mit `web.TranslateStoreError(err, errPostNotFound)` in 404 und 409.
  Einen eigenen Wert ohne diese Hülle erkennt `TranslateStoreError` nicht, die Antwort wäre ein 500.
  Eigene Werte behalten nur die Anbindungen für die Antworten der anderen Seite: `discord.ErrNotFound` und
  `keycloak.ErrNotFound` sind deren 404 und dürfen keine „nicht gefunden“-Seite von Respawn werden. Eine fehlende Verknüpfung in der eigenen Datenbank ist `discord.ErrNotLinked`. Fehlt ein Nebenobjekt (ein Bild, eine Rolle), übersetzt der Service das vorher selbst, sonst meldet die Seite das Falsche.
- Adresse des veröffentlichten Quellcodes: `buildinfo.SourceURL`, nie als Text im Code. Den Link der Fußzeile, den Betreiber ändern können, liefert `site.Settings.SourceLink`.
- Datensatz zur Adresse laden: `web.LoadByPathID(render, w, r, "id", errPostNotFound, load)` – ungültige ID und „nicht gefunden“ ergeben den 404 des
  Bereichs, alles andere läuft über `render.Fail`.
- Ungültiges Formular: `render.InvalidForm(w, r, "admin_news_form", data, showPage)` – HTMX bekommt das Fragment mit 200, sonst die Seite mit 422. Braucht
  die Seite einen anderen Status (429 bei einer Grenze), setzt ihn `showPage` selbst (Vorlage `answerPostError` in `internal/support/handler.go`).
- **Alter Stand im Formular:** Jedes neue oder überarbeitete Formular, das Bestehendes ändert, trägt `{{template "form_version" .FormVersion}}`
  (`web.FormatFormVersion(updatedAt)`) und `autocomplete="off"`. Der Handler liest ihn mit `web.ReadFormVersion(r)`, der Store vergleicht
  `updated_at` im `WHERE` oder unter der Sperre (Turniervorlagen: `created_at` der neuesten Version) und gibt sonst `ErrChanged` zurück. Nach einem Feldfehler den abgeschickten Stand wieder zeigen, nicht
  den frischen. Fehlt er, gilt das Formular als veraltet. Bleibt es nach dem Speichern stehen (HTMX), zeigt es den neuen Stand, sonst ist das nächste
  Speichern veraltet. Was daneben auf derselben Seite geändert wird (Empfänger, Bilder), lässt `updated_at` stehen. Ausnahmen Support (Tickets, Kategorien) und
  Teamplanung (Fenster, Schichtarten, Schichten) und das Turnierformular: Sie haben kein `updated_at`, dort gewinnt der letzte Stand. Auch die Einstellungsseiten unter `/admin/settings/…` tragen keinen Stand: Wenige
  Leute ändern sie selten. Ausnahme ist „Zwei-Faktor-Anmeldung“: Ein alter Stand schaltete dort sonst unbemerkt eine Pflicht aus. Keinen Stand tragen auch „Mein Konto“ und die interne Notiz:
  Dort teilen sich mehrere Formulare einer Seite `updated_at`, jedes schreibt deshalb nur seine eigenen Spalten. Ohne `autocomplete="off"` setzt Firefox nach dem Neuladen den alten Text neben den frischen
  Stand (`TestFormsWithVersionAreNotRefilled`). Wurde so ein Formular abgesendet, lädt `app.js` die Seite nach „Zurück“ neu (`unlockSentForms`).
  Integrationstests holen den Stand mit `formVersion`, `saveLoaded` oder `restoreVersion` aus der Seite (`test/e2e/helpers_test.go`).
- **Eingriff in ein Turnierspiel:** Eintragen, Kampflos, Zurücksetzen und Bestätigen tragen statt `form_version` die gezeigte Paarung (`team1_id`, `team2_id`), beim Bestätigen auch die Punkte. Der Handler liest sie mit
  `readMatchIntervention`, der Store vergleicht sie unter der Sperre (`MatchIntervention`, `matchChange`). Auch „Ergebnis melden“ trägt die Paarung (`readExpectedTeams`), dort vergleicht
  `ReportScore` nur die Teams: Eine frühere Meldung darf ein Kapitän überschreiben. Eine Rückfrage nennt jedes betroffene Spiel einzeln
  (`reset_match_id`) statt nur „ja“ zu schicken: Bis zur Antwort kann eines dazugekommen sein. Integrationstests: `postMatchForm` und `postFollowUpPrompt` schicken, was die Seite
  zeigt, `postMatchWithoutPage` geht mit gültiger Paarung an ihr vorbei (kein Recht, geschlossen, abgebrochen).
- Zeichen, die PostgreSQL ablehnt (NUL, kaputtes UTF-8), meldet jedes `Validate()` am Feld statt als 500: `textcheck.IsLine` für Titel und Namen,
  `textcheck.IsStorable` für mehrzeilige Texte, Meldung `common.invalid_characters`. Nur wo es kein Feld für eine Meldung gibt (Suchtexte, Kennung des Browsers),
  bereinigt `textcheck.MakeStorable`.
- Nickname, Clan, Rollenname und den Namen des Quellcode-Links (sonst verschwände er aus der Fußzeile) prüft `textcheck.IsName` statt `IsLine`: Es lehnt auch Zeichen ab, die niemand sieht (Leerzeichen ohne
  Breite, Schreibrichtung), sonst gäbe es zwei gleich aussehende Namen. Emojis bleiben erlaubt. Namen von außen und gekürzte Namen bereinigt `textcheck.MakeName`.
- Doppeltes Absenden: `hx-disabled-elt="find button[type=submit]"` am Formular. Enthaltene Elemente mit eigenem `hx-…` erben das und brauchen
  `hx-disabled-elt="unset"` (Vorlage `markdown_editor`). Pflicht an jedem Formular mit `form_version`: Nur so findet `unlockSentForms` es nach „Zurück“, sonst
  kommt beim nächsten Speichern ein falsches „inzwischen geändert“. `TestFormsWithVersionAreNotRefilled` prüft es.
  Formulare ohne HTMX, deren zweites Absenden schadet (Anmeldung mit Code): `data-submit-once`. Der Knopf ist gesperrt, bis die Seite wieder gezeigt wird, höchstens zehn Sekunden.
- Rückfrage vor einer Aktion: `hx-confirm` am Element, der Browser fragt. Soll die Seite selbst fragen (Vollbild, oder eine Frage, die Leute oft nacheinander bekommen und deren Browser-Fenster sie abschalten könnten), ruft sie einmal
  `{{template "confirm_dialog"}}` auf, außerhalb von allem, was HTMX austauscht. Dann gilt der Dialog für alle Fragen der Seite, außer für Aktionen unter `/admin` und `/management`: Dort fragt
  überall außer an der Kasse weiter der Browser, weil `theme.css` den Dialog unlesbar machen könnte. Kein zweiter Dialog, kein eigenes JavaScript. Hat ein Formular mehrere Knöpfe mit eigenem Wert, stehen `hx-post` und `hx-confirm`
  am Knopf (Vorlage `seat_map`). Grund: htmx merkt sich den geklickten Knopf eines Formulars nur, solange er den Fokus hat, und der Dialog nimmt ihn weg. Sein Wert kann dann in der Anfrage fehlen.
- Einmal-Code eingeben: Fragmente `one_time_code_input` (nur das Feld, Zifferntastatur, für Codes aus Keycloak) und `account_code_field` (mit Beschriftung und Hinweis, neben dem aktuellen Passwort) in `partials/account.html`. Beide bekommen nur den Anfang der `id` (`""`, `"email-"`), der Hinweis zum Feld heißt `<Anfang>one-time-code-hint`. Das Feld für den eigenen Code bei der Anmeldung steht nur in `pages/login_code.html`, es nimmt auch Ersatzcodes mit Buchstaben.
  Jedes Code-Feld trägt `one-time-code` oder `second-factor` in der `id` und nirgends „recovery“ oder „backup“ (`TestCodeFieldsAreRecognisable`). Auch Beschriftung und Hinweis meiden die beiden Wörter, das prüft der Test nicht. Grund: `input.autocomplete` ist in Firefox für `one-time-code` leer. Bitwarden geht dort nur nach Namen und übersah das Feld `code`.
  Einen eingetippten Code bereinigt `totp.ReadTyped`, Tests rechnen Codes mit `totp.CodeAt`.
- Eigenen Einmal-Code prüfen, bei Angemeldeten: nur `secondfactor.Service.Check`, es zählt falsche Codes mit. Der Aufruf verbraucht nichts: Er liefert einen `auth.SecondFactorProof`, und erst die Transaktion dessen, was der Code erlaubt, verbraucht ihn
  (`consumeSecondFactorInTx`). Sonst wäre er weg, wenn die Änderung scheitert, oder zwei Anfragen kämen mit demselben durch.
- Ein neuer Weg zur Anmeldung: Sobald das Passwort stimmt, `credentials.requireOwnCode` (nach einem Ja von Keycloak `requireCodeUnlessProven`), **vor** jeder Folge und jeder anderen Antwort („gesperrt“, „nicht bestätigt“, 503). Beide gehen über `secondfactor.Service.CheckAtLogin`: Ohne eingerichteten Code ist der Nachweis leer. `secondfactor.ErrCodeMissing` und `ErrWrongCode` reicht der Weg unverändert weiter, sie führen zur Seite für den Code. **Das darf nur, wer das geltende Passwort geprüft hat:** Passt nach einem Nein von Keycloak nur die lokale Kopie, entscheidet `checkAfterRefusal`. Grund: Sonst zeigte die Seite, dass jemand ein altes Passwort kennt. Ein Beleg aus Keycloak entsteht nur über `proofFromKeycloak` oder, wenn die Anmeldearten schon geladen sind, `secondFactorOf`, nie direkt aus `Identity.HasProvenCode`. Grund: Mit `otp` an der falschen Zeile des Ablaufs hätten sechs beliebige Ziffern den eigenen Code ersetzt.
- Passwort prüfen, bevor jemand seinen Einmal-Code ändert: `credentials.VerifyForSetUp` beim Einrichten (bei verknüpften Konten nur ein Ja von Keycloak; das lokale Passwort zählt dort nur, wenn in Keycloak weder Passwort noch Code liegt), sonst `credentials.VerifyBeforeChange`.
- Zufälliger Code, den Leute abschreiben und eintippen: `readablecode.New`, `Normalize`, `HasForm` (`K7QF-M2XH-6RTB-4WNC`, 80 Bit, darum genügt SHA-256 zum Speichern); lange Schlüssel in Vierergruppen mit `readablecode.Group`.
- Ein Wert, der verschlüsselt durch ein Formular reist, statt auf dem Server zu warten: `secrets.NewFormSeal(box, zweck, frist)` mit `Seal` und `Open` (Vorlagen `internal/account/login_step.go`, `internal/secondfactor/setup.go`). Je Zweck ein eigener Schlüssel aus `secrets.DeriveKey`, ohne `APP_SECRET_KEY` liefert
  `secrets.KeyOrRandom` einen bis zum Neustart. Abgelaufen, verändert und fremd sind derselbe Fehler. Wem der Wert gehört, prüft der Aufrufer selbst. Die Antwort setzt `Cache-Control: no-store`, wenn Gäste sie bekommen.
- Ein Geheimnis, das eine Seite einmal zeigt: als Feld mit einer Funktion ins Template (`secondfactor.Setup.Key`), aufgerufen mit `{{call …}}`. So steht es weder in `{{dump .}}` noch in einer Log-Zeile.
- Anfragen: `web.PathID(r, "id")`, `web.PageNumber(r)`, `web.Offset`, `web.NewPagination` (in die
  Daten einbetten: `web.Pagination` liefert `.Page`, `.Pages`, `.PreviousURL`, `.NextURL`).
  Blättern unter der Liste: Fragment `pagination` (`partials/pagination.html`), als Links
  `{{template "pagination" .Pagination}}`, per HTMX in ein Ergebnis-Element
  `{{template "pagination" (paginationInto .Pagination "#news-results")}}`. Eine Liste in einer anderen Seite (Bildauswahl,
  Versionen) nutzt `pagination_in_place`: Es ersetzt das Element `.ResultsID` und lässt die Adresse stehen.
  Adressen der Listenseiten mit Suche und Filtern: `web.ListURL(path, url.Values{"q": {query}, …}, page)`
  (leere Werte fallen weg, `page` erst ab Seite 2, ohne Parameter kein `?`); nur die Parameter liefert
  `web.ListQuery`.
- Routen registrieren: `Register` nimmt `mux web.Router`, nie `*http.ServeMux` – so merkt sich `internal/server` jedes Muster für
  die Routen-Matrix (`test/e2e/route_matrix_test.go`).
- „Nur Administratoren“: `guard.RequireAdministrator(fn, perms...)` statt einer eigenen Prüfung auf `IsSuperuser()`; antwortet mit
  403 und `common.administrators_only`. Die Seite bekommt ein Feld `CanChangeSettings`, zeigt darüber das Fragment
  `administrators_only_notice` (Argument ist der Satzanfang, z. B. „Die Einstellungen“) und sperrt das Formular mit
  `<fieldset disabled>` ohne Speichern-Knopf (Vorlage `internal/mail/admin.go`, `partials/mail_admin.html`).
- Wer gehandelt hat, in einer Log-Zeile: `append(currentUser.LogAttributes(), …)...` (`by`, bei einer Übernahme zusätzlich
  `impersonator`; nur IDs). Die übrigen Werte aus der eigenen Anfrage nehmen, nicht aus `service.Current()` – dort steht womöglich
  schon, was jemand anderes gleichzeitig gespeichert hat.
- Suche: `database.SearchPattern(query)` für `ILIKE` (Sonderzeichen maskiert, ungültige Zeichen entfernt, leer = keine Suche). Geht ein Suchtext daneben
  noch roh an SQL (ein Tag, eine Kartennummer), vorher durch `textcheck.MakeStorable`. Jede neue Suche kommt in die Liste in
  `test/e2e/search_characters_test.go`.
- Eine Benachrichtigung einreihen: `queueInTransaction` (`internal/notifications/service.go`), darin den Gegenstand sperren (`store_subjects.go`) und genau einmal
  `queueMessagesInTx` aufrufen (`store_queue.go`). Es lässt gelöschte Empfänger weg. Nie selbst in `notification_messages` schreiben, nur Rundmails tun das in einer Anweisung.
- Lange Werte im Log kürzt `limitLogValue` (`cmd/server/logger.go`) für alle Zeilen, die Aufrufer brauchen nichts. Ein neuer Schlüssel, dessen Wert ein Besucher mit jeder Anfrage frei wählt, kommt dort zu `path`, `method` und `client`.
- Lesefunktion, die mit dem Pool und in einer Transaktion läuft: Parameter `db database.Querier`, kein eigenes Interface.
- Seitenweise Listen mit Gesamtzahl: `count(*) OVER () AS total` in der Abfrage, gelesen mit
  `database.CollectRowsWithTotal[T](rows)`.
- Bildauswahl aus der Mediathek: `library.LoadPickerPage(ctx, media.ReadPickerRequest(r), perPage, pickerURL, resultsID)`
  (einbetten) und `library.GetSelected(ctx, media.ReadSelectedID(r))` (Feld `media_id`); für ein einzelnes Bild
  `media.SinglePicker` mit dem Fragment `media_single_picker`, Blättern über `pagination_in_place`; ein einzelnes Bild hochladen
  mit `media.UploadFirst(library, w, r, userID)`
- Verwendete Bilder: Quelle mit `media.DefineUsageSource(name, Rechte…)` anmelden, melden mit `media.SyncUsagesInTx`, ein Bild ohne
  Fremdschlüssel vorher mit `media.LockInTx(ctx, tx, mediaID)` festhalten
- Höchstgröße eines Bildes: `web.MaxUploadMegabytes` / `web.MaxUploadBytes` (einzige Stelle), im Template
  `{{maxUploadMegabytes}}` bzw. `{{maxUploadBytes}}` – nie „50 MB“ fest in Texte schreiben.
- Statische Dateien (`web/static/`) im Template nur über `{{staticURL "js/app.js"}}` einbinden (liefert
  `/static/js/app.js?v=<Hash>`, vom Browser ein Jahr behalten; ein fester Pfad `/static/…` fragt der Browser bei
  jeder Seite neu nach). `css/main.css` wird beim Laden gebündelt: nur `@import url("…") layer(…);`, und die
  importierten Dateien enthalten kein `url(…)` (`web/static.go`, Wiki: Design). Eine Datei, die unter einem eigenen
  Pfad ausgeliefert werden muss (der Service Worker unter `/sw.js`, damit sein Scope `/` gilt), mountet
  `web.StaticFileHandler("js/…")`; Go-Code, der eine statische Datei selbst braucht, liest sie mit `web.StaticFileContent`.
- Markdown-Editor: `web.NewMarkdownEditor(…)`, Vorschau-Route `web.MarkdownPreview(feldname)` (liest das Feld des Editors, z. B. `"body"`).
  Jedes `Validate()` eines Markdown-Felds ruft nach der Längenprüfung `markdown.CheckLimits(text)` auf und meldet
  `common.text_too_complex` am Feld (Vorlage `internal/news/news.go`); im e2e-Test `s.checkTooComplexText`.
- Versionen: `revisions.Config` + `Mount`, Fehler beim Wiederherstellen mit `revisions.FirstFieldError`. Speichern in der Transaktion des
  Datensatzes mit `revisions.RecordInTx`, löschen mit `revisions.DeleteAllInTx` (vor dem Datensatz).
- Zwischenspeicher für das Layout: `layoutcache.New(name, load)` mit `Get`, `Reload` und nach dem Speichern `ReloadAfter` (Vorlage `internal/articles`). `Reload` läuft nacheinander
  und auch nach dem Ende der Anfrage zu Ende, damit nichts Zurückgezogenes stehen bleibt.
- Andere Bereiche nach dem Speichern informieren: `internal/hooks` – `hooks.New[T](name, log)` als Feld des Service, `Fire` nach dem Commit,
  `Add` in `internal/app/services.go`. Die Empfänger laufen nacheinander, überleben das Ende der Anfrage (höchstens fünf Minuten), und ihr
  Fehler steht nur im Log. Ist ein Ausfall der anderen Seite normal, protokolliert der Empfänger selbst als Warnung und gibt `nil` zurück.
- Was nach dem Speichern noch folgt, darf nicht am Ende der Anfrage hängen: `detach.FromRequest(ctx, timeout)` (`internal/detach`) behält die Werte der Anfrage, endet aber erst nach der eigenen
  Frist. Auch für Speichern und Übernehmen in den Speicher zusammen, nie für die Anfragen nach außen davor, außer beim Prüfen eines Passworts (nächster Punkt) oder wenn die Anfrage selbst die Änderung ist (ein neues Passwort, ein neuer oder wieder eingeschalteter Nutzer in Keycloak, etwa `setPasswordInKeycloak` und `createInKeycloakThenLocally` in `internal/credentials`, `createAndLink` in `internal/keycloaksync`). Die Frist ist länger als alles, worauf der Schritt warten kann: 30 Sekunden, wenn eine Zeile an einem
  PayPal-Aufruf hängt. Grund: Brach der Browser nach dem Speichern ab, blieben Turniereinträge von Leuten stehen, die nicht mehr teilnehmen durften.
  **Auch was nach einem Fehler zurückgenommen oder freigegeben wird, bekommt so eine eigene Frist.** Grund: In #291 wäre ein Link nach einer abgelaufenen Frist verbraucht geblieben.
- Was gegen Raten zählt, läuft auch nach einem Abbruch zu Ende: Beim Login und unter „Mein Konto“ die Frage an Keycloak (`keycloakQuestionTimeout`) und das Laden des Hashs (`VerifyLocalPassword`). Nur das Warten auf einen Platz fürs Hashen endet mit dem Besucher.
  Grund: Sonst rät jemand ohne Grenze, indem er rechtzeitig auflegt (#301).
- Eine Anmeldung ablehnen, ohne ein Passwort gehasht zu haben: `errRefusedUnhashed` zurückgeben, nie `ErrInvalidCredentials`. `Authenticate` rechnet dann über `refuseLogin` den Dummy-Hash, damit jede Ablehnung wegen Adresse oder Passwort genau einen Platz braucht. Ein fehlender oder falscher eigener Code nach dem geltenden Passwort gehört nicht dazu. Wann die Antwort
  kommt, bestimmt allein `loginGuard` (`waitForAnswerStep`). Ein neuer Weg bekommt einen Fall in `test/e2e/keycloak_login_alike_test.go`.
- Einstellungen, die ein Service im Speicher hält: Speichern und Übernehmen laufen zusammen unter `detach.FromRequest`, Fragen nach außen davor (Vorlage `saveStep` in
  `internal/discord/service_setup.go`). Grund: Brach der Browser dazwischen ab, stand in der Datenbank das Neue, und bis zum Neustart galt das Alte.
- Wann eine News öffentlich ist: in SQL `news.PublishedCondition("news")`, in Go `news.StatusOf(publishedAt)` – nie `published_at <= now()` von Hand.
- Wer eine News vor der Veröffentlichung sieht, auch nur ihren Titel: `news.CanSeeUnpublished(viewer)`.
- Rechte eines Kontos, das nicht selbst anfragt: `accounts.HasActiveUserPermissions(ctx, userID, …)`, in einer Transaktion nach dem Sperren
  `auth.HasActivePermissionsInTx(ctx, tx, userID, …)`, für eine Auswahl oder eine ganze Liste `ListActiveUsersWithPermissions`. Alle drei nutzen dieselbe
  Bedingung. Wer Tickets bearbeiten darf, sagt `support.Service.CanHandleTickets`. Was erst später im Namen eines Kontos geschieht (geplante Mail,
  Nachricht an Zuständige), prüft das Recht dann noch einmal.
- Persönliche Angaben eines Kontos: `auth.ReadProfileForm(r)` + `Profile.Validate()`, im Template
  das Fragment `profile_fields` (erwartet `.Values` und `.Errors`). Öffentlich nur den Nickname zeigen.
- Datum und Uhrzeit in Formularen (`<input type="datetime-local">`): `web.ParseDateTimeLocal` /
  `web.FormatDateTimeLocal` mit der Zeitzone aus der Konfiguration; Zeiträume im Template mit `formatPeriod`.
- Datum mit Uhrzeit für Meldungen: `web.FormatDateTime(moment, location)` („13.11.2026, 18:00 Uhr“).
- Was von einer Zahlung in PayPal zurückging und wem es noch nicht zugeordnet ist: `newRefundPicture` (`internal/payments/refund_amounts.go`) mit der Antwort von `lookUpRefunds`
  (nur ansehen) oder `lookUpRefundsToChange` (vor einer Änderung, merkt sich den letzten Fehler). Wer PayPal fragt, wartet erst mit `enterGate` und nimmt den Transaktionsplatz
  (`takeTransactionSlot`) danach. Einen Anteil erstatten: `resetRegistration` setzt die Anmeldung zurück und gibt den Platz frei, `finishRefund` entscheidet, ob die ganze Zahlung erstattet ist.
- Filter der Zahlungsliste in einer anderen Adresse mitnehmen: `payments.ReadListFilter(r)` mit `AddTo` und `ListURL`.
- Geldbeträge in Cent: `web.ParseEuroCents` (Formular, `25` / `12,50`), `web.FormatEuroCents` bzw. im
  Template `formatEuro` („25,00 €“).
- Uhrzeit zum Vergleichen zweier Uhren: im Template `formatTimeWithSeconds` („18:00:24 Uhr“).
- Kurze Zeitangaben: `web.FormatWeekdayTime(moment, location)` („Fr 13.11., 18:00“),
  `web.FormatWeekdayDate(day)` („Fr 13.11.“), `web.FormatDurationHours(minutes)` („1,5 Std.“).
- Datenbankfehler: `database.IsUniqueViolation(err, constraintName)` (leer = beliebiger Index),
  `database.IsForeignKeyViolation(err)` (23503 und 23001), `database.ViolatedConstraintName(err)`.
- Löschen mit großer Kaskade: `database.RetryOnLockConflict(ctx, transact)` wiederholt die ganze Transaktion (höchstens drei Versuche), wenn sie an einer Sperre
  gescheitert ist. Nur um Transaktionen ohne Wirkung nach außen (keine Anfrage, keine Mail, keine Datei); die feste Sperrfolge ersetzt es nicht
  (`database.md`). Darin sperrt `database.WithoutWaiting(ctx, tx, lock)` außer der Reihe, ohne je zu warten.
- Vorsperren beim Löschen: `LockForEventDeletionInTx` (`payments`, `teamplan`, `tournaments`, `support`) und `LockForUserDeletionInTx`
  (`tournaments`, `support`, `news`, `articles`, `revisions`; `payments` und `circulars` mit `DetachForUserDeletionInTx`, `events` mit `LockAttendeesForUserDeletionInTx`), je Bereich im eigenen Store.
- Anmelde-Status bei Events: Paket `attendance` (`StatusRegistered/Paid/Orga`, `IsKnownStatus`,
  `StatusLabel`) – keine Kopien der Werte in anderen Paketen. Was ein Status erlaubt (Platz wählen oder haben, in Turnieren spielen, einen der „Max. Teilnehmer“ belegen), hängt davon ab, ob das Event Eintritt kostet, und steht nur in
  `attendance.Rules`: `event.Rules()` in `events` und `seats`, `EventInfo.Rules` in `tournaments`. In SQL `attendance.TakesPlaceCondition` und `HoldsSeatCondition`. Nie selbst auf `StatusPaid` prüfen. Ob ein Event frei ist, sagt `attendance.IsFree`.
  Ändert sich der Status und hängt daran ein Platz, hält die Transaktion das Event (`FOR KEY SHARE`) vor der Anmeldung, sonst liest sie den Eintritt von vor dem Umstellen.
- Admin-Seiten: `h.render.AdminPage(w, r, status, pageName, title, areaMenuItem, data)`, Seiten der Verwaltung
  ebenso mit `h.render.ManagementPage(…)`.
- Services, die ein Formular selbst prüfen: Feldfehler als `web.FieldErrors` (Map Feld → Meldung) zurückgeben,
  im Handler `errors.As(err, &fieldErrors)`. Text von außen auf eine Spaltenlänge kürzen: `web.TruncateRunes`
  (in `auth`, das `web` nicht importieren darf: `textcheck.Truncate`).
- Adresse des Besuchers: `clientip.From(r)`, wo nur der Kontext da ist `clientip.FromContext(ctx)`. Schlüssel daraus: `ratelimit.ClientNetworkKey` (IPv6 je `/64`) für alles, was jemanden abweist, `ratelimit.ClientSiteKey` (je `/48`) **nie** dafür,
  nur für die Reihenfolge: Nachbarn beim selben Anbieter können sich ein `/48` teilen. Die eingetippte E-Mail-Adresse als Schlüssel: `auth.LoginEmailKey`.
- Grenzen je Netz (im Speicher): `ratelimit.Window` mit `ratelimit.ClientNetworkKey(clientip.From(r))`; wer etwas
  zählt, das erst nach einer langsamen Arbeit (eine Mail) fertig ist, reserviert mit `Allow` vorher und gibt mit
  `Release` zurück, wenn nichts entstand – nie erst prüfen und nachher zählen, sonst läuft ein paralleler Schwung
  vorbei. Grenzen je Konto (Datenbank): in der Transaktion der Nutzerzeile nach `FOR UPDATE`, Zeitfenster mit `now()`
  in SQL (Vorlage `support.checkTicketCreationRate`); die Orga bleibt unbegrenzt.
- Wo jemand ein Passwort prüft: `ratelimit.AttemptLimiter`, `Attempt(keys, check)` mit der Prüfung als Funktion. Er zählt laufende Versuche mit, ein Schwung
  gleichzeitiger kommt also nicht an der Grenze vorbei. In `check` nur die Prüfung, weder Formular lesen noch Antwort schreiben. Ablehnungen: erst
  `ErrTooManyRunning` abfragen (gerade zu viele zugleich, keine Sperre), dann `ErrTooManyBusy`, dann `ErrTooManyAttempts`, denn die ersten beiden sind auch ein `ErrTooManyAttempts`. Zähler je Konto: `ratelimit.UserKey` und `DescribeUser`.
  Den Login zählt nur `loginGuard.attempt`: Bekannte Geräte haben eigene Versuche, danach gelten die normalen Grenzen. Dieser Zähler weist allein niemanden ab und steht deshalb nicht in `Limiters()`.
  **Endet eine Prüfung ohne Ergebnis und kann Keycloak vorher gefragt worden sein** (`credentials.ErrBusy`; beim Login für jede Adresse gleich, sonst verrät die Sperre, wer zum Team gehört), zählt sie über `busyOutcome` und `LimitBusy` in einer eigenen Grenze. Grund: Das falsche Passwort las 503, das richtige kam herein, und wer den Server beschäftigt hielt, riet ohne Grenze (#306).
- Neuer Weg, auf dem eine Sitzung nach einer Anmeldung entsteht: danach `rememberDevice` (`internal/account/known_devices.go`) aufrufen, sonst bleibt das Gerät für den nächsten Login fremd. Nie bei einer Übernahme.
- Neuer Zähler im Speicher, der jemanden abweist: in `Limiters()` seines Pakets aufnehmen (`ratelimit.LimiterName`, `Describe`), die Art in
  `internal/security` (`kindOfLimiter`, CHECK von `security_incidents` per Migration) und die Wörter in
  `partials/security_admin.html` ergänzen – sonst sieht niemand die Sperre und kann sie nicht aufheben. Gilt ein Zähler nur
  zeitweise (Ausfall von Keycloak), sagt das `Limiter.IsInForce`. Zwei Zähler dürfen denselben Namen tragen, jeder wird einzeln aufgehoben.
- Passwort hashen oder prüfen kostet einen von wenigen Plätzen (einer je Prozessor): `auth.HashPassword(ctx, …)` **vor** jeder Anfrage an Keycloak und nie in
  einer Transaktion; der Store bekommt den fertigen `auth.PasswordHash`. Ist 15 Sekunden keiner frei, kommt `credentials.ErrBusy` (503). Grund: Sonst wäre das
  Passwort in Keycloak schon geändert und die Anfrage trotzdem gescheitert.
  Die Plätze gehen reihum an Anschlüsse, Netze und Konten. **Ein neuer Weg ohne Anmeldung nennt vorher mit `auth.WithPasswordCheckAccount(ctx, email, isKnownDevice)` die Adresse**, noch bevor er nachsieht, ob es das Konto gibt, und bekommt einen Fall
  in `test/e2e/password_lines_test.go`. Grund: Sonst teilen sich alle aus einem Netz eine Reihe, und einer hält die ganze Halle auf. Angemeldete brauchen nichts.
- Was ein geprüftes Passwort erlaubt, schreibt der Store nur mit dem `auth.PasswordProof` der Prüfung (`passwordUnchanged` im `WHERE`); wer kein aktuelles Passwort braucht, übergibt
  ausdrücklich `auth.WaivedPasswordProof()`. Schreibt ein anderer Bereich, was das Passwort erlaubt hat, sperrt er das Konto mit `auth.LockProvenInTx(ctx, tx, userID, proof)`: Es prüft den Nachweis in derselben Anweisung und liefert die aktuelle Adresse
  (Vorlage `reserveChange` in `internal/emailconfirm`). `auth.ErrPasswordChanged` ist ein `ErrInvalidCredentials`. Grund: Zwischen Prüfen und Schreiben konnte jemand das Passwort ändern, das alte galt trotzdem.
- Ein neues Passwort in Keycloak setzen: `replaceKeycloakPassword` (`internal/credentials/unlinked_password.go`), nie `SetPassword` direkt. Es übersetzt die Ablehnung durch die
  Passwortregeln und meldet das Passwort auch dann als geändert, wenn nur die Antwort fehlt. Ausnahme ist `handPasswordOver`: Dort zieht ein schon gültiges nur um.
- Zwei E-Mail-Adressen vergleichen, nie mit `strings.EqualFold` oder `lower()` allein. Es gibt zwei Fragen:
  - **Ist es dasselbe Postfach?** `auth.IsSameEmail` (gilt eine Bestätigung, ein Link, ein Beweis noch?), für ein Keycloak-Konto `HasExactEmail` (`keycloak.AdminUser`, `keycloak.Identity`). In SQL `lower()` **und**
    `upper()` gleich (Vorlage `emailConfirmedAfterChange`).
  - **Speichert Keycloak diese Adresse schon so?** `keycloak.IsStoredAs` (gibt es etwas zu übertragen oder zu übernehmen?).

  Grund: Das Kelvin-Zeichen und `k` sind zwei Postfächer, Keycloak speichert beide als `k`. Mit der ersten Frage allein schriebe jeder Abgleich das Konto neu, mit der zweiten allein bliebe eine Adresse bestätigt, die niemand bewiesen hat.
  Eine Suche (Login, „Passwort vergessen?“, eindeutiger Index) darf großzügiger sein, solange danach die erste Frage kommt, bevor etwas gilt.
  `lower()` allein genügt auch dort, wo ein `WHERE` nur abfängt, dass sich die Adresse seit der Prüfung geändert hat (`LinkKeycloakSubject`, `LinkTeamMember`, `ResetPassword`, `MarkEmailConfirmed`).
- Ein neues Keycloak-Konto anlegen: `keycloak.NewUser` mit `IsEmailVerified: user.IsEmailConfirmed()`. Wer das Konto danach verknüpft, gibt eine Bestätigung weiter, die währenddessen kam (Vorlage `passOnConfirmation` in `internal/keycloaksync/membership.go`).
  Grund: Bis #245 galt jede Adresse dort als bestätigt, auch eine fremde.
- Ein Keycloak-Konto ein- oder ausschalten: `keycloak.Client.SetEnabled`. Ein verknüpftes sperrt nur `lockAccount` (`internal/keycloaksync/accounts.go`): Hat Keycloak einen Namen gespeichert, den es
  nicht mehr annimmt, lehnt es auch die Sperre allein ab. Eins, das niemandem mehr gehört, nur `keycloaksync.DisableUnlinked` (nach einer gescheiterten Verknüpfung oder einem gescheiterten Einschalten
  über `abandonLink`): Es lässt Konten in Ruhe, mit denen inzwischen jemand anderes verknüpft ist, und hat eigene Zeit.
- Wer außerhalb von `syncgate` ein verknüpftes Keycloak-Konto schreibt, ruft danach `keycloaksync.DisableIfReleased` auf, auch nach einem Fehler. Grund: Jede Änderung schreibt das ganze Konto zurück. In #243 schaltete
  das Bestätigen einer Adresse ein Konto wieder ein, das eben das Team verlassen hatte.
- Was nur gilt, solange ein Konto dieselbe Verknüpfung hat, bekommt im Store das geladene Konto und vergleicht sie in derselben Anweisung (`ClearLocalPassword`, `FollowKeycloakPassword`, `UpdateEmail`).
  Meldet eine Änderung von Passwort oder Adresse `auth.ErrLinkChanged`, entscheidet `withCurrentLink` mit dem neuen Stand genau einmal neu. Beim Entfernen einer Kopie heißt derselbe Fehler nur: Sie bleibt (`dropLocalCopy`).
- Viele Konten nacheinander in Keycloak ändern: Nach jedem Fehler entscheidet `keycloak.OutageCheck`, ob nur dieses Konto oder ganz Keycloak betroffen ist. Dazu `ctx.Err()` prüfen: Ein Abbruch ist
  kein Ausfall (Vorlagen `skipFailedEntry` in `internal/keycloaksync`, `skipFailedAccount` in `internal/credentials`).
- Was eine 400 von Keycloak bedeutet, sagt nur `internal/keycloak/refusals.go`: `PasswordPolicyError`, `NameRefusedError`, `ErrAccountRefused`, sonst Ausfall. `NameRefusedError` und `ErrAccountRefused`
  sind auch ein `ErrUnavailable`, ein Aufrufer fragt sie also vorher ab. `PasswordPolicyError` ist keiner und braucht einen eigenen Zweig.
- Was in einer Transaktion auf Rollen verweist, sperrt sie vorher mit `auth.LockRolesInTx(ctx, tx, roleIDs)`; zurück kommen nur die, die es noch gibt.
  Ebenso `auth.LockUsersInTx(ctx, tx, userIDs)` für Konten, auf die gleich mehrere neue Zeilen verweisen (Empfänger einer Rundmail, einer Nachricht).
- Was beim Wechsel von Passwort oder eigener Adresse geschehen soll, hängt an den Hooks `credentials.Service.PasswordChanged` und `EmailChanged`. Beide feuern auch, wenn
  nur die Antwort von Keycloak fehlt (`EmailChanged` nicht nach `ReplaceWithConfirmedEmail`, dort erst nach dem Speichern), `EmailChanged` außerdem, wenn ein Login oder ein Passwort-Link eine in Keycloak geänderte Adresse übernimmt; Empfänger müssen ein Ereignis zu viel vertragen.
- Löschen eines Kontos: immer `userdeletion.Service.Delete`, nie `auth.Store.DeleteUser` allein (sonst bleiben das
  Keycloak-Konto und die Discord-Rollen stehen).
- Geheimnisse in Einstellungen (Passwort, Secret, Token; SQL bleibt im Store): `box.EncryptOptional` /
  `box.DecryptOptional` (leere Spalte = nicht gesetzt), die Regel „behalten / ersetzen / entfernen“ mit
  `box.DecideReplacement(stored, entered, keepsStored)` (Paket `secrets`). Nicht lesbares Geheimnis: Service
  merkt sich `IsSecretUnreadable`, die Seite zeigt Administratoren das Fragment `secret_unreadable_alert`, allen anderen
  `secret_unreadable_notice`.
- Eine Mail sofort senden (an der Warteschlange der Benachrichtigungen vorbei): `mail.Service.SendTemplate(ctx, an, vorlage, daten)` – Vorlage
  füllen, höchstens 15 Sekunden warten, Ergebnis für Admin → E-Mail festhalten. Wartet niemand darauf, mit eigener Frist: `SendTemplateWithin`.
  Eine kaputte Vorlage ist `mail.ErrTemplate`. Bricht der Aufrufer ab, gilt das nicht als Fehler des Mailservers.
- Hinweis-Mail an ein Konto, weil sich etwas geändert hat, das auch jemand anderes gewesen sein kann: `mail.NewNotices(…)` mit den Grenzen je Konto und je Adresse in 24 Stunden, dann `SendInBackground(ctx, userID, email, vorlage, daten)`. Es sendet im
  Hintergrund und schreibt das Ergebnis ins Log. Ob überhaupt gesendet wird, entscheidet der Aufrufer (`IsEnabled`). Nennt die Mail einen nächsten Schritt, muss er auch ohne Anmeldung gehen.
- Letzter Fehler einer Verbindung (Admin → E-Mail, PayPal, Web-Push): Paket `lasterror` (`LastError`, `FromColumns`,
  `OccurredAtColumn`, `Tracker.Record` schreibt nur bei Änderung und lässt Zeichen weg, die PostgreSQL ablehnt), Anzeige mit dem Fragment
  `connection_last_error` in `.connection-status`.
