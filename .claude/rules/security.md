---
paths:
  - "internal/**"
  - "cmd/**"
  - "web/**"
  - "deploy/**"
  - "test/e2e/**"
---

# Sicherheit

Was geschützt ist und wo, beschreibt [docs/entwicklung/sicherheit.md](../../docs/entwicklung/sicherheit.md); hier stehen die
Regeln für jede Änderung.

Grundsatz: Jede Eingabe – Formularfeld, URL, Pfadteil, Header, Cookie, Upload, Markdown – ist feindlich,
bis der Server sie geprüft hat. Browser-Attribute (`maxlength`, `min`, `required`, `disabled`) sind
Komfort, kein Schutz. Ein Orga-Mitglied darf über keine Lücke zum Administrator werden.

- **Jede Route ist geschützt:** Admin-Routen `guard.RequireAdmin(fn, perms...)`, Verwaltung
  `guard.RequireManagement`, Aktionen angemeldeter
  Nutzer `guard.Require`/`RequireAny`, öffentlich nur Lesen veröffentlichter Inhalte. Das Recht schützt
  die Route, **das Objekt prüft der Store**: gehört der Datensatz dem Nutzer (`captain_user_id = $n`,
  `IsTeamMember`, `CanManage`), ist er veröffentlicht (`WHERE is_published` in SQL)? Nie nur im Template
  ausblenden – `{{if .User.Can "feature.aktion"}}` (nil-sicher) steuert die Anzeige, nicht den Zugriff.
- **Einstellungen mit Folgen für alle nur für Administratoren:** Wer Mailserver, öffentliche Adresse, Zahlungsempfänger oder
  eine Anbindung umstellen kann, liest Passwort-Links mit, lenkt Geld um oder gibt Zugänge aus – ein Fachrecht genügt dafür
  nicht. Solche Routen nehmen `guard.RequireAdministrator(fn, perms...)`; Seite und Verbindungstest bleiben beim Fachrecht.
  Jede Änderung hinterlässt eine Log-Zeile mit `currentUser.LogAttributes()`, nie mit einem Geheimnis.
- **Templates bekommen nur, was der Betrachter sehen darf.** Ein `{{if}}` im Template blendet nur
  Bedienelemente aus, nie Daten: Was die Seite nicht zeigen darf (fremdes Team-Passwort, Geburtsdatum,
  wo nur das Alter erscheint, interne Felder), filtert der Handler vorher heraus oder lässt es im
  View-Struct weg. Nie ganze `auth.User`/`auth.CurrentUser` an Seiten ohne `users.view` geben, sondern
  schmale Typen (Nickname, ID). `.User` im Layout ist `web.Viewer` (ID, Nickname, E-Mail, `Can`,
  `IsImpersonating`), nicht das Konto. `{{dump .}}` zeigt im Dev-System, was ein Template erreicht;
  der e2e-Bereich „Template-Daten“ (`test/e2e/template_leak_test.go`) crawlt alle Seiten mit diesem
  Dump und sucht markierte Geheimnisse.
- **Admin-Templates bleiben in den gesperrten Dateien.** Was nur Orga oder Admins bedienen, steht in
  `pages/admin_*`, `pages/management_*`, `partials/admin.html`, `partials/management.html` oder einer
  `partials/*_admin.html` – nur dort ist es für Theme-Ordner gesperrt (`web/template_sets.go`). Ein
  öffentlicher Block (auch einer, den die Admin-Seiten mitbenutzen) enthält keine Orga-Formulare; die
  kommen in einen eigenen Block einer `*_admin.html` (Vorlage `admin_tournament_match_actions`).
