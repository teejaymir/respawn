---
paths:
  - "internal/**/*.go"
  - "**/*.sql"
---

# Datenbank

Tabellen je Bereich und Einzelheiten: [docs/entwicklung/datenbank.md](../../docs/entwicklung/datenbank.md).

## Migrationen

- **Vorführsystem mit echten Daten** (seit 2026-11-28): Respawn läuft als Vorführsystem, das nicht mehr zurückgesetzt
  wird. Bestehende Migrationen werden **nie mehr geändert**. Der Runner merkt geänderte Dateien nicht, sie laufen auf
  bestehenden Datenbanken nie noch einmal.
- Jede Schemaänderung ist eine neue Datei `internal/database/migrations/00NN_<name>.sql` (fortlaufend), auch für bestehende
  Bereiche (`ALTER TABLE …`). Sie laufen beim Start automatisch.
- Bestehende Zeilen übernehmen: neue Spalten mit einem sinnvollen Wert füllen (z. B. der bisherigen Sortierung),
  `NOT NULL` und Prüfungen erst danach.
- Benachrichtigungen sind ein eigener Bereich (`0017_notifications.sql`), Erweiterungen ebenfalls als neue Migration.
- Pull Requests verlangen kein `make dev-reset`.
- Kopfkommentar und Abschnitte auf Englisch, Tricks begründen.

## SQL

- Nur mit Parametern (`$1`), nie mit `fmt.Sprintf` oder Konkatenation von Eingaben – auch nicht für `ORDER BY` oder
  Spaltennamen (dafür `switch` über feste Werte). Feste Bausteine aus dem Code sind erlaubt: Spaltenlisten wie
  `paymentColumns`, Bedingungen wie `eventaccess.Condition`.
- **Das Objekt prüft das `WHERE`:** Wem gehört der Datensatz, zu welchem Event gehört er, ist er veröffentlicht? Eine fremde
  Schicht unter `/events/{id}/…` gilt als nicht gefunden (Vorlage `lockShift` in `internal/teamplan/store_locks.go`).
- Listen mit `LIMIT` und `OFFSET` (die Seitenzahl liest der Handler mit `web.PageNumber`), Suche über
  `database.SearchPattern`.
- Regeln, die immer gelten, gehören als `CHECK`, `UNIQUE` oder Fremdschlüssel in die Datenbank. Den Fehler übersetzt der
  Store mit `database.IsUniqueViolation` und Co.

## Transaktionen und Sperren

- Transaktionen mit `pgx.BeginFunc`. Innerhalb davon nur über `tx` arbeiten, nie über den Pool, und keine Anfragen nach außen
  stellen. Abbuchen und Erstatten bei PayPal (`internal/payments`) laufen bewusst trotzdem unter der Sperre;
  was PayPal nur gefragt wird, kommt davor.
- **Hat ein Aufruf nach außen schon gewirkt, darf das Speichern nicht mehr an einem Fremdschlüssel scheitern.** PayPal hat das Geld dann schon
  bewegt, nur Respawn weiß es nicht. Wer gehandelt hat, kommt deshalb als `(SELECT id FROM users WHERE id = $n FOR KEY SHARE)` in die Zeile:
  Ist das Konto inzwischen gelöscht, bleibt die Spalte leer. **Scheitert das Speichern trotzdem, nennt der Fehler die Kennung des anderen Systems**
  (Vorlage `errCaptureNotSaved` in `internal/payments/service_late_captures.go`). Grund: Beim letzten Blick des Tickers wäre die Capture-ID verloren
  gegangen, obwohl PayPal das Geld hatte.
- Erst sperren, dann prüfen, dann schreiben: Zählgrenzen mit `SELECT … FOR UPDATE` auf der Zeile, an der die Grenze hängt,
  oder in einer Anweisung mit `ON CONFLICT`. Nie lesen und getrennt davon schreiben.
- **Nach dem Sperren in einer eigenen Anweisung lesen.** Eine Anweisung, die auf eine Sperre gewartet hat, liest danach nur die gesperrte Zeile
  neu. Unterabfragen auf andere Tabellen (`EXISTS`, `count(*)`) sehen weiter den Stand von vor dem Warten, die Prüfung geht dann mit alten Zahlen
  durch. Vorlage: `loadEventFacts` (`internal/payments/store.go`).
