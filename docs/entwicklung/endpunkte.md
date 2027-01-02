# Endpunkte

Alle Routen der Anwendung mit dem nötigen Recht, gegliedert nach Bereichen. Bei Admin-Routen steht
`+ recht` für „`admin.access` und dieses Recht“ (`guard.RequireAdmin`), bei Routen unter `/management`
für „`management.access` und dieses Recht“ (`guard.RequireManagement`). „nur Administratoren“ verlangt
zusätzlich die Rolle Administrator (`guard.RequireAdministrator`). „angemeldet“ heißt: Login nötig,
aber kein besonderes Recht. `*` steht für alle Methoden unterhalb des Pfads.

Registriert werden die Routen in der Methode `Register` des jeweiligen Handlers (`internal/<bereich>/`),
zusammengeführt nach Themen in `internal/server/areas.go`. Dass keine ohne Schutz ist, prüft die
[Routen-Matrix](tests.md#integrationstests). Jede Antwort an Angemeldete trägt `Cache-Control: no-store`, außer bei
Dateien, die für alle gleich sind.

## Inhalt

- [Öffentlich](#öffentlich)
- [Konto und Anmeldung](#konto-und-anmeldung)
- [Events, Teamplanung und Turniere für Teilnehmer](#events-teamplanung-und-turniere-für-teilnehmer)
- [Support für Teilnehmer](#support-für-teilnehmer)
- [Admin: Übersicht, Nutzer, Rollen](#admin-übersicht-nutzer-rollen)
- [Admin: Artikel, Galerie, Team, Darstellung](#admin-artikel-galerie-team-darstellung)
- [Admin: Mediathek](#admin-mediathek)
- [Verwaltung: Start](#verwaltung-start)
- [Verwaltung: News](#verwaltung-news)
- [Verwaltung: Rundmails](#verwaltung-rundmails)
- [Verwaltung: Events](#verwaltung-events)
- [Verwaltung: Check-in](#verwaltung-check-in)
- [Verwaltung: Teamplanung](#verwaltung-teamplanung)
- [Verwaltung: Turniere](#verwaltung-turniere)
- [Verwaltung: Locations](#verwaltung-locations)
- [Verwaltung: Sponsoren](#verwaltung-sponsoren)
- [Admin: Keycloak](#admin-keycloak)
- [Admin: Discord](#admin-discord)
- [Admin: E-Mail](#admin-e-mail)
- [Admin: Sicherheit](#admin-sicherheit)
- [Verwaltung: Support](#verwaltung-support)
- [Alte Adressen](#alte-adressen)

**Pflicht zum zweiten Faktor:** Administratoren können ihn für `/admin` und `/management` [verlangen](../orga/zwei-faktor-pflicht.md). Hat die Sitzung keinen, leitet jede Route des Bereichs auf `/account/second-factor?required=admin` bzw. `…=management` um,
während einer Übernahme auf `/` (303, HTMX: 401 mit `HX-Redirect`). Vorher werden die Rechte geprüft (403), nachher „nur Administratoren“. Nur Routen, denen eines von mehreren Rechten genügt (`RequireAny`), prüfen das erst nach der Umleitung.

## Öffentlich

| Methode | Pfad | Recht |
|---------|------|-------|
| GET | `/` | – (Startseite: laufende und kommende Events, News) |
| GET | `/news`, `/news/{id}` | – (öffentlich, nur veröffentlichte News) |
| GET | `/events`, `/events/{id}` | – (öffentlich; [eingeschränkte Events](#events-teamplanung-und-turniere-für-teilnehmer) nur für Berechtigte) |
| GET | `/events/{id}/tournaments/{tid}` | – (Turnierseite: Regeln, Teams, Baum) |
| GET | `/info` | – (Übersicht aller veröffentlichten Artikel) |
| GET | `/team` | – (Teamseite) |
| GET | `/articles/{slug}` | – (öffentlich; Entwürfe nur mit `articles.edit`) |
| GET | `/gallery`, `/gallery/{id}`, `/gallery/{id}/{number}` | – (öffentlich; Entwürfe nur mit `gallery.manage`) |
| GET | `/media/{id}`, `/media/{id}/thumbnail`, `/media/{id}/original` | – (Webansicht / Thumbnail / Original, öffentlich, dauerhaft gecacht; Favicons liefern für jede Fassung ihre eine Datei) |
| GET | `/favicon.ico` | – (Weiterleitung auf das aktuelle Favicon) |
| GET | `/discord/server-icon/{hash}`, `/discord/server-banner/{hash}` | – (Icon bzw. Banner der Discord-Karte als PNG aus dem Speicher, `public, max-age=31536000, immutable`; nur der aktuelle Hash der gezeigten Karte, sonst 404) |
| GET | `/theme/theme.css?v=…` | – (`theme.css` des aktiven Themes, aus dem Speicher, `immutable`; ohne aktives Theme oder ohne Datei 404) |
| GET | `/theme/assets/{path...}` | – (Schriften und Bilder des aktiven Themes, `no-cache` mit `ETag` aus Theme, Größe und Änderungszeit; nur `.css`, `.woff2`, `.woff`, `.png`, `.jpg`, `.webp`, `.avif`, `.gif`, `.ico`, keine versteckten Dateien, sonst 404) |
| GET | `/healthz` | Health-Check inkl. DB-Ping |
| POST | `/csp-report` | – (Verstoßberichte der Content Security Policy, Antwort 204, Log `csp violation` und ein Vorfall unter Admin → Sicherheit, je Netz, Direktive und blockierter Adresse höchstens einmal je Stunde; Adressen ohne Query-String; von der CSRF-Prüfung ausgenommen) |

## Konto und Anmeldung

| Methode | Pfad | Recht |
|---------|------|-------|
| GET/POST | `/login`, `/register`, `/setup`; POST `/logout` | – (`/register` leitet nach `/setup`, solange es kein Konto gibt; POST `/setup` verlangt `setup_code` aus dem Log der App, sonst 422, und leitet zur Anmeldung, sobald es ein Konto gibt; eine gelungene Anmeldung, Registrierung oder Einrichtung setzt neben der Sitzung das Cookie `respawn_known_devices`; `/login` antwortet bei zu vielen Versuchen mit 429, auf [bekannten Geräten](sicherheit.md#maßnahmen) erst, wenn auch deren eigene Versuche verbraucht sind, bei zu vielen Passwortprüfungen zugleich mit 503 und nach 15 davon in 10 Minuten mit 429 (nur mit eingeschaltetem Keycloak), mit 403, wenn das Konto in Keycloak noch einen Schritt braucht (offene Aktion), und mit 409, wenn sich das Konto geändert hat, nachdem der Code schon an Keycloak ging. `code` ist der Code aus Keycloak, der eigene oder ein Ersatzcode. Fehlt der eigene, kommt mit 200 die Seite für den Code; ihr Feld `login_step` trägt Adresse und Passwort verschlüsselt und ersetzt `email` und `password`. Ist er falsch, kommt sie mit 401 wieder, ist er leer, mit 422. Ist `login_step` abgelaufen (zehn Minuten) oder verändert, kommt 422 mit der ersten Seite. Fehlt der Code aus Keycloak oder ist er falsch, kommt 401 wie bei einem falschen Passwort. Nach einem Ersatzcode zeigt die nächste Seite, wie viele übrig sind; POST `/register` antwortet mit 429 nach 10 neuen Konten oder 30 Antworten, ob es eine Adresse gibt, je Client-Netz und Stunde) |
| GET | `/account` | angemeldet („Mein Konto“) |
| GET/POST | `/account/complete` | angemeldet (fehlende Profilangaben nachtragen; Weiterleitung dorthin, solange das Profil unvollständig ist) |
| POST | `/account/profile`, `/account/email`, `/account/password` | angemeldet (Angaben, E-Mail, Passwort ändern; E-Mail und Passwort nicht während einer Übernahme: 403. Beide verlangen das aktuelle Passwort `current_password`; nach 5 falschen in 10 Minuten 429, bei HTMX ein Feldfehler mit 200, bei verknüpften Konten ebenso nach 15-mal 503 ohne freien Platz fürs Hashen, alle Formulare mit `current_password` zusammen gezählt. Ebenso antwortet `/account/email` nach 30 Antworten, ob es eine Adresse gibt, je Client-Netz und Stunde, zusammen mit `/register` gezählt. Müssen Adressen bestätigt werden (`requires_confirmed_addresses`), merkt `/account/email` die neue nur vor und schickt den Link dorthin: 503 ohne öffentliche Adresse, 502, wenn die Mail nicht hinausgeht, 429 an den Grenzen für Bestätigungsmails) |
| GET | `/account/second-factor` | angemeldet, mit `admin.access` oder `management.access` oder schon eingerichtetem Code, sonst 403; 403 während einer Übernahme. Zeigt QR-Code und Formular oder Stand und Formulare; speichert nichts, das Geheimnis steckt verschlüsselt im Formularwert `setup_token`. Ohne `APP_SECRET_KEY` nur ein Hinweis. `required` = `admin` oder `management`: Von diesem Bereich kommt jemand, oben steht der Grund, solange er stimmt; alles andere wird übergangen |
| POST | `/account/second-factor` | wie eben, der Zugang ist hier immer nötig: Code einrichten (`setup_token`, `new_code`, `current_password`, `required` wie eben). Zeigt einmal die Ersatzcodes, mit `required` samt Knopf in den Bereich, und beendet die anderen Sitzungen. 422 bei falschem Code, falschem Passwort oder abgelaufenem Formularwert (HTMX: Fragment `second_factor_content` mit 200), 409, wenn schon einer eingerichtet ist, 429 nach 5 falschen Passwörtern, 403, wenn das Konto in Keycloak noch einen Schritt braucht (offene Aktion), 503, wenn Keycloak ein verknüpftes Konto nicht prüfen kann |
| POST | `/account/second-factor/recovery-codes` | angemeldet, nicht während einer Übernahme: neue Ersatzcodes (`current_password`, `second_factor_code`, bei verknüpften Konten dazu `code` für Keycloak). Eine Meldung für falsches Passwort und falschen Code (422), 409 ohne Code oder wenn er gerade benutzt wurde, 429 wie oben |
| POST | `/account/second-factor/remove` | ebenso: Code entfernen, beendet die anderen Sitzungen. Danach Weiterleitung auf die Seite, ohne Zugang zu Admin und Verwaltung auf `/account` |
| POST | `/account/email-change/resend` | angemeldet (schickt den Link an die vorgemerkte Adresse noch einmal, sie gilt dann wieder 48 Stunden als vorgemerkt; HTMX: Fragment `account_email_form` + Toast, sonst Flash + Weiterleitung auf `/account`; 409, wenn nichts mehr vorgemerkt ist, 403 während einer Übernahme, Grenzen und Fehler wie `/account/confirm-email/resend`) |
| POST | `/account/email-change/discard` | angemeldet (verwirft die vorgemerkte Adresse und schließt ihre Links; Antworten wie `/account/email-change/resend`) |
| POST | `/impersonation/end` | angemeldet (beendet eine Übernahme) |
| POST | `/account/discord/connect` | angemeldet, Discord-Anbindung an (setzt das state-Cookie `respawn_discord_state` – 32 Byte Zufall, HttpOnly, SameSite=Lax, Pfad `/account/discord`, 10 Minuten – und leitet zu Discord weiter, Scopes `identify guilds.join`; 403 während einer Übernahme, 404 bei ausgeschalteter Anbindung) |
| GET | `/account/discord/callback` | angemeldet (Rückkehr von Discord mit `code` und `state`: speichert die Verknüpfung und holt das Konto auf den Server, danach Flash + Weiterleitung auf `/account`. **Bewusste Ausnahme von „GET ändert nichts“:** OAuth2 schreibt den Rückweg per GET vor; den CSRF-Schutz übernimmt der einmalige `state` aus dem Cookie, verglichen mit `subtle.ConstantTimeCompare`. Ohne oder mit falschem `state` 400, Discord-Konto schon anderweitig verknüpft 409, Übernahme 403) |
| POST | `/account/discord/unlink` | angemeldet (eigene Verknüpfung lösen; 403 während einer Übernahme) |
| POST | `/account/notifications` | angemeldet (Block „Benachrichtigungen“: ein Haken `is_enabled_<topic>_<channel>` je Thema und Kanal, z. B. `is_enabled_support_discord`, Tabelle `notification_preferences`, `internal/notifications`; Discord-Spalte nur mit verknüpftem Konto, E-Mail-Spalte nur bei aktivem Mailserver, Push-Spalte nur bei aktivem Web-Push; wird ein E-Mail-Haken ohne bestätigte Adresse eingeschaltet, geht sofort eine Bestätigungsmail hinaus) |
| POST | `/account/color-mode` | angemeldet (Karte „Farbschema“: `color_mode` = `system`, `light` oder `dark` für das eigene Konto, anderes → 422; auch während einer Übernahme; Flash + Weiterleitung auf `/account`, bei HTMX `HX-Redirect`. Wirkt nicht, solange eine `theme.css` [ohne beide Modi](../betrieb/theme.md#hell-und-dunkel) eingebunden ist) |
| POST | `/account/push/subscriptions` | angemeldet (Gerät für Push hinzufügen: `endpoint`, `p256dh`, `auth` – das Abo, das `pushManager.subscribe` im Browser liefert, als `URLSearchParams`; das Skript sendet `HX-Request`, damit Fehler als Klartext zurückkommen. Push aus → 404, Übernahme → 403, Endpunkt nicht bei einem Push-Dienst der Liste (https, Port 443, `fcm.googleapis.com`, `*.push.services.mozilla.com`, `*.push.apple.com`, `*.notify.windows.com`; nur Namen aus Buchstaben, Ziffern, Punkt und Bindestrich, die ganze Adresse nur sichtbares ASCII) oder Schlüssel ungültig → 422, mehr als 10 Geräte mit gültiger Sitzung → 422, Sitzung oder Konto endet währenddessen → 404. Erfolg: Flash + 204, das Skript lädt die Seite neu. Das Abo gehört zur Sitzung, ein vorhandener Endpunkt wechselt zum aktuellen Konto; `internal/webpush`) |
| POST | `/account/push/subscriptions/{id}/delete` | angemeldet (eigenes Gerät entfernen; fremde und unbekannte Nummer → 404; HTMX: Fragment `account_push_devices` + Toast, sonst Flash + Weiterleitung auf `/account`) |
| GET | `/account/confirm-email?token=…` | – (Seite hinter dem Link der Bestätigungsmail: zeigt die maskierte Adresse und einen Knopf, **ändert nichts** – Mail-Scanner, die Links vorab öffnen, bestätigen so nichts. Der Token steht nur im versteckten Feld; `internal/emailconfirm`) |
| POST | `/account/confirm-email` | – (bestätigt mit `token`: einmalig, 48 Stunden gültig, an Konto und Adresse gebunden; ungültig, benutzt, abgelaufen oder Adresse geändert → Meldung auf der Seite; 403 während einer Übernahme. Der Link an eine vorgemerkte Adresse ersetzt damit die alte und beendet alle Sitzungen des Kontos außer der des Browsers; hat das Konto sie schon, bestätigt er sie nur. Dabei außerdem 409, wenn sie inzwischen jemand anderem gehört, 422, wenn Keycloak sie ablehnt, 403 für ein gesperrtes Konto, 503, wenn Keycloak nicht antwortet – nur dann und nach einem internen Fehler gilt der Link weiter) |
| POST | `/account/confirm-email/resend` | angemeldet (Bestätigungsmail an die eigene Adresse, direkt im Request; höchstens alle 5 Minuten je Konto und Adresse, 10-mal am Tag je Konto und 10-mal am Tag je Adresse; HTMX: Toast; 403 während einer Übernahme) |
| POST | `/account/confirm-email/request` | – (Formular nach der Registrierung und bei gesperrter Anmeldung: `email`; antwortet für bekannte und unbekannte Adressen gleich) |
| GET | `/account/forgot-password` | – (Formular „Passwort vergessen?“; nur mit aktivem Mailserver und öffentlicher Adresse, sonst Hinweis; `internal/passwordreset`) |
| POST | `/account/forgot-password` | – (`email`; antwortet für jede Adresse gleich, die Mail geht im Hintergrund hinaus; Link 1 Stunde gültig; je Adresse höchstens alle 5 Minuten und 5-mal am Tag, je Client-IP 20 Anfragen pro Stunde, darüber 429; erster Administrator und gesperrte Konten bekommen keine Mail) |
| GET | `/account/reset-password?token=…` | – (Seite hinter dem Link: maskierte Adresse und Formular, **ändert nichts**; Token nur im versteckten Feld, `Cache-Control: no-store`) |
| POST | `/account/reset-password` | – (`token`, `password`, `password_confirm`: setzt das Passwort über `internal/credentials`, beendet alle Sitzungen des Kontos, bestätigt eine unbestätigte Adresse, schickt „Passwort geändert“; ungültig, benutzt, abgelaufen oder Adresse geändert → Meldung; 403 während einer Übernahme) |

## Events, Teamplanung und Turniere für Teilnehmer

**Eingeschränkte Events** (nur für bestimmte Rollen): Für alle ohne Berechtigung antwortet **jede** Adresse
unter `/events/{id}` – auch die aus den Tabellen unten – mit 404 wie bei einem unbekannten Event, vor jeder
Anmeldeprüfung (`internal/server/event_access.go`). Berechtigt sind Inhaber einer gewählten Rolle,
`events.manage`, `events.check_in` und Angemeldete. Ausnahme: `GET …/payment/return` und `…/payment/cancel`
gelten zusätzlich, wenn `token` eine Order dieses Events ist und deren **Zahler** es sehen darf; ist der
Browser dafür nicht eingeloggt, führt die Weiterleitung nach `/login?return_to=/events/{id}`.

| Methode | Pfad | Recht |
|---------|------|-------|
| POST/DELETE | `/events/{id}/attendance` | angemeldet (zum Event an- bzw. abmelden, nur bis zum Ende; Anmelden bei einem vollen Event ohne Eintritt: 409) |
| POST | `/events/{id}/payment` | angemeldet, nicht während einer Übernahme (Eintritt mit PayPal bezahlen: Weiterleitung 303 zu PayPal; normales Formular ohne HTMX; Felder `nickname` (mehrfach, die anderen Personen) und `is_self_included` – nur der Wert `false` lässt den Käufer aus, ohne beide Felder zahlt er für sich selbst; höchstens 10 Personen, 429 nach zu vielen Versuchen oder Nickname-Prüfungen) |
| GET | `/events/{id}/payment/others` | angemeldet, nicht während einer Übernahme (Seite „Clan-Anmeldung“; ist Online-Bezahlen nicht möglich – PayPal nicht bereit, kostenlos, vorbei, ausgebucht –, Weiterleitung auf `/events/{id}` mit Hinweis) |
| POST | `/events/{id}/payment/others` | angemeldet, nicht während einer Übernahme (Liste der Seite ändern: `nickname` mehrfach, `new_nickname`, `remove_nickname`, `is_self_included`; ändert nichts in der Datenbank; HTMX: nur das Fragment, immer 200; sonst ganze Seite, 422 bei Hinweis; jede Eingabe zählt gegen 30 Prüfungen je Konto und Stunde) |
| GET | `/events/{id}/payment/return?token=…` | – ohne Login (Rückweg von PayPal: bucht ab, wenn noch ein Platz frei ist, und setzt „bezahlt“; Flash, Weiterleitung auf `/events/{id}`) |
| GET | `/events/{id}/payment/cancel?token=…` | – ohne Login (Abbruch bei PayPal: ändert nichts, Flash, Weiterleitung auf `/events/{id}`) |
| POST | `/events/{id}/seat` | angemeldet, Status „bezahlt“ (ohne Eintritt auch „angemeldet“), Platzwahl offen (Platz wählen oder wechseln: `seat` = Bezeichnung wie `A-07`; ungültig 422, nicht im Plan 404, nicht angemeldet/berechtigt 403, belegt, gesperrt oder Platzwahl zu 409; mit HTMX immer 200 mit dem Abschnitt `event_seats` und Toast, ohne HTMX Flash und 303 auf `/events/{id}`; `internal/seats`) |
| DELETE | `/events/{id}/seat` | angemeldet, Status „bezahlt“ (ohne Eintritt auch „angemeldet“), Platzwahl offen (eigenen Platz freigeben; HTMX) |
| POST | `/events/{id}/presence` | Teammitglied (Block an-/abwählen: `block_start`, `is_present`) |
| POST | `/events/{id}/presence/day` | Teammitglied (alle Blöcke eines Tages an-/abwählen: `day` als `2026-11-13`, `is_present`; die Blöcke bestimmt der Server; Tag ohne Block 404, Abwählen mit eigener Schicht 409) |
| POST/DELETE | `/events/{id}/shifts/{shiftID}/assignment` | Teammitglied (selbst ein- bzw. austragen, nur vor Beginn) |
| GET | `/events/{id}/team/shifts?tab=…` | Teammitglied (Karte „Schichtplan“ mit gewähltem Tab, per HTMX nachgeladen) |
| POST/DELETE | `/events/{id}/tournaments/{tid}/registration` | angemeldet, berechtigt (Teamgröße 1: an- bzw. abmelden) |
| POST | `/events/{id}/tournaments/{tid}/teams` | angemeldet, berechtigt (Team gründen: `name`) |
| POST | `/events/{id}/tournaments/{tid}/teams/{teamID}/members` | angemeldet, berechtigt, mit Team-Passwort (Team beitreten) |
| POST | `/events/{id}/tournaments/{tid}/teams/{teamID}/password` | Kapitän, Anmeldephase (neues Team-Passwort) |
| POST | `/events/{id}/tournaments/{tid}/teams/{teamID}/captain` | Kapitän, Anmeldephase (Kapitänsamt übergeben: `user_id`; Team-Passwort wandert mit) |
| DELETE | `/events/{id}/tournaments/{tid}/teams/{teamID}/members/{userID}` | Kapitän bzw. man selbst, Anmeldephase (Mitglied entfernen, Team verlassen; Kapitän = Team auflösen; der Knopf „Team verlassen“ schickt `?expected_role=member` mit – ist man inzwischen Kapitän, kommt 409) |
| POST | `/events/{id}/tournaments/{tid}/matches/{matchID}/report` | Kapitän im Spiel (Ergebnis melden: `own_score`, `opponent_score` und die gezeigte Paarung `team1_id`, `team2_id` – fehlt sie oder stehen inzwischen andere Teams im Spiel, kommt 409; höchstens 10 geänderte Meldungen je Konto und Spiel, danach 429) |
| POST | `/events/{id}/tournaments/{tid}/highscores` | Teilnehmer bzw. Kapitän, solange das Einreichen offen ist (Highscore einreichen: `score`, `note`) |

## Meine LAN

`internal/dashboard`. Persönliche Übersicht des angemeldeten Teilnehmers; liest nur die eigenen Daten (Event
über `events.PickPersonalEvent`, eigene Turniere über `tournaments.Service.ListOwnTournaments`, eigene Schichten,
eigene offene Tickets). Das Fragment lädt sich alle 30 Sekunden per HTMX neu.

| Methode | Pfad | Recht |
|---------|------|-------|
| GET | `/dashboard` | angemeldet (ohne Login → `/login?return_to=…`; HTMX: Fragment `dashboard_content`, `Vary: HX-Request`) |

## Installierbare App

`internal/webapp`. Manifest, Icons, Service Worker und Offline-Seite machen Respawn auf dem Handy installierbar
(nur über HTTPS oder `localhost`: Browser registrieren Service Worker nur in sicheren Kontexten). Alle Routen sind
öffentlich, lesend und für alle gleich – nichts Persönliches. `/sw.js`, `/manifest.webmanifest` und `/app-icon/…`
laufen ohne Sitzungsabfrage und ohne Zeile im Anfrage-Protokoll (`webapp.IsAssetPath`, wie `/static/`).

| Methode | Pfad | Recht |
|---------|------|-------|
| GET | `/manifest.webmanifest` | – (`application/manifest+json`, `no-cache`; Name aus dem Seitentitel, Hintergrund des dunklen eingebauten Aussehens, Start `/dashboard`) |
| GET | `/app-icon/{size}` | – (nur 180, 192 und 512, sonst 404; PNG aus dem aktiven Favicon oder `web/static/app-icon.png`, `no-cache` + ETag) |
| GET | `/sw.js` | – (`web/static/js/service-worker.js` unter dem Wurzelpfad, damit der Scope `/` gilt; `no-cache` + ETag) |
| GET | `/offline` | – (die Seite „Keine Verbindung“; der Service Worker holt sie ohne Cookies und zeigt sie, wenn der Server nicht erreichbar ist) |

Der Service Worker speichert nur `/offline` und Dateien mit `?v=` (unveränderlich); Seiten, HTMX-Fragmente und
Formulare gehen immer ans Netz. Ein Fehler 502, 503 oder 504 **ohne** den Header `Respawn-App` stammt von
einem Proxy vor der App und zeigt ebenfalls die Offline-Seite (die App sendet den Header mit jeder Antwort).
Die CSP nennt `worker-src 'self'` und `manifest-src 'self'` ausdrücklich.

## Support für Teilnehmer

`internal/support`. Der Store prüft das Objekt: Teilnehmer-Routen lesen nur Tickets mit
`author_user_id` = eigenes Konto und nie interne Notizen; fremde Tickets → 404.

| Methode | Pfad | Recht |
|---------|------|-------|
| GET | `/support` | angemeldet (eigene Tickets, „Neu“-Markierung, Seiten) |
| GET/POST | `/support/new` | angemeldet (Ticket schreiben: `subject`, `category_id`, `event_id`, `body`; höchstens 10 nicht erledigte Tickets) |
| GET | `/support/{id}` | angemeldet, Autor (Ticket mit öffentlichen Beiträgen; setzt die Gelesen-Markierung) |
| POST | `/support/{id}/replies` | angemeldet, Autor (Antwort `body`; Status → offen, öffnet auch erledigte Tickets) |
| POST | `/support/{id}/close` | angemeldet, Autor (Status → erledigt) |

## Admin: Übersicht, Nutzer, Rollen

| Methode | Pfad | Recht |
|---------|------|-------|
| GET | `/admin` | `admin.access` (Übersicht: Karten Sicherheit, Gerade aktiv, Discord, Web-Push, E-Mail, PayPal, Keycloak, Nutzer und System aus `internal/overview` – jede nur mit dem Recht ihrer eigenen Seite, „Gerade aktiv“ und „System“ für alle; die Karten laden sich alle 30 Sekunden per HTMX neu: dann nur das Fragment `admin_overview_cards`) |
| GET | `/admin/users`, `/admin/users/{id}` | + `users.view`; `/admin/users` nimmt `q`, `role`, `page` und `source` (`local`, `keycloak`, `no_password`, `incomplete`) und zeigt über der Suche die Zahl der Nutzer und Rollen und „Rollen im Überblick“ (nur auf der ganzen Seite, nicht im Such-Fragment) |
| POST/DELETE | `/admin/users…` | + `users.manage` bzw. `users.roles`; Speichern verlangt den geladenen Stand `form_version`, sonst 409 |
| POST | `/admin/users/{id}/internal-note` | + `users.manage`: `internal_note` (Klartext, höchstens 2000 Zeichen, leer = löschen) speichern; 403 bei Konten mit mehr Rechten und während einer Übernahme |
| POST | `/admin/users/{id}/impersonate` | + `users.impersonate` (Nutzer übernehmen) |
| POST | `/admin/users/{id}/second-factor/remove` | + `users.manage`: den Code eines anderen Kontos entfernen und alle seine Sitzungen beenden; 403 beim eigenen Konto, bei Konten mit mehr Rechten und während einer Übernahme, 409, wenn keiner eingerichtet ist |
| POST | `/admin/users/{id}/email-confirmed` | + `users.manage` (Adresse als bestätigt markieren, `internal/emailconfirm`; das Feld `email` ist die angezeigte Adresse, fehlt sie oder weicht sie ab: 409; gibt ein wartendes Konto zum Anmelden frei und schaltet ein gesperrt angelegtes Keycloak-Konto frei) |
| POST | `/admin/users/{id}/discord/unlink` | + `discord.manage` (Discord-Verknüpfung des Kontos lösen) |
| * | `/admin/roles…` | + `roles.manage` (Speichern verlangt den geladenen Stand `form_version`, sonst 409; Ändern von „Team“ und Löschen einer Team-Rolle verknüpfen bzw. lösen die Inhaber in Keycloak; `is_team` und bei Team-Rollen `is_default` zählen nur von Administratoren, sonst bleibt der gespeicherte Stand; eine Team-Rolle löschen nur Administratoren, sonst 403; „/“ im Namen ist ein Feldfehler, ebenso ein reservierter Name wie `admin`, wenn kein Administrator ihn vergibt) |

## Admin: Artikel, Galerie, Team, Darstellung

| Methode | Pfad | Recht |
|---------|------|-------|
| * | `/admin/articles…` | + `articles.edit` (Löschen: `articles.delete`; Versionen wie bei News unter `/admin/articles/{id}/versions…`; `form_version` beim Speichern und Wiederherstellen wie bei News) |
| POST | `/admin/articles/order` | + `articles.edit` – Reihenfolge per Drag & Drop (Feld `order` = Artikel-IDs in neuer Reihenfolge, höchstens 500; ungültige und unbekannte IDs werden ignoriert, fehlende rücken ans Ende); Antwort: neu gerenderte Liste |
| POST | `/admin/articles/{id}/move?direction=up\|down` | + `articles.edit` – Artikel um eine Stelle verschieben; HTMX: neue Liste, ohne JavaScript Weiterleitung auf `/admin/articles` |
| * | `/admin/gallery…` | + `gallery.manage` (Hochladen ins Album zusätzlich `media.upload`; Feld `form_version` beim Speichern eines Albums wie bei News; höchstens 500 Bilder je Hinzufügen und 5.000 je Sortieren, sonst 422) |
| POST | `/admin/team/order` | + `team.manage` – Reihenfolge per Drag & Drop (Feld `order` = Nutzer-IDs in neuer Reihenfolge, höchstens 500; nur aktuelle Mitglieder zählen, ungültige und fremde IDs werden ignoriert, fehlende rücken ans Ende); Antwort: neu gerenderte Liste |
| * | `/admin/team…` | + `team.manage` (Foto hochladen zusätzlich `media.upload`; frühere Mitglieder mit Foto: nur `GET /admin/team/{id}` und `DELETE …/photo`) |
| * | `/admin/settings/appearance…` | + `site.manage` (Seitentitel, Datum und Zahlen, öffentliche Adresse `POST …/public-url` nur für Administratoren, Banner, Favicon; Hochladen zusätzlich `media.upload`) |
| POST | `/admin/settings/appearance/theme-folder` | + `site.manage` – aktives Theme wählen (Feld `active_theme` = Name eines Unterordners von `THEME_DIR`, leer = eingebautes Theme; unbekannter Name 422, nichts gespeichert; `internal/theme`) |
| POST | `/admin/settings/appearance/theme-folder/reload` | + `site.manage` – Theme-Ordner neu durchsuchen, Templates und `theme.css` des aktiven Themes neu lesen |
| GET | `/admin/settings/agpl` | + `site.manage` – Link zum Quellcode in der Fußzeile ansehen |
| POST | `/admin/settings/agpl` | + `site.manage`, nur Administratoren (speichern: `label` höchstens 60 Zeichen, `url` mit `http(s)`, höchstens 500 Zeichen; leer = Standard) |

## Admin: Mediathek

| Methode | Pfad | Recht |
|---------|------|-------|
| GET | `/admin/media`, `/admin/media/{id}` | + `media.view` |
| POST | `/admin/media` | + `media.upload` (Upload der Mediathek und des Editors der Artikel, max. 50 MB, 60 Megapixel und 65.535 Pixel je Seite; die Editoren der Verwaltung haben eigene Upload-Routen) |
| POST/DELETE | `/admin/media/{id}/tags`, `/admin/media/{id}` | + `media.view` + `media.manage` |

## Verwaltung: Start

Die Verwaltung (Menüpunkt „Verwaltung“, Paket `internal/management`) bündelt die laufende Arbeit der
Orga: News, Rundmails und alles rund um Events. Sichtbar ist sie nur mit `management.access` („Verwaltung
öffnen“) und mindestens einem Recht des Bereichs (`news.create`, `news.edit`, `news.delete`, `circulars.manage`,
`circulars.send`, `events.manage`, `events.check_in`, `tournaments.manage`, `locations.manage`, `support.manage`,
`sponsors.manage`).

| Methode | Pfad | Recht |
|---------|------|-------|
| GET | `/management` | `management.access` – leitet auf die erste Seite weiter, die das Konto öffnen darf, in der Reihenfolge des Menüs (News zuerst; 403 ohne passendes Recht) |

## Verwaltung: News

| Methode | Pfad | Recht |
|---------|------|-------|
| GET | `/management/news` | `management.access` + eines der News-Rechte |
| GET/POST | `/management/news/new`, `/management/news` | + `news.create` |
| GET/POST | `/management/news/{id}` | + `news.edit` (Feld `notifies_on_publish`: Schalter „Bei Veröffentlichung benachrichtigen“, wie bei `/management/news`; Feld `form_version`: Stand beim Laden, 409 ohne gültigen Stand oder wenn inzwischen jemand gespeichert hat) |
| DELETE | `/management/news/{id}` | + `news.delete` |
| POST | `/management/news/preview` | + `news.create` oder `news.edit` (Markdown-Vorschau) |
| POST | `/management/news/upload` | + `news.create` oder `news.edit`, zusätzlich `media.upload` (Bild-Upload des Editors) |
| GET | `/management/news/{id}/versions`, `…/versions/{v}` | + `news.edit` (Versionsliste mit zehn je Seite, `?page=`; Vergleich mit der Vorversion) |
| POST | `/management/news/{id}/versions/{v}/restore` | + `news.edit` (Titel und Text wiederherstellen; `form_version` wie beim Speichern) |
| GET/POST | `/management/news/{id}/circular` | + `circulars.manage` und `news.edit` (Karte „Rundmail“ im Editor; POST legt einen Rundmail-Entwurf aus der News an, 422 bei News-Entwurf) |

## Verwaltung: Rundmails

Paket `internal/circulars`. Geändert, mit Quellen versehen und gelöscht werden nur Entwürfe (sonst 409). Das Speichern eines Entwurfs und das
Umbenennen einer Gruppe tragen den geladenen Stand (`form_version`) und antworten mit 409, wenn er veraltet ist.

| Methode | Pfad | Recht |
|---------|------|-------|
| GET | `/management/circulars` (`q`, `status=draft\|scheduled\|sent`) | `management.access` + `circulars.manage` oder `circulars.send` |
| GET | `/management/circulars/{id}` (Editor, geplante Mail oder Bericht) | + `circulars.manage` oder `circulars.send` |
| GET/POST | `/management/circulars/new`, `/management/circulars` | + `circulars.manage` |
| POST, DELETE | `/management/circulars/{id}` | + `circulars.manage` |
| POST | `/management/circulars/preview` | + `circulars.manage` (Markdown-Vorschau) |
| POST | `/management/circulars/upload` | + `circulars.manage`, zusätzlich `media.upload` (Bild-Upload des Editors) |
| POST, DELETE | `/management/circulars/{id}/sources`, `…/sources/{sourceID}` | + `circulars.manage` (Empfängerquellen) |
| POST | `/management/circulars/{id}/test-mail` | + `circulars.manage` (nur an die eigene Adresse; 403 bei Übernahme, 409 wenn gesendet) |
| GET | `/management/circulars/{id}/send` | + `circulars.send` (Bestätigungsseite, ändert nichts) |
| POST | `/management/circulars/{id}/send` | + `circulars.send` (`edit_count`, `timing=now\|at\|with_news`, `scheduled_at`; 403 bei Übernahme oder wenn das Konto inzwischen nicht mehr senden darf, 409 kein Entwurf mehr oder geändert, 422 niemand erreichbar/Zeitpunkt ungültig/News nicht geplant, 503 bei „jetzt“ ohne Mailserver oder öffentliche Adresse) |
| POST | `/management/circulars/{id}/unschedule` | + `circulars.send` (Planung aufheben; 409, wenn nicht geplant) |
| GET/POST | `/management/circular-groups` | + `circulars.manage` (Empfängergruppen, anlegen) |
| GET/POST/DELETE | `/management/circular-groups/{id}` | + `circulars.manage` |
| GET | `/management/circular-groups/{id}/candidates` (`q`) | + `circulars.manage` (Suche nach Nickname, Name und E-Mail, nur aktive Konten, die noch nicht Mitglied sind) |
| POST, DELETE | `/management/circular-groups/{id}/members`, `…/members/{userID}` | + `circulars.manage` |

## Verwaltung: Events

| Methode | Pfad | Recht |
|---------|------|-------|
| * | `/management/events…` | + `events.manage` (`/management/events/{id}` Seite des Events mit Teilnehmerliste, `?q=…&status=…&page=…`; `/management/events/{id}/edit` Formular; beim Ändern `form_version` mit dem geladenen Stand, veraltet oder fehlend 409) |
| GET | `/management/events/{id}/attendees/candidates?q=…` | + `events.manage` (Suche „Teilnehmer anmelden“) |
| POST | `/management/events/{id}/attendees` | + `events.manage` (Nutzer mit Status anmelden, ohne Regelprüfung) |
| POST | `/management/events/{id}/attendees/{userID}/status` | + `events.manage` (Status ändern; „angemeldet“ gibt den Sitzplatz frei) |
| DELETE | `/management/events/{id}/attendees/{userID}` | + `events.manage` (Anmeldung entfernen) |
| POST | `/management/events/{id}/payments/shares/{shareID}/refund` | + `events.manage` + `payments.refund` (Anteil einer Person mit gelöschtem Konto an den Zahler erstatten, optional `status` und `page` der Liste; 404 unbekannt oder anderes Event, 409 nicht bezahlt, Konto noch da, in PayPal ging schon etwas zurück, das niemandem zugeordnet ist, oder von PayPal abgelehnt, 503 wenn PayPal nicht erreichbar ist) |
| GET | `/management/events/{id}/payments/{paymentID}/paypal-refund?share_id=…` | + `events.manage` + `payments.refund` (Seite „In PayPal erstattet“: fragt PayPal, was zurückging, und zeigt, was sich eintragen lässt; ändert nichts; optional `status` und `page` der Liste; 404 unbekannt, anderes Event oder Person einer anderen Zahlung, 409 nichts einzutragen. Lässt sich PayPal nicht fragen, steht der Grund auf der Seite) |
| POST | `/management/events/{id}/payments/{paymentID}/paypal-refund` | + `events.manage` + `payments.refund` (die Erstattung eintragen, ohne etwas zu überweisen: `share_id` und `amount` für eine Person oder `is_whole_payment=true` für die ganze Zahlung; 404 und 409 wie oben, 409 auch im anderen Modus oder wenn PayPal die Zahlung nicht kennt, 503 wenn PayPal nicht erreichbar ist; passt der Betrag nicht mehr, kommt das Formular mit dem neuen Stand zurück) |
| POST | `/management/events/{id}/attendees/{userID}/refund` | + `events.manage` + `payments.refund` (den PayPal-Anteil der Anmeldung voll an den Zahler erstatten, „bezahlt“ → „angemeldet“; 409 ohne Zahlung, bei nicht zugeordneten Erstattungen in PayPal oder bei Ablehnung durch PayPal, 503 wenn PayPal nicht erreichbar ist) |
| GET | `/management/events/{id}/payments?status=…&page=…` | + `events.manage` (alle PayPal-Zahlungen des Events, neueste zuerst, 50 je Seite) |
| GET | `/management/events/seating-plan-options?location_id=…` | + `events.manage` (Sitzplan-Optionen einer Location für das Event-Formular) |
| GET | `/management/events/{id}/seats?q=…&seat=…&page=…` | + `events.manage` + `seats.manage` (Platzvergabe: Plan zum Ansehen, Liste der Personen mit Status bezahlt/Orga mit „Zuweisen“/„Umsetzen“ (`seat` = `with`/`without`), Karte „Gesperrte Plätze“ mit dem Knopf „Platz sperren“; mit HTMX nur die Ergebnisliste; ohne Sitzplan 404; `internal/seats`) |
| GET | `/management/events/{id}/seats/assign?user_id=…&q=…&seat=…&page=…` | + `events.manage` + `seats.manage` (Seite „Platz für <Nickname> wählen“, nur der Sitzplan: freie und gesperrte Plätze sind Knöpfe, Feld `reason`; unbekannte oder fehlende Person 404, nur angemeldet 422; `q`, `seat` und `page` halten Rückweg und Formularadresse der Liste; ohne Sitzplan 404) |
| GET | `/management/events/{id}/seats/blocks/new?q=…&seat=…&page=…` | + `events.manage` + `seats.manage` (Seite „Platz sperren“, nur der Sitzplan: freie Plätze sind Knöpfe, Feld `note`; ohne Sitzplan 404) |
| POST | `/management/events/{id}/seats` | + `events.manage` + `seats.manage` (Platz zuweisen oder umsetzen, der Klick auf einen Platz der Seite `…/seats/assign`: `user_id`, `seat`, optional `reason` – höchstens 100 Zeichen, eine Zeile ohne Steuerzeichen, sonst 422; der Grund wird nicht am Platz gespeichert, sondern geht nur in Mail und Push „Platz geändert“; ohne Zeitfenster, nur bezahlt/Orga – sonst 422; von einer anderen Person belegt 409; ein **gesperrter** Platz lässt sich vergeben: die Sperre des Events wird gelöscht, eine Sperre aus dem Sitzplan nur für dieses Event aufgehoben (`event_lifted_plan_blocks`), die Meldung sagt es; ohne HTMX Flash und 303 zurück zur Liste mit `q`, `seat`, `page`, bei einem Fehler die Wählseite neu mit Meldung im Status des Fehlers; mit HTMX Inhalt neu bzw. Fehlermeldung) |
| DELETE | `/management/events/{id}/seats` | + `events.manage` + `seats.manage` (alle Reservierungen und Sperren des Events aufheben; aufgehobene Sperren aus dem Sitzplan gelten wieder) |
| DELETE | `/management/events/{id}/seats/{userID}` | + `events.manage` + `seats.manage` (Platz einer Person freigeben; ohne Platz 404) |
| POST | `/management/events/{id}/seats/blocks` | + `events.manage` + `seats.manage` (freien Platz für dieses Event sperren, der Klick auf einen Platz der Seite `…/seats/blocks/new`: `seat`, `note` höchstens 100 Zeichen, eine Zeile ohne Steuerzeichen, sonst 422; belegt oder schon gesperrt – auch durch den Sitzplan – 409; Antwort wie beim Zuweisen) |
| DELETE | `/management/events/{id}/seats/blocks/{seat}` | + `events.manage` + `seats.manage` (Sperre aufheben: eine Sperre des Events wird gelöscht, eine Sperre aus dem Sitzplan nur für dieses Event aufgehoben; nicht gesperrt 404) |

## Verwaltung: Check-in

Die Check-in-Kasse (`internal/events/admin_check_in*.go`). Alle Routen brauchen `management.access` und
`events.check_in`, unabhängig von `events.manage`. Aktionen tragen Suche, Filter und Seite der Liste in der
Adresse (`q`, `filter` = `missing`/`checked-in`, `page`) und antworten mit HTMX mit Liste, Zähler und
Personen-Panel. Eine Person, die nicht zum Event angemeldet ist, ergibt 404. Ist das Event vorbei, antworten alle Routen mit `{id}`
mit 409, der Zähler zusätzlich mit `HX-Refresh: true`: Eine offene Kasse lädt sich dann neu und zeigt, warum sie geschlossen ist.

| Methode | Pfad | Zweck |
|---------|------|-------|
| GET | `/management/check-in` | Eventwahl (laufende und kommende); genau ein laufendes Event leitet auf seine Kasse |
| GET | `/management/check-in/{id}` | Kasse ohne Kopf- und Fußzeile; mit HTMX nur die Liste, beim Treffer einer LAN-Card samt Panel |
| GET | `/management/check-in/{id}/counts` | Zähler der Kopfleiste (alle 30 Sekunden per HTMX) |
| POST/DELETE | `/management/check-in/{id}/attendees/{userID}/checked-in` | einchecken (wiederholbar, die erste Uhrzeit bleibt; 409 ohne Zahlung bei Events mit Eintritt) / zurücknehmen |
| POST | `/management/check-in/{id}/attendees/{userID}/paid` | „angemeldet“ → „bezahlt“, ohne einzuchecken (409 bei anderem Status oder solange PayPal prüft) |
| GET | `/management/check-in/{id}/attendees/{userID}` | Personen-Panel mit dem nächsten Schritt (ohne HTMX die Kasse mit offenem Panel); für ein aktives, nicht angemeldetes Konto nur lesend mit „Anmelden“ (404 bei gesperrtem oder unbekanntem Konto ohne Anmeldung) |
| POST | `/management/check-in/{id}/attendees/{userID}/profile` | `first_name`, `last_name`, `birth_date`, `lan_card_id` speichern (403 bei Konten mit mehr Rechten und während einer Übernahme) |
| GET | `/management/check-in/{id}/candidates?q=…` | aktive, noch nicht angemeldete Konten (höchstens 10) |
| POST | `/management/check-in/{id}/attendees/{userID}/internal-note` | `internal_note` speichern (wie im Admin; 404 ohne Anmeldung zu diesem Event, 403 bei Konten mit mehr Rechten und während einer Übernahme) |
| POST | `/management/check-in/{id}/attendees` | `user_id`, `status` = `registered`: nur anmelden – weder bezahlt noch eingecheckt (422 für jeden anderen Status, 409 wenn schon angemeldet, 404 gesperrtes Konto) |

## Verwaltung: Teamplanung

| Methode | Pfad | Recht |
|---------|------|-------|
| GET/POST | `/management/events/{id}/team` | + `events.manage` (Teamplanung: Seite; Anwesenheitsfenster und Blocklänge speichern) |
| GET | `/management/events/{id}/team/shifts?tab=…` | + `events.manage` (Abschnitt „Schichten“ mit gewähltem Tab, per HTMX nachgeladen) |
| POST | `/management/events/{id}/team/shift-types` | + `events.manage` (Schichtart samt Schichten anlegen) |
| POST/DELETE | `/management/events/{id}/team/shift-types/{typeID}` | + `events.manage` (Name und Personen ändern; Schichtart löschen) |
| POST | `/management/events/{id}/team/shift-types/{typeID}/shifts` | + `events.manage` (Schicht hinzufügen) |
| POST/DELETE | `/management/events/{id}/team/shifts/{shiftID}` | + `events.manage` (Schicht verschieben – hat eine eingetragene Person in der neuen Zeit schon eine andere Schicht, 409 mit Person und Schicht –; löschen) |
| POST | `/management/events/{id}/team/shifts/{shiftID}/assignments` | + `events.manage` (Mitglied eintragen: `user_id`) |
| DELETE | `/management/events/{id}/team/shifts/{shiftID}/assignments/{userID}` | + `events.manage` (Mitglied austragen) |

## Verwaltung: Turniere

| Methode | Pfad | Recht |
|---------|------|-------|
| * | `/management/tournament-templates…` | + `tournaments.manage` (Liste, `/new`, `/{id}` Seite, `/{id}/edit`, `/{id}/versions/{version}`, POST `/preview`, DELETE `/{id}`) |
| POST | `/management/tournament-templates/upload` | + `tournaments.manage` + `media.upload` (Bild-Upload des Regel-Editors) |
| GET/POST | `/management/events/{id}/tournaments/new`, `/management/events/{id}/tournaments` | + `tournaments.manage` (Turnier anlegen) |
| GET/POST/DELETE | `/management/events/{id}/tournaments/{tid}` | + `tournaments.manage` (Seite mit Teams und Baum; ändern; löschen; `/edit` Formular) |
| POST | `/management/events/{id}/tournaments/{tid}/upgrade` | + `tournaments.manage` (auf neueste Vorlagen-Version) |
| DELETE | `/management/events/{id}/tournaments/{tid}/teams/{teamID}`, `…/entries/{userID}` | + `tournaments.manage` (Team bzw. Person entfernen, erstattet) |
| GET | `/management/events/{id}/tournaments/{tid}/candidates?q=…`, `…/teams/{teamID}/candidates?q=…` | + `tournaments.manage` (Suche nach Nickname: wen die Orga eintragen kann, Fragment) |
| POST | `/management/events/{id}/tournaments/{tid}/entries` | + `tournaments.manage` (Teilnehmer eintragen, Teamgröße 1: `user_id`) |
| POST | `/management/events/{id}/tournaments/{tid}/teams` | + `tournaments.manage` (Team anlegen: `name`, `captain_user_id`) |
| POST | `/management/events/{id}/tournaments/{tid}/teams/{teamID}/members` | + `tournaments.manage` (Mitglied hinzufügen ohne Team-Passwort: `user_id`) |
| POST | `/management/events/{id}/tournaments/{tid}/seeding` | + `tournaments.manage` (Team auf die Setzliste setzen, ans Ende: `team_id`; nur Anmeldephase, nicht Highscore) |
| POST | `/management/events/{id}/tournaments/{tid}/seeding/order` | + `tournaments.manage` (Reihenfolge der Setzliste nach Drag & Drop: `order` je Team-ID; antwortet immer mit dem Abschnitt „Teams“) |
| POST | `/management/events/{id}/tournaments/{tid}/seeding/{teamID}/move?direction=up\|down` | + `tournaments.manage` (gesetztes Team einen Platz verschieben) |
| DELETE | `/management/events/{id}/tournaments/{tid}/seeding/{teamID}` | + `tournaments.manage` (Team von der Setzliste nehmen) |
| POST | `/management/events/{id}/tournaments/{tid}/draw` | + `tournaments.manage` (Auslosen: Status `drawn`; nicht Highscore) |
| POST | `/management/events/{id}/tournaments/{tid}/start` | + `tournaments.manage` (Turnier starten; Bracket-Modi aus dem Status `drawn`, Highscore aus der Anmeldephase) |
| POST | `/management/events/{id}/tournaments/{tid}/schedule/settings` | + `tournaments.manage` (Karte „Zeitplan“, Anmeldephase und ausgelost – dort werden alle Rundenzeiten neu berechnet: `round_minutes`, leer = Vorlage; `changeover_minutes`) |
| POST | `/management/events/{id}/tournaments/{tid}/schedule/breaks` | + `tournaments.manage` (Pause hinzufügen, Anmeldephase und ausgelost: `break_name`, `break_starts_at`, `break_ends_at`) |
| DELETE | `/management/events/{id}/tournaments/{tid}/schedule/breaks/{breakID}` | + `tournaments.manage` (Pause entfernen, Anmeldephase und ausgelost) |
| POST | `/management/events/{id}/tournaments/{tid}/schedule/time-slots` | + `tournaments.manage` (Rundenzeiten einzeln setzen, nur ausgelost: `starts_at_<Runde>` je Runde als `datetime-local`; Protokoll „Rundenzeiten einzeln gesetzt“) |
| POST | `/management/events/{id}/tournaments/{tid}/matches/{matchID}/confirm` | + `tournaments.manage` (Meldung bestätigen, aus dem Baum; `score1`, `score2`, `team1_id`, `team2_id` nennen die gezeigte Meldung – hat sie sich geändert, kommt 409) |
| GET | `/management/events/{id}/tournaments/{tid}/matches/{matchID}` | + `tournaments.manage` (Spielseite mit Werkzeugen und Protokoll) |
| POST | `/management/events/{id}/tournaments/{tid}/matches/{matchID}/score`, `…/walkover`, `…/reset` | + `tournaments.manage` (Ergebnis eintragen/korrigieren: `score1`, `score2`; kampflos: `winner_team_id`; zurücksetzen – jeweils `reason` und die gezeigte Paarung `team1_id`, `team2_id`, leer = Platz frei; andere Paarung → 409. Die Rückfrage schickt je Folgespiel, das zurückgesetzt werden darf, ein `reset_match_id`) |
| POST | `/management/events/{id}/tournaments/{tid}/matches/{matchID}/note` | + `tournaments.manage` (Hinweis: `note`) |
| GET | `/management/events/{id}/tournaments/{tid}/teams/{teamID}` | + `tournaments.manage` (Teamseite mit Werkzeugen und Protokoll) |
| POST | `/management/events/{id}/tournaments/{tid}/teams/{teamID}/name`, `…/captain` | + `tournaments.manage` (umbenennen: `name`; Kapitän: `captain_user_id`) |
| POST | `/management/events/{id}/tournaments/{tid}/teams/{teamID}/members/{userID}/replacement` | + `tournaments.manage` (Mitglied tauschen: `replacement_user_id`) |
| POST/DELETE | `/management/events/{id}/tournaments/{tid}/teams/{teamID}/disqualification` | + `tournaments.manage` (disqualifizieren: `are_tokens_refunded`, `reason`; aufheben) |
| POST | `/management/events/{id}/tournaments/{tid}/schedule`, `…/swap` | + `tournaments.manage` (Zeitplan: `from_time_slot`, `shift_minutes`; tauschen: `first_team_id`, `second_team_id`) |
| POST | `/management/events/{id}/tournaments/{tid}/playoff` | + `tournaments.manage` (K.-o.-Runde nach Gruppen bzw. Schweizer Runden starten) |
| POST | `/management/events/{id}/tournaments/{tid}/swiss-rounds` | + `tournaments.manage` (nächste Schweizer Runde auslosen) |
| POST | `/management/events/{id}/tournaments/{tid}/highscores` | + `tournaments.manage` (Wert für ein Team eintragen, gleich bestätigt: `team_id`, `score`, `note`) |
| POST | `/management/events/{id}/tournaments/{tid}/highscores/{entryID}/confirmation`, `…/rejection` | + `tournaments.manage` (Einreichung bestätigen; ablehnen bzw. bestätigten Wert zurücknehmen: `reason`) |
| POST | `/management/events/{id}/tournaments/{tid}/reset`, `…/cancellation` | + `tournaments.manage` (zurücksetzen: `reason`; abbrechen: `are_tokens_refunded`, `reason`) |

## Verwaltung: Locations

| Methode | Pfad | Recht |
|---------|------|-------|
| * | `/management/locations…` | + `locations.manage` (Liste, `/new`, `/{id}` Seite der Location, `/{id}/edit` Formular, DELETE `/{id}` löschen; Formularfelder `name`, `street`, `postal_code`, `city` und optional `website_url` – nur `http(s)://`, höchstens 500 Zeichen –, beim Ändern `form_version` mit dem geladenen Stand, veraltet oder fehlend 409) |
| POST | `/management/locations/{id}/seating-plans` | + `locations.manage` (Sitzplan anlegen, danach Editor) |
| GET/POST/DELETE | `/management/locations/{id}/seating-plans/{planID}` | + `locations.manage` (Editor; Speichern mit `name`, `width`, `height`, `cells` und `groups` als JSON und `version` – Stand des geladenen Plans, veraltet oder fehlend 409, die neue Version kommt im Header `X-Seating-Plan-Version` –; fehlt ein Platz, den ein laufendes oder kommendes Event reserviert oder gesperrt hat, 409 mit Event und Plätzen; in `cells` trägt ein Platz `blocked` und optional `blockNote` (höchstens 100 Zeichen) – eine Sperre auf einem anderen Feldtyp oder ein Grund ohne Sperre ist 422, nennt die Antwort „Schon vergeben …“, behält die Person den neu gesperrten Platz; löschen) |

## Verwaltung: Sponsoren

| Methode | Pfad | Recht |
|---------|------|-------|
| * | `/management/sponsors…` | + `sponsors.manage` (Liste mit `status`, `q`; `/new`, `/{id}` Seite, `/{id}/edit` Formular, POST `/preview`, DELETE `/{id}` löschen) |
| POST | `/management/sponsors/upload` | + `sponsors.manage` + `media.upload` (Bild-Upload des Editors für den Info-Text) |
| GET/POST/DELETE | `/management/sponsors/{id}/picker`, `…/logo/upload`, `…/logo/select`, `…/logo` | + `sponsors.manage` (Logo wählen, hochladen – zusätzlich `media.upload` –, setzen, entfernen) |
| GET/POST | `/management/sponsor-levels`, `/management/sponsor-levels/{id}` | + `sponsors.manage` (Stufen: Liste, anlegen, ändern mit `name`, `position`) |
| DELETE | `/management/sponsor-levels/{id}` | + `sponsors.manage` (Stufe löschen) |

## Admin: Keycloak

| Methode | Pfad | Recht |
|---------|------|-------|
| GET | `/admin/settings/keycloak` | + `keycloak.manage` (Einstellungen und Verbindungstest) |
| POST | `/admin/settings/keycloak` | + `keycloak.manage`, nur Administratoren (speichern: `is_enabled`, `issuer_url`, `internal_url`, `client_id`, `client_secret` – leer = behalten –, `allows_new_users`, `keeps_local_passwords`, `is_account_sync_enabled`, `group_parent_name`) |
| POST | `/admin/settings/keycloak/test` | + `keycloak.manage` (Verbindung mit den gespeicherten Einstellungen testen, Antwort: Bericht als Fragment) |
| POST | `/admin/settings/keycloak/transfer` | + `keycloak.manage`, nur Administratoren (alle unverknüpften Team-Mitglieder nach Keycloak übertragen; HTMX: Bericht als Fragment, sonst Flash + Weiterleitung; 503 ohne Keycloak) |
| POST | `/admin/settings/keycloak/import` | + `keycloak.manage`, nur Administratoren (Team-Konten aus Keycloak übernehmen: bestehende Konten von Team-Mitgliedern verknüpfen, neue Konten nur, wenn eine Standardrolle zum Team gehört; HTMX: Bericht als Fragment, sonst Flash + Weiterleitung; 503 ohne Keycloak) |
| POST | `/admin/settings/keycloak/local-passwords/clear` | + `keycloak.manage`, nur Administratoren (lokale Passwort-Kopien verknüpfter Konten löschen, wenn Keycloak ein Passwort hat) |
| POST | `/admin/settings/keycloak/sync` | + `keycloak.manage` (Gruppen, Konten und Team-Mitgliedschaften jetzt mit Keycloak abgleichen, `internal/keycloaksync`; HTMX: Fragment `keycloak_sync_report`, sonst Flash + Weiterleitung; 409 wenn der Abgleich ausgeschaltet ist, 503 ohne Keycloak) |

## Admin: Discord

Alle Routen brauchen `+ discord.manage` (`internal/discord`, `internal/discordsync`; Nachrichten in `internal/notifications`).
Die Schritte antworten bei HTMX mit `HX-Redirect` auf `/admin/settings/discord` bzw. bei Feldfehlern mit der Karte des
Schritts (Status 200), ohne HTMX mit Weiterleitung bzw. der ganzen Seite (422). Bot-Token und Client Secret
gehen nie zurück an den Browser.

| Methode | Pfad | Recht |
|---------|------|-------|
| GET | `/admin/settings/discord` | + `discord.manage` (Einrichtung in Schritten; die Prüfliste wird per `hx-trigger="load"` nachgeladen) |
| GET | `/admin/settings/discord/checks` | + `discord.manage` (Prüfliste; HTMX: Fragment `discord_checks`, sonst die ganze Seite mit gefüllter Prüfliste; nur lesende Anfragen an Discord) |
| POST | `/admin/settings/discord/bot` | + `discord.manage`, nur Administratoren (Schritt 1: `bot_token` prüfen, Bot-Name und Application ID übernehmen) |
| POST | `/admin/settings/discord/intent` | + `discord.manage` (Server Members Intent einschalten, `PATCH /applications/@me`; HTMX: neue Prüfliste) |
| POST | `/admin/settings/discord/server` | + `discord.manage`, nur Administratoren (Schritt 3: `guild_id` aus der Serverliste des Bots) |
| POST | `/admin/settings/discord/login` | + `discord.manage`, nur Administratoren (Schritt 4: `client_secret` – leer = behalten –, Secret wird bei Discord geprüft; die Adresse kommt aus Darstellung) |
| POST | `/admin/settings/discord/options` | + `discord.manage`, nur Administratoren (Schritt 5: `announcement_channel_id`, `is_nickname_sync_enabled`, `notifies_tournament_start`, `notifies_next_match`, `ticket_channel_id`, `ticket_mention_role_id`, `notifies_ticket_created`, `notifies_ticket_user_reply`, `notifies_ticket_direct_messages`, `news_channel_id`, `news_mention_role_id`, `notifies_news_published`) |
| POST | `/admin/settings/discord/server-card` | + `discord.manage` (Karte „Discord-Banner“: `is_server_card_enabled`, `server_card_header` – `logo_white`, `logo_blurple` oder `banner`, jeder andere Wert und ein fehlendes Feld sind ein Feldfehler –, `invite_channel_id` – der Bot muss dort Einladungen erstellen dürfen; aktualisiert die Karte vor der Weiterleitung) |
| POST | `/admin/settings/discord/roles` | + `discord.manage` (Schritt 6: Zuordnung, ein Feld `discord_role_id_<Rollen-ID>` je Respawn-Rolle; nur Rollen, die Discord gerade liefert) |
| POST | `/admin/settings/discord/roles/{id}/create` | + `discord.manage` (Discord-Rolle mit dem Namen der Respawn-Rolle anlegen und zuordnen) |
| POST | `/admin/settings/discord/activation` | + `discord.manage` (Schritt 7: `is_enabled` an/aus) |
| POST | `/admin/settings/discord/sync` | + `discord.manage` (voller Abgleich jetzt, `internal/discordsync`; HTMX: Fragment `discord_sync_report`, sonst Flash + Weiterleitung; 409 bei ausgeschalteter Anbindung, 503 ohne Discord) |
| GET | `/admin/settings/discord/messages` | + `discord.manage` (Warteschlange der Turnier-, Ticket- und News-Nachrichten: Zähler und die letzten 50 Discord-Zeilen der gemeinsamen Warteschlange, `internal/notifications`; Name und Adresse des Gegenstands nur mit dem Recht der verlinkten Seite, sonst nur die Art – ebenso bei E-Mail und Web-Push) |

## Admin: E-Mail

| Methode | Pfad | Recht |
|---------|------|-------|
| GET | `/admin/settings/mail` | + `mail.manage` (Mailserver-Einstellungen, letzter Fehler, Testmail) |
| POST | `/admin/settings/mail` | + `mail.manage`, nur Administratoren (speichern: `is_enabled`, `host`, `port`, `encryption` – `none`/`starttls`/`tls` –, `username`, `password` – leer = behalten –, `should_remove_password`, `from_address`, `from_name`, `reply_to_address`, `requires_confirmed_addresses`; Einschalten verschiebt die Baseline der Benachrichtigungen) |
| POST | `/admin/settings/mail/test` | + `mail.manage` (Testmail an die eigene Adresse, wartet höchstens 15 s; HTMX: Fragment `mail_status` + Toast, sonst Flash + Weiterleitung; ein Fehler wird als letzter Fehler gespeichert) |
| GET | `/admin/settings/mail/messages` | + `mail.manage` (Warteschlange der Benachrichtigungs-Mails: Zähler und die letzten 50 E-Mail-Zeilen, `internal/notifications`; Bestätigungsmails stehen nicht darin) |
| GET | `/admin/settings/push` | + `push.manage` (Web-Push: An/Aus, Kontakt, ob Schlüssel angelegt sind – die Schlüssel selbst nie –, Zahl der Geräte, letzter Fehler, Testnachricht, neue Schlüssel; `internal/webpush`) |
| POST | `/admin/settings/push` | + `push.manage` (speichern: `is_enabled`, `contact` – `mailto:<Adresse>` oder `https://…` –; das erste Einschalten erzeugt das VAPID-Schlüsselpaar, der private Schlüssel wird mit `APP_SECRET_KEY` verschlüsselt, ohne den Schlüssel Feldfehler; Einschalten verschiebt die Baseline der Benachrichtigungen) |
| POST | `/admin/settings/push/keys` | + `push.manage` (neues Schlüsselpaar **und alle Geräte löschen**, in einer Transaktion; die Seite fragt per `hx-confirm`) |
| POST | `/admin/settings/push/test` | + `push.manage` (Testnachricht an die eigenen Geräte, geht auch vor dem Einschalten; HTMX: Fragment `push_status` + Toast, sonst Flash + Weiterleitung) |
| GET | `/admin/settings/push/messages` | + `push.manage` (Warteschlange der Push-Nachrichten: Zähler und die letzten 50 Zeilen, `internal/notifications`) |
| GET | `/admin/settings/paypal` | + `paypal.manage` (PayPal-Zugang: An/Aus, Modus Sandbox/Live, Client-ID, Secret nur „gespeichert“, Warnungen, letzter Fehler, Verbindungsprüfung; `internal/paypal`) |
| POST | `/admin/settings/paypal` | + `paypal.manage`, nur Administratoren (speichern: `is_enabled`, `mode` – `sandbox`/`live` –, `client_id`, `client_secret` – leer = behalten –, `should_remove_client_secret`; Einschalten braucht Client-ID und Secret) |
| POST | `/admin/settings/paypal/test` | + `paypal.manage` (holt mit den gespeicherten Zugangsdaten ein Token, wartet höchstens 15 s; HTMX: Fragment `paypal_status` + Toast, sonst Flash + Weiterleitung; ein Fehler wird als letzter Fehler gespeichert) |

## Admin: Sicherheit

`internal/security`, die Pflicht zum zweiten Faktor in `internal/secondfactor`; `security.manage` ist keiner Rolle zugewiesen.

| Methode | Pfad | Recht |
|---------|------|-------|
| GET | `/admin/security` | + `security.manage` (aktive Sperren dieser Instanz, höchstens 200, und Vorfälle: `kind` – `login_blocked`, `registration_blocked`, `registration_bot_rejected`, `email_confirmation_blocked`, `password_reset_blocked`, `payment_lookup_blocked`, `account_password_blocked`, `team_changes_blocked`, `second_factor_blocked`, `csp_violation`, `unblocked`; unbekannt = alle –, `page`; HTMX: Fragment `admin_security_incidents`; Administratoren sehen darüber veröffentlichte Zugangsdaten, die in Betrieb sind) |
| POST | `/admin/security/blocks/{id}/unblock` | + `security.manage` (eine Sperre aufheben; die ID ist ein HMAC und gilt bis zum Neustart; 404, wenn die Sperre nicht mehr besteht, 403 während einer Übernahme; Flash + Weiterleitung auf die Seite) |
| GET | `/admin/settings/second-factor` | + `security.manage`, nur Administratoren (Pflicht zum zweiten Faktor: zwei Schalter; die Zahlen lädt die Seite nach) |
| POST | `/admin/settings/second-factor` | + `security.manage`, nur Administratoren (speichern: `is_required_for_admin`, `is_required_for_management`, `form_version`; 403 ohne zweiten Faktor in dieser Sitzung und während einer Übernahme, 409 bei altem Stand, 422 beim Einschalten ohne `APP_SECRET_KEY`, mit HTMX 200 und Text am Formular; sonst Flash + Weiterleitung auf die Seite) |
| GET | `/admin/settings/second-factor/accounts` | + `security.manage`, nur Administratoren (wie viele Konten mit Zugang zu Admin oder Verwaltung einen Code haben, ohne Namen, höchstens 200, mit Abfrage bei Keycloak; HTMX: Fragment `second_factor_accounts`, sonst die ganze Seite; 403 während einer Übernahme) |

## Verwaltung: Support

`internal/support`, alle Routen `+ support.manage`. Formularfehler bei HTMX mit Status 200, Erfolg mit
`HX-Redirect` auf das Ticket.

| Methode | Pfad | Recht |
|---------|------|-------|
| GET | `/management/support` | + `support.manage` (Liste: `view=mine\|unassigned\|open\|closed`, `q` – Betreff, Autor oder `#42` –, `category`, `event`, `assignee` – ID oder `none` –; `unassigned` und `none` zeigen auch nicht erledigte Tickets, deren zuständige Person keine Tickets mehr bearbeiten darf; `page`; HTMX: Fragment `admin_support_results`) |
| GET | `/management/support/{id}` | + `support.manage` (Ticket mit allen Beiträgen, Notizen und Verlauf; setzt die Gelesen-Markierung) |
| POST | `/management/support/{id}/replies` | + `support.manage` (Antwort an den Nutzer `body`; Status → wartet) |
| POST | `/management/support/{id}/notes` | + `support.manage` (interne Notiz `body`) |
| POST | `/management/support/{id}/assignee` | + `support.manage` (`assignee_user_id`: ID, `me` oder leer = Zuweisung entfernen; nur aktive Konten mit `management.access` und `support.manage`) |
| POST | `/management/support/{id}/status` | + `support.manage` (`status`: `open`, `waiting`, `closed`) |
| POST | `/management/support/{id}/details` | + `support.manage` (`category_id`, `event_id`; leer = keine) |
| GET/POST | `/management/support-categories` | + `support.manage` (Kategorien: Liste, anlegen mit `name`, `description`, `is_active` – die neue Kategorie steht zuletzt, höchstens 100) |
| POST | `/management/support-categories/order` | + `support.manage` (Reihenfolge nach dem Ziehen: Feld `order` = Kategorie-IDs in neuer Folge, unbekannte und doppelte werden ignoriert, nicht genannte folgen dahinter; Antwort: Fragment `admin_support_categories_list`) |
| POST | `/management/support-categories/{id}/move?direction=up\|down` | + `support.manage` (eine Stelle verschieben, an den Enden passiert nichts; HTMX: Fragment `admin_support_categories_list`, sonst Weiterleitung; unbekannte Kategorie 404) |
| POST/DELETE | `/management/support-categories/{id}` | + `support.manage` (Kategorie ändern – `name`, `description`, `is_active`, nicht die Stelle – bzw. löschen – Tickets bleiben ohne Kategorie; HTMX: Fragment `admin_support_categories_section`) |

[Zurück zur Übersicht](../README.md)

## Alte Adressen

Die Seiten der Verwaltung lagen früher unter `/admin/<bereich>` (`news`, `events`, `tournament-templates`,
`locations`, `support`, `support-categories`, `sponsors`, `sponsor-levels`), die Systemeinstellungen unter
`/admin/<bereich>` statt `/admin/settings/<bereich>` (`appearance`, `mail`, `paypal`, `discord`, `keycloak`).
`GET` auf eine alte Adresse leitet dauerhaft (301) auf die neue weiter, samt Unterpfad und Query-String
(Tabelle `legacyPrefixes` in `internal/server/legacy_redirects.go`) – so bleiben Lesezeichen und Links in
alten Mails gültig. `POST` und andere Methoden werden nicht weitergeleitet.