- **Keine Rechteausweitung:** Nicht-Admins vergeben nur Rechte und Rollen, die sie selbst haben
  (`CanAssign`, `CanManage`, `mergeRoles`); die Admin-Rolle ist für Nicht-Admins schreibgeschützt; der
  letzte aktive Administrator wird nie entfernt; der erste Administrator (`is_first_admin`, aus der
  Ersteinrichtung) wird nie gelöscht, gesperrt oder herabgestuft und bleibt immer in der lokalen
  Datenbank. Beim Bearbeiten vom **gespeicherten Stand** ausgehen und
  nur erlaubte Felder aus dem Formular übernehmen (Vorlage `applyUserForm` in `internal/admin/rules.go`); `RoleIDs`, `IsActive`,
  `IsSuperuser`, `LANCardID` nie aus öffentlichen Formularen lesen. Änderungen an Rollen, Status
  (gesperrt/aktiv) oder Namen verknüpfter Konten müssen über `keycloaksync` nach Keycloak und über
  `discordsync` nach Discord gelangen (Hook nach dem lokalen Speichern oder voller Lauf), sonst behält ein
  gesperrtes Konto den Zugang zu anderen Apps bzw. seine Discord-Rollen. Bei Nutzer-Übernahme ist
  `CurrentUser` der Übernommene – alles, was Zugangsdaten ändert, prüft `IsImpersonating()` und lehnt
  mit 403 ab.
- **GET ändert nichts.** Zustandsänderungen nur per POST/DELETE – nur dann greift der CSRF-Schutz
  (`http.CrossOriginProtection`, keine Tokens nötig). Ausnahmen (`AddInsecureBypassPattern`) nur für
  `/csp-report`. Erste Ausnahme, die etwas speichert: der OAuth2-Rückweg `/account/discord/callback`
  (OAuth2 schreibt GET vor; den CSRF-Schutz übernimmt ein einmaliger, ans Konto gebundener `state` im Cookie).
  `GET /account/confirm-email?token=…` und `GET /account/reset-password?token=…` zeigen nur eine Seite mit
  Knopf bzw. Formular, erst `POST` bestätigt (und ersetzt dabei eine vorgemerkte Adresse) bzw. setzt das Passwort.
  Zweite Ausnahme: der PayPal-Rückweg `GET /events/{id}/payment/return?token=…` bucht ab, ohne Login (PayPal
  kehrt auf dem Handy oft in einem anderen Browser zurück); erlaubt, weil die Person bei PayPal schon bestätigt
  hat, die Order an Konto und Event gebunden ist und der Abschluss idempotent ist.
  Harmlose dritte Ausnahme: `GET /support/{id}` und `GET /management/support/{id}` merken sich, bis wohin man das Ticket gelesen hat.
- **Ausnahme Token in der URL:** Bestätigungslinks in Mails tragen ihren Token im Query-String (wie der
  OAuth2-Rückweg den `state`). Erlaubt, weil der Token aus `crypto/rand` kommt, nur als SHA-256-Hash
  gespeichert, einmalig, 48 h (Passwort-Links 1 h) gültig und an Konto und Adresse gebunden
  ist und das Request-Log den Query-String weglässt; „erneut senden“ und „Passwort vergessen“ antworten für
  unbekannte Adressen genauso wie für bekannte. Links in Mails nur aus der öffentlichen Adresse (Admin → Darstellung), nie aus dem Host-Header.
- **SQL nur mit Parametern** (`$1`), nie `fmt.Sprintf` oder Konkatenation mit Eingaben – auch nicht für
  `ORDER BY` oder Spaltennamen (dafür `switch` über feste Werte). Suche über `database.SearchPattern`,
  Listen mit `LIMIT`, Seiten über `web.PageNumber`.
- **HTML nur aus html/template.** `template.HTML/JS/URL/HTMLAttr` nur für Markup, das der Server selbst
  erzeugt (goldmark-Ausgabe, `email`-Helfer), nie für Eingaben; kein `safeHTML`-Helfer. Markdown nur über
  `internal/markdown` (goldmark ohne `WithUnsafe`). Im JavaScript `textContent`/`createElement`;
  `innerHTML` & Co. nur mit HTML, das vom Server kommt. Links aus Eingaben zusätzlich auf `http(s)://`
  prüfen.