- **Ein angelegter oder geänderter Datensatz kommt aus derselben Anweisung zurück** (`RETURNING` mit allen Spalten) oder wird in derselben
  Transaktion gelesen, nie danach. Dazwischen kann ihn jemand löschen, und die Antwort heißt dann „nicht gefunden“, obwohl gespeichert wurde.
  Vorlage: `UpdateLocation` (`internal/locations/store.go`), bei Spalten aus Verknüpfungen `Update` (`internal/events/store.go`).
- **Ein `UPDATE` ohne passende Zeile wartet auf niemanden.** `UPDATE … WHERE spalte IS NOT NULL` sperrt nichts, wenn keine Zeile passt, ein
  Upsert mit `DO UPDATE` sperrt immer eine (mit `DO NOTHING` nicht). Wer das eine durch das andere ersetzt, verliert die Sperre. Hängt etwas
  davon ab, vorher ausdrücklich sperren: eine Zeile, die es sicher gibt, oder eine Advisory-Sperre. Grund: Beim Entfernen eines Fotos ging so
  die Verwendung eines gleichzeitig gesetzten Bildes verloren (`testLocksPhotoTwice`).
- **Eine Zeile je Transaktion nur einmal schreiben.** Beim zweiten `UPDATE` derselben Zeile (oder einem `UPDATE` nach ihrem `INSERT`) prüft PostgreSQL alle
  gesetzten Fremdschlüssel neu, auch unveränderte, und kann dann auf Zeilen warten, die in der Sperrfolge früher stehen. Das gilt auch für Kaskaden: Verweisen zwei Spalten
  einer Zeile auf dasselbe Konto (`ON DELETE SET NULL`), schreibt das Löschen sie zweimal. Dann leert die Vorsperre beide in einer Anweisung (Vorlagen
  `DetachForUserDeletionInTx` in `circulars` und `payments`) oder hält vorher, worauf die Zeile sonst verweist (Vorlage `support.LockForUserDeletionInTx`). Grund: „News
  löschen“ verklemmte sich so mit „Rundmail senden“ und mit „Konto löschen“, „Ticket zuweisen“ und „Alle Plätze freigeben“ ebenso mit „Konto löschen“.
- **Sperrfolge:** Zwei Wege, die dieselben Zeilen sperren, tun es in derselben Reihenfolge, sonst verklemmen sie sich. Für die
  ganze App gilt:

  `event_payments` → `team_plans` → `shift_types` → `shifts` → `tournaments` → `support_tickets` → `news` → `articles` →
  `revisions` → `circular_mails` → `events` → `event_attendees` → `locations` → `seating_plans` →
  `event_lifted_plan_blocks` → `users` → `roles` → `event_seats` → Bild-Tags (Advisory-Sperre)

  Was ein Weg nicht braucht, lässt er aus, die Reihenfolge dreht er nie um. Mehrere Zeilen einer Tabelle immer aufsteigend nach ID
  (`ORDER BY … FOR UPDATE`), auch vor einem `UPDATE` oder Upsert über mehrere Zeilen.

