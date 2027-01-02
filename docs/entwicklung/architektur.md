# Architektur

Diese Seite beschreibt, wie der Code aufgebaut ist: Pakete, Verdrahtung, Middleware, Rechte und die
Muster, nach denen Handler und Templates arbeiten.

## Inhalt

- [Überblick](#überblick)
- [Aufbau eines Bereichs](#aufbau-eines-bereichs)
- [Projektstruktur](#projektstruktur)
- [Verdrahtung: internal/app](#verdrahtung-internalapp)
- [Middleware-Kette](#middleware-kette)
- [Paketgrenzen](#paketgrenzen)
- [Rechte und Rollen](#rechte-und-rollen)
- [Sicherheit](#sicherheit)
- [HTMX-Muster](#htmx-muster)
- [Templates](#templates)
- [Gemeinsame Bausteine](#gemeinsame-bausteine)
- [Fachliche Details im Code](#fachliche-details-im-code)

## Überblick

Respawn ist eine Go-Anwendung mit serverseitig gerenderten Templates und
[htmx](https://htmx.org) für die Dynamik; die Daten liegen in PostgreSQL. Das Produktions-Image ist ein
statisches Go-Binary auf `distroless/static`. Templates, CSS, JS und Migrationen sind per `embed` im
Binary enthalten.

```
cmd/server/          Start: Config → internal/app → Hintergrundaufgaben (tasks.go: Highscore-Ende, Keycloak, Discord, Discord-Karte, Benachrichtigungen, Zahlungen, Sicherheitsvorfälle, Discord-Gateway) → HTTP
internal/app/        Verdrahtung: DB → Migrationen → Medien → Dienste (services.go) → Templates → Routen
internal/<feature>/  ein Paket je Bereich (news, media, auth, account, admin …)
internal/server/     Routen (areas.go), Menüs (menus.go) und Middleware (middleware.go: Sessions, Logging, Recover, CSRF)
web/                 Templates + statische Dateien (per embed im Binary)
```

## Aufbau eines Bereichs

Jeder Bereich hat drei Schichten, die nur in eine Richtung rufen:

1. **Handler** (`handler*.go`, `admin*.go`, `public*.go`) lesen das Formular, rufen den Service und antworten mit Seite,
   Fragment oder Weiterleitung.
2. **Service** (`service*.go`) enthält die Anwendungsfälle: Regeln zum handelnden Konto, Transaktionen über mehrere
   Stores, Nebenwirkungen wie Mediathek, Versionen und Benachrichtigungen. Er kennt keine Anfrage und rendert nichts.
3. **Store** (`store*.go`) enthält alles SQL und prüft darin, ob das Objekt zur Person passt.

Alle Bereiche sind so gebaut, Vorlage ist `news`. Die genauen Regeln stehen in
[.claude/rules/architecture.md](../../.claude/rules/architecture.md), `scripts/check-architecture` prüft sie
([Tests](tests.md#statische-analyse-make-lint)).

## Projektstruktur

```
cmd/server/            Einstiegspunkt (main.go): Konfiguration, Signale, HTTP-Server, Herunterfahren; die acht
                       Hintergrundaufgaben mit ihrem Zeitplan (tasks.go)
internal/
  app/                 Verdrahtung (DB, Migrationen, Medien, Einstellungen, Templates, Routen) –
                       genutzt von cmd/server und den Integrationstests
  config/              Konfiguration aus Umgebungsvariablen
  database/            Verbindungsaufbau + Migrationsrunner, Erkennung von PostgreSQL-Fehlern (errors.go)
    migrations/        SQL-Migrationen, laufen beim Start automatisch – je Bereich eine
  server/              Routing + Middleware: Zusammenbau (server.go), Routen der Bereiche nach Themen (areas.go), Routen
                       ohne Bereich (routes.go), Weiterleitungen alter Adressen (legacy_redirects.go), Menüs (menus.go),
                       Middleware-Kette (middleware.go), Header und Größen (security.go), Zähler „Gerade aktiv“
                       (activity.go), Sperre der Events (event_access.go), Typ `Services` (services.go)
  auth/                Nutzer, Rollen, Rechte-Registry, Sitzungen, Guard; Passwörter hashen (password.go), dafür je Prozessor
                       ein Platz (password_limiter.go), und wer als Nächstes drankommt (password_lines.go); eigene
                       Codes und was ein geprüfter beweist (second_factor.go, store_second_factors.go)
  account/             Login, Logout, Registrierung, Ersteinrichtung, „Mein Konto“: Anwendungsfälle (service*.go), Routen
                       (handler.go), Login und Einrichtung (handler_login.go), verschlüsselter Stand zwischen Passwort
                       und Code (login_step.go), Einrichtungscode (setup_code.go),
                       „Mein Konto“ (handler_account.go), Bot-Fallen (registration.go), Zähler der Anmeldung und
                       der Adress-Abfragen (limiter.go), bekannte Geräte (known_devices.go), eigener Code
                       (service_second_factor.go, handler_second_factor.go) und der Weg dorthin aus einem Bereich, der ihn
                       verlangt (second_factor_required.go)
  admin/               Admin-Bereich: Nutzer, Rollen & Rechte. Wer was darf (rules.go), Anwendungsfälle
                       (service_users.go, service_roles.go), Liste und Formular (users.go), Aktionen an einem
                       Konto (user_actions.go), Rollen (roles.go)
  markdown/            Markdown → HTML (goldmark, Roh-HTML wird verworfen), Grenzen für aufwendige Texte (limits.go)
  media/               Mediathek: Upload, Bildverarbeitung, Dateiablage, Tags, Verwendungsnachweis,
                       Bildauswahl für andere Bereiche (picker.go)
  news/                Feature-Modul News und Vorlage für die Schichten: Modell (news.go), Datenbank (store.go,
                       Sperren in store_locks.go), Anwendungsfälle (service.go), öffentliche Seite (handler.go),
                       Editor unter Verwaltung → News (admin.go), Versionen (revisions.go)
  circulars/           Rundmails: Modell und Grenzen (circulars.go), Empfängerquellen, Gruppen und Auflösen (sources.go,
                       groups.go, recipients.go), Senden und Bericht (send.go), Planen (schedule.go), Entwurf aus einer News
                       (news.go), Inhalt der Mail (mail.go), Datenbank (store*.go, Sperren in store_locks.go), Anwendungsfälle
                       (service*.go), Seiten (handler*.go); zugestellt über die Warteschlange hinter der
                       Schnittstelle MailQueue (implementiert von notifications); liest Events und News per SQL
  events/              Events mit Zeitraum; verweist optional auf Location und Sitzplan. Modell und Prüfung der Eingabe
                       (events.go), Fehler und ihre Meldungen (errors.go), Anwendungsfälle: Lesen und Karten (service.go),
                       An- und Abmelden samt Hook `Registered` (service_registration.go), Teilnehmerliste und Änderungen
                       der Orga (service_attendees.go), Anlegen und Bearbeiten (service_form.go); Datenbank (store.go,
                       store_registration.go, store_attendees.go, store_delete.go, store_visible_roles.go);
                       Seiten: Übersicht /events und Event-Seite (handler.go), Verwaltung (admin.go, Formular
                       admin_form.go, Teilnehmerliste admin_attendees.go). Zeigt die Platzwahl über seats.Handler,
                       Karte und Teambereich der Teamplanung über teamplan.Handler;
                       Eintritt je Event, Bezahlknopf auf der Karte, PayPal-Zeichen und „Erstatten“ in der
                       Teilnehmerliste und Löschschutz über payments;
                       Check-in-Kasse unter Verwaltung → Check-in: Seiten (admin_check_in.go Eventwahl und Liste,
                       admin_check_in_steps.go Anmelden, Bezahlt und Einchecken, admin_check_in_person.go
                       Personen-Panel mit Kurzformular und Notiz), Anwendungsfälle (service_check_in.go,
                       service_check_in_person.go über credentials), Abfragen (store_check_in.go); app.js hält den
                       Cursor für den Kartenleser im Suchfeld
  eventaccess/         Wer ein eingeschränktes Event sieht: die Regel als SQL-Bedingung (`Condition`, für Listen) und
                       als Prüfung eines Events (`IsVisible` in store.go, für die Sperre in server/event_access.go; eine
                       Paketfunktion ohne Service, weil sie vor jedem Handler läuft); importiert nur auth und database.
                       Neue Routen unter /events/{id} deckt die Sperre ab, neue Listen filtern mit `Condition`
  attendance/          Anmelde-Status bei einem Event (angemeldet/bezahlt/Orga) und was er je nach Eintritt erlaubt
                       (`Rules`, in SQL `TakesPlaceCondition` und `HoldsSeatCondition`) – gemeinsam für alle
                       Bereiche, die mit Anmeldungen arbeiten
  seats/               Platzwahl: Modell, Zeitfenster und Prüfung der Gründe (seats.go), Anwendungsfälle und Hook
                       SeatChanged (service.go), Datenbank (store.go liest, store_reserve.go belegt und gibt frei,
                       store_ineligible.go gibt frei, was jemandem nicht mehr zusteht,
                       store_blocks.go sperrt, store_messages.go für die Benachrichtigungen; Event-Daten selbst per SQL),
                       Sitzplan auf der Event-Seite mit Wählen/Freigeben (event_page.go), Platzvergabe der Orga und Karte
                       auf der Event-Seite der Verwaltung (management.go, seat_pick.go, management_changes.go, `LoadSummary`);
                       ohne Import von events und payments – beide rufen seats auf (Event-Seite, Freigabe
                       bei Statuswechsel und Erstattung)
  teamplan/            Teamplanung je Event: Anwesenheitsraster, Schichtarten, Schichten, Eintragungen;
                       Regeln (teamplan.go), Eingaben (inputs.go), Anwendungsfälle (service.go), Datenbank (store*.go,
                       liest Event-Daten selbst per SQL, Sperren in store_locks.go), Routen im Admin (admin*.go) und auf
                       der Event-Seite (event_page.go); ohne Import von events
  tournaments/         Turniere (tournaments.go). Kern: Modell, Fehler, Eingaben, Namen für die Oberfläche (model.go, errors.go,
                       field_errors.go, inputs.go, labels.go, team_password.go), Regeln ohne Datenbank für Meldungen der
                       Teams (reports.go), Eingriffe der Orga in Spiele (interventions.go), Zeitplan (schedule_checks.go),
                       Start und Vorschau (start_plan.go) und Highscore (highscore.go).
                       Anwendungsfälle: service.go mit dem Hook TeamChanged (team_change.go) und der Grenze der Team-Änderungen, je Aufgabe eine Datei
                       (service_templates.go, service_tournaments.go, service_registration.go, service_teams.go,
                       service_schedule.go, service_matches.go, service_highscores.go, service_control.go), dazu die eigenen
                       Turniere für „Meine LAN“ (own.go) und die Typen der Ankündigungen (announcements.go).
                       Datenbank: Lesen (store.go, store_reading.go, store_memberships.go, store_announcements.go), Vorlagen und Turniere
                       (store_templates.go, store_tournaments.go), Anmeldung und Einträge (store_registration.go,
                       store_leaving.go, store_orga_entries.go, store_eligibility.go, store_deletion.go), Setzliste und Start
                       (store_seeding.go, store_start.go), Spiele (store_matches.go für die Orga, store_reports.go für die Teams,
                       store_bracket.go zwischen Datenbank und Engine), Teams (store_teams.go), Ablauf und Zeitplan
                       (store_control.go, store_schedule.go), Modi (store_groups.go, store_swiss.go, store_highscores.go),
                       Protokoll und Sperre des handelnden Kontos (store_log.go).
                       Verwaltung: Routen und Fehlerübersetzung (admin.go), Vorlagen (admin_templates.go), Turnier
                       (admin_tournaments.go, admin_tournament_teams.go, admin_entries.go, admin_seeding.go), Spielseite
                       (admin_matches.go, match_tools.go), Teamseite (admin_teams.go), Zeitplan (admin_schedule.go),
                       Einreichungen (admin_highscores.go), Ablauf (admin_control.go).
                       Öffentlich: public.go, public_registration.go, public_reports.go, public_highscores.go,
                       participation_team.go. Anzeige: Turnierbaum (bracket_view.go), Gruppen, Schweizer System und Platzierung
                       (stage_view.go), Highscore (highscore_view.go), Texte (display_labels.go).
                       Regeltexte lädt nur, wer sie zeigt, bearbeitet oder vergleicht (`VersionWithRules`); ohne Import von events
    competition/       reine Turnierlogik ohne Datenbank und HTTP (nur Standardbibliothek, vollständig
                       unit-getestet): Konstanten und Fehler (competition.go), Plan-Generatoren
                       (plans.go), Baum-Engine im Speicher (bracket_engine.go, competition.State),
                       Gruppen und Tabellen (standings.go), Schweizer Paarung (swiss.go), Setzliste
                       vor dem Start (seeding.go), Zeitplan mit Rundenzeit, Umbauzeit und Pausen
                       (competition.Schedule), Highscore-Werte
                       und Bestenliste (highscore.go); der Store übersetzt DB-Zeilen ↔ competition-Typen
  locations/           Locations (Name, Adresse) und ihre Sitzpläne: Verwaltung im Admin (handler.go),
                       Sitzplan-Editor (seating_handler.go), Anwendungsfälle (service.go), Modell und Prüfung der
                       Sitzplan-Daten (seating_plan.go, seating_plan_parse.go), Datenbank (store.go, store_seating_plans.go)
  sponsors/            Sponsoren und Sponsoring-Stufen in der Verwaltung: Daten und Prüfung (sponsors.go),
                       Anwendungsfälle und Speicher-Liste der aktiven Sponsoren für die öffentliche Leiste
                       (service.go), Datenbank (store.go, store_levels.go), Liste und Seite (admin.go),
                       Formular, Logo und Stufen (admin_form.go, admin_logo.go, admin_levels.go)
  keycloak/            Optionale Keycloak-Anbindung: Einstellungen und Service (keycloak.go, service.go,
                       store.go), Client für Token-Endpunkt und Admin-API (client.go: Senden, Fehler und was eine
                       404 bedeutet; refusals.go: was eine 400 bedeutet; client_login.go, client_users.go,
                       client_groups.go), Gegenprobe „ein Konto oder ganz Keycloak?“ (outage.go), Admin-Bereich
                       „Keycloak“ (admin.go); keycloaktest/ ist ein Fake-Keycloak für Tests
  credentials/         Prüft und ändert Zugangsdaten (Login-Regel, Registrierung, Passwort, E-Mail) lokal
                       und bei verknüpften Konten in Keycloak zugleich (credentials.go, authenticate.go,
                       authenticate_keycloak.go, move_to_keycloak.go, manage.go, passwords.go, names.go,
                       update_user.go, email.go, reset.go; verify_password.go: aktuelles Passwort unter „Mein Konto“;
                       verify_for_second_factor.go: dasselbe vor dem Einrichten und Entfernen eines eigenen Codes;
                       one_time_code.go: Einmal-Code bei der Anmeldung, aus Keycloak oder eigener; unlinked_password.go: neues Passwort für ein Konto,
                       das erst noch verknüpft wird) und die Sammelübertragung nach/aus Keycloak (transfer.go,
                       transfer_handler.go); account und admin rufen es auf, auth und keycloak importieren
                       es nicht. Wer nach Keycloak gehört (nur Team-Mitglieder, nie der erste
                       Administrator), steht einmal in auth/store_keycloak_membership.go
  keycloaksync/        Synchronisation Respawn → Keycloak: Eintritt und Austritt aus dem Team
                       (membership.go: anlegen/verknüpfen bzw. sperren und lösen), eine Untergruppe je Rolle
                       unter einer Obergruppe und ihre Mitglieder (groups.go), Status (aktiv/gesperrt), Namen und
                       Adresse verknüpfter Konten (accounts.go); Ein- und Austritt laufen auch, wenn Respawn die Konten
                       sonst nicht steuert; Einzelabgleich nach Änderungen (SyncUser, SyncRole in
                       single_updates.go, SyncTeamMembership in membership.go), Sperren vor dem Löschen eines Kontos
                       und noch einmal danach (PrepareUserDeletion, FinishUserDeletion), der volle Lauf
                       (Synchronize, full_run.go), Knopf „Jetzt abgleichen“ (service.go, handler.go); die Regeln
                       stehen in keycloaksync.go; keycloaksync importiert auth und keycloak, nicht umgekehrt
  syncgate/            Reihenfolge für keycloaksync und discordsync: voller Lauf und Einzelabgleiche wechseln
                       sich ab; ein Einzelabgleich während eines Laufs wartet nicht, sondern wird vorgemerkt
                       und vom Lauf am Ende nachgeholt; nur Standardbibliothek
  discord/             Optionale Discord-Anbindung: Einstellungen und Service mit Cache (discord.go, service.go,
                       store.go), REST-Client (client.go, je Aufgabe client_*.go), Rechte-Bits des Bots
                       (permissions.go), Admin → Discord mit Einrichtung in Schritten (admin.go, admin_steps.go,
                       service_setup.go, service_setup_page.go) und Prüfliste (checks.go), Rollen-Zuordnung (roles.go,
                       service_roles.go, store_roles.go), Verknüpfungen discord_links und „Mit Discord verknüpfen“
                       per OAuth2 unter Mein Konto (links.go, service_linking.go, store_links.go, account.go),
                       Gateway-Läufer mit Status (gateway_runner.go), Markdown-Maskierung und Kürzen für Nachrichten
                       (message_text.go), Discord-Karte der Seitenleiste: Schnappschuss (server_card.go),
                       Aktualisierung (server_card_refresh.go), Bild-Routen (server_card_handler.go) und wer
                       verknüpft ist (linked_members.go); Recht discord.manage
    gateway/           Gateway-Protokoll von Discord (Hello, Heartbeat, Identify, Resume, Ereignisse als
                       Callbacks); kennt weder Datenbank noch Respawn, nur coder/websocket + Standardbibliothek
    discordtest/       Fake-Discord für Unit- und Integrationstests: REST, OAuth2, Gateway, Einladungen und
                       CDN-Bilder; zeichnet Anfragen und Nachrichten auf
  discordsync/         Respawn → Discord: zugeordnete Rollen und Server-Nicknames (discordsync.go plant die
                       Änderungen, service.go führt sie aus), Einzelabgleich (single_updates.go), voller Lauf mit
                       Bericht (Synchronize, full_run.go), Gateway-Ereignisse (gateway_events.go), Knopf
                       „Jetzt abgleichen“ (service.go, handler.go)
  support/             Support-Tickets: Modell, Grenzen und Statusregeln (support.go), Datenbank mit Objektprüfung im SQL
                       (store.go lesen, store_posts.go Beiträge und Verlauf, store_changes.go ändern, store_categories.go,
                       store_locks.go), Zuweisung und Hook `TicketChanged` (service.go, service_categories.go), Seiten der
                       Teilnehmer (handler.go), Orga-Seiten unter Verwaltung → Support (admin.go), Kategorien
                       (categories.go); Recht support.manage; importiert weder discord noch notifications
  notifications/       Benachrichtigungs-Kern für alle Kanäle: Themen, Kanäle und Standardwerte
                       (notifications.go), Arten mit Lebensdauer und Gründe fürs Verwerfen (kinds.go).
                       Anwendungsfälle nach Thema: ein Lauf mit Baseline und Weck-Signal (service.go), Turnierstarts und
                       nächste Spiele (service_tournaments.go), Team-Änderungen (service_team_changes.go), Tickets
                       (service_tickets.go), Anmeldungen (service_events.go), Zahlungen (service_payments.go), Platzwahl
                       (service_seats.go), News (service_news.go: Scan jede Minute, sofort über den Hook `news.Service.Published`;
                       wann eine News angekündigt wurde, fragt `news.Service` über `NewsAnnouncedAt`), Rundmails
                       (service_circulars.go: Warteschlange, Bericht, fällige geplante Mails), Schalter je Konto
                       (service_preferences.go), Versand (service_sending.go) und was eine Nachrichten-Seite zeigt
                       (service_messages.go). Datenbank: Baseline (store.go), Warteschlange `notification_messages`
                       (store_queue.go), Gegenstände sperren (store_subjects.go), Ankündigungen (store_announcements.go) und
                       je Thema store_*.go. Zusteller pro Kanal (delivery.go, discord_delivery.go, email_delivery.go,
                       push_delivery.go; Push-Texte in push_texts.go, Wörter in messages/push.tmpl), die Daten der
                       Turnier- und Ticket-Nachrichten einmal für alle Kanäle geladen (subjects.go). Admin → Discord,
                       E-Mail und Web-Push → Nachrichten (ein Handler, messages_admin.go)
  mail/                Mailserver: Einstellungen mit verschlüsseltem Passwort (store.go, service.go),
                       SMTP-Client ohne/STARTTLS/SSL-TLS (smtp.go), Nachrichtenbau multipart Text + HTML
                       (message.go, templates.go, Texte aus web/templates/mail/), Mail-Layout des aktiven Themes
                       mit Prüfungen und Rückfall (theme_layout.go), Admin → E-Mail mit Testmail (admin.go); eine Mail
                       sofort senden und das Ergebnis festhalten: `SendTemplate` (15 s), `SendTemplateWithin` (eigene Frist);
                       Hinweise an das Konto im Hintergrund mit zwei Tagesgrenzen (`Notices`, notices.go);
                       Recht mail.manage
    mailtest/          Fake-SMTP-Server im Prozess für Unit- und Integrationstests
  webpush/             Web-Push, der dritte Kanal: Einstellungen mit verschlüsseltem privatem VAPID-Schlüssel
                       (webpush.go, store.go, service.go), Geräte je Sitzung (push_subscriptions), Verschlüsselung
                       nach RFC 8291 (encrypt.go), VAPID-Nachweis nach RFC 8292 (vapid.go), HTTP-Client ohne
                       Weiterleitungen (client.go), Liste der erlaubten Push-Dienste gegen SSRF und welche davon sicher
                       ein Push-Dienst sind (hosts.go: nur deren Ausfall hält den Kanal an),
                       Gerätebezeichnung (label.go), Admin → Web-Push mit Testnachricht (admin.go); nur
                       Standardbibliothek; Recht push.manage
    webpushtest/       Fake-Push-Dienst im Prozess: prüft die VAPID-Signatur, entschlüsselt unabhängig vom
                       Code der App, antwortet auf Wunsch mit 410/429/500 – für Unit- und Integrationstests
  paypal/              Optionale PayPal-Anbindung: Einstellungen mit verschlüsseltem Secret (paypal.go,
                       store.go, service.go), REST-Client für Token, Orders v2, Captures und Refunds mit
                       Token-Cache, PayPal-Request-Id und Prüfung des Checkout-Links (Aufbau client.go, Token und
                       Senden client_requests.go, Aufrufe client_orders.go, Fehler client_errors.go),
                       Admin → PayPal mit Verbindungsprüfung (admin.go); Recht paypal.manage
    paypaltest/        Fake-PayPal im Prozess (API + Checkout-Seite) für Unit- und Integrationstests,
                       steuerbar (Bestätigen, Ergebnis von Capture/Refund, nicht erreichbar)
  payments/            Zahlungen der Eintritte, auch für mehrere Personen in einer Zahlung: Status und Gründe
                       (payments.go), Tabellen event_payments (die PayPal-Zahlung des Käufers) und
                       event_payment_shares (ein Anteil je Person) plus eigenes SQL auf events/event_attendees
                       (store.go; Anlegen store_create.go, Ändern store_changes.go, Listen store_lists.go, Sperren
                       store_locks.go, Konten zu Nicknames store_recipients.go, Mails store_mail.go),
                       Start und Hook `PaymentChanged` (service.go), Abschluss mit
                       Platzprüfung für alle (service_complete.go), Ticker (service_checks.go), Orders,
                       die PayPal nicht zeigt (service_lost_orders.go), späte
                       Abbuchungen nach einer Absage (service_late_captures.go), Warten je Zahlung und insgesamt
                       vor den Aufrufen von PayPal (service_slots.go), Auswahl und Prüfung der Personen
                       (recipients.go), Seite „Clan-Anmeldung“ (service_others.go, handler_others.go), Erstatten je Anteil
                       (service_refund.go), Erstattungen eintragen, die direkt in PayPal gemacht wurden
                       (service_paypal_refund.go, das Rechnen dazu in refund_amounts.go), Lesen für Orga-Seiten, Mails und die Sperre für eingeschränkte Events
                       (service_reading.go), Bezahlen, Rückweg, Abbruch und Zahlungsliste in der Verwaltung
                       (handler.go, admin.go); Recht payments.refund
  emailconfirm/        Bestätigung von E-Mail-Adressen: Tokens (store.go), Senden mit Grenzen und Bestätigen
                       (service.go), Seiten /account/confirm-email (handler.go); neue Adressen unter „Mein
                       Konto“, die bis zum Klick nur vorgemerkt sind (service_change.go, store_change.go);
                       Bestätigungsmails gehen direkt hinaus, nicht über die Warteschlange
  passwordreset/       Passwort vergessen: Tokens und Versandgrenzen (store.go), Anfordern und Zurücksetzen
                       (service.go), Seiten /account/forgot-password und /account/reset-password (handler.go);
                       Mails direkt, nicht über die Warteschlange
  userdeletion/        Gemeinsame Löschfolge für Konten (Keycloak sperren, Discord räumen, lokal löschen und Keycloak
                       noch einmal sperren, bei Ablehnung zurückrollen) für Admin → Nutzer und den Ticker, der unbestätigte Konten nach 7 Tagen entfernt;
                       locks.go nennt die Zeilen anderer Bereiche, die vor dem Konto gesperrt werden (service.go, SQL in store.go)
  ratelimit/           Gleitendes Zeitfenster im Speicher je Instanz (unter anderem Login-Sperre, Passwort-Reset-Anfragen,
                       Registrierung, Adress-Abfragen, Bestätigungsmail anfordern), Schlüssel je Client-Netz (IPv6 je /64),
                       je Anschluss (IPv6 je /48) nur für die Reihenfolge der Passwortprüfungen;
                       `Allow` prüft und zählt in einem Schritt, `Release` gibt einen Platz zurück, `Allows`/`Record` trennen
                       beides; die Registry
                       (registry.go) kennt alle Zähler, meldet jede neue Sperre einmal und hebt einzelne auf;
                       der `AttemptLimiter` (attempts.go) zählt bei Passwortprüfungen auch die laufenden mit
                       und getrennt davon die ohne Ergebnis (`LimitBusy`)
  security/            Admin → Sicherheit: aktive Sperren der Registry mit „Entsperren“ und die Vorfälle
                       (security_incidents, service_blocks.go für die Sperren); welche gespeichert werden, entscheidet admission.go (Wiederholungen,
                       Grenze je Art und Stunde); Recht security.manage
  activity/            „Gerade aktiv“ für Admin → Übersicht: wie viele Konten und Gäste in den letzten 5 Minuten da
                       waren, nur Zahlen, im Speicher je Instanz; Gäste nur als HMAC aus Adresse und User-Agent mit
                       einem Schlüssel, der bei jedem Start neu entsteht; Obergrenze je Menge
  overview/            Karten von Admin → Übersicht: eine Quelle je Karte mit dem Recht der eigenen Seite (Sicherheit,
                       Gerade aktiv, Discord, Web-Push, E-Mail, PayPal, Keycloak, Nutzer) und die Karte „System“, die
                       immer folgt; die Karten selbst entstehen in reinen Funktionen (cards.go, ohne Datenbank
                       getestet), sources.go liest die Dienste; eine Karte, die nicht lädt, zeigt „nicht ladbar“
                       und reißt die Seite nicht mit; „System“ nennt auch Geheimnisse, die sich nicht entschlüsseln lassen
  buildinfo/           Version des laufenden Programms (beim Bauen per `-X` aus `IMAGE_VERSION`, sonst Commit aus
                       den Build-Daten, sonst „dev“) und Startzeitpunkt, für die Karte „System“; Adresse des veröffentlichten Quellcodes
  secondfactor/        Codes, die Respawn selbst prüft: Einrichten mit QR-Code und verschlüsseltem Formularwert (setup.go,
                       qrcode.go), Prüfen mit Grenze gegen Raten, neue Ersatzcodes und Entfernen (check.go), Mail an
                       die Person (notice.go). Die Zeilen schreibt auth, weil ein Code in derselben Transaktion
                       verbraucht wird wie das, was er erlaubt. Dazu die Pflicht für Admin und Verwaltung: Schalter
                       im Speicher (requirement.go, store.go), Speichern (service_requirement.go), Zahl der Konten
                       ohne Code mit Keycloak (service_accounts.go), Seite (handler_requirement.go)
  totp/                Codes der Authenticator-Apps nach RFC 6238 (reine Funktionen): rechnen, prüfen, `otpauth`-Adresse
  readablecode/        Zufällige Codes zum Abtippen („K7QF-M2XH-6RTB-4WNC“, 80 Bit): Einrichtungscode und Ersatzcodes
  linktoken/           Einmalige Link-Tokens (Zufall, SHA-256-Hash, Formatprüfung) für emailconfirm und
                       passwordreset
  secrets/             Verschlüsselt Zugangsdaten, die im Admin eingetragen werden (AES-256-GCM,
                       Schlüssel aus APP_SECRET_KEY), samt Regel „behalten / ersetzen / entfernen“; leitet
                       zweckgebundene Schlüssel ab (HKDF), z. B. für den Formular-Stempel der Registrierung
  lasterror/           Letzter Fehler einer Verbindung (Mailserver, PayPal, Web-Push) für die Admin-Seite: Typ,
                       Spalten last_error/last_error_at, Tracker im Speicher
  home/                Startseite: laufende und kommende Events (Karten über eine Funktion von außen), darunter der News-Feed
  dashboard/           „Meine LAN“ (/dashboard): persönliche Seite des angemeldeten Teilnehmers; setzt Karten aus events
                       (`PickPersonalEvent`), seats (Zeitfenster), tournaments (`ListOwnTournaments`), teamplan und support
                       zusammen (Laden service.go, Karten cards.go, Seite dashboard.go), keine eigenen Tabellen, im
                       Template nur Links (keine Formulare)
  webapp/              Installierbare App: Manifest (Name aus dem Seitentitel, Farbe des eingebauten Aussehens), Icons in
                       festen Größen aus dem Favicon (`media.Library.SquarePNG`, Speicher-Cache), Service Worker /sw.js
                       (Datei web/static/js/service-worker.js über `web.StaticFileHandler`) und Offline-Seite;
                       öffentlich, lesend, für alle gleich; für diese Dateien gibt es keine Sitzungsabfrage und keine
                       Log-Zeile (`IsAssetPath`); importiert site, theme und media
  management/          Startroute /management der Verwaltung: leitet auf die erste erlaubte Seite weiter; Recht
                       management.access. Die Seiten bekommt es aus dem Menü der Verwaltung (server/menus.go)
  gallery/             Bildergalerie: Alben (öffentlich unter /gallery) + Verwaltung im Admin
  team/                Team: Teamseite /team (public.go), Verwaltung (admin.go: Motto, Foto, Reihenfolge;
                       admin_group_photo.go), Anwendungsfälle (service.go); Mitglieder aus Rollen
  articles/            Artikel ohne Datum (Impressum, AGB, FAQ …) unter /articles/<adresse>,
                       Übersicht /info, Verlinkung in Fußleiste und Menü „Infos“ (links.go)
  revisions/           Versionierung von News und Artikeln: Versionen, Zeilenvergleich, Wiederherstellen
                       (News in der Verwaltung, Artikel im Admin)
  layoutcache/         Zwischenspeicher für das, was das Layout auf jeder Seite zeigt
  hooks/               Ereignisse nach dem Speichern: Ein Service feuert, andere Bereiche hören zu (ohne Import)
  detach/              Context für das, was nach dem Speichern folgt, und für Speichern und Übernehmen in den Speicher zusammen:
                       endet nicht mit der Anfrage, sondern nach eigener Frist
  textcheck/           Zeichen, die die Datenbank oder eine einzeilige Angabe nicht verträgt
  site/                Seiteneinstellungen (Seitentitel, Banner, Favicon), Admin-Bereich „Darstellung“; Link zum Quellcode in
                       der Fußzeile, Admin-Bereich „AGPL“
  templaterules/       Prüfungen, die Theme-Templates bestehen müssen (keine Formulare, keine Aktion in
                       Tag- oder Attributnamen; `CheckCallContexts`: ein Block in einem Attributwert, `<style>`, `<title>` oder Kommentar
                       verlässt diese Stelle nicht), gemeinsam für Seiten (web) und Mail-Layout (mail), dazu
                       der Status des Mail-Layouts für Admin → Darstellung; ohne Bezug zu Seiten oder Mails
  theme/               Theme-Ordner (THEME_DIR): Themes suchen, Wahl speichern, theme.css und Assets des
                       aktiven Themes, Karte „Theme-Ordner“ unter Admin → Darstellung (Renderer fragt
                       PageTheme je Seite); importiert site, das die Karte als Funktion bekommt
  messages/            Oberflächentexte für den Go-Code: messages.Text/TextWith lesen die Meldungen aus
                       web/templates/messages; TestMessageKeys prüft Schlüssel und Nutzung
  sampledata/          Testkonten (einige Orga-Konten mit Keycloak verknüpft), Beispiel-Events, Beispiel-Location mit Sitzplan, Beispiel-Turniere
                       und erklärende News für das Dev-System (APP_SAMPLE_DATA): Ablauf (sampledata.go), Text der News
                       (welcome.go), sonst je Bereich eine Datei (sampleevent.go, samplelocation.go …)
web/
  web.go               Template-Renderer
  template_functions.go Funktionen, die Templates aufrufen können: allgemeine und solche fürs Layout, Seitentitel
  template_sets.go     Template-Sets: eingebaute und die des Themes, gesperrte Dateien, geschützte Blöcke, Rückfall
  template_rules.go    Prüfung der Templates eines Themes, bevor sie benutzt werden
  menu.go              Menüs: Einträge mit Rechten, gefiltert für den Betrachter (`IsVisibleTo`)
  static.go            statische Dateien: embed, Versionen (staticURL), main.css gebündelt, Cache-Header
  errors.go            Fehlerantworten (UserError: Meldung für den Nutzer, sonst 500 + Log)
  request.go           IDs aus dem Pfad, Seitennummer, Blättern (Pagination), Listen-Adressen (ListURL)
  editor.go            Markdown-Editor (Daten fürs Template, Live-Vorschau)
  flash.go             Flash-Meldungen (nach Redirect) und HTMX-Toasts
  form.go, load.go     ungültiges Formular beantworten, Stand eines Formulars, Datensatz zur Adresse laden
  formats.go           Datum, Uhrzeit und Beträge für Formulare und Meldungen
  viewer.go            was Layout und Templates über den Betrachter wissen (`Viewer`)
  router.go            `Router`: Schnittstelle, über die jeder Bereich seine Routen registriert
  templates/           einzige Stelle mit deutschem Oberflächentext; templates.go bettet alles ein
    layouts/           Grundgerüst (base.html, mit den Meldungen für app.js als JSON)
    pages/             Vollständige Seiten (definieren "content")
    partials/          Fragmente, auch einzeln für HTMX-Antworten renderbar
    messages/          Meldungen für den Go-Code (*.tmpl, je Bereich eine Datei, gemeinsame in common.tmpl)
  static/
    css/               Design, siehe design.md
    js/htmx.min.js     htmx 2.0.11, lokal ausgeliefert (LAN ohne Internet!), daneben sein Lizenztext (htmx-license.txt)
    js/app.js          eigenes JavaScript: Toasts, Burgermenü, Editor-Toolbar,
                       Bild-Upload im Editor, Rückfrage bei ungespeichertem Text, Sortieren per Drag & Drop,
                       Pfeiltasten in der Bildansicht, Rückfragen im Dialog der Seite
    js/seating-editor.js  Sitzplan-Editor (nur auf der Editor-Seite geladen)
    img/seating-icons.svg Symbole der Sitzplan-Felder (SVG-Sprite)
test/e2e/              Integrationstests (Build-Tag e2e, `make e2e`), ein File je Bereich
  testdata/            Testdateien (Bilder mit EXIF usw.)
scripts/               Hilfsskripte: Schema-Fingerabdruck, ungenutzte CSS-Klassen, Link-Prüfung, Sprachprüfung,
                       Schichtprüfung (check-architecture), Lizenztexte (check-licenses), Prüfsummen der Basis-Images und Actions
                       (check-pins), Planprüfung (check-plan), Doku-Screenshots; container-image.sh (Image bauen und pushen),
                       publish-source.sh (Release auf GitHub), check-release-tag.sh und check-private-data.sh (Prüfungen vor jedem Push),
                       newer-release.sh (welche Version `:latest` bekommt),
                       check-published.sh (Vergleich danach) mit ihren Tests in publish_test.go und check_published_test.go
deploy/                Beispiele für den Betrieb (compose, .env), ziehen das Image von Docker Hub;
                       bunkerweb/ = Plugin-Ordner mit dem BunkerWeb-Template `respawn`, respawn-ui-template.json = dasselbe
                       Template für den Upload in der Weboberfläche, erzeugt aus dem Plugin-Ordner – nie von Hand ändern;
                       themes/signal = Beispiel-Theme; keycloak/ = Realm für den Dev-Stack
.gitea/workflows/      Gitea Actions: container-image.yaml baut das Image, publish-source.yaml veröffentlicht den Quellcode
.claude/               Regeln und Subagenten für Claude Code (rules/, agents/), siehe CLAUDE.md
docs/                  dieses Wiki
```

Die Liste der Migrationen steht unter [Datenbank](datenbank.md).

## Verdrahtung: internal/app

`internal/app` baut die ganze Anwendung zusammen: `app.New` öffnet die Datenbank, spielt die
Migrationen ein, richtet die Medienablage ein, lädt Seiteneinstellungen, die Keycloak-Einstellungen
(das Client-Secret wird mit `APP_SECRET_KEY` entschlüsselt; Keycloak selbst wird erst bei Bedarf
angesprochen), Artikel-Links und die Sponsoren-Leiste, baut den Template-Renderer und alle Handler und gibt einen fertigen
`http.Handler` zurück. Alle Dienste baut `buildServices` in `internal/app/services.go`. `cmd/server` kümmert sich nur noch um Signale und das
Herunterfahren (`main.go`) und um die Hintergrundaufgaben (`tasks.go`: Ticker und Discord-Gateway).

**Aufteilung `internal/app` ↔ `internal/server`:** `internal/app` baut Datenbank, Renderer und **alle Dienste**, jeden genau einmal, und
verdrahtet sie (`buildServices`, `wireServices` in `services.go`). Der Typ `Services` steht in `internal/server/services.go`, weil
`internal/app` dieses Paket importiert und nicht umgekehrt. `server.New` bekommt ihn mit `server.Dependencies` und baut darauf nur noch
Handler und Sitzungen, registriert die Routen (`areas.go`) und legt die Middleware darum (`middleware.go`). Die
Hintergrundaufgaben (`App.Run…`) arbeiten mit denselben Diensten.

**Hooks** (`internal/hooks`): Ein Dienst, der nach dem Speichern andere informiert, bietet einen Hook an; `wireServices` meldet die
Empfänger an. `Fire` läuft nach dem Commit, ruft die Empfänger nacheinander in der Anfrage auf und löst sie vom Browser: Wer die Seite
schließt, bricht keinen Abgleich ab. Zusammen haben sie fünf Minuten, ein Fehler steht nur im Log.

| Hook | Empfänger |
|---|---|
| `news.Service.Published` | `notifications.RequestRun` |
| `events.Service.Registered` | `notifications.QueueEventRegistration` |
| `support.Service.TicketChanged` | `notifications.QueueTicketMessages` |
| `payments.Service.PaymentChanged` | `notifications.QueueEventPayment` |
| `seats.Service.SeatChanged` | `notifications.QueueEventSeatChange` |
| `tournaments.Service.TeamChanged` | `notifications.QueueTournamentTeamChange` |
| `account.Service.BotRejected` | `security.RecordBotRejection` |
| `credentials.Service.PasswordChanged` | `passwordreset.InvalidateLinks`: offene Passwort-Links enden; `emailconfirm.EndAddressChange`: eine vorgemerkte Adresse ist verworfen |
| `credentials.Service.EmailChanged` (eigene Änderung, sofort oder mit dem Link, oder ein Login bzw. ein Passwort-Link übernimmt eine in Keycloak geänderte Adresse) | `emailconfirm.NotifyAddressChanged`: Hinweis an die alte Adresse |
| `keycloak.Service.SettingsChanged` | voller Lauf von `keycloaksync` |
| `discord.Service.LinkChanged`, `RoleMappingChanged`, `SettingsChanged` | `discordsync` (`wireDiscordSync`) |
| `site.Settings.PublicURLChanged` | `discord.Service.PublicURLChanged` |

Keine Hooks sind Funktionen, deren Antwort zählt: Die drei `Set…SwitchedOnListener` laufen **vor** dem Einschalten eines Kanals und brechen
es bei einem Fehler ab, `emailconfirm.SetConfirmedListener` liefert, ob Keycloak mitgezogen hat, und an der Antwort von
`emailconfirm.SetAddressChanger` (`credentials.ReplaceWithConfirmedEmail`) hängt, ob der Link einer neuen Adresse verbraucht ist oder weiter gilt.
Wiederholt sich „Verbindung nutzbar? → voller Abgleich → Warnung im Log“ (Keycloak- und Discord-Ticker, Discord-Hooks), nutzt `internal/app`
dafür `synchronizeIfUsable`.

**Hintergrundaufgaben und Herunterfahren** (`internal/app/background.go`): `app.BackgroundTasks` startet
Ticker mit `RunPeriodically(ersteVerzögerung, Abstand, Weck-Kanal, Aufgabe)` und Daueraufgaben wie den
Gateway mit `Go`; der Zeitplan aller Aufgaben steht an einer Stelle, `startBackgroundTasks` in `cmd/server/tasks.go`. `app.Serve` startet
den HTTP-Server und fährt bei Signal (Ctrl+C, SIGTERM) und ebenso bei einem Serverfehler (Port belegt)
geordnet herunter: erst nimmt der Server keine neuen Verbindungen an und laufende Anfragen dürfen bis
10 Sekunden fertig werden, dann enden die Hintergrundaufgaben – kein neuer Ticker-Lauf, der Gateway
verabschiedet sich bei Discord, ein laufender Durchlauf darf seine Schreibvorgänge bis 5 Sekunden lang
abschließen (sein Kontext wird erst danach abgebrochen). Erst danach schließt `App.Close` den Pool. Der
Screenshot-Server (`scripts/docs-screenshots/server`) nutzt denselben Weg.

Dieselbe Verdrahtung nutzen die Integrationstests: Sie bauen die App im Prozess und starten sie mit
`httptest` (siehe [Tests](tests.md)).

**Highscore-Ticker:** `cmd/server/tasks.go` ruft beim Start und dann jede Minute
`App.FinishExpiredHighscoreTournaments` auf. Das setzt Highscore-Turniere, deren Einreichzeit abgelaufen
ist, auf *beendet* und schreibt den Sieger ins Protokoll („automatisch“). Ob noch eingereicht werden darf,
prüft die App ohnehin an der Uhrzeit – der Ticker sorgt nur dafür, dass der Status stimmt.

**Keycloak-Ticker:** `cmd/server/tasks.go` startet eine zweite Schleife, die eine Minute nach dem Start (damit
ein gleichzeitig startender Keycloak-Container bereit ist) und dann alle 10 Minuten
`App.SynchronizeKeycloakAccounts` aufruft, den vollen Lauf von `keycloaksync.Synchronize`. Er holt nach, was
Einzelabgleiche verpasst haben (Keycloak war nicht erreichbar): Er löst verknüpfte Konten ohne Team-Rolle,
verknüpft fehlende Team-Mitglieder und nimmt manuelle Änderungen an den Respawn-Gruppen und am Status
verknüpfter Konten in Keycloak zurück. Ohne die Steuerung von Gruppen und Konten löst er nur und entfernt
die Gruppen. Ohne Keycloak-Anbindung tut er nichts;
beim Speichern der Keycloak-Einstellungen läuft er sofort einmal (Hook `keycloak.Service.SettingsChanged`).
Scheitert eine Anfrage zu einem Konto, einer Mitgliedschaft oder einer Gruppe, entscheidet `skipFailedEntry` mit `keycloak.OutageCheck`: Antwortet Keycloak auf eine einfache
Gegenprobe (`CountUsers`), kommt der Eintrag in Bericht und Log, und der Lauf macht mit dem nächsten weiter. Sonst endet er, ebenso bei der dritten
Zeitüberschreitung und bei einem Datenbankfehler (außer beim Verknüpfen und Lösen, dort zählt er nur für das eine Konto). Weil drei Zeitüberschreitungen genügen, kommen die
Konten vor den Gruppen dran: Eine Gruppe, die immer hängt, hält so keine Sperre auf. Lässt sich die Liste der Konten nicht lesen, lässt der Lauf die Konten aus und macht mit den Gruppen weiter. `updateAccount` überträgt ein Konto: Eine Sperre geht vorweg allein hinaus (`lockAccount`; lehnt Keycloak
das ab, weil es seinen eigenen gespeicherten Namen nicht mehr nimmt, zusammen mit dem Namen aus Respawn ohne die verbotenen Zeichen, `keycloak.MakeNameAcceptable`; so sperren auch Austritt und Löschen), danach alles zusammen, und lehnt Keycloak das ab (`keycloak.ErrAccountRefused`), noch einmal ohne
den Namen. Eingeschaltet wird ein Konto dabei nie allein, sondern nur zusammen mit seiner richtigen Adresse. Einzelabgleiche nutzen dieselben Helfer.
Die drei Handaktionen (übertragen, übernehmen, Passwort-Kopien löschen; `transfer.go` in `internal/credentials`) entscheiden in `skipFailedAccount` genauso: ein Konto überspringen oder bei einem Ausfall
enden. Hat der Browser abgebrochen, enden sie auch, das gilt aber nicht als Ausfall.
Einzelabgleiche (`SyncUser`, `SyncRole`, `RemoveRoleGroup`, `SyncTeamMembership`) kommen aus HTTP-Anfragen und warten nie auf
einen laufenden vollen Lauf: `syncgate.Gate` merkt sie vor, der Lauf arbeitet sie am Ende unter derselben
Sperre ab (auch nach einem Fehler) – mit eigenem Kontext ohne Abbruch durch den Browser und einer Minute
Zeitgrenze je Abgleich. Ist kein Lauf aktiv, laufen sie sofort, noch in der Anfrage. `SyncUser` nimmt die
Gruppen-IDs aus der Datenbank und legt nur fehlende Gruppen an; Aufräumen, Umbenennen und Übernehmen der
Gruppen bleibt dem vollen Lauf und `SyncRole`. Nur `PrepareUserDeletion` wartet auf einen laufenden Lauf:
Das Konto muss in Keycloak deaktiviert sein, bevor es gelöscht wird, sonst lehnt Respawn das Löschen ab. Danach sperrt
`FinishUserDeletion` es noch einmal, weil ein Abgleich es dazwischen entsperrt haben kann – vorgemerkt wie ein Einzelabgleich. Es bekommt die Verknüpfung, die die Zeile beim Löschen hatte
(`auth.Store.DeleteUser` gibt sie zurück): Ein Team-Mitglied kann erst nach dem Laden verknüpft worden sein. Gehört das Keycloak-Konto inzwischen einem neuen Respawn-Konto, bleibt es an.
Wird das Konto doch nicht gelöscht, schaltet `RestoreAfterRefusedDeletion` es wieder ein, aber nur, wenn `PrepareUserDeletion` es eingeschaltet vorgefunden hat
(oder als unbestätigte Registrierung, die jemand währenddessen bestätigt haben kann).
**Was eine Absage von Keycloak bedeutet** (`refusals.go`): Eine 400 mit einer Kennung `invalidPassword…` ist ein abgelehntes Passwort (`PasswordPolicyError`), eine mit `field` ein
abgelehnter Wert (`ErrAccountRefused`, bei Vor- oder Nachname `NameRefusedError`). Jede andere 400 gilt als Ausfall (`ErrUnavailable`), auch ein Fehler der Datenbank oder des LDAP hinter Keycloak und die
Seite eines Proxys. `internal/credentials` übersetzt sie in eigene Werte (`ErrPasswordRejected`, `ErrAccountRefused`, `NameRefusedError`); beim Ändern der Adresse ist es nie der Name im Formular, sondern der gespeicherte.

**Discord:** `app.New` lädt die Discord-Einstellungen (Bot-Token und Client Secret werden mit
`APP_SECRET_KEY` entschlüsselt; Discord selbst wird erst bei Bedarf angesprochen) und verdrahtet die
Hooks von `discord.Service` mit `discordsync` (`wireDiscordSync`):
`LinkChanged` (Verknüpfung neu oder gelöst → altes Discord-Konto verliert die Rollen, neues wird
abgeglichen), `RoleMappingChanged` (nicht mehr zugeordnete Discord-Rollen allen nehmen, dann voller
Lauf) und `SettingsChanged` (voller Lauf). Die Hooks laufen synchron in der Anfrage
(die Seite nach dem Speichern zeigt den abgeglichenen Stand), aber erst nach dem Freigeben der Sperre der
Einrichtungsschritte (`updateMutex`, Reihenfolge speichern → entsperren → abgleichen, `unlockUpdate`) und
mit eigenem Kontext (`detach.FromRequest`, 5 Minuten Zeitgrenze): Ein abgebrochener Browser beendet den
Abgleich nicht mehr, und er wird nicht als „fehlgeschlagen“ verbucht. Einzelabgleiche aus Anfragen
(`SyncUser`, `RemoveMember`, `RemoveDiscordRoles`) warten wie bei Keycloak nie auf einen laufenden vollen
Lauf (`syncgate.Gate`, vorgemerkt und am Ende des Laufs nachgeholt); Gateway-Ereignisse (`CorrectMember`,
`MemberLeft`) und volle Läufe warten. `cmd/server/tasks.go` startet dazu drei Aufgaben:

- **Discord-Gateway** (`App.RunDiscordGateway` → `discord.Service.RunGateway`): hält den Bot online, solange die
  Anbindung an ist, reicht Ereignisse an `discordsync` weiter und baut die Verbindung nach dem Speichern unter
  Admin → Discord neu auf. Beim Herunterfahren schließt er die Verbindung sauber (bis 5 Sekunden, siehe
  oben).
- **Benachrichtigungs-Ticker jede Minute** (`App.RunNotificationTasks`, sofort nach dem Start): alte Tokens
  und Versandzeilen von `emailconfirm` und `passwordreset` sowie nie bestätigte Konten löschen (auch ohne aktiven
  Kanal), fällige geplante Rundmails senden, Turnierstarts, nächste Spiele, geöffnete Platzwahl und neue News erkennen,
  die Warteschlange je Kanal versenden, alte Einträge löschen (`notifications`).
- **Discord-Abgleich alle 10 Minuten** (`App.SynchronizeDiscordMembers`, erster Lauf eine Minute nach dem
  Start): voller Lauf von `discordsync.Synchronize`. Einen Fehler zu einem Mitglied meldet er und macht weiter, solange `hasDiscordFailed` nicht sagt, dass Discord
  insgesamt ausgefallen ist (keine Antwort, 429, ungültiger Token oder auch der Server nicht lesbar).

Ausgeschaltet tun alle drei nichts.

**Zahlungs-Ticker:** `cmd/server/tasks.go` ruft beim Start und dann jede Minute `App.RunPaymentTasks` auf
(`payments.Service.RunOpenPaymentChecks`). Er schaut höchstens 20 offene Zahlungen (`created`, `pending`) bei
PayPal nach, die seit einer Minute nicht geprüft wurden: bestätigte Orders, deren Zahler nicht zurückkam,
schließt er mit denselben Prüfungen wie der Rückweg ab (`completeBehindGate`), und Captures, die PayPal später
entschieden hat, übernimmt er. Zahlungen, die älter als 72 Stunden sind, solche aus dem anderen
Modus und solche, deren Capture PayPal nicht kennt, schaut er nur stündlich an (`rareCheckInterval`). Die letzten kennzeichnet er für die Orga
(`is_capture_unknown`). Ausstehende Zahlungen (`pending`, PayPal hält das Geld) gibt er nie auf –
sonst könnte dieselbe Anmeldung ein zweites Mal bezahlen.

**Aufgeben:** Eine Zahlung auf `created` kann schon abgebucht sein, ohne dass Respawn es weiß. Deshalb fragt der Ticker PayPal, bevor er sie aufgibt.
`decideOpenPaymentStep` entscheidet, was ohne Nachfrage geht, `followOrder` und `handleMissingOrder`, was aus der Antwort folgt:

| Zahlung auf `created` | Was geschieht |
|---|---|
| ohne Order-ID | nach 10 Minuten aufgegeben, bezahlen konnte dort niemand |
| Sandbox-Zahlung, Live eingestellt | aufgegeben, kein echtes Geld |
| Live-Zahlung, Sandbox eingestellt | wartet ohne Obergrenze; nur das Live-System kennt die Order |
| Order `COMPLETED` | übernommen (`adoptCapture`), wie alt sie auch ist |
| Order `COMPLETED` ohne Abbuchung, oder das Übernehmen scheitert | offen, wie alt sie auch ist: Dort ist Geld im Spiel |
| Order `VOIDED` oder unbekannt (404) | aufgegeben |
| Order `APPROVED` | bis 72 Stunden abgebucht, danach aufgegeben. Kommt die Person vorher selbst zurück, bucht der Rückweg ohne Blick auf das Alter ab |
| Order noch nicht bestätigt | bis 72 Stunden offen, danach aufgegeben |
| PayPal weist die Abfrage ab (`ErrRejected`) | bis 72 Stunden offen, danach mit Warnung aufgegeben |
| PayPal antwortet nicht (`payPalOutage`) | offen. Ist sie älter als 30 Tage, holt jeder gescheiterte Blick zur Gegenprobe ein neues Token (`isOrderLost`). Gelingt das einen Tag lang jedes Mal (`unshownOrders`), gilt die Order als verloren: mit Warnung aufgegeben |

Ohne die Gegenprobe gäbe ein Server, der nach Wochen ohne Netz startet, alle alten Zahlungen auf, und ohne den ganzen Tag genügte dafür eine kurze Störung
beim ersten Blick. Den Tag merkt sich nur der Speicher, nach einem Neustart beginnt er von vorn. Scheitert schon das Token, ist das immer ein Ausfall und nie eine
Aussage über die Order (`newTokenError`), auch bei 403 oder 404.

Ob eine aufgegebene Zahlung ohne Capture-ID sicher nicht abgebucht wurde, steht nirgends. Der Rückweg (`returnFlash`) sagt deshalb bei jeder nur, dass Respawn von keiner
Abbuchung weiß, und schickt zuerst zu PayPal. Ein Merkmal in der Datenbank lohnt dafür nicht: Die Meldung sieht nur, wer den Rückweg einer aufgegebenen Zahlung öffnet, und bei
älteren Zeilen fehlte es. Eine entschiedene Zahlung zeigt ihren Ausgang auch, wenn PayPal ausgeschaltet ist.

Der Rückweg wendet im anderen Modus dieselbe Regel an (`completeInTx`). Welcher Modus gilt, sagt der Client, der PayPal fragt (`Client.IsSandbox`), nicht die
Einstellung: Stellt jemand mitten in einer Runde um, fragte sie sonst das falsche System, bekäme 404 und gäbe die Zahlung auf.

Eine Zahlung, an der gerade ein Rückweg oder eine Erstattung arbeitet, lässt er für die nächste Runde
stehen. Den „Letzten Fehler“ löscht am Ende nur eine Runde, in der PayPal geantwortet hat und kein Blick auf eine offene Zahlung gescheitert ist;
eine gelungene Abbuchung löscht ihn sofort, scheitert in derselben Runde ein anderer Blick an PayPal, steht er danach wieder da.
Scheitert der Blick auf eine Zahlung, protokolliert er das, merkt sie als geprüft (sie rückt ans Ende) und macht mit den anderen weiter.
Das gilt auch, wenn PayPal nicht brauchbar antwortet (`payPalOutage`: keine Verbindung, 5xx, 429, unlesbare Antwort, abgelehnte Zugangsdaten), denn
das kann an dieser einen Order oder Abbuchung liegen. Nach dem zweiten solchen Ausfall einer Runde (`maxOutagesPerRound`) warten die übrigen offenen Zahlungen auf
die nächste. Gezählt wird je Runde und nicht in Folge: Hängt nur das Abbuchen, liegen Antworten dazwischen, und jede hängende Abbuchung hält das
Event bis zu 20 Sekunden gesperrt. Bricht das Herunterfahren die Runde ab (nach 5 Sekunden, siehe `app.Serve`), hält sie zu der Zahlung, an der
sie gerade war, weder Blick noch Fehler fest. Ohne eingerichtetes PayPal tut er nichts. Respawn hat **keine Webhooks** – der Ticker
ersetzt sie, damit der Server für PayPal nicht aus dem Internet erreichbar sein muss.

**Späte Abbuchungen:** Lief eine Abbuchung in die Zeitüberschreitung und passt die Zahlung beim nächsten Blick nicht mehr, wird
sie `not_captured` – und PayPal kann die erste Abbuchung danach noch ausführen. Den Platz, den die offenen Zahlungen in der
Runde übrig lassen, bekommen deshalb die Zahlungen in `not_captured` (`watchNotCaptured`, `service_late_captures.go`): alle
10 Minuten ein Blick auf die Order, bis einer mindestens 24 Stunden nach der Absage liegt (`ListNotCapturedToWatch`). Ob
Respawn je versucht hat abzubuchen, merkt es sich nicht; so ist auch ein Absturz mitten in der Abbuchung abgedeckt. Hält PayPal
Geld (`Capture.HoldsMoney`), wird die Zahlung `expired` mit Capture-ID, also „Geld eingezogen“ für die Orga. Anmeldung und
Platz bleiben, wie sie sind. Hier zählt auch ein gescheiterter Blick als Blick: Eine Order, zu der PayPal nie antwortet, stünde
sonst für immer vorn. Der erste Ausfall beendet die Suche für diese Runde. Zwei Ausnahmen zählen nicht als Blick, weil es der letzte sein könnte und dann
niemand von dem Geld erführe: `errCaptureNotSaved` (PayPal hält Geld, nur das Speichern scheiterte) und ein Ausfall, nachdem schon die offenen Zahlungen
gezeigt haben, dass PayPal ganz ausgefallen ist (`checkFindings.isPayPalDown`: mindestens ein Ausfall und keine Antwort in dieser Runde).

**Was der Status einer Abbuchung bedeutet,** entscheidet nur `applyCapture` (`service_complete.go`), für Rückweg und Ticker gleich.
`REFUNDED` und `PARTIALLY_REFUNDED` kommen vor, wenn die Orga direkt in PayPal erstattet hat, bevor Respawn die Zahlung verbucht hatte:
ganz erstattet wird `refunded` ohne Hook und ohne Mail, teilweise erstattet wird `completed` mit `has_unexpected_amount`.

**Erstattungen direkt in PayPal:** Nach dem Verbuchen fragt der Ticker nicht mehr nach einer Zahlung. Was die Orga danach im PayPal-Konto erstattet, liest
`paypal.Client.LookUpRefunds` erst auf Anfrage: Die Order nennt unter `payments.refunds` jede Erstattung mit ID, Status und Betrag, auch die von Hand
gemachten (nachgemessen in der Sandbox im Dezember 2026). Für wen eine war, sagt PayPal nicht. `newRefundPicture` rechnet deshalb: Erstattungen, deren ID an keinem Anteil
steht, minus das, was schon ohne ID eingetragen ist, ergibt den **nicht zugeordneten Betrag**. Zwei Wege nutzen ihn:

- **Eintragen** (`PreviewPayPalRefund`, `RecordPayPalRefund`): ein Teil für die gewählte Person mit Betrag, alles für alle noch bezahlten Personen, bei „Geld
  eingezogen“ die ganze Zahlung ohne Hook und ohne Mail. Eingetragen wird höchstens, was die Seite angekündigt hat; hat sich PayPals Antwort geändert, kommt
  `ErrRefundsChanged`. Die Refund-ID wird nicht gespeichert, weil eine Erstattung mehrere Personen betreffen kann. Route und Seite liegen in `events`
  (`admin_paypal_refund.go`), weil `payments` die Turniere nicht kennt.
- **Erstatten** (`refundAtPayPal`): Vor dem Überweisen dieselbe Frage. Ist etwas nicht zugeordnet, auch wenn es noch läuft, überweist Respawn nichts
  (`UnassignedRefundError`). Sonst bekäme der Zahler das Geld doppelt, denn PayPal nimmt weitere Erstattungen an, solange genug übrig ist. Steht die
  zurückgelieferte Refund-ID schon vorher in der Liste, hat PayPal nur eine alte Antwort wiederholt (`RefundResult.IsRepeated`), und Meldung und Log sagen es.

Beide fragen hinter der Schranke der Zahlung (`enterGate`), aber bevor sie einen der zwei Transaktionsplätze nehmen (`takeTransactionSlot`): So hält ein langsames
PayPal keine Zahler auf. Verglichen wird erst unter der Sperre mit den dort gelesenen Anteilen. Meldet PayPal „teilweise erstattet“ ohne eine Erstattung zu nennen, ist der
Betrag unbekannt und nie 0. „Erstatten“ geht dann nur weiter, wenn Respawn für die Zahlung selbst schon erstattet hat, denn das erklärt den Status. Eine
weitere Erstattung von Hand fiele in diesem Fall nicht auf.

**Zahlungen:** `app.New` lädt die PayPal-Einstellungen (`paypal.Load`, Secret mit `APP_SECRET_KEY`
entschlüsselt; `config.PayPalBaseURL` lenkt API und Checkout-Link in Tests auf `paypaltest`, wird aber nicht
aus der Umgebung gelesen) und baut `payments.Service` mit der öffentlichen Adresse und dem Seitentitel.
Der Hook `payments.Service.PaymentChanged` meldet abgeschlossene und erstattete Zahlungen nach dem Commit an
`notifications.QueueEventPayment` (Mails „Zahlung eingegangen“ an den Käufer, „Dein Eintritt wurde bezahlt“ an jede andere bezahlte Person,
„Zahlung erstattet“ an die erstattete Person und „Erstattung an dich“ an den Käufer, Thema `events`;
Kanäle E-Mail und Push). Die Warteschlangenzeile trägt nur die ID der Zahlung bzw. des Anteils
(`event_payment_id`, `event_payment_share_id`), den Text baut die Nachricht beim Senden; eine Zeile ohne
passende ID gilt als überholt.
Abbuchen (Capture) und Erstatten laufen **in** einer Transaktion. Sperrfolge: Zahlung `FOR UPDATE`, dann das
Event `FOR NO KEY UPDATE` (serialisiert Abschlüsse desselben Events, blockiert aber keine neuen Anmeldungen),
dann die Anmeldungen aller Personen der Zahlung `FOR UPDATE`, **aufsteigend nach Nutzer-ID** (gleiche Folge
überall, sonst verklemmen sich zwei Zahlungen mit denselben Personen). Unter der Sperre der Zahlung ändern sich
die Anteile ohne eigene Sperre. So entscheiden Platzgrenze (für alle Personen zusammen) und Abbuchung
gemeinsam: Passt eine Person nicht, wird für niemanden abgebucht. Der eindeutige Teilindex
`event_payment_shares_one_successful_idx` verhindert eine zweite erfolgreiche Zahlung je Anmeldung.

**Sperren und Vorfälle:** Jedes Paket mit Zählern, die jemanden abweisen, nennt sie in `Limiters()` (`account`, `secondfactor`, `emailconfirm`,
`passwordreset`, `payments`, `tournaments`); `internal/server/areas.go` meldet sie beim `security.Service` an, der sie in die
`ratelimit.Registry` aus `app.New` einträgt. Ein Zähler meldet eine Sperre **einmal** – die Login-Zähler beim Erreichen der Grenze, die
übrigen bei der ersten Ablehnung –, der Service schreibt sie als Vorfall. Als Bot abgewiesene Registrierungen kommen über
den Hook `BotRejected` von `account.Service` (verdrahtet in `internal/app/services.go`), CSP-Verstöße aus `handleCSPReport`
(verdrahtet in `internal/server`).
Gespeichert wird in der Anfrage, aber mit eigenem Kontext: Wer die Verbindung gleich nach dem Absenden schließt, bleibt
so nicht aus der Liste. Scheitert das Speichern, steht nur eine Warnung im Log, die Anfrage läuft weiter.
`App.RunSecurityTasks` läuft beim Start und jede Minute: Es schreibt, wie viele Vorfälle über der Grenze lagen (eine Zeile
je Art und Stunde), und löscht alte und überzählige Zeilen.

**Gerade aktiv:** Die Middleware `countActivity` (`internal/server/activity.go`) steht in der Kette hinter den Sitzungen
und trägt jeden ohne Fehler beantworteten Aufruf in den `activity.Tracker` ein: ein angemeldetes Konto mit seiner ID (bei
einer Nutzer-Übernahme die echte Person), alle anderen als Gast. Nicht gezählt werden `/static/`, `/theme/assets/`, die
Dateien der installierten App, `/healthz` und `/csp-report`. Der Tracker kennt nur Zeitpunkte je ID bzw. je Hash, keine
Adressen und keine Seiten, schreibt nichts in Datenbank oder Log und beginnt nach einem Neustart bei null; die Zahlen sind
deshalb eine Näherung (zwei Besucher hinter einer Adresse mit gleichem Browser zählen einmal).

**Admin → Übersicht:** `internal/overview` setzt die Karten zusammen. Jede Quelle nennt ihre Rechte; `Service.Cards`
lässt aus, was der Betrachter nicht sehen darf, und lädt es gar nicht erst. Eine Karte enthält nur Zahlen und Zustände
– keine Einstellungen, keine Geheimnisse und von einem Fehler nur den Zeitpunkt, nie den Text (der steht auf der Seite
der Anbindung). Ein nicht lesbares Geheimnis zeigt die Karte vor „an“ und „aus“ und nennt die Anbindung in der Karte
„System“. Die Seite lädt die Karten alle 30 Sekunden per HTMX (`admin_overview_cards`, `no-store`).

**Bekannte Zugangsdaten:** Den veröffentlichten `APP_SECRET_KEY` lehnt `config.Load` im Betrieb ab, bevor die Datenbank angefasst wird. Vor den
übrigen warnt `internal/security` (`known_credentials.go`): beim Start im Log, unter Admin → Sicherheit und auf der Karte „Sicherheit“.
`internal/app/known_credentials.go` übergibt dafür nur Antworten und eine Funktion, nie einen Wert, und nur im Betrieb. `security` importiert deshalb weder
`keycloak` noch `sampledata`. Aktive Testkonten und Client-Secret werden bei jedem Aufruf neu nachgesehen, das Passwort der Datenbank steht seit dem Start fest.

**Gemeinsame Adresse:** `internal/security` (`shared_address.go`) sieht bei jedem Aufruf der Seite und der Karte in `sessions` nach, von welchen Adressen die zuletzt angemeldeten Konten kamen. Es meldet, wenn fast alle dieselbe haben
oder mehrere eine vertraute (`APP_TRUSTED_PROXIES`). Was vertraut ist, entscheidet `clientip.IsTrusted`, dieselbe Funktion wie bei jeder Anfrage. Was nur die App weiß (Start, eigene Adressen, vertraute Proxys), übergibt
`internal/app/shared_address.go`, nur im Betrieb. Eine Ursache (`SharedAddressCause`) wählt den Text im Template.

**Benachrichtigungs-Kern:** `internal/notifications` erkennt jedes Ereignis **einmal** und stellt es je
Empfänger und Kanal zu. Die Regeln stehen im Paketkommentar (`notifications.go`); kurz:

- **Erkennung:** Der Turnier-Scan findet Turnierstarts und nächste Spiele und merkt sie in
  `notification_tournament_announcements`/`notification_match_announcements`. `support.Service` meldet jede
  gespeicherte Änderung (neues Ticket, Antwort des Autors, Antwort des Teams, Zuweisung – nie interne Notizen)
  nach dem Commit über `TicketChanged` → `QueueTicketMessages` (verdrahtet in `internal/app`).
  `events` meldet neue Anmeldungen (eigene und durch die Orga, keine Statuswechsel) an
  den Hook `Registered` → `QueueEventRegistration` (verdrahtet in `internal/app`), `payments`
  abgeschlossene und erstattete Zahlungen über `PaymentChanged` → `QueueEventPayment` (verdrahtet in
  `internal/app`), `seats` Plätze, die die Orga ändert, über `SeatChanged` → `QueueEventSeatChange`
  (verdrahtet in `internal/app`). Öffnungen der Platzwahl findet der Scan selbst und merkt sie in
  `notification_seat_selection_announcements`, ebenso neu veröffentlichte News (`service_news.go`, höchstens 24 Stunden
  alt) in `notification_news_announcements`; `news.Service.Published` weckt ihn dafür über `RequestRun` sofort. `tournaments` meldet ein vom Kapitän aufgelöstes Team, ein
  entferntes Mitglied und ein übergebenes Kapitänsamt (`TeamChange`, `team_change.go`) an
  den Hook `TeamChanged` → `QueueTournamentTeamChange` (`service_team_changes.go`, verdrahtet in
  `internal/app`; Regel 12 im Paketkommentar). Betroffene sind die Mitglieder, nie der Handelnde; die
  Orga löst (noch) nichts aus. Die Nachricht wird erst beim Versand aus dem aktuellen Stand gebaut und als
  „überholt“ verworfen, wenn sie nicht mehr stimmt. Je Empfänger, Turnier und Kanal wartet höchstens eine
  Nachricht dieser drei Arten: Eine neue Änderung ersetzt die wartende (`queueTeamChangeInTx`), sonst könnten
  zwei Konten die Warteschlange füllen. Es zählt der Zeitpunkt der Änderung (`TeamChange.ChangedAt`), nicht der
  des Einreihens. „Aufgelöst“ und „entfernt“ tragen den Teamnamen in `notification_messages.team_name` und kommen auch an,
  wenn es das Team nicht mehr gibt. „Neuer Kapitän“ ist ohne Team überholt. So importieren `support`, `events`, `payments`, `seats` und `tournaments` den Kern
  nicht.
- **Auffächern:** je Empfänger eine Zeile in `notification_messages` je aktivem Kanal, dessen Schalter die Art
  wollen. Kanal-Posts (Ticket-Kanal, News-Kanal, Turnier-Ankündigung) sind Discord-eigene Arten ohne Empfänger.
  In die Warteschlange führt nur `queueMessagesInTx`: Die Transaktion sperrt erst den Gegenstand und prüft, ob es ihn noch
  gibt, trägt die Ankündigung ein und sperrt dann alle Empfänger in einem Schritt. Wer inzwischen gelöscht ist, fällt
  weg, die anderen bekommen ihre Nachricht.
- **Zustellung:** Jede Zeile trägt ihren Kanal (`discord`, `email`, `push`) und geht an den Zusteller dieses Kanals –
  eine kleine Schnittstelle in `delivery.go`. Ein weiterer Kanal braucht nur einen neuen Zusteller. Zeilen
  eines Kanals ohne aktiven Zusteller werden nie abgeholt.
- **Baseline:** Wird ein Kanal oder eine Art eingeschaltet, verschiebt der Kanal den Zeitpunkt in
  `notification_settings` (`MoveBaseline`, über `discord.Service.SetNotificationsSwitchedOnListener`,
  `mail.Service.SetSwitchedOnListener` und `webpush.Service.SetSwitchedOnListener`); was gerade läuft, gilt dann als angekündigt. Die Baseline gilt für
  alle Kanäle gemeinsam: Vorher reiht `MoveBaseline` (unter derselben Sperre wie ein Lauf) noch ein, was für
  die schon aktiven Kanäle fällig ist (Turniere, News, geöffnete Platzwahl) – ein Turnier, das Sekunden vor dem
  Einschalten des Mailservers begonnen hat, erscheint so trotzdem auf Discord, per Mail kommt keine alte Ankündigung.
  Den neuen Zeitpunkt und das Laufende vermerkt sie in einer Transaktion. Was danach beginnt, kündigt der nächste Lauf auf
  allen Kanälen an. Scheitert das Vermerken, bleibt der Kanal aus.
- **E-Mail:** nur an aktive Konten mit bestätigter Adresse (`users.email_confirmed_at`), geprüft beim Einreihen
  und beim Versand; Links aus der öffentlichen Adresse (Admin → Darstellung, fehlt sie, wartet die Mail).
  Bestätigungsmails für Adressen schickt `emailconfirm` direkt im Request (der Link ist ein Geheimnis, das
  die Warteschlange nicht speichern darf).
- **Weck-Signal:** Nach dem Einreihen gibt der Kern ein nicht blockierendes Signal auf einen gepufferten Kanal
  (Größe 1). Die Ticker-Schleife in `cmd/server/tasks.go` wartet zusätzlich auf `App.NotificationTaskWakeups()`
  und ruft `RunNotificationTasks` dann sofort auf. Die Integrationstests rufen `RunNotificationTasks` und
  `SynchronizeDiscordMembers` direkt auf und starten den Gateway selbst.

`emailconfirm` meldet eine bestätigte Adresse über `SetConfirmedListener` an
`credentials.ConfirmEmailInKeycloak` (schaltet das bei der Registrierung gesperrt angelegte Keycloak-Konto
eines Team-Mitglieds frei bzw. verknüpft ein Mitglied, das erst jetzt dazukommen darf). Das läuft auch ohne den Browser zu Ende: Die Bestätigung ist schon gespeichert, und ohne Steuerung holt
niemand sie in Keycloak nach. Die öffentliche Adresse meldet `site` über `PublicURLChanged` an `discord`.

**Keycloak-Konten, die gerade gelöst werden:** Eine Änderung in Keycloak liest das ganze Konto und schreibt es ganz zurück, auch das Aktiv-Flag. Der Abgleich arbeitet unter `syncgate`,
Bestätigen, Ändern der Adresse und „Nutzer übertragen“ nicht. Sie könnten ein Konto also wieder einschalten, das der Abgleich eben gesperrt hat. Deshalb rufen sie danach `keycloaksync.DisableIfReleased` auf
(`internal/keycloaksync/abandoned_links.go`), auch nach einem Fehler, denn vielleicht fehlt nur die Antwort. Das hilft nur bei gelösten Konten: Hebt eine Adressänderung so die Sperre eines Mitglieds auf, berichtigt es mit Steuerung spätestens der nächste Lauf, ohne sie niemand
([Bewusst offen](sicherheit.md#bewusst-offen)). Gehört das Keycloak-Konto niemandem mehr, sperrt `DisableUnlinked` es und sieht danach noch einmal nach,
ob es genau dann jemand bekommen hat. Wechselt die Verknüpfung, bevor ein neues Passwort irgendwo steht, entscheidet `internal/credentials` mit dem neuen Stand noch einmal (`withCurrentLink`, `ResetPasswordOfKeycloakUser`). Hat
Keycloak es schon, wird es dann auch hier gespeichert (`auth.Store.FollowKeycloakPassword`), sonst gälte nach dem Lösen das alte. Eine neue eigene Adresse hat Keycloak in dem Moment schon: Es bekommt erst die alte
zurück (`restoreEmailInKeycloak`), dann entscheidet `withCurrentLink` ebenso neu.

## Middleware-Kette

`internal/server/areas.go` registriert die Routen aller Pakete, je Thema eine Methode (Inhalte, Events, Anbindungen, Darstellung,
Konten und Administration) und je Paket `NewHandler(…).Register(…)`. `server.New` legt die Middleware aus
`internal/server/middleware.go` darum. Von außen nach innen:

1. **`securityHeaders`** (`internal/server/security.go`) – setzt auf jede Antwort die Content Security
   Policy (Skripte nur aus der eigenen Origin plus per Hash das eine Bootstrap-Skript in `base.html`),
   `X-Frame-Options`, `nosniff`, Referrer-, Permissions- und Cross-Origin-Opener-Policy. Verstöße meldet der Browser an
   `POST /csp-report`, die App schreibt sie als `csp violation` ins Log und als Vorfall unter Admin → Sicherheit. Ganz außen, damit auch die 403
   der CSRF-Prüfung und Panics die Header tragen.
2. **`http.CrossOriginProtection`** – CSRF-Schutz: lehnt nicht-sichere Anfragen fremder Origins ab
   (Header `Sec-Fetch-Site`/`Origin`, Go ≥ 1.25). Deshalb braucht kein Formular ein CSRF-Token.
   `/csp-report` ist ausgenommen, weil Browser Berichte ohne brauchbaren `Origin` senden.
3. **`clientip.Middleware`** – ermittelt die Besucher-IP (bei vertrauten Proxys aus `X-Forwarded-For`,
   `APP_TRUSTED_PROXIES`) und legt sie in den Kontext; Abruf mit `clientip.From(r)`, ohne Anfrage mit `clientip.FromContext(ctx)`.
4. **`limitRequestBody`** – begrenzt Anfragekörper auf 2 MiB (413 bei zu großem `Content-Length`,
   sonst `MaxBytesReader`). Ausgenommen sind nur die Upload-Routen aus der festen Liste
   `uploadRoutePatterns` (`internal/server/security.go`), die in `media.ParseUploads` ihre eigene Grenze
   haben; neue Upload-Routen müssen dort eingetragen werden (der Name der Route spielt keine Rolle).
5. **`logRequests`** – schreibt jede Anfrage mit Status, Dauer und Client-IP ins Log. Lange Werte kürzt erst der Logger selbst, für alle Zeilen
   (`limitLogValue` in `cmd/server/logger.go`).
6. **`recoverPanics`** – fängt Panics ab, schreibt sie mit Stacktrace ins Log (nie an den Browser) und
   antwortet mit 500 – nur, wenn der Handler noch nichts gesendet hat. Liegt innerhalb von
   `logRequests`, damit auch die abgebrochene Anfrage ihre Zeile im Request-Log bekommt.
7. **`sessions.Middleware`** – liest das Sitzungs-Cookie und hängt den angemeldeten Nutzer an die Anfrage. Die Dateien der
   installierten App (`webapp.IsAssetPath`) überspringen die Schritte 7 bis 10.
8. **`forbidStoring`** – setzt für Angemeldete `Cache-Control: no-store`, bevor der Handler läuft. Was für alle gleich ist (Bilder,
   Theme-Dateien, Favicon, Discord-Karte), überschreibt den Header selbst.
9. **`countActivity`** (`internal/server/activity.go`) – zählt Konten und Gäste der letzten Minuten für „Gerade aktiv“.
10. **`account.RequireCompleteProfile`** – schickt angemeldete Nutzer mit unvollständigem Profil (Konten aus
    einem Keycloak-Login) auf `/account/complete`; ausgenommen sind diese Seite, Abmelden, Übernahme
    beenden, der Link aus der Bestätigungsmail (`/account/confirm-email`), `/static/`, `/media/`, `/favicon.ico`, `/healthz`
    und `/csp-report`.
11. **Sperre eingeschränkter Events** (`internal/server/event_access.go`) – beantwortet jede Adresse unter
    `/events/{id}` mit 404, wenn die Person das Event nicht sehen darf oder es das Event nicht gibt
    (`internal/eventaccess`). Auf dem Rückweg von PayPal genügt es, wenn der Zahler der Order das Event sehen darf
    (`payments.Service.CanOrderPayerSeeEvent`). Sie ist selbst ein `http.ServeMux` und zerlegt Pfade damit wie der Router; alles
    andere reicht sie durch. Neue Routen unter `/events/{id}` sind ohne eigene Prüfung geschützt.
12. **Router** (`http.ServeMux`) – alles ohne passende Route bekommt die eigene 404-Seite.

Statische Dateien (`web/static.go`, eingebettet per `embed`) liegen nach dem ersten Zugriff im Speicher und
haben je eine **Version** (die ersten 16 Zeichen des SHA-256 ihres Inhalts). Templates verweisen nur über
`{{staticURL "css/main.css"}}` darauf (`/static/css/main.css?v=…`; eine unbekannte Datei bricht das Rendern ab,
`TestTemplatesUseKnownStaticFiles` prüft alle Verweise). Der Handler `web.Static` antwortet je nach Adresse:

- **mit der aktuellen Version:** `Cache-Control: public, max-age=31536000, immutable` – der Browser behält die
  Datei ein Jahr und fragt nicht nach. Nach einem Update ändert sich der Inhalt, damit die Version und die
  Adresse, und die neue Fassung kommt sofort.
- **ohne oder mit alter Version** (feste Adresse in JavaScript, eine Seite aus dem Browser-Cache): `no-cache`
  mit `ETag` – der Browser fragt bei jeder Nutzung nach und bekommt 304 ohne Inhalt, solange sich nichts
  geändert hat.

`css/main.css` wird beim Laden **gebündelt**: Jede Zeile `@import url("…") layer(…);` ersetzt `bundleStylesheet`
durch `@layer … { Inhalt der Datei }`. So lädt eine Seite ein Stylesheet statt vieler, und der Browser muss die
Seiten-Stylesheets nicht erst nach `main.css` entdecken. Die Einzeldateien bleiben unter `/static/css/…`
erreichbar. Das gilt auch im Dev-Modus: air baut bei jeder Änderung neu, und die geänderte Datei bekommt eine
neue Version, deshalb gibt es dort keinen Sonderweg mehr (früher `no-store`).

## Paketgrenzen

- `events` importiert `tournaments`, `teamplan` und `seats` (für Turnierliste, Teambereich und Platzwahl auf der
  Event-Seite) sowie `locations` – **nicht umgekehrt**. `tournaments`, `teamplan` und `seats` lesen die Event-Daten, die
  sie brauchen, selbst per SQL.
- Die Check-in-Kasse in `events` ändert Namen, Geburtsdatum und LAN-Card nur über `credentials` (wie `admin`
  und `account`), damit verknüpfte Konten in Keycloak und Discord folgen.
- `attendance` enthält Anmelde-Status und Regeln, die `events`, `tournaments`, `teamplan`, `seats`, `payments`, `dashboard`,
  `notifications`, `circulars` und `sampledata` gemeinsam brauchen – so muss dafür keines von `events` abhängen.
- `eventaccess` importiert nur `auth` und `database`; `events`, `support`, `payments`, `dashboard`, `server` und `sampledata` importieren es.
  `tournaments`, `teamplan` und `seats` brauchen es nicht: Ihre Adressen unter `/events/{id}` deckt die Sperre ab.
- `discord` importiert weder `discordsync` noch `notifications`: `discordsync` → `discord`,
  `discord/gateway`, `auth`; `notifications` → `discord`, `mail`, `webpush`, `events`, `news`, `seats`, `support`, `tournaments`, `payments`,
  `circulars`, `auth`; `emailconfirm` → `mail`, `auth`, `linktoken`, `ratelimit`, `detach` und `credentials` (nur dessen Fehlerwerte); `passwordreset` → `auth`, `mail`, `credentials`,
  `emailconfirm`, `linktoken`, `ratelimit`; `secondfactor` → `auth`, `keycloak` (nur für die Zahl der Konten ohne Code), `mail`, `ratelimit`, `secrets`, `detach`, `totp`, `readablecode` (`credentials`, `account` und `admin` rufen es auf, nie umgekehrt); `mail` → `auth`, `secrets`, `lasterror`, `ratelimit`, `templaterules`; `credentials` → `auth`, `keycloak`,
  `keycloaksync`, `discordsync`, `mail`, `secondfactor`, `totp`; `credentials`, `account`, `admin` und `userdeletion` rufen `discordsync` für Einzelabgleiche auf. Die Rückrichtung läuft über Hooks, die `internal/app`
  verdrahtet (wie bei `keycloak` und `keycloaksync`). `discord/gateway` kennt nur `buildinfo` (Adresse des Quellcodes für den User-Agent).
- `support` und `events` importieren weder ein Discord-Paket noch `notifications`; ihre Änderungen erreichen
  den Kern über die Hooks `TicketChanged` bzw. `Registered`. Weder `discord` noch `mail` importieren
  `notifications` (die Kanäle kennen die Themen nicht).
- `circulars` importiert `notifications` **nicht**: Es kennt nur die Schnittstelle `MailQueue`. Der Kern importiert
  `circulars` und erfüllt sie; weil jeder den anderen braucht, verbindet `internal/app` beide nach dem Bauen mit `circulars.Service.UseQueue`.
  Von `news` nutzt `circulars` nur die Regeln, wann eine News öffentlich ist (`PublishedCondition`, `StatusOf`) und wer sie vorher sieht
  (`CanSeeUnpublished`); umgekehrt importiert `news` kein `circulars`.
- `events` importiert `support` nur, um beim Löschen eines Events dessen Tickets vorher zu sperren
  (`support.LockForEventDeletionInTx`). Aus demselben Grund importiert `userdeletion` die Bereiche `payments`, `tournaments`,
  `support`, `news`, `articles`, `revisions`, `circulars` und `events`; `auth` bekommt die Sperren als Funktionen und kennt keinen davon.
- `events` importiert `payments` (Karte, Teilnehmerliste, Erstatten-Route, Löschschutz) – **nicht
  umgekehrt**; `payments` liest Event und Anmeldung selbst per SQL und importiert `paypal`, `seats` (Platz freigeben),
  `eventaccess`, `attendance`, `ratelimit`, `hooks`, `textcheck`, `database`, `auth`, `web` und `messages`. `paypal` importiert kein Zahlungs- oder Event-Paket, `paypaltest` kein
  internes Paket (so nutzen ihn auch die Unit-Tests von `paypal`).
- `management` importiert nur `auth` und `web`, keinen Fachbereich: Die Seiten der Verwaltung und ihre Rechte bekommt es von
  `internal/server` aus dem Menü (`managementPages`).
- `activity` und `buildinfo` importieren kein internes Paket (nur die Standardbibliothek).
- `overview` importiert die Dienste, deren Zustand es zeigt (`security`, `discord`, `webpush`, `mail`, `paypal`,
  `keycloak`, `notifications`, `theme`, `auth`, `activity`, `buildinfo`); keiner davon importiert `overview`, nur
  `admin`, `internal/server` und `internal/app` (baut den Dienst).
- `security` importiert nur `ratelimit`, `auth`, `web` und `messages`, keines der Pakete, die etwas melden; diese
  importieren `security` auch nicht. Nur `internal/server` und `internal/app` kennen beide Seiten.
- `tournaments/competition` importiert **kein internes Paket**, nur die Standardbibliothek. Die ganze
  Turnierlogik (Baum-Engine, Tabellen, Schweizer Paarung, Highscore) ist damit ohne Datenbank testbar;
  der Store übersetzt Datenbankzeilen in `competition`-Typen und zurück.

## Rechte und Rollen

- **Rechte** werden im Code definiert – jedes Feature meldet seine eigenen an, und sie erscheinen
  automatisch im Admin-Bereich unter *Rollen & Rechte*:
  ```go
  var PermCreate = auth.Define("news.create", messages.Text("news.permission_group"),
  	messages.Text("news.permission_create"), messages.Text("news.permission_create_description"))
  ```
  Wo sinnvoll, weist eine Migration das Recht der Rolle Orga zu.
- **Rollen** bündeln Rechte und stehen in der Datenbank. Ein Nutzer kann mehrere Rollen haben; seine
  Rechte sind die Vereinigung. Standardrollen: *Administrator* (alle Rechte, auch künftige; Systemrolle),
  *Orga* (frei anpassbar, gehört zum Team), *Teilnehmer* (keine Rechte; Systemrolle, Standard bei
  Registrierung). Bedienung: [Nutzer und Rollen](../orga/nutzer-und-rollen.md).
- **Routen schützen** mit dem Guard:
  - `guard.RequireAdmin(fn, perms...)` – Admin-Routen: `admin.access` und alle genannten Rechte
  - `guard.RequireManagement(fn, perms...)` – Routen der Verwaltung (`/management/…`): `management.access`
    und alle genannten Rechte
  - `guard.Require(fn, perms...)` – alle genannten Rechte
  - `guard.RequireAny(fn, perms...)` – eines von mehreren Rechten
  - `guard.RequireAdministrator(fn, perms...)` – nur Administratoren, für Einstellungen mit Folgen für alle
  ```go
  mux.HandleFunc("POST /management/news", h.guard.RequireManagement(h.createPost, PermCreate)) // management.access + news.create
  ```
- **In Templates:** `{{if .User.Can "news.create"}}` – nil-sicher, funktioniert auch ohne Login.
  Rechte-Flags für die Seite berechnet besser schon der Handler vor. `.User` ist `web.Viewer` (ID,
  Nickname, E-Mail, `Can`, `IsImpersonating`), nicht das ganze Konto.
- **Menüs:** Hauptmenü, Bereichs-Links (Verwaltung, Admin) und die Seitenmenüs von Admin und Verwaltung
  stehen mit den Rechten ihrer Routen in `internal/server/menus.go` (`web.Menus`). `Renderer.Page`
  filtert sie für den Betrachter, die Templates geben nur `.MainMenu`, `.AreaMenu` und `.SideMenu` aus –
  ein Link ohne Recht steht gar nicht im HTML. `IsForAdministrators` gehört an Seiten, deren Route `RequireAdministrator` nutzt. `managementMenu` ist die einzige Liste der Seiten der Verwaltung: Daraus
  kommen auch das Ziel von `/management` und die Rechte, mit denen der Link „Verwaltung“ erscheint.
- **Schutz gegen Rechteausweitung:** Wer kein Administrator ist, kann nur Rechte und Rollen vergeben, die
  er selbst hat (`CurrentUser.CanAssign`, `CanManage`). Konten mit mehr Rechten als den eigenen sind nur
  lesbar. Eigene Rollen und den eigenen Aktiv-Status kann man nicht selbst ändern. Der letzte aktive
  Administrator kann weder gesperrt, gelöscht noch herabgestuft werden.
- **Nutzer übernehmen** (`users.impersonate`): Die Sitzung merkt sich den übernommenen Nutzer in
  `sessions.impersonated_user_id` (Migration `0001_accounts`); `auth.Store.UserForSession` prüft bei
  jedem Aufruf, ob die Übernahme noch erlaubt ist, und beendet sie sonst. Protokoll:
  `user impersonated` / `impersonation ended`. Bedienung:
  [Nutzer und Rollen](../orga/nutzer-und-rollen.md).

## Sicherheit

Details: [Sicherheit](sicherheit.md)

- Passwörter mit bcrypt.
- Sitzungen serverseitig in PostgreSQL: Das Cookie enthält nur ein zufälliges Token, die Datenbank nur
  dessen Hash.
- CSRF-Schutz über `http.CrossOriginProtection` (siehe oben).
- Login-Sperre nach 5 Fehlversuchen in 10 Minuten, je E-Mail-Adresse und Client-IP (`internal/clientip`, `APP_TRUSTED_PROXIES`),
  und nach 50 Fehlversuchen je Client-IP allein; IPv6-Adressen zählen je /64-Netz. War kein Platz fürs Hashen frei (503), zählt das bei eingeschaltetem Keycloak getrennt, 15-mal in 10 Minuten (`busyOutcome`). Geräte, auf denen sich das Konto schon einmal angemeldet hat, erkennt die App am Cookie
  `respawn_known_devices` und gibt ihnen 5 eigene Versuche je Konto (und 15 ohne freien Platz), bevor diese Grenzen gelten (`loginGuard.attempt`). Eine gescheiterte Anmeldung wird erst zur vollen Sekunde
  beantwortet und zählt auch, wenn der Besucher abbricht ([warum](sicherheit.md#maßnahmen)).
- Markdown wird mit goldmark ohne `WithUnsafe` gerendert – Roh-HTML bleibt verboten.
- Angemeldet wird mit E-Mail-Adresse und Passwort (Groß-/Kleinschreibung der Adresse egal); einen
  Benutzernamen gibt es nicht.
- **Ein geprüftes Passwort gilt nur, solange es noch das gespeicherte ist:** Jede Prüfung liefert ein `auth.PasswordProof` (den Hash
  von diesem Moment). `CreateSession`, `ChangePassword`, `ChangeOwnEmail` und `LinkKeycloakSubject` schreiben nur, wenn er noch passt, sonst
  kommt `auth.ErrPasswordChanged`, ein `ErrInvalidCredentials`. Nur `CreateSession` meldet stattdessen `auth.ErrNotFound`, wie für ein
  gelöschtes oder gesperrtes Konto. Wer kein aktuelles Passwort braucht (Verwaltung, Passwort-Link, die erste
  Sitzung nach Registrierung und Ersteinrichtung), sagt das mit `auth.WaivedPasswordProof`. `account.Service.LogIn` prüft nach so einem
  Konflikt erneut, insgesamt höchstens dreimal: Es kann auch eine zweite Anmeldung derselben Person gewesen sein, die das Passwort gerade nach Keycloak gebracht hat.
  Ist dabei schon ein Einmal-Code an Keycloak gegangen, gibt es keinen zweiten Durchgang, denn der Code ist verbraucht: Die Anmeldung endet mit 409 („… mit dem nächsten Code noch einmal“,
  `credentials.ErrChangedAfterCode`) und zählt als Fehlversuch.
- **Ein geprüfter eigener Code gilt erst mit der Sitzung:** `credentials` fragt gleich nach dem richtigen Passwort nach ihm (`requireOwnCode`, je Durchgang einmal) und reicht den Nachweis (`auth.SecondFactorProof`) bis zu `CreateSession` durch.
  Fehlt der Code, kommt `secondfactor.ErrCodeMissing` bis zum Handler, und der zeigt die Seite dafür. Adresse und Passwort stehen verschlüsselt darin (`SealLoginStep`), und mit dem Code läuft `LogIn` noch einmal von vorn: Das Passwort wird dann weiter gebraucht, für Keycloak, den
  Umzug dorthin und die lokale Kopie. Nach einem Nein von Keycloak entscheidet `checkAfterRefusal`, ob der fehlende oder falsche Code überhaupt gemeldet wird.
  Das ist eine Transaktion: Konto sperren (`FOR SHARE`) und Passwort-Nachweis prüfen, dann in einer eigenen Anweisung den Faktor (`requireSecondFactorInTx`: Schritt merken oder Ersatzcode löschen), dann die Sitzung. Die eigene Anweisung
  ist nötig, weil eine, die auf die Sperre gewartet hat, von anderen Zeilen noch den Stand davor sähe. Passt der Nachweis nicht mehr (gerade eingerichtet, ersetzt, entfernt oder benutzt), kommt `auth.ErrSecondFactorChanged`, und
  `LogIn` prüft noch einmal wie bei `auth.ErrPasswordChanged`. Wer ein Konto zu einem Keycloak-Nutzer sucht (`resolveAccountForIdentity`), übergibt die Prüfung als Funktion, damit sie vor Verknüpfen und neuer Adresse läuft; „Passwort vergessen?“
  übergibt `withoutLogin`, weil dort niemand angemeldet wird.
- **Ob ein Bereich einen zweiten Faktor verlangt, fragt nur `auth.Guard`:** `auth` kennt `secondfactor` nicht, deshalb bekommt der Guard zwei Funktionen (`IsSecondFactorRequired`, `SecondFactorMissing`), die `internal/server` verdrahtet. Eine neue Route unter `/admin`
  oder `/management` braucht also nur den passenden Wächter. `RequireAny` prüft erst danach: Wer den Bereich, aber keins der Fachrechte hat, sieht zuerst die Seite zum Einrichten und dann 403.
  Den Grund auf der Seite zum Einrichten prüft `newSecondFactorNotice` noch einmal am Konto; dafür trägt `LoadRequirement` die Schalter in den `secondfactor.Service` ein (`IsRequired`).
- **Scheitert das Speichern der Schalter, liest `Requirement` sie neu:** Die Zeitgrenze kann mitten im Commit abgelaufen sein, oder jemand hat sie mit `psql` geändert. Ohne das neue Lesen bliebe jedes Formular veraltet.
- **Der Nachweis aus Keycloak entsteht nur in `secondFactorOf`:** Es braucht `Identity.HasProvenCode` und einen Code, der dort eingerichtet ist (`keycloak.LoginMethods`). Danach fragt `proofFromKeycloak`, und zwar nur, wenn `amr` einen Code nennt; `checkExisting` hat
  die Antwort schon. Ohne Antwort ist der Nachweis leer, und `requireCodeUnlessProven` verlangt den eigenen Code.
- **Ein neues Passwort und eine neue Adresse landen dort, wo das Konto jetzt lebt:** `ChangePassword`, `ResetPassword`, `ChangeOwnEmail` und
  `UpdateUser` in `auth.Store` vergleichen beim Schreiben auch die Verknüpfung mit der, die beim Laden galt. Ist es eine andere
  (`auth.ErrLinkChanged`), lädt `internal/credentials` das Konto neu und geht den passenden Weg; die Nutzerverwaltung meldet „inzwischen geändert“,
  und der Passwort-Link eines Keycloak-Nutzers ohne Respawn-Konto endet mit 503, außer das Konto wurde gerade mit dem Keycloak-Konto verknüpft, das das neue Passwort schon hat. Beim Verknüpfen vergleichen `LinkKeycloakSubject` und
  `LinkTeamMember` genauso die Adresse, zu der das Keycloak-Konto gesucht wurde (`auth.ErrEmailChanged`), und lassen eine Verknüpfung mit einem anderen stehen.
- **Ein neues Passwort bekommt Keycloak vor dem Verknüpfen:** Hat das Keycloak-Konto, mit dem ein Team-Mitglied verknüpft würde, schon ein Passwort,
  setzen `UpdateUser`, `ResetPassword` und `ResetPasswordOfKeycloakUser` das neue zuerst dort und speichern es dann hier
  (`saveWithPasswordInKeycloak`). Danach ist egal, wann verknüpft wird: sofort, nach einem vollen Lauf oder beim nächsten Login. Nach dem Verknüpfen wäre
  es zu spät: Während eines vollen Laufs wird es nur vorgemerkt (`syncgate`), und eine Ablehnung durch die Passwortregeln käme erst nach dem
  Speichern. Die Reihenfolge ist immer: hashen, Konto frisch laden und vergleichen, Keycloak-Konto suchen (`findAccountWithPassword`), dort setzen, hier speichern.
- Die **LAN-Card** (`LANCardID`) gehört bewusst nicht zu `auth.Profile`, sondern steht direkt in
  `auth.User` bzw. `auth.UserInput` – so taucht sie in keinem Formular für Nutzer auf. Gespeichert in
  Großbuchstaben; die Nutzersuche findet Konten auch über die Kartennummer.

**Wer sieht welche persönlichen Angaben** (`auth.Profile`):

| Angabe | Pflicht | Sichtbar für |
|---|---|---|
| Nickname (eindeutig) | ja | alle (Kopfzeile, Teamseite, Autor von News) |
| E-Mail (eindeutig) | ja | Nutzer selbst, Orga |
| Vorname, Nachname | ja | Nutzer selbst, Orga (Nutzerliste, Angemeldete eines Events, Team intern) |
| Straße und Hausnummer, PLZ, Ort | ja | Nutzer selbst, Nutzerverwaltung |
| Geburtsdatum | ja | Nutzer selbst, Nutzerverwaltung, Personen-Panel der Check-in-Kasse |
| Clan | nein | Nutzer selbst, Orga (Angemeldete eines Events) |
| LAN-Card | nein, eindeutig | Nutzerverwaltung und Personen-Panel der Check-in-Kasse – der Nutzer selbst sieht sie nicht |

## HTMX-Muster

- Seiten: `render.Page(w, r, status, "seite", web.PageData{…})`; Fragmente: `render.Partial(…)`.
- Bei HTMX-Anfragen nur das Fragment liefern: `web.IsPartial(r)` (berücksichtigt History-Restore); liefert eine
  GET-Adresse je nach Anfrage Seite oder Fragment (Ergebnislisten), stattdessen `web.SelectPartial(w, r)` – setzt
  zusätzlich `Vary: HX-Request`, damit der Browser-Cache beide Antworten trennt.
- **Formularfehler bei HTMX immer mit Status 200** zurückgeben – HTMX swappt 4xx-Antworten nicht. Ohne
  HTMX die ganze Seite mit 422.
- Meldungen: `web.Toast(w, kind, message)` nach HTMX-Aktionen, `web.SetFlash` vor Redirects. Fehler über
  `render.Fail` bzw. `render.Error` (bei HTMX als Klartext, der als Toast erscheint).
- Weiterleiten mit `web.Redirect` (setzt bei HTMX `HX-Redirect`).

## Templates

- `web/templates/pages/*.html` definieren jeweils `content`, eingebettet in `layouts/base.html`.
- `web/templates/partials/*.html` enthalten benannte Fragmente, die auch einzeln für HTMX-Antworten
  gerendert werden.
- Seitenspezifische Daten kommen als Struct in `PageData.Data`. Daneben füllt `Renderer.Page` den
  Betrachter (`.User`, `web.Viewer`), die Flash-Meldung und die gefilterten Menüs.
- **Nur Daten, die der Betrachter sehen darf:** Ein Template kann ausgeben, was in seinen Daten steckt –
  ein `{{if}}` ist kein Schutz. Details unter
  [Sicherheit](sicherheit.md#templates-bekommen-nur-was-der-betrachter-sehen-darf).
- `{{dump .}}` gibt im Dev-System (`APP_ENV=development`) alles aus, was ein Template aus seinen Daten
  erreicht: Felder, Einträge, Elemente und Ergebnisse von Methoden ohne Argumente
  (`web/dump.go`); im Betrieb liefert es nichts.
- **Theme-Templates:** `web.Options.TemplateOverrides` sind weitere Template-Dateien (`layouts/*.html`,
  `partials/*.html`, `pages/<seite>.html`), die nach den eingebauten geparst werden – jedes `{{define}}`
  ersetzt den gleichnamigen Block. Quelle ist `templates/` des aktiven Themes (ein Unterordner von
  `THEME_DIR`, geöffnet mit `os.Root`; beim Wechsel tauscht `Renderer.SetTemplateOverrides` sie zur
  Laufzeit), in den Integrationstests `config.Config.TemplateOverrides`. Der Renderer hält eingebaute und
  Theme-Sets getrennt (`web/template_sets.go`). Beim Laden prüft er die Regeln (`web/template_rules.go`): Admin-Bereich und
  Verwaltung gesperrt (Seiten `admin_*`/`management_*` bekommen nur das Layout des Themes, ihre
  HTMX-Fragmente kommen immer aus dem eingebauten Set), keine Formulare in Theme-Templates, geschützte
  Blöcke `html_start`, `head_assets`, `impersonation_bar`, `site_main`, Blöcke am Platz ihres eingebauten
  Vorbilds (`templateCatalog`). Ein Verstoß oder Parse-Fehler lässt die eingebauten aktiv; scheitert ein
  Theme-Template beim Ausführen, rendert der Renderer die Antwort mit dem eingebauten Set und zählt den
  Rückfall. Der Seitenlader maskiert vor dem Prüfen alles, was der Renderer
  ausführt (`renderRoots`, `escapeRoots`), nicht nur die Blöcke des Themes; so sieht die Prüfung die
  Kopien, die html/template je Aufrufstelle anlegt. Die Prüfungen, die auch für Mails gelten, stehen in `internal/templaterules`. Bedienung:
  [Theme-Ordner](../betrieb/theme.md).
- **Mail-Templates** (`web/templates/mail/`): `layout.html` ist in Blöcke gegliedert – Palette
  (`mail_color_*`, hell und dunkel), Stile (`mail_style_*`), `mail_head_style` (Dark Mode), Rahmen
  `mail_layout` und `mail_footer_notice`; daneben `layout.txt` und je Mail eine `<name>.html`/`.txt`. Die
  Mail-Templates enthalten keine Farben und Inline-Styles, nur Klassen und Aufrufe der Stil-Blöcke (ein Test
  prüft das und vergleicht die Palette mit `tokens.css`). `mail.Service.Compose` rendert beim Versand in zwei
  Schritten: erst `content` mit den Daten der Mail, dann `mail_layout` mit `mail.FrameData` ohne diese Daten.
- **Mail-Layout eines Themes:** `mail.Service.SetTemplateOverrides` liest `templates/mail/layout.html` und baut
  je Mail ein eigenes Set aus eingebautem Inhalt und Theme-Blöcken (`internal/mail/theme_layout.go`);
  `internal/app` verdrahtet das beim Start und beim Wechsel oder „Neu laden“ des Themes, ohne dass
  `internal/theme` `mail` importiert. Der Textteil bleibt eingebaut. Bedienung:
  [Mails](../betrieb/theme.md#mails).
- `web/templates/messages/*.tmpl` enthalten die **Meldungen** für den Go-Code (siehe nächster Abschnitt).
  Es sind Textvorlagen (`text/template`): reiner Text, maskiert wird erst beim Einsetzen in die Seite.
- JavaScript bekommt seine Texte aus JSON-Blöcken im Template: `#client-messages` in `layouts/base.html`
  für `app.js` (`clientMessage(key, values)`), `#seating-editor-messages` auf der Seite des Sitzplan-Editors.

## Gemeinsame Bausteine

Nicht nachbauen, sondern diese verwenden:

- **Oberflächentexte:** Der Go-Code enthält keinen deutschen Text. Feldfehler, `UserError`, Toasts,
  Flash-Meldungen, Seitentitel, Labels und die Namen der Rechte kommen aus Meldungen:
  ```go
  fieldErrors["title"] = messages.Text("common.title_required")
  web.SetFlash(w, web.KindSuccess, messages.TextWith("news.deleted", post.Title))
  ```
  ```
  {{/* Data: title of the news post */}}
  {{define "news.deleted"}}News „{{.}}“ gelöscht.{{end}}
  ```
  Daten sind ein einzelner Wert (`.`), eine Map oder ein Struct. Welcher Fall gilt, entscheidet der
  Go-Code; das Template wählt nur die Wörter (`{{if eq .Kind "final"}}Finale{{else}}…{{end}}`).
  Schlüssel stehen immer als String-Literal im Code, damit `TestMessageKeys` prüfen kann, dass es jeden
  gibt und jede Meldung genutzt wird. Gemeinsame Meldungen (`common.changes_saved`,
  `common.event_not_found` …) stehen in `common.tmpl`. Die Datenbank speichert keine fertigen Sätze:
  das Turnierprotokoll etwa speichert Aktion und Parameter, den Satz baut die Meldung beim Anzeigen.

- **Fehler:** `render.Fail(w, r, err)` – `*web.UserError{Status, Message}` erscheint als Meldung
  (Status 0 = 422), alles andere wird protokolliert und als 500 beantwortet. Für gemeinsame Meldungen gibt es fertige Werte:
  `web.ErrEventNotFound`, `web.ErrAccountNotFound` (404). Fehler der Stores wickeln `database.ErrNotFound` bzw. `database.ErrChanged` ein;
  `web.TranslateStoreError(err, notFound)` macht daraus 404 und 409, `web.LoadByPathID` lädt den Datensatz zur Adresse gleich mit.
- **Ungültiges Formular:** `render.InvalidForm(w, r, fragment, data, showPage)` – HTMX bekommt das Fragment mit 200, sonst die ganze Seite mit 422.
- **Alter Stand im Formular:** Das Fragment `form_version` trägt `updated_at` in Mikrosekunden. Der Server speichert nur, wenn der Datensatz noch diesen
  Stand hat, sonst antwortet er mit 409 (`web.ErrFormOutdated`) und der Text bleibt im Formular. So veröffentlicht ein alter Tab keine
  zurückgezogene News wieder. Bei Alben ändern Bilder und Titelbild `updated_at` nicht, bei Rundmails die Empfänger nicht, weil sie auf derselben Seite wie das Formular stehen. Der Sitzplan-Editor nutzt dieselben Funktionen (Feld `version`).
- **Zeichen:** `internal/textcheck` erkennt NUL, kaputtes UTF-8 und in einzeiligen Feldern Steuerzeichen, bevor PostgreSQL sie ablehnt. Formulare
  melden sie am Feld, Suchen entfernen sie (`MakeStorable`).
- **Anfragen:** `web.PathID(r, "id")`, `web.PageNumber(r)`, `web.Offset`, `web.NewPagination` (in die
  Daten einbetten: `web.Pagination` liefert `.Page`, `.Pages`, `.PreviousURL`, `.NextURL`).
  Blättern unter der Liste: Fragment `pagination` (`partials/pagination.html`), als Links
  `{{template "pagination" .Pagination}}`, per HTMX in ein Ergebnis-Element
  `{{template "pagination" (paginationInto .Pagination "#news-results")}}`. Eine Liste in einer anderen Seite (Bildauswahl,
  Versionen) nutzt `pagination_in_place`.
  Adressen der Listenseiten mit Suche und Filtern: `web.ListURL(path, url.Values{"q": {query}, …}, page)`
  (leere Werte fallen weg, `page` erst ab Seite 2, ohne Parameter kein `?`); nur die Parameter liefert
  `web.ListQuery`.
- **Suche:** `database.SearchPattern(query)` für `ILIKE` (Sonderzeichen maskiert, ungültige Zeichen entfernt, leer = keine Suche).
- **Seitenweise Listen mit Gesamtzahl:** `database.CollectRowsWithTotal[T](rows)` für Abfragen mit
  `count(*) OVER () AS total`, siehe [Datenbank](datenbank.md).
- **Datenbankfehler:** `database.IsUniqueViolation` & Co., siehe [Datenbank](datenbank.md).
- **Löschen mit großer Kaskade:** `database.RetryOnLockConflict` und `database.WithoutWaiting`, siehe [Sperren und Reihenfolge](datenbank.md#sperren-und-reihenfolge).
- **Bildauswahl aus der Mediathek:** `library.LoadPickerPage(ctx, media.ReadPickerRequest(r), perPage, pickerURL, resultsID)`
  (einbetten) und `library.GetSelected(ctx, media.ReadSelectedID(r))` (Feld `media_id`); einzelne Uploads mit `media.UploadFirst`.
  Verwendete Bilder melden: siehe [Medien](medien.md).
- **Höchstgröße eines Bildes:** `web.MaxUploadMegabytes` / `web.MaxUploadBytes` (einzige Stelle), im Template
  `{{maxUploadMegabytes}}` bzw. `{{maxUploadBytes}}`; der Editor liest die Grenze aus `data-max-upload-bytes`.
- **Markdown-Editor:** `web.NewMarkdownEditor(…)`, Vorschau-Route `web.MarkdownPreview(feldname)` (liest das Feld des Editors, z. B. `"body"`).
- **Versionen:** `revisions.Config` + `Mount` (`IsInManagementArea`: Guard und Seitenmenü der Verwaltung
  statt des Admin-Bereichs), Fehler beim Wiederherstellen mit `revisions.FirstFieldError`.
- **Persönliche Angaben:** `auth.ReadProfileForm(r)` + `Profile.Validate()`, im Template das Fragment
  `profile_fields` (erwartet `.Values` und `.Errors`). Alle Formulare (Registrierung, Ersteinrichtung,
  *Mein Konto*, Nutzerverwaltung) nutzen dieselben. Öffentlich nur den Nickname zeigen.
- **Datum und Uhrzeit** in Formularen (`<input type="datetime-local">`): `web.ParseDateTimeLocal` /
  `web.FormatDateTimeLocal` mit der Zeitzone aus der Konfiguration (`APP_TIMEZONE`); Zeiträume im
  Template mit `formatPeriod`. Für Meldungen vorher formatieren: `web.FormatDateTime`
  („13.11.2026, 18:00 Uhr“), `web.FormatWeekdayTime`, `web.FormatWeekdayDate`, `web.FormatDurationHours`.
  Zum Vergleichen zweier Uhren mit Sekunden: `formatTimeWithSeconds` („18:00:24 Uhr“).
- **Geldbeträge** in Cent (`int`): Eingabe mit `web.ParseEuroCents` (`25`, `25,5`, `25,50`, `25.50`, mit `€`),
  Anzeige mit `web.FormatEuroCents` bzw. im Template `formatEuro` („25,00 €“). An PayPal gehen Beträge immer
  als `25.00`, unabhängig von der Anzeige.
- **Feldfehler aus Services:** Prüft ein Service ein Formular selbst (Mail, PayPal, Keycloak, Discord), gibt
  er `web.FieldErrors` zurück (Feld → Meldung); der Handler holt sie mit `errors.As(err, &fieldErrors)`.
  Text von außen (Fehlermeldungen, Namen aus Discord) kürzt `web.TruncateRunes` auf die Spaltenlänge.
- **Geheimnisse in Einstellungen:** `box.EncryptOptional` / `box.DecryptOptional` aus `internal/secrets`
  (leere Spalte = kein Geheimnis) und `box.DecideReplacement(stored, entered, keepsStored)` für das Formular:
  Eingabe ersetzt, leeres Feld behält, `keepsStored = false` (Haken „entfernen“ oder neues Ziel, siehe
  `mail.keepsStoredPassword`) entfernt; ohne Schlüssel `secrets.ErrNoKey`. Lässt sich ein Geheimnis nicht
  entschlüsseln, merkt sich der Service das (`IsSecretUnreadable`) und die Seite zeigt das Fragment
  `secret_unreadable_alert` aus `partials/admin.html`.
- **Letzter Fehler einer Verbindung:** `internal/lasterror` – `LastError` mit `FromColumns` /
  `OccurredAtColumn` für die Spalten `last_error`/`last_error_at`, `Tracker` hält den Wert im Speicher und
  schreibt über die Store-Funktion nur bei Änderungen (`Tracker.Record`). Zeichen, die PostgreSQL ablehnt, lässt er weg:
  Der Text wiederholt oft, was die andere Seite geantwortet hat. Angezeigt mit dem Fragment
  `connection_last_error` in `.connection-status` (Klassen in `css/pages/admin.css`).

## Fachliche Details im Code

Die Bedienung steht in den Orga-Seiten; hier nur, was für Entwickler wichtig ist:

- **Events:** Ob ein Event kommt, läuft oder vorbei ist, ergibt sich aus der aktuellen Zeit – ohne
  Hintergrund-Job.
- **Check-in:** `event_attendees.checked_in_at` und `checked_in_by_user_id` – an der Anmeldung, deshalb
  verschwindet der Check-in mit ihr. Jede Änderung prüft ihre Bedingung in derselben Anweisung oder
  Transaktion (zwei Kassen arbeiten gleichzeitig): Einchecken setzt nur eine leere Zeit, „bezahlt“ geht nur
  aus „angemeldet“ unter Zeilensperre, Anmelden vor Ort mit `ON CONFLICT DO NOTHING`. Ob das Event vorbei ist,
  prüft jede schreibende Methode des Service selbst (`LoadDeskEvent`), nicht nur die Seite. Die Kasse ist eine
  Vollbild-Seite (`Renderer.FullScreenManagementPage`, `PageData.IsFullScreen`): Das Layout lässt Banner,
  Kopf- und Fußzeile weg, die Leiste der Nutzer-Übernahme bleibt.
- **Zahlungen:** `PayPal-Request-Id` und `custom_id` kommen aus `event_payments.request_key` (UUID), die
  Request-Id einer Erstattung aus `event_payment_shares.refund_request_key` (je Anteil), nie aus
  der Zeilen-ID – nach einem `make dev-reset` beginnen IDs wieder bei 1, und PayPal würde mit dem Ergebnis
  einer alten Anfrage antworten. Aus demselben Grund gibt es kein `invoice_id`. Der Bezahlknopf ist ein
  normales Formular ohne `hx-post`, weil die Antwort eine Weiterleitung zu PayPal ist.
- **Rundmails:** Senden und Planen sperren die Zeile (`FOR UPDATE`) und prüfen `edit_count`; der Versand löst
  die Quellen auf, friert Empfänger und Zählungen ein, setzt `sent` und reiht die Mails **in derselben
  Transaktion** ein – so geht jede Rundmail genau einmal raus. Eine geplante Mail ist fällig, wenn ihr
  Zeitpunkt bzw. der ihrer News erreicht ist; solange kein Mailserver läuft oder die öffentliche Adresse fehlt,
  bleibt sie geplant. Ebenso, wenn die Person, die sie geplant hat, nicht mehr senden darf, gesperrt oder gelöscht ist: Das prüft
  der Versand unter der Sperre (`auth.HasActivePermissionsInTx`), und Liste und Seite sagen es sofort.
- **Artikel-Links** für Fußleiste und Menü „Infos“ liegen im Speicher (`articles/links.go`, `internal/layoutcache`) und werden
  nach jedem Speichern, Sortieren, Löschen oder Wiederherstellen eines Artikels neu geladen (höchstens 500 Artikel). Das Dropdown „Infos“
  öffnet per reinem CSS.
- **Sponsoren-Leiste:** Die aktiven Sponsoren stehen als `web.PublicSponsor` (nur Name, Website, Logo) im
  Speicher (`sponsors/service.go`, `internal/layoutcache`) und werden nach jeder Änderung unter Verwaltung →
  Sponsoren neu geladen – Sponsor, Logo, Stufe, aktiv/inaktiv, Löschen. Der Renderer füllt
  `PageData.Sponsors` nur für öffentliche Seiten (`showsSidebar` in `web/web.go`: nicht Admin und
  Verwaltung, nicht die Anmelde-Seiten und die Fehlerseite); der Layout-Block `site_sidebar` zeigt sie.
  Die Entscheidung liegt im Renderer, nicht im Template, und die schmale Liste ist zugleich die Sperre
  gegen Kontaktdaten und Notizen in öffentlichen Templates.
- **Discord-Karte in der Seitenleiste:** Über den Sponsoren steht, wenn der Schalter unter Admin → Discord an
  und die Anbindung nutzbar ist, die Karte des Servers (`web.DiscordCard`: Name, Icon, Banner, Zahlen, ein
  Knopf). Der Bot holt sie (`discord/server_card_refresh.go`, `Service.RefreshServerCard`: `GET /guilds/{id}?with_counts=true`,
  Einladung, Icon und Banner vom CDN) und hält den Stand als unveränderlichen Schnappschuss im Speicher – der
  Renderer fragt ihn je Seite über `Options.DiscordCard` (`Service.ServerCard`), nie Discord oder die
  Datenbank. Aktualisiert wird alle 10 Minuten, beim Speichern der Karte gleich in der Anfrage und nach jeder anderen Änderung der
  Anbindung über den Weck-Kanal `ServerCardWakeups`; ist Discord nicht erreichbar, bleibt der letzte Stand, sieht der Bot den Server
  nicht mehr, verschwindet die Karte. Ob die Karte gezeigt wird, prüft `ServerCard` bei jedem Aufruf gegen die
  aktuellen Einstellungen, ein Ausschalten wirkt also sofort. Die Einladung ist die Vanity-URL, sonst die
  dauerhafte Einladung, die der Bot im gewählten Kanal anlegt (`invite_code` in `discord_settings`, damit
  ein Neustart keine neue anlegt). Führt sie auf einen anderen Server als den gewählten, wird sie vergessen, und
  der Bot legt nur in Kanälen des gewählten Servers eine neue an (`resolveInviteCode`). Icon und Banner werden je Hash einmal geladen (nur PNG, höchstens 2 MB,
  Hash vorher gegen `^(a_)?[0-9a-f]{32}$` geprüft) und von `/discord/server-icon/{hash}` bzw.
  `/discord/server-banner/{hash}` ausgeliefert: Besucher verbinden sich nie mit Discord, die CSP bleibt
  unverändert. Der Knopf hängt vom Besucher ab; `Service.linkedMembers` hält dafür je Konto „verknüpft“ und
  „auf dem Server“ im Speicher (alle Schreibwege laufen über `SaveLink`, `Unlink`, `SetGuildMember`).
- **Versionen:** Jedes Speichern einer News oder eines Artikels legt eine Version mit dem vollständigen
  Stand in der Tabelle `revisions` an – aber nur, wenn sich etwas geändert hat. Wiederhergestellt werden
  Titel und Text, Einstellungen bleiben. Die Liste lädt zehn Versionen und die nächstältere zum Vergleichen, nie alle Texte.
- **Turnierablauf:** Alle Eingriffe der Orga ändern den Baum über die Engine im Speicher
  (`competition.State`, `bracket_engine.go`): Der Store lädt den ganzen Baum unter der Turnier-Sperre,
  wendet eine Operation an und speichert nur geänderte Spiele. Jedes Spiel speichert, wohin Sieger und
  Verlierer weiterziehen (`winner_next_match_id`/`loser_next_match_id` mit Platz).
- **Eingriffe gelten für das, was die Seite zeigte:** Eintragen, Kampflos, Zurücksetzen und Bestätigen tragen die gezeigte Paarung, „Bestätigen“ auch die
  gemeldeten Punkte. Nur der Hinweis kommt ohne aus. Der Store vergleicht beides unter der Sperre (`MatchIntervention`); weicht etwas ab, kommt 409 und nichts wird
  gespeichert. Eine Rückfrage nennt jedes Folgespiel, dessen Ergebnis oder Meldung verloren ginge, und nur diese darf die Antwort zurücksetzen.
  Auch „Ergebnis melden“ trägt die Paarung: Wechselt der Gegner durch eine Korrektur im Vorspiel oder „Paarungen tauschen“, gilt die alte Seite nicht mehr.
  Eine andere Meldung darf ein Kapitän dagegen überschreiben, deshalb vergleicht `Store.ReportScore` die Punkte nicht.
  Geprüft wird in fester Reihenfolge: nicht gefunden, abgebrochen, nicht gestartet, geschlossen, veraltet, dann erst die Eingaben. Ein Fehler
  am Feld erscheint also nur, wenn die Seite das Formular auch zeigt. Ausnahme: Fehlt bei „Kampflos“ der Sieger, meldet das schon der Handler.
- **Zeitplan und Auslosen:** `competition.Schedule` (Rundenzeit, Umbauzeit, Pausen) berechnet den Beginn jedes
  Zeitfensters: Fenster 1 beginnt zur Startzeit, jedes weitere nach Rundenzeit und Umbauzeit; eine Runde, die
  in eine Pause ragen würde, beginnt nach deren Ende. Die Pausen stehen in `tournament_breaks`, Rundenzeit
  (`tournaments.round_minutes`, NULL = Wert der Vorlagenversion) und Umbauzeit am Turnier; Vorschau und Start
  rechnen mit derselben Funktion. Der Status `drawn` liegt zwischen `registration` und `running`: Das
  Auslosen (`POST …/draw`) legt den Baum an, `start` schaltet ihn live; die öffentlichen Seiten zeigen im
  Status `drawn` keinen Baum. Highscore kennt keinen Zeitplan und keine Auslosung.
- **Team-Passwort:** 8 Zeichen aus einem Alphabet von 56 Buchstaben und Ziffern ohne leicht
  verwechselbare Zeichen (kein `0`, `O`, `1`, `l`, `I`), erzeugt mit `crypto/rand`
  (`tournaments/team_password.go`). Im Klartext gespeichert, weil der Kapitän es jederzeit sehen soll;
  nur Kapitän und Orga bekommen es ins HTML.
- **Sitzpläne:** Gespeichert wird bei Wänden nur `"type":"wall"`; die Form (Gerade, Ecke, T-Stück,
  Schräge) leitet der Editor beim Zeichnen aus den Nachbarn ab. Format und Prüfung: siehe
  [Datenbank](datenbank.md#sitzpläne).

[Zurück zur Übersicht](../README.md)