- **Kein Inline-JavaScript** in Templates: kein `<script>` mit Code, kein `onclick=`, kein `hx-on`, kein
  `hx-vals='js:…'`. Verhalten gehört in `web/static/js/`, Daten in `data-*`-Attribute oder
  `<script type="application/json">`. Die Content-Security-Policy (`internal/server`) blockiert alles
  andere und meldet Verstöße unter `/csp-report` ins Log und als Vorfall unter Admin → Sicherheit. `form-action` nennt außer `'self'` die
  PayPal-Checkout-Hosts und `discord.com`, weil Chromium auch die Weiterleitung nach einem Formular-POST
  prüft (Bezahlen, Discord verknüpfen) – neue externe Formularziele dort eintragen. Inline-`style=` nur für CSS-Variablen aus
  geprüften Zahlen oder Farben (`colorPattern`).
- **Redirects nur auf eigene Pfade:** fest im Code oder aus IDs gebaut; Nutzerwerte (`return_to`) nur
  über eine Prüfung wie `safeReturnPath` (beginnt mit `/`, nicht mit `//`, enthält weder Steuerzeichen noch `\`: Browser lesen
  `/<Tab>/` und `/\` als `//`). Ausnahme: „Mit PayPal
  bezahlen“ leitet auf den `payer-action`-Link aus der Antwort von PayPal weiter – nur `https` und nur auf
  den Checkout-Host des Modus (`internal/paypal`).
- **Eine Liste erlaubter Hosts nimmt nur einfache ASCII-Namen an, nie eine IP-Adresse**, und prüft das, bevor sie die Schreibweise ändert.
  Grund: Bei den Push-Diensten kamen eine IPv6-Adresse mit Zone und ein `İ`, das beim Kleinschreiben zu `i` wird, an der Prüfung vorbei.
- **Uploads nur über `internal/media`** (`ParseUploads`, `Library.Upload`): Typ per Inhalt
  (`allowedContentTypes`, kein SVG), Pixel-Deckel `maxPixels`, UUID-Dateinamen – nie Nutzertexte in
  Pfade. Neue Bildquellen (Logo, Foto) nutzen die Mediathek, keine eigene Dateiablage.
- **Prüfen und Benutzen lesen dieselben Bytes.** Was eine Prüfung bestanden hat, wird genau so weiterverwendet. Wer
  filtert oder umformt, tut das vor der Prüfung und gibt danach nur noch das geprüfte Ergebnis weiter. Grund: Die Größe
  eines JPEGs wurde an der rohen Datei geprüft, dekodiert wurde eine gefilterte Fassung – eine präparierte Datei kam so
  durch.
- **Was eine Prüfung außerhalb der Transaktion erlaubt** (ein Passwort, eine Antwort von Keycloak), **vergleicht das `WHERE` des
  Schreibens noch einmal** mit dem Stand, der geprüft wurde. Nimmt die andere Seite keine Bedingung an (Keycloak), wird direkt davor
  frisch gelesen und verglichen. Grund: Das alte Passwort, die unbewiesene Adresse und die falsche Verknüpfung mit Keycloak kamen
  alle aus derselben Lücke zwischen Prüfen und Schreiben.
- **Alles begrenzen:** Jede Zeichenkette hat in `Validate()` eine Höchstlänge, Zahlen einen Bereich,
  Listen eine Höchstzahl (`maxGroupCount`, `maxGridSize`). Request-Bodies deckelt die Middleware in
  `internal/server` (2 MB; Upload-Routen 501 MB) – neue Upload-Routen dort eintragen. Zählgrenzen
  (Teilnehmerlimit, Token-Budget, Teamgröße) in **einer** Transaktion mit `SELECT … FOR UPDATE` oder
  `ON CONFLICT` prüfen, nie erst lesen und dann getrennt schreiben.
- **Ohne brauchbare Antwort bewegt sich kein Geld.** Bekommt eine Prüfung vor einer Überweisung keine oder eine unklare Antwort, bricht der Vorgang ab, statt das Beste anzunehmen. Grund: In #250 hätte
  Respawn sonst noch einmal erstattet, was in PayPal schon zurückgegangen war.
- **Was für alle gilt, darf kein einzelner Besucher auslösen:** einen Ausfall, eine Sperre, einen gemerkten Fehler. Wurde nur die
  Anfrage selbst abgebrochen (`ctx.Err()`), ist die andere Seite nicht ausgefallen. Grund: Wer eine Anmeldung abbrach, ließ Keycloak
  an zwei Stellen für alle als ausgefallen gelten.
- **Geheimnisse:** Zugangsdaten (Passwort, E-Mail, Konto anlegen) nur über `internal/credentials` ändern –
  nie `auth.Store` direkt, sonst laufen Datenbank und Keycloak auseinander.
  Passwörter nur als bcrypt-Hash (`auth.HashPassword`), Sitzungs- und Team-Token nur
  aus `crypto/rand`, Vergleiche mit `subtle.ConstantTimeCompare`. Passwörter, Token und Cookies nie
  loggen und nie in URLs tragen (das Request-Log lässt den Query-String bewusst weg). Einzige Ausnahme ist der Einrichtungscode (`AnnounceSetup`): Vor dem ersten Konto erreicht
  nur das Log den Betreiber und sonst niemanden, und mit dem ersten Konto ist der Code wertlos. Zugänge nur über
  Umgebungsvariablen oder, wenn Administratoren sie in der Oberfläche pflegen, verschlüsselt über
  `internal/secrets` (AES-GCM, Schlüssel `APP_SECRET_KEY`) – nie im Klartext in der Datenbank, nie wieder an
  den Browser. Ausnahme ist `known_device_key`: `APP_SECRET_KEY` ist freiwillig, und der Schlüssel meldet niemanden an, er bringt nur 5 eigene Anmeldeversuche für ein Konto (und 15 ohne freien Platz fürs Hashen); in `deploy/.env.example` sind Geheimnisse leer, denn ein Platzhalter wird übernommen. Was im Entwicklungssystem steht, ist öffentlich: Kommt dort ein Geheimnis dazu, lehnt der Betrieb es ab
  (`config.Load`) oder warnt davor (`internal/security/known_credentials.go`).
- **Antworten an Angemeldete speichert kein Browser:** `forbidStoring` (`internal/server/middleware.go`) setzt `Cache-Control: no-store` vor jedem Handler, neue Routen brauchen nichts Eigenes,
  außer Seiten, die Gästen einen Token oder persönliche Daten zeigen (Links aus Mails, Vorlage `internal/passwordreset/handler.go`).
  Einen anderen Wert setzt ein Handler nur für Inhalte, die für alle gleich sind (Bilder, Theme-Dateien); hat die Route keinen Platzhalter, steht sie mit Grund in `test/e2e/no_store_test.go`. Grund: Nach dem Abmelden zeigte
  „Zurück“ auf einem gemeinsamen Gerät die Teilnehmerliste.
- **Antworten, die gleich aussehen sollen, vergleicht ein Test auch in der Dauer, unter Volllast und nach einem Abbruch,** nicht nur im Text. Grund: Bei #301 las jede Adresse dieselbe Meldung. An der Dauer, am 503
  unter Volllast und daran, ob ein abgebrochener Versuch zählt, sah man trotzdem, ob es ein Konto gab. Eine Anmeldung, die ohne eigenen Hash abgelehnt wird, meldet `errRefusedUnhashed` (`internal/credentials`).
  Anders aussehen darf nur, was erst nach dem geltenden Passwort kommt: der zweite Schritt für den eigenen Code (`checkAfterRefusal`), danach „gesperrt“ oder „nicht bestätigt“.
- **Fehler verraten nichts:** Nutzer sehen nur `UserError`-Texte; interne Fehler und Panics werden
  geloggt und generisch als 500 beantwortet – keine Stacktraces, SQL-Texte oder Pfade im Browser.
- **Abhängigkeiten:** `make vulncheck` (govulncheck) gehört zur Prüfkette; Schwachstellen in erreichtem
  Code sofort durch Aktualisieren beheben. htmx liegt als geprüfte Release-Datei unter
  `web/static/js/` (Version im Dateikopf und in der README-Tabelle).
- **Negativtests gehören dazu:** Jede neue Route bekommt im e2e-Test die Gegenprobe – ohne Login
  (Weiterleitung/401), ohne Recht (403), fremdes Objekt (403/404), Entwurf öffentlich (404). Neue
  Eingabefelder, die öffentlich erscheinen, bekommen einen XSS-Test (`<script>` erscheint nur escaped).