| Weg | Reihenfolge |
|---|---|
| Event löschen | Zahlungen, Teamplanung, Turniere, Tickets (je Bereich `LockForEventDeletionInTx`) → `events` → dieselben Vorsperren noch einmal, ohne zu warten → `event_attendees` |
| Konto löschen | Zahlungen, Turniere, Tickets (auch die, die es sich einmal selbst zugewiesen hatte), News, Artikel (alle, weil das Sortieren alle hält), Versionen, Rundmails, Anmeldungen (`internal/userdeletion/locks.go`) → `users` → dieselben Vorsperren noch einmal, ohne zu warten → `DELETE` → Bild-Tags (Teamfoto). Das Aufräumen unbestätigter Konten prüft nach dem Sperren von `users` noch einmal, ob seine Bedingung gilt |
| Zahlung abschließen | `event_payments` → `events` (`FOR NO KEY UPDATE`) → `event_attendees` |
| Zahlung erstatten | `event_payments` → `events` (`FOR KEY SHARE`, sonst gilt für den Platz der Eintritt von vor dem Umstellen) → `event_attendees` → `users` (wer erstattet, Fremdschlüssel) → `event_seats` |
| In PayPal erstattet eintragen | `event_payments` → `events` (`FOR KEY SHARE`, weil mehrere Plätze frei werden können und „Alle Plätze freigeben“ das Event hält) → `event_attendees` aller Personen (aufsteigend) → `users` (wer einträgt, in der Anweisung) → `event_seats` |
| Zahlung beginnen | `events` (`FOR KEY SHARE`) → `event_attendees` → `users` (wer zahlt, `FOR NO KEY UPDATE`), erst danach die Versuche zählen |
| Event speichern | `events` (`FOR UPDATE`) → `event_lifted_plan_blocks` → Location und Sitzplan (Fremdschlüssel) → `roles` (`FOR KEY SHARE`, aufsteigend) → `event_visible_roles` → `event_seats` (was nach dem neuen Eintritt niemandem mehr zusteht). Danach in einer zweiten Transaktion alle offenen Turniere des Events (aufsteigend) und ihre Einträge |
| Zum Event anmelden | `events` (`FOR KEY SHARE`, liest den Eintritt; ohne Eintritt danach `FOR NO KEY UPDATE`, zählt die Plätze) → `users` (Fremdschlüssel) → neue Zeile in `event_attendees` |
| Konto speichern | Advisory-Sperre der Administratoren → `users` (`FOR NO KEY UPDATE`) → `roles` (`FOR KEY SHARE`, aufsteigend) → `user_roles` |
| Konto anlegen | neue Zeile in `users`, auf die noch niemand wartet → `roles` (`FOR KEY SHARE`, aufsteigend) → `user_roles` |
| Rolle speichern | `roles` (`FOR NO KEY UPDATE`) → `role_permissions` |
| Rolle löschen | `roles` (`FOR UPDATE`), erst danach die Inhaber lesen → `DELETE` (Kaskade: Rechte, `user_roles`, `event_visible_roles`, Discord-Zuordnung) |
| Discord-Zuordnung speichern | `roles` (`FOR KEY SHARE`, aufsteigend) → Tabelle `discord_role_mappings` |
| Turniere: anmelden | `tournaments`, danach erst lesen (`lockTournament`) → `event_attendees` (Token-Budget) → Teams; neuer Captain: `tournaments` → Team (beim Übergeben) → `users` (neuer Captain und wer handelt zusammen, aufsteigend) |
| Turniere: Eingriff der Orga in Einträge oder Teams (eintragen, Team anlegen, Mitglied aufnehmen, entfernen, austauschen, umbenennen, auslosen, starten, abbrechen, disqualifizieren und aufheben) | `tournaments` → `event_attendees` (nur wenn jemand dazukommt) → wer handelt (`lockActor`, `FOR KEY SHARE`) → Teams und Einträge |
| Turniere: Spiel ändern, bestätigen, Hinweis, Paarungen tauschen, Zeitplan, Turnier ändern, Vorlagenversion wechseln, nächste Schweizer Runde, K.-o.-Runde | `tournaments` → wer handelt → Spiele, Zeitfenster und Teams |
| Turniere: Ergebnis melden | `tournaments` → wer meldet → geänderte Meldungen zählen → Spiel |
| Turniere: Highscore eintragen, bestätigen, ablehnen | `tournaments` → wer handelt → Einreichung |
| Turniere: Highscore einreichen | `tournaments` → neue Einreichung (Fremdschlüssel auf das Konto; es ist Captain, also hält das Löschen das Turnier ohnehin) |
| Turnier zurücksetzen | `tournaments` → `events` (`FOR KEY SHARE`) → `event_attendees` aller Eingetragenen (`FOR SHARE`, aufsteigend) → wer handelt → Teams |
| Turniervorlage speichern | Tabellensperre `tournament_templates` → `users` (Fremdschlüssel) → Bilder |
| Turniervorlage löschen | erst prüfen, ob ein Turnier sie nutzt → `tournament_templates` → Versionen (Kaskade) → Bilder |
| Teamplanung | `team_plans` → `shift_types` → `shifts` → `event_attendees` |
| Platz vergeben oder sperren | `events` (`FOR KEY SHARE`) → `event_attendees` (`FOR SHARE`) → `seating_plans` (`FOR SHARE`) → `event_seats` |
| Alle Plätze freigeben, Sitzplan wechseln | `events` (`FOR UPDATE`) → `event_lifted_plan_blocks` → `event_seats` |
| Sitzplan speichern | alle `events` mit dem Plan (`FOR KEY SHARE`, aufsteigend) → `seating_plans` (`FOR NO KEY UPDATE`) → `event_lifted_plan_blocks` |
| Location löschen | ihre `events` (`FOR KEY SHARE`, aufsteigend) → `locations` → `seating_plans` (Kaskade) |
| Status einer Anmeldung ändern | `events` (`FOR KEY SHARE`, aus demselben Grund wie beim Erstatten) → `event_attendees` (`FOR NO KEY UPDATE`) → `event_seats` → `team_presence` → `shift_assignments` |
| Support | Ticket → `users` (Grenzen je Konto); beim Anlegen Event (`FOR KEY SHARE`) → `users`; Einordnung ändern: Ticket → Kategorie und Event in einer Anweisung → `users` (Verlauf) |
| News anlegen | `users` (`FOR KEY SHARE`) → neue Zeilen, auf die noch niemand wartet → Bilder |
| News ändern, Version wiederherstellen | `news` (`FOR NO KEY UPDATE`) → Version (Advisory-Sperre je Eintrag) → `users` (`FOR KEY SHARE`) → Bilder |
| News löschen | `news` (`FOR UPDATE`) → `revisions` → ihre `circular_mails` → `DELETE` (Kaskade: Ankündigung, Nachrichten) → Bilder |
| Artikel anlegen, ändern, löschen | wie News mit `articles` statt `news`, ohne `circular_mails` |
| Artikel sortieren, verschieben | alle `articles` (`FOR UPDATE`, aufsteigend nach ID), erst danach die Reihenfolge lesen |
| Rundmail anlegen | `users` (`FOR KEY SHARE`) → neue Zeile, auf die noch niemand wartet → Bilder |
| Rundmail aus einer News | `news` (`FOR SHARE`) → `users` → neue Zeile → Bilder |
| Rundmail ändern, löschen | `circular_mails` (`FOR UPDATE`) → Bilder |
| Rundmail senden | `circular_mails` (`FOR UPDATE`), dann die Rechte lesen → `users` (`FOR KEY SHARE`, wer sendet und die Empfänger zusammen, aufsteigend) |
| Rundmail planen | `circular_mails` (`FOR UPDATE`) → `users` (`FOR KEY SHARE`, wer plant), dann die Rechte lesen |
| Empfänger einer Rundmail | `circular_mails` (`FOR UPDATE`) → `events`, `circular_groups` oder `roles` (Fremdschlüssel) |
| Konto in eine Empfängergruppe | `circular_groups` (`FOR UPDATE`) → `users` (Fremdschlüssel) |
| Benachrichtigung einreihen | Gegenstand der Nachricht (`FOR KEY SHARE`, bei Zahlungen erst `event_payments`, dann `events`; `internal/notifications/store_subjects.go`) → Ankündigung → `users` aller Empfänger in einem Aufruf (`queueMessagesInTx`, `FOR KEY SHARE`, aufsteigend) → neue Zeilen |
| Laufendes als angekündigt vermerken (Kanal einschalten, erster Lauf danach) | `notification_settings` (`FOR UPDATE`) → `tournaments` → `news` → `events` (je `FOR KEY SHARE`, aufsteigend) → Ankündigungen |
| Empfänger einer Nachricht wechseln | `users` (`FOR KEY SHARE`) → Nachricht |
| Alte Nachrichten löschen | nur Nachrichten, wartet nie (`FOR UPDATE SKIP LOCKED`): Die Kaskaden beim Löschen von Events und Konten erreichen dieselben Zeilen in keiner festen Reihenfolge |
| Benachrichtigungs-Schalter speichern | `users` (`FOR KEY SHARE`) → `notification_preferences` (nach Thema und Kanal) |
| Team-Änderung einreihen | `tournaments` (`FOR NO KEY UPDATE`, damit zwei Änderungen nacheinander laufen) → `users` der Empfänger (`FOR KEY SHARE`, aufsteigend) → ihre wartenden Nachrichten → neue Zeilen |
| Anmelden (Sitzung anlegen) | `users` (`FOR SHARE`, prüft in derselben Anweisung Passwort-Hash und „aktiv“) → in eigener Anweisung `user_second_factors` (Schritt merken) oder der benutzte Ersatzcode (löschen) → neue Zeile in `sessions`, auf die noch niemand wartet. Zwei Anmeldungen mit demselben Code treffen sich an der Zeile, die ihn verbraucht. Wer das Konto stärker sperrt und danach seine Sitzungen beendet (Passwort setzen, sperren, löschen, Einmal-Code ändern), wartet auf sie oder verhindert sie |
| Eigenen Einmal-Code einrichten | `users` (`FOR NO KEY UPDATE`, prüft in derselben Anweisung Passwort-Nachweis und Verknüpfung) → neue Zeilen in `user_second_factors` und `user_recovery_codes` → `sessions` (andere beenden, die eigene belegen) |
| Eigenen Einmal-Code entfernen | `users` (ebenso) → `user_second_factors` (Kaskade: Ersatzcodes) → `sessions`. Der Code steht im `WHERE` des `DELETE`: Ihn vorher zu verbrauchen schriebe die Zeile zweimal |
| Neue Ersatzcodes | `users` (ebenso) → `user_second_factors` (Schritt merken) oder der benutzte Ersatzcode → die übrigen `user_recovery_codes` |
| Einmal-Code eines anderen Kontos entfernen | `users` (`FOR NO KEY UPDATE`) → `user_second_factors` → alle `sessions` des Kontos |
| Alle (anderen) Sitzungen eines Kontos beenden | `users` (`FOR NO KEY UPDATE`) → `sessions`. Ohne die Sperre verklemmt es sich mit dem Einrichten eines Einmal-Codes, wenn jeder die Sitzung behält, die der andere beendet |
| E-Mail bestätigen | `users` (`FOR UPDATE`) → Token. Ersetzt der Link die Adresse, ist das eine eigene Transaktion, danach `users` → `sessions` wie beim Ändern der eigenen Adresse |
| Bestätigungsmail buchen, neue Adresse vormerken | `users` (`FOR UPDATE`, beim Vormerken mit dem Passwort-Nachweis) → beim Vormerken offene Links einer anderen Adresse (aufsteigend nach `token_hash`) → Advisory-Sperre der Adresse → neue Versandzeile → neuer Token |
| Vorgemerkte Adresse verwerfen oder mit einem neuen Passwort beenden, nach dem Klick die übrigen Links zu ihr schließen | `users` (`FOR KEY SHARE`) → ihre `email_confirmation_tokens` (aufsteigend nach `token_hash`), nur nicht abgelaufene: Der Ticker löscht nur längst abgelaufene |
| Offene Passwort-Links beenden | `users` (`FOR KEY SHARE`) → `password_reset_tokens` (aufsteigend nach `token_hash`) |
| Galerie: Album speichern, Bilder hinzufügen, entfernen, Titelbild | Album (`FOR NO KEY UPDATE`) → `gallery_items` → `media` (`FOR KEY SHARE`, aufsteigend) → Bild-Tags |
| Galerie: Bilder sortieren | Album (`FOR KEY SHARE`) → alle `gallery_items` des Albums (`FOR UPDATE`, aufsteigend), erst danach die Reihenfolge lesen |
| Push-Gerät hinzufügen | `users` (`FOR NO KEY UPDATE`, zählt die Geräte) → `push_subscriptions` → `sessions` (Fremdschlüssel) |
| Banner, Favicon | `site_settings` → `media` (`FOR KEY SHARE`) → Bild-Tags; in der App nacheinander (`site.Settings`) |
| Motto und Foto eines Mitglieds | `users` (`FOR KEY SHARE`) → `media` (`FOR KEY SHARE`) → `team_profiles` → Bild-Tags |
| Team sortieren, verschieben | Advisory-Sperre `team_order` → `users` der Mitglieder (`FOR KEY SHARE`, aufsteigend), danach die Reihenfolge lesen → `team_profiles` (aufsteigend) |
| Teamfoto | Advisory-Sperre `team_group_photo` → `site_settings` → `media` (`FOR KEY SHARE`) → Bild-Tags |
| Sponsor speichern, Logo | `sponsors` (`FOR NO KEY UPDATE`) → `media` (`FOR KEY SHARE`) → Bild-Tags |
| Bilder melden (`media.SyncUsagesInTx`), Tags ändern | `media` (`FOR KEY SHARE`, aufsteigend) → Bild-Tags; immer als Letztes in der Transaktion |

