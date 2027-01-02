# Datenbank

Diese Seite beschreibt die Migrationen, die Tabellen je Bereich und die Hilfen rund um PostgreSQL.

## Inhalt

- [Migrationen](#migrationen)
- [Tabellen je Bereich](#tabellen-je-bereich)
- [Sitzpläne](#sitzpläne)
- [Sperren und Reihenfolge](#sperren-und-reihenfolge)
- [Schema-Fingerabdruck](#schema-fingerabdruck)
- [Fehler von PostgreSQL erkennen](#fehler-von-postgresql-erkennen)

## Migrationen

Die SQL-Dateien liegen in `internal/database/migrations/`, sind per `embed` im Binary und laufen beim
Start automatisch (`database.Migrate`): in lexikografischer Reihenfolge, jede in einer eigenen
Transaktion. Welche schon gelaufen sind, steht in der Tabelle `schema_migrations`. Der ganze Lauf hält eine
Advisory-Sperre (`pg_advisory_lock`): Starten zwei Instanzen gleichzeitig, wartet die zweite und findet
danach alles eingespielt, statt dieselbe Migration ein zweites Mal auszuführen.

Je Bereich gibt es eine Migration:

| Datei | Bereich |
|---|---|
| `0001_accounts.sql` | Nutzer, Rollen, Rechte, Sitzungen |
| `0002_site_settings.sql` | Seiteneinstellungen |
| `0003_media.sql` | Mediathek |
| `0004_news.sql` | News |
| `0005_gallery.sql` | Galerie |
| `0006_articles.sql` | Artikel |
| `0007_revisions.sql` | Versionen |
| `0008_team.sql` | Team |
| `0009_locations.sql` | Locations und Sitzpläne |
| `0010_events.sql` | Events und Anmeldungen |
| `0011_team_planning.sql` | Teamplanung |
| `0012_tournaments.sql` | Turniere |
| `0013_sponsors.sql` | Sponsoren |
| `0014_keycloak.sql` | Keycloak-Anbindung (Einstellungen) |
| `0015_discord.sql` | Discord-Anbindung (Einstellungen, Verknüpfungen, Rollen-Zuordnung, Spalten für Ticket-Nachrichten) |
| `0016_support.sql` | Support-Tickets |
| `0017_notifications.sql` | Benachrichtigungs-Kern für alle Kanäle: Einstellungen je Konto, Baseline, Ankündigungen, gemeinsame Warteschlange |
| `0018_mail.sql` | Mailserver-Einstellungen, Bestätigungs-Tokens und Versandzähler für Bestätigungsmails |
| `0019_payments.sql` | PayPal-Einstellungen und Zahlungen der Eintritte |
| `0020_password_reset.sql` | Tokens und Versandzähler für „Passwort vergessen“ |
| `0021_article_order.sql` | Reihenfolge der Artikel (`position`) |
| `0022_management_area.sql` | Recht `management.access` für den Bereich Verwaltung |
| `0023_tournament_seeding.sql` | Setzliste der Turniere (`tournament_teams.seeding_position`) |
| `0024_event_seats.sql` | Platzwahl: Zeitfenster am Event, reservierte und gesperrte Plätze (`event_seats`), Recht `seats.manage` |
| `0025_seat_notifications.sql` | Mails zur Platzwahl: neue Arten der Warteschlange, angekündigte Öffnungen (`notification_seat_selection_announcements`) |
| `0029_push_notifications.sql` | Web-Push: Einstellungen (`push_settings`), Geräte (`push_subscriptions`, je Sitzung), Kanal `push` in den Prüfungen von `notification_preferences` und `notification_messages` |
| `0034_circulars.sql` | Rundmails: Gruppen, Rundmails mit Empfängerquellen und Empfängern, Art `circular_mail` der Warteschlange, Thema `circulars`, Rechte `circulars.manage`/`circulars.send` |
| `0037_tournament_schedule.sql` | Zeitplan der Turniere: `tournaments.round_minutes` (NULL = Vorlage), `changeover_minutes`, Pausen (`tournament_breaks`), Status `drawn` |
| `0038_tournament_team_notifications.sql` | Arten `tournament_team_dissolved`, `tournament_member_removed`, `tournament_captain_assigned` der Warteschlange, Spalte `notification_messages.team_name` |
| `0039_news_notifications.sql` | Ankündigung neuer News: `news.notifies_on_publish`, `notification_news_announcements`, `notification_messages.news_id`, Arten `news_published` (nur Push) und `channel_news_published` (Discord-Post), `discord_settings.news_channel_id`/`news_mention_role_id`/`notifies_news_published`, Thema `news` |
| `0040_payment_shares.sql` | PayPal-Zahlungen für mehrere Personen: baut `event_payments` um (Zahler `payer_user_id`, Summe) und legt `event_payment_shares` an (ein Anteil je Person, jede alte Zahlung wird eine Zahlung mit einem Anteil); Spalten `notification_messages.event_payment_id`/`event_payment_share_id`, Arten `event_payment_received` und `event_payment_refunded_to_payer` |
| `0041_share_not_captured_reason.sql` | Anteile einer nicht abgebuchten Zahlung: ein Grund nur bei `not_captured`, aber nicht jeder Anteil braucht einen |
| `0045_security_incidents.sql` | Vorfälle für Admin → Sicherheit (`security_incidents`) |
| `0049_payment_marks.sql` | Kennzeichen an Zahlungen, die die Orga in PayPal prüfen muss: `event_payments.is_capture_unknown` und `has_unexpected_amount` |
| `0050_account_password_blocks.sql` | Neue Art `account_password_blocked` für `security_incidents.kind`: zu viele falsche Passwörter beim Ändern von Passwort oder E-Mail-Adresse |
| `0054_refunds_at_paypal.sql` | Ein erstatteter Anteil (`event_payment_shares`) darf ohne Refund-ID sein, wenn Respawn nicht selbst erstattet hat (keine Zeit, kein Akteur) |
| `0055_recorded_paypal_refunds.sql` | Spalte `event_payment_shares.refunded_cents` (was für die Person zurückging, bei bestehenden Erstattungen der volle Anteil); ein erstatteter Anteil ohne Refund-ID darf jetzt Zeit und Akteur haben: Die Orga hat eingetragen, was direkt in PayPal erstattet wurde |
| `0056_confirmed_address_change.sql` | Eine geänderte E-Mail-Adresse gilt erst nach dem Klick auf den Link: Zweck `change` und `old_email` in `email_confirmation_tokens`; der Schalter heißt jetzt `mail_settings.requires_confirmed_addresses` |
| `0057_known_device_key.sql` | Schlüssel für die Kennzeichen bekannter Geräte: `known_device_key` (genau eine Zeile, die App füllt sie beim ersten Start) |
| `0058_session_second_factor.sql` | `sessions.second_factor`: womit der zweite Faktor belegt wurde (`app_code`, `recovery_code`, `keycloak`, `NULL` = gar nicht). Bestehende Sitzungen behalten `NULL` |
| `0059_own_second_factor.sql` | Codes, die Respawn selbst prüft: `user_second_factors` (höchstens einer je Konto) und `user_recovery_codes`; neue Art `second_factor_blocked` für `security_incidents.kind` |
| `0060_second_factor_settings.sql` | Pflicht zum zweiten Faktor: `second_factor_settings` (genau eine Zeile) mit je einem Schalter für Admin und Verwaltung, beide aus. Ein Update sperrt also niemanden aus |
| `0053_team_message_names.sql` | „Aus dem Team entfernt“ überlebt das Team: füllt `notification_messages.team_name` bei diesen Zeilen, `team_id` wird beim Löschen eines Teams geleert (`ON DELETE SET NULL`); Teilindizes auf Turnier, Spiel, Team, Ticket und Ticket-Beitrag, damit das Löschen nicht je Zeile die ganze Warteschlange durchsucht |
| `0052_tournament_template_images.sql` | Trägt die Bilder vorhandener Turniervorlagen (alle Versionen) in `media_usages` ein und setzt den automatischen Tag `tournaments` |
| `0051_team_change_blocks.sql` | Neue Art `team_changes_blocked` für `security_incidents.kind`: zu viele Team-Änderungen bei Turnieren in einer Stunde |
| `0048_lifted_plan_blocks.sql` | Sperren aus dem Sitzplan, die die Orga für ein Event aufgehoben hat: `event_lifted_plan_blocks` (Platz je Event, Fremdschlüssel auf `events (id, seating_plan_id)`) |
| `0047_seat_change_reason.sql` | Grund der Orga für einen zugewiesenen oder umgesetzten Platz: `notification_messages.seat_change_reason` (nur bei `event_seat_changed`, 1–100 Zeichen) |

**Regeln:**

- Neue Migrationen fortlaufend nummerieren: `000N_<name>.sql`.
- **Bestehende Migrationen werden nie geändert** (seit 2026-11-28, Respawn läuft als Vorführsystem mit
  echten Daten). Eine geänderte Datei liefe auf bestehenden Datenbanken nicht noch einmal – der Runner
  vergleicht nur die Versionsnamen, nicht den Inhalt.
- Jede Schemaänderung bekommt eine **neue Datei**, auch für einen bestehenden Bereich (`ALTER TABLE …`).
- Neue Migrationen **übernehmen bestehende Daten**: neue Spalten bekommen für alte Zeilen einen sinnvollen
  Wert (z. B. die bisherige Sortierung), `NOT NULL` und Prüfungen erst, wenn alle Zeilen passen.
- **Benachrichtigungen** sind ein eigener Bereich mit eigener Migration (`0017_notifications.sql`, nach
  0016, weil die Warteschlange auf Tickets verweist).
- Jede Migration bekommt einen Kopfkommentar und Abschnitte; Tricks werden begründet.

**Neuaufsetzen im November 2026:** Die Migrationen wurden damals zu je einer Datei pro Bereich
zusammengefasst. Datenbanken mit älterem Stand lassen sich damit nicht weiterführen; solche
Installationen werden neu aufgesetzt (Dev: `make dev-reset`).

**Schutz im Runner:** Bevor etwas eingespielt wird, vergleicht `Migrate` die Einträge in
`schema_migrations` mit den Dateien im Binary. Kennt das Binary eine schon angewendete Version nicht
(älterer Stand oder neuere Programmversion), bricht der Start mit einer Fehlermeldung ab, statt die
Datenbank zu verändern. Was Betreiber dann tun: [Fehlersuche](../betrieb/fehlersuche.md).

## Tabellen je Bereich

| Bereich | Tabellen | Hinweise |
|---|---|---|
| Konten | `users`, `roles`, `role_permissions`, `user_roles`, `sessions`, `known_device_key` | `known_device_key`: genau eine Zeile, 32 Byte Schlüssel für die Kennzeichen bekannter Geräte, legt die App beim ersten Start an; Sitzungen enthalten nur den Hash des Tokens; `sessions.impersonated_user_id` für „Nutzer übernehmen“; `sessions.second_factor`: womit der zweite Faktor belegt wurde, leer = gar nicht. Das Anmelden setzt es, Einrichten in Respawn ebenso, Entfernen leert es (außer bei `keycloak`); `users.internal_note` (interne Notiz der Orga, höchstens 2000 Zeichen; nicht Teil von `auth.User`), `users.email_confirmed_at` (bestätigte Adresse, leer nach Adresswechsel) und `users.requires_email_confirmation` (Anmelden erst nach der Bestätigung) |
| Zwei-Faktor-Anmeldung | `user_second_factors`, `user_recovery_codes` | höchstens ein Faktor je Konto (`user_id` eindeutig), das Geheimnis nur mit `APP_SECRET_KEY` verschlüsselt; `last_used_step` ist der 30-Sekunden-Schritt des letzten Codes, nur spätere gelten; Ersatzcodes nur als SHA-256-Hash, ein benutzter wird gelöscht. Beides geht mit dem Konto (Kaskade) |
| Pflicht zum zweiten Faktor | `second_factor_settings` | genau eine Zeile (`id = 1`): `is_required_for_admin`, `is_required_for_management`. Respawn liest sie beim Start und hält sie im Speicher, eine Änderung mit `psql` gilt erst nach einem Neustart; `updated_at` ist der Stand des Formulars |
| Einstellungen | `site_settings` | Schlüssel/Wert, z. B. Seitentitel, Banner, `team.photo_media_id`, `team.photo_caption`, öffentliche Adresse `site.public_url` (höchstens 200 Zeichen) |
| Mediathek | `media`, `media_tags`, `media_usages` | nur Metadaten, die Dateien liegen in `MEDIA_DIR` ([Medien](medien.md)) |
| News | `news` | |
| Rundmails | `circular_groups`, `circular_group_members`, `circular_mails`, `circular_mail_sources`, `circular_mail_recipients` | `status` `draft`/`scheduled`/`sent`; geplant mit festem `scheduled_at` oder mit der News (`is_scheduled_with_news`, `source_news_id`); `edit_count` gegen Änderungen zwischen Bestätigung und Versand; Quellen und Empfänger werden beim Versand eingefroren (Namen als Kopie, `skip_reason`); Verweise auf gelöschte Events, Gruppen, Rollen und News werden `NULL` |
| Galerie | `gallery_albums`, `gallery_items` | |
| Artikel | `articles` | |
| Versionen | `revisions` | vollständiger Stand je Version, für News und Artikel |
| Team | `team_profiles` | Motto, Foto, Reihenfolge; wer Mitglied ist, ergibt sich aus den Rollen |
| Locations | `locations`, `seating_plans` | siehe [Sitzpläne](#sitzpläne) |
| Events | `events`, `event_attendees`, `event_visible_roles` | Anmeldungen mit Status; verschwinden mit Event oder Konto; `event_visible_roles` sind die Rollen, die ein eingeschränktes Event (`is_restricted`) sehen; `events.entry_fee_cents` ist der Eintritt in Cent (0 = frei, höchstens 100000); eine eigene Spalte für „frei“ gibt es nicht, sie könnte dem Betrag widersprechen |
| Plätze | `event_seats` | siehe [Reservierte Plätze](#reservierte-plätze) |
| Teamplanung | `team_plans`, `team_presence`, `shift_types`, `shifts`, `shift_assignments` | Anwesenheit und Eintragungen hängen per Fremdschlüssel an der Anmeldung – verliert jemand den Status Orga, löscht sie `teamplan.RemoveMemberInTx` in der Transaktion des Statuswechsels |
| Turniere | `tournament_templates`, `tournament_template_versions`, `tournaments`, `tournament_teams`, `tournament_entries`, `tournament_matches`, `tournament_time_slots`, `tournament_breaks`, `tournament_highscore_entries`, `tournament_log_entries` | siehe unten |
| Sponsoren | `sponsor_levels`, `sponsors` | |
| Keycloak | `keycloak_settings` | genau eine Zeile; Client-Secret verschlüsselt |
| Support | `support_categories`, `support_tickets`, `support_ticket_posts`, `support_ticket_events`, `support_ticket_reads` | Beiträge mit `is_internal_note`; der Verlauf speichert Aktion + Parameter, der Satz entsteht im Template; Tickets verschwinden mit dem Konto des Autors, Beiträge gelöschter Orgas bleiben (`SET NULL`) |
| Benachrichtigungen | `notification_preferences`, `notification_settings`, `notification_tournament_announcements`, `notification_match_announcements`, `notification_seat_selection_announcements`, `notification_news_announcements`, `notification_messages` | Einstellungen je Konto, Thema (`tournaments`, `support`, `support_team`, `events`, `circulars` – nur E-Mail, `news` – nur Push) und Kanal (`discord`, `email`, `push`) – keine Zeile = Standard der Zelle (Discord an; E-Mail `support`/`events`/`circulars` an, `tournaments`/`support_team` aus; Push alles an); `notification_news_announcements` (`news_id`, `announced_at`) merkt angekündigte News, der Eintrag entsteht mit `ON CONFLICT DO NOTHING` in der Transaktion des Einreihens; `notification_settings` (eine Zeile) mit der gemeinsamen Baseline aller Kanäle; Ankündigungen merken, was schon erkannt wurde; `notification_messages` ist die Warteschlange aller Kanäle mit Spalte `channel` (Zeilen mit `circular_mail_id` bleiben für den Bericht erhalten) |
| Web-Push | `push_settings`, `push_subscriptions` | genau eine Zeile Einstellungen (Kontakt, öffentlicher VAPID-Schlüssel, privater nur verschlüsselt); ein Gerät je Zeile mit geheimer Adresse beim Push-Dienst (`endpoint`, eindeutig) und den Schlüsseln der Verschlüsselung; `session_token_hash` verweist mit `ON DELETE CASCADE` auf `sessions` – Abmelden löscht das Gerät, ein Wechsel von Passwort oder E-Mail-Adresse die Geräte der anderen Sitzungen. Eine abgelaufene Sitzung bleibt bis zum nächsten Login irgendeines Kontos stehen, deshalb verlangen Senden, Liste, Zählung und die Grenze von 10 Geräten eine gültige Sitzung (`validSessionCondition`); neue Schlüssel löschen alle Zeilen |
| E-Mail | `mail_settings`, `email_confirmation_tokens`, `email_confirmation_sends` | genau eine Zeile Einstellungen, Passwort verschlüsselt; Tokens nur als SHA-256-Hash, einmalig, 48 h gültig, an Konto und Adresse gebunden; Zweck `registration`, `notifications` oder `change`. Ein Token mit `change` ist zugleich die einzige Spur einer vorgemerkten neuen Adresse: `email` ist die neue, `old_email` die, die das Konto dabei hatte (genau bei `change` gesetzt); die Versandzähler setzen die Grenzen für Bestätigungsmails durch; der Ticker der Benachrichtigungen löscht jede Minute Versandzeilen älter als ein Tag und Tokens, die seit mehr als einem Tag abgelaufen sind (Indizes auf `email_confirmation_sends (sent_at)` und `email_confirmation_tokens (expires_at)`) |
| Zahlungen | `paypal_settings`, `event_payments`, `event_payment_shares` | siehe unten |
| Sicherheit | `security_incidents` | Sperren, abgewiesene Bots, CSP-Verstöße, aufgehobene Sperren und unterdrückte Vorfälle (`kind`); gespeichert werden Codes und Parameter (`detail`), den Satz baut das Template; `user_id` (betroffenes Konto) und `unblocked_by_user_id` werden beim Löschen des Kontos `NULL`, die eingetippte Adresse in `subject` bleibt; `suppressed_count` nur bei `suppressed`; der Ticker löscht nach 90 Tagen und über 2000 Zeilen je Art. Die aktiven Sperren selbst stehen nicht in der Datenbank, sondern im Speicher (`internal/ratelimit`) |

Einzelheiten zu den Zahlungen (`0019_payments.sql`):

- `paypal_settings`: genau eine Zeile (`id = 1`) mit An/Aus, Modus (`is_sandbox`), Client-ID, dem mit
  `APP_SECRET_KEY` verschlüsselten Secret und dem letzten Fehler.
- `event_payments`: eine Zeile je **PayPal-Zahlung** (ein Zahlungsversuch eines Käufers, auch für mehrere
  Personen). `payer_user_id` ist der Käufer (wird beim Löschen des Kontos `NULL`), `amount_cents` die Summe
  (Währung fest `EUR`, 1 bis 1 000 000 Cent = 10 × 1000 €) als Schnappschuss des Eintritts beim Start;
  `is_sandbox` merkt den Modus beim Start (unbestätigte Sandbox-Zeilen gibt der Ticker im Live-Modus auf, unbestätigte
  Live-Zeilen und alle ausstehenden warten, bis der Modus zurückgestellt ist). `request_key` (UUID) ist die Grundlage der `PayPal-Request-Id` und der
  `custom_id` – bewusst nicht die Zeilen-ID. `paypal_order_id` und `paypal_capture_id` sind auf
  `^[A-Z0-9-]{1,50}$` beschränkt. Migration `0049_payment_marks.sql` ergänzt zwei Kennzeichen für die Orga:
  `is_capture_unknown` (PayPal kennt die Abbuchung einer ausstehenden Zahlung nicht; nur eine Antwort zu dieser Abbuchung
  nimmt es zurück) und `has_unexpected_amount` (PayPal hat einen anderen Betrag eingezogen, oder ein Teil wurde dort erstattet,
  bevor Respawn die Zahlung verbucht hatte; verschwindet, wenn alles Zurückgezahlte einem Anteil zugeordnet ist und PayPal genau die Summe eingezogen hatte). Beide ändern den Status nicht.
- `event_payment_shares` (Migration `0040_payment_shares.sql`): ein **Anteil je Person** der Zahlung.
  `user_id` ist der bezahlte Teilnehmer (wird beim Löschen des Kontos `NULL`, der Buchungsnachweis bleibt),
  `event_id` eine Kopie für den Teilindex, `amount_cents` der Betrag (1 bis 100 000 Cent). Der Status eines
  Anteils **folgt der Zahlung**; nur `refunded` gilt je Anteil, weil die Erstattung person für person zum Käufer
  zurückgeht (die Zahlung wird `refunded`, wenn kein Anteil mehr `pending` oder `completed` ist).
  `refund_request_key` (UUID, eindeutig) ist die Grundlage der `PayPal-Request-Id` der Erstattung dieses
  Anteils; dazu `paypal_refund_id`, `refunded_at` und `refunded_by_user_id`. `refunded_cents` (Migration
  `0055_recorded_paypal_refunds.sql`) ist gesetzt, sobald der Anteil `refunded` ist, und liegt zwischen 0 und `amount_cents`; die Summe
  „Erstattet“ zählt diese Spalte. Die Migration `0040` baut die alte Tabelle
  um und übernimmt jede bisherige Zahlung als Zahlung mit **einem** Anteil (`refund_request_key` = alter
  `request_key`, Erstattungs-ID, -zeit und -akteur wandern vom alten Zahlungsfeld in den Anteil).
- Eine neue Zahlung sperrt das Event, die Anmeldungen der bezahlten Personen und zuletzt das Konto des Käufers. Erst danach
  zählt sie dessen Versuche der letzten Stunde: Zwei gleichzeitige Starts für verschiedene Personen haben keine Anmeldung
  gemeinsam, nur den Käufer (`lockPayer`, `internal/payments/store_locks.go`).
- `status` (Zahlung und Anteil): `created` (wartet auf den Zahler), `pending` (abgebucht, PayPal hält das
  Geld), `completed`, `refunded`, `declined`, `not_captured` (Respawn hat nicht abgebucht; Grund in
  `not_captured_reason`: `event_full`, `event_ended`, `not_registered`, `already_paid`), `expired`. CHECKs
  koppeln Status und Pflichtfelder: Capture-ID bei `pending`, `completed` und `refunded`; am Anteil bei `refunded` die
  Refund-ID, außer die Erstattung lief direkt in PayPal. Hat die Orga sie eingetragen, stehen Zeit und Akteur da (nach dem Löschen
  seines Kontos nur die Zeit), hat Respawn sie beim Verbuchen vorgefunden, fehlt beides. Ein Akteur ohne Zeit ist ohne Refund-ID nicht erlaubt. `expired` **mit** Capture-ID heißt: PayPal hat Geld, das Respawn nicht annehmen konnte. **Ohne** heißt es nur, dass
  Respawn von keiner Abbuchung weiß. Bei
  `not_captured` ist `updated_at` die Zeit der Absage; daran hängt, wie lange der Ticker noch nachsieht. Bei einer nicht
  abgebuchten Zahlung sind **alle** Anteile `not_captured`, den Grund tragen aber nur die Personen, die die
  Abbuchung verhindert haben – Migration `0041_share_not_captured_reason.sql` lockerte dafür die Regel auf
  „ein Grund nur bei `not_captured`“.
- Der eindeutige Teilindex `event_payment_shares_one_successful_idx` auf `(event_id, user_id)` der Anteile
  (nur Anteile mit Status `pending` oder `completed`) erlaubt höchstens eine erfolgreiche Zahlung je
  Anmeldung (nach einer Erstattung darf eine neue folgen). Mit dem Event verschwinden die Zeilen (ein Event
  mit bezahlten oder geprüften Zahlungen lässt sich nicht löschen).
- `notification_messages` (Migration 0017) kennt dafür die Arten `event_payment_completed`,
  `event_payment_refunded` und seit Migration 0040 `event_payment_received` (der bezahlte Teilnehmer erfährt,
  wer für ihn bezahlt hat) und `event_payment_refunded_to_payer` (der Käufer erfährt von einer Erstattung). Die
  Spalten `event_payment_id` und `event_payment_share_id` verweisen auf Zahlung bzw. Anteil
  (`ON DELETE CASCADE`); die Nachricht baut ihren Text beim Senden aus der Zahlung bzw. dem Anteil, eine Zeile
  ohne passende ID gilt als überholt.

Einzelheiten zu den Turnier-Tabellen:

- `tournament_matches`: Ergebnis, Status (z. B. `walkover`), Zeitfenster `time_slot` und die Verweise
  `winner_next_match_id`/`loser_next_match_id` mit Platz, über die die Engine Ergebnisse weiterreicht.
- `tournament_time_slots`: Beginn je Zeitfenster. Fenster f beginnt um Start + (f − 1) × Rundenzeit, dazu
  Umbauzeit und Pausen (siehe `tournament_breaks` und `tournaments.round_minutes`/`changeover_minutes`), und
  lässt sich verschieben; mehrere Bereiche des Baums können im selben Fenster parallel spielen.
- `tournament_breaks`: Pausen im Zeitplan (Name bis 60 Zeichen, `starts_at`, `ends_at`); Überschneidungen,
  Lage im Event und die Höchstzahl 10 prüft der Store.
- `notification_messages.seat_change_reason`: der optionale Grund, den die Orga beim Zuweisen oder Umsetzen eines Platzes
  angibt. Mail und Push werden erst beim Senden gebaut und nichts am Platz speichert den Grund, deshalb trägt die Zeile ihn;
  er verschwindet mit der Nachricht.
- `notification_messages.team_name`: Name des Teams bei „aufgelöst“ und „aus dem Team entfernt“ (`CHECK`: genau bei diesen
  Arten). Beide Nachrichten überleben das Team. Wird es gelöscht, leert der Fremdschlüssel nur `team_id`; Zeilen der übrigen
  Arten bleiben ohne Team stehen und werden beim Versand als überholt verworfen.
- `tournament_teams`: u. a. `join_password` (Team-Passwort im Klartext), `seed` (Los, das der Start
  vergibt – letzter Gleichstand-Brecher in Gruppen und Schweizer System; mit Setzliste die Gesetzten vorn),
  `seeding_position` (Setzliste der Orga vor dem Start, NULL = nicht gesetzt; nur Ordnungsschlüssel – Start
  und Vorschau sortieren danach und überspringen unvollständige und disqualifizierte Teams, Lücken sind
  erlaubt; eindeutig je Turnier, geprüft erst beim Commit), Markierung für Disqualifikation.
- `tournament_entries`: Plätze der Personen mit `tokens_paid`.
- `tournaments.submissions_end_at`: Ende der Einreichzeit beim Highscore (Start + Einreichzeit).
- `tournament_highscore_entries`: Wert als Zahl bzw. Millisekunden, Hinweis, Status
  eingereicht/bestätigt/abgelehnt, geprüft von/um mit Begründung.
- `tournament_log_entries`: Protokoll der Orga – Aktion (`action`) und Parameter als JSON (`details`, Teamnamen von damals); der Satz entsteht erst bei der Anzeige aus der Nachricht `tournaments.log_entry`.
  Von den Teams stehen dort die Übergabe des Kapitänsamts und geänderte Meldungen (`report_changed`, mit dem vorigen Ergebnis);
  die Zahl dieser Einträge je Konto und Spiel ist zugleich die Grenze für geänderte Meldungen.
- Indizes für Fremdschlüssel und Zählungen: `tournament_matches (winner_next_match_id)` und
  `(loser_next_match_id)`, `tournament_log_entries (match_id)` und `(team_id)`,
  `tournament_highscore_entries (team_id)` – sonst müsste PostgreSQL beim Löschen jedes Spiels oder Teams
  (Zurücksetzen löscht bis zu 255 Spiele) die ganze Tabelle durchsuchen; `tournament_entries (team_id)` für
  die Teamgröße beim Beitreten und beim Start, `tournament_entries (user_id, event_id)` für die Token-Summe
  je Person und Event (und das Löschen eines Kontos).

## Sitzpläne

Tabelle `seating_plans` mit `width`, `height` und `cells` (JSONB) – einer Liste nur der Felder, die
nicht Boden sind, sortiert nach Zeile, dann Spalte:

```json
[{"x":0,"y":0,"type":"wall"}, {"x":3,"y":1,"type":"arrow","direction":"up"},
 {"x":5,"y":2,"type":"label","text":"L"}, {"x":7,"y":8,"type":"seat","group":"A","number":1}]
```

Feldtypen (leeres Feld = Boden, wird nicht gespeichert):

| Code (`type`) | Oberfläche | Zusatz |
|---|---|---|
| `wall` | Wand | – |
| `window` | Fenster | – |
| `door` | Tür | – |
| `table` | Tisch | – |
| `seat` | Platz | `group` und `number` (optional); wird gezählt |
| `label` | Text | `text`: genau ein Zeichen |
| `arrow` | Pfeil | `direction`: `up`, `right`, `down`, `left` |
| `emergency_exit` | Notausgang | – |
| `info` | Info | – |
| `toilet` | WC | – |
| `catering` | Getränke | – |
| `device` | Gerät | – (Check-in-PC, Konsole …) |

Die Platzgruppen stehen in der Spalte `seat_groups` (JSONB) als Liste in der Reihenfolge des Editors:
`[{"name":"A","numbering":"rows"}, {"name":"B","numbering":"columns"}]`; welcher Platz zu welcher Gruppe
gehört, steht in `cells` (`group`, `number` – nur bei `seat`). Die Platzbezeichnung (`A-01`, ab 100
dreistellig) bildet `locations.SeatLabel`.

Beim Speichern prüft der Server erst die Gruppen (`locations.ParseSeatGroups`: Name nach Muster,
eindeutig, bekannte Reihenfolge, höchstens 52), dann jedes Feld (`locations.ParseCells`: nicht mehr Felder, als das Raster hat, bekannter Typ,
innerhalb des Rasters, keine Position doppelt, Richtung/Text passend zum Typ, `group`/`number` nur bei
Plätzen und nur zusammen, Gruppe bekannt, Nummer 1–999 und je Gruppe eindeutig) und zählt die Plätze in
`seat_count`. Bedienung des Editors: [Locations](../orga/locations.md).

### Reservierte Plätze

Ein Platz hat keine eigene ID – er steht nur als Feld im JSON des Plans. Reserviert wird er deshalb über
seine Bezeichnung: Tabelle `event_seats` mit `event_id`, `seating_plan_id`, `seat_group`, `seat_number` und
`user_id` (leer = von der Orga gesperrt, Grund in `block_note`). Die Regeln, die bei gleichzeitigen
Anfragen zählen, stehen in der Datenbank:

| Regel | Umsetzung |
|---|---|
| eine Person oder Sperre je Platz | Primärschlüssel `(event_id, seat_group, seat_number)` |
| ein Platz je Person | `UNIQUE (event_id, user_id)` (NULL-Werte zählen nicht – beliebig viele Sperren) |
| Abmelden/Entfernen gibt den Platz frei | Fremdschlüssel `(event_id, user_id)` auf `event_attendees`, `ON DELETE CASCADE` |
| Sitzplan des Events nicht wechseln, solange Plätze vergeben sind | Fremdschlüssel `(event_id, seating_plan_id)` auf `events (id, seating_plan_id)`, `NO ACTION` |

Was die Datenbank nicht sieht, prüft `seats.Store.Reserve` in derselben Transaktion, nachdem sie das Event gesperrt hat
(`FOR KEY SHARE`): die Anmeldung
(`FOR SHARE`, Status nach `attendance.Rules`: „bezahlt“, ohne Eintritt auch „angemeldet“, durch die Orga auch „Orga“), das Zeitfenster
(`events.seat_reservation_opens_at`/`_closes_at`, leer = Platzwahl aus) und den Platz im Plan
(`seating_plans` `FOR SHARE`). Umgekehrt sperrt der Editor beim Speichern den Plan und lehnt ab, wenn ein
Platz eines laufenden oder kommenden Events fehlen würde (`locations.Store.UpdateSeatingPlan`). Erlaubt der
neue Status einer Anmeldung keinen Platz mehr (Erstattung, Status von Hand), gibt `seats.ReleaseIfIneligible` ihn in derselben Transaktion frei. Sie hält dafür zuerst
das Event (`FOR KEY SHARE`), weil die Antwort vom Eintritt abhängt: Sonst läse sie noch „frei“, während „Event speichern“ gerade einen Eintritt einführt, und der Platz bliebe. Dieses
Speichern gibt alle Plätze frei, die nun niemandem mehr zustehen (`seats.ReleaseAllIneligible`), solange das Event nicht vorbei ist. Die Turniere räumt es gleich danach auf
(`tournaments.Service.RemoveIneligible`); scheitert das, holt es das nächste Speichern nach.

#### Sperren aus dem Sitzplan

Der Editor kann Plätze sperren (`blocked` und `blockNote` im JSON der Zelle, ohne Migration – bei alten Plänen
fehlen die Schlüssel einfach). Eine solche Sperre hat **keine Zeile je Event**: `seats.addPlanBlocks` ergänzt
sie zu dem, was das Event in `event_seats` hält – für Events, die noch nicht vorbei sind, auf Plätzen, die
niemand hat und die die Orga nicht aufgehoben hat. Alles, was Plätze zeigt oder zählt (Event-Seite, Platzvergabe,
Zähler), liest sie über `seats.Store.LoadOccupancy` in einer Transaktion, damit sie sich nicht widersprechen.
`Reserve` prüft dieselbe Regel unter der Sperre des Plans (`FOR SHARE`), ein gleichzeitiges Speichern im Editor
und eine Wahl können also nicht beide gewinnen.

Hebt die Orga eine Sperre aus dem Sitzplan auf (einen Platz vergeben oder „Entsperren“), schreibt sie eine Zeile
in `event_lifted_plan_blocks` – Primärschlüssel `(event_id, seat_group, seat_number)`, Fremdschlüssel
`(event_id, seating_plan_id)` auf `events (id, seating_plan_id)` wie bei `event_seats`. „Alle Plätze freigeben“
löscht die Zeilen des Events; beim Planwechsel löscht `events.Update` sie zuerst
(`seats.DeleteLiftedPlanBlocksOfOtherPlans`), weil sonst der Fremdschlüssel den Wechsel verhindern würde.

Eine Aufhebung gilt nur, solange der Plan den Platz sperrt. Speichert der Editor, löscht `locations.Store.UpdateSeatingPlan` alle Aufhebungen von Plätzen, die nicht vorher
und nachher gesperrt sind. Wer eine Sperre wegnimmt und später neu setzt, sperrt den Platz damit wieder in jedem Event. Vorher hält der Editor alle Events mit diesem
Plan (`FOR KEY SHARE`), weil „Alle Plätze freigeben“ und das Löschen eines Events dieselben Zeilen löschen.

## Sperren und Reihenfolge

Zwei Vorgänge, die dieselben Zeilen in verschiedener Reihenfolge sperren, warten aufeinander. PostgreSQL bricht dann einen
davon ab, und die Person sieht einen Fehler. Deshalb sperrt jede Transaktion in derselben Reihenfolge:

`event_payments` → `team_plans` → `shift_types` → `shifts` → `tournaments` → `support_tickets` → `news` → `articles` →
`revisions` → `circular_mails` → `events` → `event_attendees` → `locations` → `seating_plans` →
`event_lifted_plan_blocks` → `users` → `roles` → `event_seats` → Bild-Tags

Die Tags der Bilder schützt keine Zeilensperre, sondern eine gemeinsame Advisory-Sperre (`lockTagWritersInTx`, `internal/media/store.go`):
Wer Bilder meldet, löscht ihre automatischen Tags und schreibt sie neu. Wer noch auf die alte Zeile wartet, sieht die neu geschriebene
nicht. Deshalb ändert immer nur eine Transaktion Tags, und zwar als Letztes.

Schreibt eine Transaktion dieselbe Zeile zweimal, prüft PostgreSQL beim zweiten Mal alle gesetzten Fremdschlüssel neu, auch wenn sich
keiner geändert hat. Die Transaktion kann dann auf Zeilen warten, die in der Reihenfolge früher stehen. Deshalb setzt der Versand einer Rundmail Person und Status
in einem einzigen `UPDATE` (`internal/circulars/store_sending.go`). Auch eine Kaskade kann eine Zeile zweimal schreiben: Hat dasselbe Konto eine
Rundmail geschrieben und gesendet, leerte das Löschen des Kontos erst die eine, dann die andere Spalte. Deshalb leert `circulars.DetachForUserDeletionInTx`
beide vorher zusammen, ebenso `payments.DetachForUserDeletionInTx` bei einem Eintritt, den sich jemand aus der Orga selbst erstattet hat. Im Verlauf
eines Tickets steht ein Konto doppelt, wenn es sich das Ticket selbst zugewiesen hat; dort hält das Löschen das Ticket vorher
(`support.LockForUserDeletionInTx`). Dasselbe gilt für einen Highscore, den die Orga selbst eingetragen hat, und sein Turnier.

Welcher Vorgang was sperrt, steht in der Regeldatei [database.md](../../.claude/rules/database.md). Auch Fremdschlüssel und Kaskaden sperren:
Eine neue Zeile hält die Zeilen, auf die sie verweist, und `DELETE` hält alles, was es mitlöscht.

**Wer handelt, wird früh gesperrt.** Das Protokoll eines Turniers nennt das handelnde Konto. Früher sperrte erst dieser Eintrag am Ende
der Transaktion das Konto. War es gerade gelöscht worden, scheiterte der Eintrag am Fremdschlüssel, und die Person sah einen 500. Jetzt hält `lockActor` das Konto vor der ersten Änderung. Ist es schon weg, gilt ein Eingriff der
Orga trotzdem, und das Protokoll nennt niemanden. Wer ein Ergebnis meldet oder sich selbst einträgt, einwechselt oder zum Kapitän macht,
wird dagegen abgelehnt. `insertLogEntry` nimmt nur ein so gesperrtes Konto an, vergessen lässt sich das also nicht.

**Löschen eines Events oder Kontos** reicht über die Kaskade in viele Bereiche. Vor der eigentlichen Zeile sperrt es
deshalb, was andere Vorgänge gerade halten können:

| Löschen | Vorsperren | Stelle |
|---|---|---|
| Event | Zahlungen, Teamplanung, Turniere und Tickets des Events, danach Event und Anmeldungen | `internal/events/store_delete.go` |
| Konto | Zahlungen, Turniere, Tickets, News, Versionen, Rundmails und Anmeldungen, in denen das Konto vorkommt, dazu alle Artikel, danach das Konto | `internal/userdeletion/locks.go` |

Das Löschen wartet dadurch auf laufende Vorgänge, zum Beispiel auf eine Abbuchung bei PayPal.

**Der zweite Blick.** Zwischen den Vorsperren und dem Konto (oder Event) kann noch etwas dazukommen: ein neues Team, ein Highscore, ein
zugewiesenes Ticket. Hielte das Löschen schon das Konto und wartete dann auf das Turnier, könnte dort jemand sitzen, der auf das Konto wartet.
Deshalb laufen alle Vorsperren ein zweites Mal, sobald das Konto oder Event gesperrt ist. Danach kann nichts mehr dazukommen: Jede neue Zeile
braucht das Konto oder Event selbst oder etwas, das der zweite Durchgang gesperrt hat. Ein Schichteintrag zum Beispiel braucht die Anmeldung.

Der zweite Durchgang wartet nie (`database.WithoutWaiting`, `lock_timeout` von einer Millisekunde). Eine neue Zeile, die frei ist, nimmt er mit. Hält sie
schon jemand, gibt das Löschen alles frei und beginnt von vorn (`database.RetryOnLockConflict`, höchstens drei Versuche). Beim nächsten Mal steht
die Zeile in der ersten Runde, und das Löschen wartet dort in der richtigen Reihenfolge. Das geht nur, weil diese Transaktionen bis zum Commit nichts
außerhalb der Datenbank tun. Scheitern alle drei Versuche, ist nichts gelöscht, und wer löschen wollte, sieht einen Fehler. Beim Aufräumen unbestätigter Konten steht
stattdessen eine Warnung im Log, und es versucht es in der nächsten Minute wieder. Beginnt das Löschen neu, weil etwas belegt war, steht im Log von PostgreSQL „canceling statement
due to lock timeout“. Das ist kein Fehler.

Bekannt sind noch diese Stellen, an denen sich das Löschen eines Kontos verklemmen kann. Es erreicht die Zeilen dort über Kaskaden, also in keiner festen
Reihenfolge, und wiederholt danach von selbst:

- **Mit dem Löschen eines Events** an den Nachrichten (`notification_messages`). Auch das Event wiederholt, niemand sieht einen Fehler.
- **Mit den Aufräumarbeiten** für alte Sicherheitsvorfälle (`security_incidents`), abgelaufene Sitzungen (`sessions`) und alte Mail-Links
  (`email_confirmation_tokens`, `email_confirmation_sends`, `password_reset_tokens`, `password_reset_sends`). Bricht PostgreSQL das Aufräumen ab, steht eine
  Warnung im Log, und der nächste Lauf holt es nach, bei Sitzungen der nächste Login.
- **Mit „Turnier zurücksetzen“** an den Nachrichten zu den Spielen, wenn das Konto aus dem laufenden Turnier ausgetauscht wurde. Nennt das Turnier es
  sonst nirgends, findet die Vorsperre es nicht. Trifft der Abbruch das Zurücksetzen, sieht die Orga einen Fehler, und das Turnier bleibt, wie es war. Ein zweiter Versuch genügt.
  Geprüft und bewusst nicht behoben (#265): Beides müsste in derselben Zehntelsekunde geschehen.

Keine Verklemmung, aber im Belastungstest ebenfalls zu sehen: Legt jemand ein Ticket an oder ändert etwas daran, während das eigene Konto gelöscht wird, scheitert der Eintrag am
Fremdschlüssel, und die Person bekommt einen 500. Gespeichert wird nichts. Auch das bleibt aus demselben Grund so (#265). Neu zu entscheiden ist es, wenn jemand sein
eigenes Konto selbst löschen darf oder ein solcher Fehler im echten Betrieb im Log steht.

Die Tests dazu: [Integrationstests](tests.md#integrationstests), Bereich „Sperrfolgen“.

## Schema-Fingerabdruck

`scripts/schema-fingerprint.sql` gibt Struktur und Startdaten einer Datenbank als sortierte Liste aus –
zum Vergleichen zweier Schemas per `diff`, z. B. beim Umbau von Migrationen. Nicht enthalten sind die
Reihenfolge der Spalten, Zeitstempel der Startdaten und der Inhalt von `schema_migrations`.

Nur gegen Wegwerf-Datenbanken ausführen, nie gegen die Dev-Datenbank:

```sh
podman exec -i respawn-e2e psql -U respawn -d respawn -tA -f - < scripts/schema-fingerprint.sql > fingerprint.txt
```

## Fehler von PostgreSQL erkennen

Die Stores übersetzen bestimmte Datenbankfehler in eigene Fehler (z. B. „Name schon vergeben“). Die
Prüfung auf die Fehlercodes steht nur in `internal/database` (`errors.go`, `retry.go`):

| Funktion | Meldet |
|---|---|
| `database.IsUniqueViolation(err, constraintName)` | Verletzung des eindeutigen Index `constraintName` (leer = jeder Index) |
| `database.IsForeignKeyViolation(err)` | Verletzung eines Fremdschlüssels |
| `database.ViolatedConstraintName(err)` | Name des verletzten Index bzw. Fremdschlüssels, sonst `""` |

Für Suchen mit `ILIKE` gibt es `database.SearchPattern(query)` (Sonderzeichen maskiert, leer = keine
Suche). Zeichen, die PostgreSQL ablehnt (NUL, kaputtes UTF-8), entfernt es vorher. Suchtexte, die ohne `SearchPattern` an
SQL gehen, etwa ein Bild-Tag oder eine LAN-Card-Nummer, bereinigt `textcheck.MakeStorable`.

Seitenweise Listen zählen alle Treffer in derselben Abfrage mit `count(*) OVER () AS total`.
`database.CollectRowsWithTotal[T](rows)` liest die Zeilen nach Spaltennamen in `T` (ohne Feld für die
Gesamtzahl) und gibt die Gesamtzahl aus der Spalte `total` dazu zurück.

[Zurück zur Übersicht](../README.md)
