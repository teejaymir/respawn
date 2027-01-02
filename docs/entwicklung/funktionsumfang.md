# Funktionsumfang

Diese Seite zählt auf, was Respawn kann, mit den Stellen im Code: Paket, Recht, Adresse, Tabelle. Sie hilft beim
Planen, Vorhandenes zu finden. Die Bedienung steht in den Orga- und Teilnehmer-Seiten, der Aufbau der Pakete unter
[Architektur](architektur.md). Kommt eine Funktion dazu oder ändert sich eine Regel, wird diese Seite mitgepflegt.

## Inhalt

- [Konten und Anmeldung](#konten-und-anmeldung)
- [Inhalte](#inhalte)
- [Darstellung](#darstellung)
- [Events](#events)
- [Turniere](#turniere)
- [Zahlungen](#zahlungen)
- [Support und Benachrichtigungen](#support-und-benachrichtigungen)
- [Anbindungen](#anbindungen)
- [Administration](#administration)
- [Geplant](#geplant)

## Konten und Anmeldung

- **Nutzer** mit persönlichen Angaben (Nickname, Name, Anschrift, Geburtsdatum, Clan – `auth.Profile`) und **LAN-Card**
  (RFID für den Check-in, im Code `LANCardID`, nur im Admin).
- **Interne Notiz** je Konto: Klartext, höchstens 2000 Zeichen, nur für die Orga (Admin → Nutzer und Personen-Panel der
  Kasse), nie in `auth.User`/`CurrentUser`; `auth/store_internal_note.go`.
- **Rollen & Rechte.**
- **Bekannte Geräte:** Wer sich in einem Browser schon einmal angemeldet hat, kommt dort trotz einer Sperre durch andere hinein (Cookie `respawn_known_devices`, eigene 5 Fehlversuche je Konto und 15 Versuche ohne freien Platz fürs Hashen; `account/known_devices.go`).
- **Login über Keycloak transparent** (Paket `internal/credentials`): Ein Keycloak-Konto haben nur Team-Mitglieder – Rolle mit
  „Team“, nie der erste Administrator –, alle anderen bleiben lokal. Konten aus Keycloak vervollständigen ihr Profil. Die
  Nutzerverwaltung zeigt den Zugang/die Quelle je Konto, filtert danach und legt Nutzer, Passwörter und E-Mail-Adressen
  über `credentials` an.
- **Code aus Keycloak:** Wer dort einen Einmal-Code eingerichtet hat, tippt ihn bei der Anmeldung (Feld nach jeder gescheiterten, für alle gleich) und unter „Mein Konto“ mit ein. Respawn reicht ihn weiter und merkt sich an der Sitzung, ob Keycloak ihn
  geprüft hat (Claim `amr`, und dort ist einer eingerichtet; `credentials/one_time_code.go`, `sessions.second_factor`).
- **Zwei-Faktor-Anmeldung, eigene Codes** (`internal/secondfactor`, `/account/second-factor`): Wer Admin oder Verwaltung öffnen darf, richtet eine Authenticator-App ein und bekommt zehn Ersatzcodes. Neue
  Ersatzcodes und Entfernen mit Passwort und Code. Danach verlangt jede Anmeldung nach dem Passwort auf einer eigenen Seite den Code oder einen Ersatzcode (`account/login_step.go`), außer Keycloak hat schon einen geprüft (`credentials/one_time_code.go`). Die Orga entfernt ihn für andere (`users.manage`). Mail beim Einrichten und Entfernen, zehn falsche Codes je Stunde (Admin → Sicherheit). Braucht `APP_SECRET_KEY`.
- **Pflicht zum zweiten Faktor** (`internal/secondfactor`, `/admin/settings/second-factor`, nur Administratoren): je ein Schalter für Admin und Verwaltung, geprüft in `auth.Guard`. Wer sich ohne Code angemeldet hat, landet auf der
  Seite zum Einrichten, mit Grund und Weg zurück. Zahl der Konten ohne Code mit Abfrage bei Keycloak ([Handbuch](../orga/zwei-faktor-pflicht.md)).
- **Mein Konto** (`internal/account`): Profil, E-Mail (mit aktuellem Passwort, Mail an die alte Adresse), Passwort. Fünf falsche
  Passwörter oder Codes sperren die Abfrage für 10 Minuten.
- **Nutzer und Rollen verwalten** (`internal/admin`): Ein veralteter Stand wird abgelehnt (409).
- **Nutzer übernehmen** (Recht `users.impersonate`).
- **Bestätigung von E-Mail-Adressen:** Double-Opt-in für Mails, auf Wunsch Pflicht (Admin → E-Mail): Nach der Registrierung geht das Anmelden erst mit
  bestätigter Adresse, und eine neue Adresse unter „Mein Konto“ ist bis zum Klick nur vorgemerkt, mit „erneut senden“ und „verwerfen“. „Als bestätigt
  markieren“ unter Admin → Nutzer; Paket `internal/emailconfirm`.
- **Passwort vergessen:** Link per Mail, 1 h gültig, Grenzen je Adresse und IP, gleiche Antwort für jede Adresse, beendet
  alle Sitzungen. Offene Links enden, sobald das Konto auf irgendeinem Weg ein neues Passwort bekommt; Paket `internal/passwordreset`, gemeinsame Link-Tokens in `internal/linktoken`.
- **Schutz der Registrierung gegen Bots:** Honeypot, signierter Formular-Stempel mit Mindestzeit und Höchstalter, höchstens
  10 neue Konten je Client-Netz und Stunde, höchstens 30 Antworten, ob es zu einer Adresse ein Konto gibt (mit „E-Mail ändern“
  zusammen), eigene Grenze für „Bestätigungsmail erneut anfordern“; unbestätigte Konten
  verschwinden nach 7 Tagen; Pakete `internal/account`, `internal/ratelimit`, `internal/userdeletion`.
- **Feste Grenzen je Konto:** Support-Tickets und Antworten, Anmeldemail je Event, offene Highscore-Einträge je Team, geänderte Ergebnismeldungen je Spiel, Team-Änderungen bei Turnieren.

## Inhalte

- **News:** öffentlich; Editor mit Markdown unter Verwaltung → News. Schalter „Bei Veröffentlichung benachrichtigen“: Neue
  News werden per Push und im Discord-News-Kanal angekündigt, einmal je News, nie per Mail.
- **Rundmails** (Verwaltung → Rundmails, Rechte `circulars.manage` und `circulars.send`; Paket `internal/circulars`): Mails wie
  News schreiben, Empfängerquellen Event-Teilnehmer, Team, eigene Gruppen und Rollen, Testmail, Bestätigung, einmaliger
  Versand über die Benachrichtigungs-Warteschlange mit Bericht, zeitlich planen oder zusammen mit einer geplanten News,
  „Als Rundmail senden“ im News-Editor; Thema „Rundmails“ unter Mein Konto nur per E-Mail.
- **Mediathek:** Bilder in drei Fassungen, ohne EXIF. **Bildergalerie:** Alben aus Mediathek-Bildern.
- **Artikel ohne Datum** (Impressum, AGB, FAQ …) unter `/articles/<adresse>`, verlinkbar in Fußleiste oder Menü „Infos“
  (Übersicht `/info`), gemeinsame Reihenfolge per Drag & Drop unter Admin → Artikel.
- **Versionierung** von News und Artikeln (Vergleich, Wiederherstellen, zehn Versionen je Seite). Wer mit einem alten Stand speichert,
  überschreibt nichts und bekommt eine Meldung.
- **Team:** Mitglieder über die Rollen-Eigenschaft „Team“, Teamseite `/team`, Admin → Team.
- **Sponsoren** (Paket `internal/sponsors`): Info-Text, Kontakt, Logo aus der Mediathek, Website, aktiv/inaktiv, interne Notizen,
  pflegbare Sponsoring-Stufen unter `/management/sponsor-levels`. Öffentlich als Sponsoren-Leiste neben dem Inhalt aller
  öffentlichen Seiten – nicht in Admin, Verwaltung, Anmelde- und Fehlerseiten –, nur Name, Logo und Website aus einem
  Speicher-Cache; Layout-Block `site_sidebar`.
- **Startseite** mit laufenden/kommenden Events und News.

## Darstellung

- **Seitentitel, Seitenbanner und Favicon** unter Admin → Darstellung, ebenso die öffentliche Adresse für Links in Mails und
  Discord.
- **Link zum Quellcode** in der Fußzeile (§ 13 der AGPL), Name und Adresse unter Admin → AGPL: ansehen mit `site.manage`,
  ändern nur Administratoren; Paket `internal/site` (`source_link.go`), Standard `buildinfo.SourceURL` mit dem Namen
  „GitHub“, bei einer anderen Adresse ohne Namen „Quellcode“; Layout-Block `source_link`.
- **Farbschema** in Violett und Grün, hell und dunkel (folgt dem Gerät; Banner in beiden Modi dunkel; Schrift Archivo, im
  Binary).
- **Farbschema je Konto:** Mein Konto → Hell/Dunkel/System, Spalte `users.color_mode`. Eine `theme.css` des aktiven Themes ohne
  Selektoren für `data-color-mode` hell und dunkel hält die Seite dunkel und blendet die Karte aus (`internal/theme`); der
  Block `html_start` schreibt das Attribut an `<html>`.
- **Theme-Ordner** – der einzige Weg, das Aussehen zu ändern (Paket `internal/theme`):
  - `THEME_DIR`, nur lesend gemountet, ein Unterordner je Theme. Auswahl des aktiven Themes (gespeichert als `theme.active`,
    Wechsel ohne Neustart) und „Neu laden“ unter Admin → Darstellung, Recht `site.manage`. Die öffentliche Adresse dort ändern
    nur Administratoren.
  - Je Theme eigene Templates je Block/Seite mit Rückfall auf die eingebauten, `theme.css`, Assets.
  - Alle HTML-Mails gestaltbar über `templates/mail/layout.html`: Farb- und Stil-Blöcke aus `web/templates/mail/layout.html`,
    keine externen Ressourcen, Rückfall auf das eingebaute Layout.
  - Admin-Bereich und Verwaltung gesperrt, keine Formulare in Theme-Templates, geschützte Blöcke `html_start`, `head_assets`,
    `impersonation_bar`, `site_main`; `web/template_sets.go`.
  - Beispiel `deploy/themes/signal` (mit `THEME_DIR=deploy/themes`) mit `theme.css`, Schriften und Mail-Farben, heller und dunkler
    Modus über `prefers-color-scheme` und `data-color-mode`, Regeln in den `@layer` von `main.css`.
- **Installierbare App** (Paket `internal/webapp`): `/manifest.webmanifest`, Icons `/app-icon/{180,192,512}` aus dem Favicon, Service
  Worker `/sw.js` und Offline-Seite `/offline`; nur über HTTPS; speichert nie Seiten, nur `/offline` und versionierte Dateien.

## Events

- **Events:** Name + Zeitraum, Teilnehmerlimit, Mindestalter, Anmeldebeginn, mit Eintritt oder frei, Status angemeldet/bezahlt/Orga,
  An-/Abmelden für angemeldete Nutzer, Teilnehmerliste und Anmelden durch die Orga unter Verwaltung → Events. Events verweisen
  optional auf Location und Sitzplan (Adresse öffentlich auf der Event-Karte).
- **Eintritt frei:** „angemeldet“ genügt dann für Platzwahl und Turniere und belegt einen der Plätze; ein volles freies Event nimmt keine eigenen
  Anmeldungen mehr an. Die Regeln je Status stehen in `attendance.Rules`. Kostet ein freies Event später Eintritt, verlieren Angemeldete ohne Zahlung
  Sitzplatz und Turniere in der Anmeldephase, mit Warnung im Formular und Nachricht.
- **Nur für bestimmte Rollen sichtbar** (auf Wunsch; Paket `internal/eventaccess`): Dann sehen es nur Inhaber einer gewählten
  Rolle, `events.manage`, `events.check_in` und Angemeldete. Für alle anderen steht es in keiner Liste, jede Adresse unter
  `/events/{id}` antwortet 404, und es gibt keinen Discord-Kanal-Post. `events.is_restricted` bleibt auch ohne Rollen.
- **Locations** (Name + Adresse, Verwaltung → Locations; Paket `internal/locations`) mit beliebig vielen Sitzplänen und
  **Sitzplan-Editor:** Raster mit Feldtypen wie Wand, Tisch, Platz; Wände verbinden sich automatisch; Platzgruppen mit Nummern
  (A-01).
- **Platzwahl** (Paket `internal/seats`, Tabelle `event_seats`): Plätze aus dem Sitzplan des Events.
  - Bezahlte, ohne Eintritt alle Angemeldeten, wählen selbst zwischen „Platzwahl ab“ und „Platzwahl bis“, leer = aus; ein Platz je Person,
    mit Rückfrage vor Wählen, Wechseln und Freigeben.
  - Wer wo sitzt und warum ein Platz gesperrt ist, sehen auf der Event-Seite nur Eingeloggte.
  - Freigabe bei Abmelden, Entfernen, mit Eintritt auch bei Erstattung und Status „angemeldet“; reservierte Plätze sperren Planwechsel und Editor.
  - Der Sitzplan-Editor kann Plätze mit Grund sperren (Zellfelder `blocked`/`blockNote`). Das gilt live in allen laufenden und
    kommenden Events. Die Orga vergibt gesperrte Plätze trotzdem und hebt die Sperre damit nur für dieses Event auf (Tabelle
    `event_lifted_plan_blocks`, die eine Regel in `internal/seats/occupancy.go`).
  - Platzvergabe der Orga unter Verwaltung → Events → Platzvergabe mit Recht `seats.manage`: zuweisen und umsetzen per Klick auf den
    Sitzplan auf einer eigenen Seite, die nur den Plan zeigt – optional mit Grund, der nur in Mail und Push an die Person geht –,
    freigeben, sperren (ebenso per Klick auf den Plan, Knopf „Platz sperren“ in der Karte „Gesperrte Plätze“), alle freigeben.
- **Teamplanung** je Event (Paket `internal/teamplan`): Anwesenheitsraster in Blöcken und Schichtplan mit Schichtarten für Mitglieder
  mit Status Orga; Verwaltung → Events → Teamplanung, auf der Event-Seite nur für das Team.
- **Check-in-Kasse** (Verwaltung → Check-in, Recht `events.check_in`; Paket `internal/events`): je Event eine Vollbild-Seite
  ohne Kopf- und Fußzeile: Liste mit „Öffnen“-Knopf je Zeile, Suche und LAN-Card-Scan. Im Personen-Panel je ein Schritt –
  Anmelden (auch vor Ort), „Bezahlt“, Einchecken, zurücknehmen; angemeldete Personen ohne Eintritt ohne Statuswechsel. Vorname,
  Nachname, Geburtsdatum, LAN-Card und interne Notiz Angemeldeter korrigieren.
- **Persönliche Übersicht „Meine LAN“** (`/dashboard`, Paket `internal/dashboard`): Event und Status, Platz, eigene Turniere mit
  nächstem Spiel, Tokens, Schichten der Orga, offene Tickets; lädt sich alle 30 Sekunden per HTMX neu, nie zwischengespeichert.

## Turniere

Paket `internal/tournaments`, die reine Turnierlogik ohne Datenbank und HTTP im Unterpaket `internal/tournaments/competition`.

- **Vorlagen** mit Versionen unter Verwaltung → Turniere; Unentschieden je Vorlage. Bilder in den Regeln aller Versionen gelten in der
  Mediathek als verwendet.
- **Turniere im Event** mit Startzeit, max. Teams und Token-Kosten, Token-Budget und Orga-Erlaubnis im Event.
- **Zeitplan je Turnier** (Karte „Zeitplan“): Rundenzeit, Umbauzeit, Pausen mit Vorschau.
- **Auslosen vor dem Start:** Status `drawn`, nur die Orga sieht den Baum, „Auslosung zurücknehmen“.
- **Teams** mit Kapitän; Team verlassen/auflösen und Kapitänsamt übergeben.
- **Modi:** Single Elimination, Double Elimination mit Bracket-Reset, Gruppenmodus mit K.-o.-Runde, Schweizer System (Buchholz,
  optional K.-o.) und Highscore (Werte nach Punkten oder Zeit einreichen, Orga bestätigt, feste Endzeit mit Ticker im Server).
- **Freilose und Setzliste** vor dem Start mit Vorschau: Standard-Setzung im Baum, Schlange über die Gruppen, Schweizer Runde 1
  obere gegen untere Hälfte.
- **Spiele** mit Verweisen für Sieger/Verlierer und Zeitfenstern, Ergebnismeldung durch die Teams und Bestätigung durch die Orga.
- **Turnierablauf für die Orga:** Ergebnisse jederzeit korrigieren mit Rückfrage, kampflos werten, disqualifizieren, Teams ändern,
  Teilnehmer und Teams selbst eintragen (Suche nach Nickname, Mitglied ohne Team-Passwort), Zeitplan verschieben, Paarungen
  tauschen, zurücksetzen/abbrechen, Hinweise je Spiel, Protokoll – alles über die Baum-Engine `competition.State`.

## Zahlungen

- **Eintritt per PayPal:** Orders API v2 über Rückweg und Ticker, keine Webhooks. Admin → PayPal mit Sandbox/Live, Recht
  `paypal.manage` (ansehen und testen; ändern nur Administratoren), Paket `internal/paypal`.
- **Zahlungen** (Paket `internal/payments`): Zahlungsliste je Event, Erstatten aus der Teilnehmerliste mit Recht `payments.refund`
  (fragt vorher, was in PayPal schon zurückging), „In PayPal erstattet“ trägt nach, was direkt im PayPal-Konto erstattet wurde, auch mit Abzug
  (`service_paypal_refund.go`), Mails „Zahlung eingegangen/erstattet“. Kennzeichen für Zahlungen, die die Orga in PayPal prüfen oder erstatten muss, auch
  nach einer späten Abbuchung (`service_late_captures.go`).
- **Clan-Anmeldung** (Eintritt für andere bezahlen): eine PayPal-Zahlung für bis zu 10 angemeldete Teilnehmer über die Seite
  `/events/<id>/payment/others` (Nicknames, optional der eigene Eintritt), alles oder nichts beim Abbuchen, Erstatten je Person als
  Teil-Erstattung der gemeinsamen Zahlung an den Käufer, „bezahlt von“ auf Event-Karte und Meine LAN, eigene Mails an Käufer
  und Empfänger.

## Support und Benachrichtigungen

- **Support-Tickets** (Paket `internal/support`): Nutzer schreiben Tickets unter `/support`. Orga mit Recht `support.manage` unter
  Verwaltung → Support: Reiter, Zuweisen, Antworten, interne Notizen, Status, Verlauf, Kategorien; Discord-Posts im Ticket-Kanal mit
  optionaler Rollen-Erwähnung und Direktnachrichten.
- **Benachrichtigungen** über einen gemeinsamen Kern für alle Kanäle (Paket `internal/notifications`): Ereignisse einmal erkennen, je
  Empfänger und Kanal über eine Warteschlange zustellen.
  - Kanäle: Discord, E-Mail und Push.
  - Themen: News (nur Push), Turniere, Support, Team-Änderungen im Turnier (Team aufgelöst, aus dem Team entfernt, neuer Kapitän),
    neue Tickets ans Support-Team, Events (Anmeldung, Zahlung, Platzwahl geöffnet, Platz durch die Orga geändert), Rundmails (nur
    E-Mail).
  - Einstellungen je Thema und Kanal unter Mein Konto → Benachrichtigungen.
- **Web-Push** (Paket `internal/webpush`): Admin → Web-Push mit Kontakt, VAPID-Schlüsselpaar – privater Schlüssel über `secrets` –,
  Testnachricht und neuen Schlüsseln, Recht `push.manage`. Verschlüsselung nach RFC 8291 und VAPID nach RFC 8292 nur mit der
  Standardbibliothek. Geräte unter Mein Konto → Benachrichtigungen, je Sitzung gespeichert und mit ihr gelöscht, höchstens 10 je
  Konto, Endpunkt nur bei den Push-Diensten der Browser. Der Service Worker zeigt die Nachricht und öffnet beim Tippen die Seite;
  braucht HTTPS und Internet.

## Anbindungen

- **Keycloak** (Einstellungen unter Admin → Keycloak, Paket `internal/keycloak`): Übertragen der Team-Konten in beide Richtungen unter
  Admin → Keycloak (Paket `internal/credentials`). Eintritt ins Team verknüpft, Austritt sperrt in Keycloak und löst. Rollen als
  Keycloak-Gruppen und Konten (Status, Namen, E-Mail) von Respawn aus gesteuert, Abgleich sofort und alle 10 Minuten (Paket
  `internal/keycloaksync`).
- **Discord** (Bot, Einrichtung in Schritten mit Prüfliste unter Admin → Discord, Recht `discord.manage`; Bot, Server, Client
  Secret und Kanäle ändern nur Administratoren):
  - Konten unter Mein Konto per OAuth2 verknüpfen mit Auto-Beitritt.
  - Zugeordnete Rollen und Nicknames von Respawn aus gesteuert, Abgleich sofort, per Gateway und alle 10 Minuten (Paket
    `internal/discordsync`).
  - Direktnachrichten zum Turnierstart und nächsten Spiel plus Kanal-Ankündigung.
  - Discord-Banner: Karte des Servers über den Sponsoren in der Seitenleiste der öffentlichen Seiten, vom Bot geholt – Name, Icon,
    Banner, Zahlen, Einladung – mit Knopf je Besucher, `internal/discord/server_card*.go`.
- **Mailserver** unter Admin → E-Mail (Paket `internal/mail`): SMTP, Testmail, Warteschlange unter Admin → E-Mail → Nachrichten, Recht
  `mail.manage` (ansehen und testen; ändern nur Administratoren).

## Administration

- **Admin-Übersicht** (Admin → Übersicht, `/admin`; Pakete `internal/overview`, `internal/activity`, `internal/buildinfo`): Karten
  Sicherheit, Gerade aktiv – nur Zahlen, Konten und Gäste der letzten 5 Minuten, eine Näherung je Instanz –, Discord, Web-Push,
  E-Mail, PayPal, Keycloak, Nutzer und System. Jede Karte nur mit dem Recht ihrer eigenen Seite, „Gerade aktiv“ und „System“ für alle
  mit `admin.access`; nur Zahlen und Zustände, von einem Fehler nur die Zeit; laden sich alle 30 Sekunden per HTMX neu, nie
  zwischengespeichert.
- **Sicherheitsübersicht** (Admin → Sicherheit, Recht `security.manage`, keiner Rolle zugewiesen; Paket `internal/security`): aktive
  Sperren aller Zähler dieser Instanz mit „Entsperren“ und Vorfälle – Sperren, abgewiesene Bots, CSP-Verstöße, aufgehobene Sperren –
  mit Filter, 90 Tage. Administratoren sehen dort und auf der Karte „Sicherheit“ außerdem, ob veröffentlichte Zugangsdaten in Betrieb sind: aktive Testkonten,
  Client-Secret des Beispiel-Realms, Passwort der Datenbank aus der Vorlage. Mit dem veröffentlichten `APP_SECRET_KEY` startet der Betrieb nicht.
  Kommen fast alle zuletzt angemeldeten Konten von derselben Adresse, nennt die Seite sie und den nächsten Schritt. Kommen mehrere von Adressen aus `APP_TRUSTED_PROXIES`, warnen
  Seite und Karte in Rot: Dann lassen sich Adressen wahrscheinlich vortäuschen.

## Geplant

Catering, weitere Zahlungswege …

[Zurück zur Übersicht](../README.md)