- **Auch Fremdschlüssel und Kaskaden sperren:** Ein `INSERT` hält die Zeile, auf die es verweist, bis zum Ende der
  Transaktion (`FOR KEY SHARE`), ein `DELETE` sperrt alles, was es mitlöscht. Beides zählt zur Reihenfolge. Verweist ein `INSERT`
  auf eine Zeile, die früher in der Folge steht, sperrt die Transaktion sie vorher selbst mit `FOR KEY SHARE`.
- **Was jemand auswählt, kann beim Speichern schon weg sein.** Der Store übersetzt den Fremdschlüsselfehler in dasselbe „gibt es nicht“ wie die Prüfung
  davor, bei mehreren Verweisen nach dem Namen (Vorlage `referenceError` in `internal/support/store_changes.go`), sonst wird es ein 500. Test: `duringDeletion`. Dasselbe
  gilt für einen Datensatz, der vor dem Warten auf seine Sperre gefunden wurde: Ist er danach weg, kommt derselbe 404 wie davor. Grund: der
  500 beim Erstatten, während jemand das Event löschte.
- **Zeilen, die jemand löscht und neu schreibt, schützt keine Zeilensperre:** Wer auf die alte Zeile wartet, sieht die neue nicht, und ein
  Dritter kann sie schon halten. So verklemmten sich die Bild-Tags trotz fester Reihenfolge. Entweder nur ändern, was sich unterscheidet,
  oder eine Advisory-Sperre davor (`pg_advisory_xact_lock(hashtext('<name>'))`, Vorlage `lockTagWritersInTx` in `internal/media/store.go`).
- **Turniere: Wer einen Protokolleintrag mit dem handelnden Konto schreibt, sperrt dieses Konto (`lockActor`) vor der ersten Änderung** an Einträgen, Teams,
  Spielen oder Highscore-Einreichungen: nach `event_attendees` und nach den Prüfungen, die ohne Mitglieder und Spiele auskommen. Ein Aufruf, der nichts ändert (gleicher
  Name, Captain oder Hinweis), steigt vorher aus. Mitglieder, Spiele und Einreichungen danach lesen oder noch einmal lesen (Vorlagen `DisqualifyTeam`, `ReplaceMember`).
  `insertLogEntry` nimmt das Konto nur als `lockedActor`, und den liefert nur `lockActor`; `serverActor` steht für Einträge, hinter denen niemand steht.
  Grund: Fünfzehn Aktionen sperrten das Konto erst mit dem Eintrag am Ende. War es dann schon gelöscht, endete fast jede Aktion am Turnier mit einem 500.
- **Neuer oder umgebauter Bereich, der Zeilen hält und dann auf ein Konto oder Event wartet** (ein Fremdschlüssel genügt, ebenso
  `revisions.RecordInTx`): Er bekommt eine Vorsperre in seinem `store_locks.go` und trägt sie in `internal/userdeletion/locks.go`
  bzw. in `lockBeforeEventInTx` (`internal/events/store_delete.go`) ein. Der Platz in der Folge kommt in die Liste oben, der Grund
  als Kommentar an den Store. **Eine Vorsperre läuft je Versuch zweimal** und muss das vertragen: nur in der Datenbank wirken, nichts zählen.
- **Wer außer der Reihe sperren muss, wartet nicht:** `database.WithoutWaiting` innerhalb von `database.RetryOnLockConflict`. Ist die Zeile belegt, beginnt die ganze
  Transaktion von vorn und wartet dann an der richtigen Stelle. Grund: Beim Löschen von Konten und Events kam nach den Vorsperren noch etwas dazu, und in #237 traf der Abbruch
  meist die Person, die gerade am Turnier arbeitete. Eine Wiederholung allein hilft ihr nicht.
- **Beides ersetzt keine Sperrfolge.** Eine neue Sperre bekommt einen Test mit `crossLocks` (`test/e2e/lock_order_test.go`).
  Er muss ohne die Sperre fehlschlagen. Zeigt sich die Verklemmung nicht, hält ein weiterer Fall die gesperrte Zeile und prüft, dass der Vorgang
  auf sie wartet (Vorlage: letzter Fall von `testLocksSavedSeatingPlan`).
