# Einstieg

Diese Seite zeigt, wie du eine Entwicklungsumgebung aufsetzt, welche Testkonten und Beispieldaten es
gibt und wie im Projekt gearbeitet wird.

## Inhalt

- [Voraussetzungen](#voraussetzungen)
- [Dev-Umgebung starten](#dev-umgebung-starten)
- [Stoppen und aufräumen](#stoppen-und-aufräumen)
- [Testkonten und Beispieldaten](#testkonten-und-beispieldaten)
- [Befehle im Überblick](#befehle-im-überblick)
- [Arbeitsweise](#arbeitsweise)
- [Claude Code](#claude-code)

## Voraussetzungen

- [Podman](https://podman.io) mit einem Compose-Provider für `podman compose`,
  z. B. `sudo apt install podman-compose`
- Optional Go ≥ 1.26 für die Entwicklung ohne App-Container

Alle Images sind voll qualifiziert angegeben (`docker.io/library/…`), daher müssen in `registries.conf`
keine Such-Registries konfiguriert sein. Wer Docker nutzt, setzt `COMPOSE="docker compose"` beim Aufruf
von `make`.

## Dev-Umgebung starten

### Komplett im Container (Hot-Reload)

```sh
make dev            # oder: podman compose -f compose.dev.yaml up --build
```

| Dienst  | URL                     |
|---------|-------------------------|
| App     | http://localhost:8080   |
| Adminer | http://localhost:8081   |
| Keycloak| http://localhost:8180 (admin / admin) |
| Postgres| localhost:5432 (respawn / respawn) |
| Mailpit | http://localhost:8025 (alle Mails der App) |

Alles lauscht auf `127.0.0.1`, andere Geräte im Netz kommen nicht heran: Die Passwörter stehen im Repo, auch das des Administrators, und
Mailpit zeigt jede Mail samt Links. Zum Ausprobieren auf dem Handy gibst du die App frei, nur in einem Netz, dem du vertraust:

```sh
make dev DEV_ADDRESS=0.0.0.0    # ebenso make run DEV_ADDRESS=0.0.0.0
```

Dann `http://<adresse-deines-rechners>:8080` öffnen. Die übrigen Dienste bleiben lokal, und Links in Mails zeigen weiter auf `localhost`. Ein
`make dev` ohne den Zusatz schließt die App wieder.

Änderungen an `.go`, `.html`, `.tmpl`, `.css`, `.js` und `.sql` lösen über [air](https://github.com/air-verse/air)
automatisch einen Rebuild aus. Im Hintergrund statt im Vordergrund:
`podman compose -f compose.dev.yaml up -d --build`, Logs dann mit `make dev-logs`.

### Nur die Datenbank im Container, App mit Go

```sh
make db             # nur PostgreSQL im Container
make run            # App direkt mit go run → http://localhost:8080
```

`make run` setzt `APP_ENV=development` und `APP_SAMPLE_DATA=true`; Bilder landen in `./data/media`.
`make psql` öffnet eine psql-Shell in der Dev-Datenbank.

`make run` kennt **kein Keycloak**: Die Beispieldaten bleiben rein lokal. Wer Keycloak dazu haben will,
startet es mit `make keycloak` und setzt `APP_SAMPLE_KEYCLOAK_ISSUER_URL=http://localhost:8180/realms/respawn`
(und optional `APP_SAMPLE_KEYCLOAK_INTERNAL_URL`) selbst, bevor die App zum ersten Mal mit leerer
Datenbank startet.

## Stoppen und aufräumen

| Befehl | Wirkung | Daten (DB, Nutzer, News) |
|--------|---------|--------------------------|
| `Ctrl+C` im `make dev`-Terminal | Container anhalten | bleiben |
| `make dev-down` | Container + Netzwerk entfernen | bleiben (Volumes) |
| `make dev-reset` | zusätzlich alle Volumes löschen (DB, Go-Caches) | **weg** – beim nächsten Start neue Testkonten |
| `make db-stop` | nur die Datenbank von `make db` anhalten | bleiben |

Gebaute Images bleiben dabei erhalten und lassen sich bei Bedarf manuell entfernen:

```sh
podman images                       # App-Image: localhost/respawn-dev_app
podman rmi localhost/respawn-dev_app
podman image prune                  # ungenutzte Zwischen-Images
```

## Testkonten und Beispieldaten

Startet das Dev-System mit leerer Datenbank (`make dev` bzw. `make run`, erstes Mal oder nach
`make dev-reset`), legt es Testkonten an – alle mit dem Passwort **`respawn123`** und vollständigen
persönlichen Angaben (Nickname, Name, Anschrift, Geburtsdatum, teils Clan). Angemeldet wird mit der
E-Mail-Adresse:

| Rolle | Anmelden mit (E-Mail) |
|---|---|
| Administrator | `admin@respawn.test` |
| Orga (10) | `orga01@respawn.test` … `orga10@respawn.test` |
| Teilnehmer (20) | `teilnehmer01@respawn.test` … `teilnehmer20@respawn.test` |
| Nur in Keycloak (5) | `keycloak01@respawn.test` … `keycloak05@respawn.test` (`keycloak05` hat eine unbestätigte E-Mail-Adresse und wird abgewiesen) |

Mit `make dev` sind `orga06` … `orga10` von Anfang an mit Keycloak verknüpft (ohne lokales Passwort).
`orga01` … `orga05` legt der erste Abgleich nach etwa einer Minute in Keycloak an; ihr Passwort wandert beim
nächsten Login dorthin. Teilnehmer und Administrator bleiben lokal, denn nur Team-Mitglieder haben ein
Keycloak-Konto ([Keycloak](../betrieb/keycloak.md#wer-ein-keycloak-konto-bekommt)).

Die Ersteinrichtung unter `/setup` entfällt damit. Alle Testkonten haben eine bestätigte E-Mail-Adresse.

**Mails im Dev-System:** Die Beispieldaten richten Admin → E-Mail auf den Container **Mailpit** ein (Server
`mailpit`, Port 1025, ohne Verschlüsselung, Absender `respawn@respawn.test`) und setzen die öffentliche
Adresse auf `http://localhost:8080`. Mailpit nimmt jede Mail an, schickt nichts weiter und zeigt alles unter
http://localhost:8025 – Bestätigungsmails, Testmails und Benachrichtigungen lassen sich dort anklicken. Mit
`make db` + `make run` läuft die App außerhalb des Compose-Netzes und findet `mailpit` nicht; das Senden
scheitert dann mit einer Warnung, die Einstellungen bleiben unter Admin → E-Mail änderbar.

Dazu kommen:

- **Respawn Testparty** (Freitag bis Sonntag in rund drei Wochen, 30 Plätze, ab 18, Eintritt 25,00 €, Anmeldung offen) mit
  allen Orga-Konten als *Orga*, `teilnehmer01@…` … `teilnehmer08@…` *bezahlt* und `teilnehmer09@…` …
  `teilnehmer12@…` *angemeldet*.
- **Respawn Winter-LAN** (in rund zehn Wochen, 60 Plätze, ab 16, Eintritt frei), deren Anmeldung erst in zwei Wochen
  öffnet. `teilnehmer19@…` und `teilnehmer20@…` sind minderjährig.
- **Orgalan** (in rund sechs Wochen, 20 Plätze, ab 18, Eintritt frei), nur für die Rolle *Orga*
  [sichtbar](../orga/events.md#sichtbarkeit-nur-für-bestimmte-rollen), noch ohne Anmeldungen.
- Location **Bürgerhaus Musterstadt** (Hauptstraße 12, 49074 Osnabrück) für alle drei Events mit dem
  Sitzplan **Halle** (40 × 28 Felder, 80 Plätze in den Gruppen A–D, `A-01` … `D-20`), den die Testparty
  benutzt, und dem leeren Plan **Halle klein** (24 × 16) zum Ausprobieren des Editors.
- **PayPal** bleibt aus (keine Zugangsdaten). Zum Ausprobieren unter Admin → PayPal eigene
  Sandbox-Zugangsdaten eintragen ([PayPal im Betrieb](../betrieb/paypal.md#zugangsdaten-bei-paypal)) und die
  öffentliche Adresse setzen; bezahlen lässt sich dann z. B. als `teilnehmer09@…`.
- **Turniere:** Die Testparty hat 10 Tokens je Person und lässt die Orga mitspielen. Vorlagen
  **Rocket League 1on1** und **CS2 5on5** (zwei Versionen); am Samstag **Rocket League Cup** (14:00,
  2 Tokens, `teilnehmer01@…` … `teilnehmer06@…` angemeldet) und **CS2 Clanwar** (18:00, 3 Tokens) mit den
  Teams *Pixelpiraten* (Kapitän `teilnehmer01@…`, 4 von 5) und *Respawn Crew* (Kapitän `orga01@…`,
  vollständig). Für jeden weiteren Modus eine Vorlage und ein startbereites Turnier (je 1 Token,
  Teamgröße 1): **Trackmania Cup** (Double Elimination, 11:00, 6 angemeldet), **FIFA Turnier**
  (Gruppenmodus à 4, die besten 2 weiter, Unentschieden erlaubt, 16:00, 7 angemeldet), **Schach Open**
  (Schweizer System, Runden automatisch, danach Top 4 im K.-o., 20:00, 6 angemeldet) und **Trackmania
  Zeitjagd** (Highscore nach Zeit, Einreichen 13:00–15:00, 5 angemeldet).
- **Sponsoren:** die Stufen **Hauptsponsor**, **Gold** und **Partner** und vier erfundene Sponsoren
  (einer ohne Stufe und inaktiv); zwei haben ein gezeichnetes Logo, einer erscheint in der Leiste nur mit
  Namen.
- **Keycloak** (nur `make dev`): Realm `respawn` aus `deploy/keycloak/realm-dev.json` mit dem Client
  `respawn` und den Konten `orga06`–`10` und `keycloak01`–`05`; die Anbindung ist unter Admin → Keycloak
  schon eingeschaltet, auch der Konto-Abgleich: Die Rollen erscheinen als Gruppen unter `/Respawn` (nach
  etwa einer Minute), die Orga-Konten sind in `/Respawn/Orga`.
- Eine **Willkommens-News**, die alle Konten, die Events, die Location und den Datenbankzugang (Adminer)
  erklärt.

Gesteuert über `APP_SAMPLE_DATA=true` (in `compose.dev.yaml` und `make run` gesetzt, Code in
`internal/sampledata`); wirkt nur mit `APP_ENV=development` und nur, solange es noch keine Nutzer gibt.
Für neue Beispieldaten also `make dev-reset`. Bricht das Anlegen mittendrin ab (z. B. nach einer
Migrationsänderung), bleibt eine Markierung in `site_settings` stehen, und der nächste Start endet mit
„sample data incomplete … run make dev-reset“ – statt ein halb gefülltes System still als fertig anzusehen.

## Befehle im Überblick

| Befehl | Zweck |
|---|---|
| `make dev` / `make dev-down` / `make dev-reset` | Dev-Stack mit Hot-Reload starten, stoppen, inkl. Daten löschen |
| `make dev-logs` | Logs des Dev-Stacks |
| `make db` + `make run` | nur Postgres im Container, App lokal mit `go run` |
| `make keycloak` | Keycloak (Realm `respawn`) zusätzlich zu `make db` starten |
| `make psql` | psql-Shell in der Dev-DB |
| `make test` / `make vet` / `make fmt` | Tests, Vet, Formatierung |
| `make lint` | statische Analyse, Link-Prüfung, Lizenztexte und Prüfsummen, siehe [Tests](tests.md) |
| `make licenses` | `THIRD_PARTY_LICENSES.txt` neu schreiben, nach jeder Änderung an Abhängigkeiten |
| `make pins` | aktuelle Prüfsummen der Basis-Images ins `Dockerfile` schreiben, vor jedem Release (braucht Internet), siehe [Container-Image](container-image.md#feste-prüfsummen) |
| `make vulncheck` | bekannte Schwachstellen in Abhängigkeiten (govulncheck, braucht Internet), siehe [Tests](tests.md) |
| `make e2e` | Integrationstests gegen eine Wegwerf-Datenbank, siehe [Tests](tests.md) |
| `make image` | Produktions-Image lokal bauen, siehe [Container-Image](container-image.md) |

Der Betrieb läuft nicht aus dem Repository, sondern über die Beispiele in `deploy/` und das Image von
Docker Hub, siehe [Installation](../betrieb/installation.md).

## Arbeitsweise

- **Branches und Releases:** Entwickelt wird auf `feature/<name>`, abgezweigt vom aktuellen `develop`;
  übernommen wird per Pull Request mit Squash-Merge nach `develop`. `main` ist der produktive Stand und
  bekommt nur Releases (Pull Request `develop` → `main` plus Tag) und Hotfixes. Auf `main` und `develop`
  wird nie direkt committet. Alles Weitere: [Branching und Releases](branching.md).
- **Commits** in sinnvollen Teilschritten; jeder Commit baut für sich. Commit-Messages nach
  Conventional Commits, komplett englisch (`feat: show sponsors publicly`); ältere Commits haben noch
  deutschen Text.
- **Pushen:** Feature-Branches nach jedem Commit pushen (beim ersten Mal `git push -u origin
  feature/<name>`).
- **Nie gegen die Dev-Datenbank testen** – sie kann echte Daten enthalten. Für Experimente eine
  Wegwerf-Instanz starten und danach entfernen:
  ```sh
  podman run -d --rm --name respawn-e2e -e POSTGRES_USER=respawn -e POSTGRES_PASSWORD=respawn \
    -e POSTGRES_DB=respawn -p 127.0.0.1:25432:5432 docker.io/library/postgres:18-alpine
  ```
  Volumes, Images und Container aus Tests wieder aufräumen.
- **Vor dem Abschluss:** `gofmt -l .`, `go vet ./...`, `go vet -tags e2e ./...`, `go test ./...`,
  `make lint`, `make vulncheck` und `make e2e` – solange es keine CI gibt, ersetzt das die grüne CI.
- **Abhängigkeiten dokumentieren:** Jede neue, aktualisierte oder entfernte Abhängigkeit im
  README-Abschnitt „Abhängigkeiten“ nachtragen – mit Version, Zweck und Lizenz – und `make licenses` ausführen. Die Lizenz
  muss zur AGPL-3.0 passen; Bausteine nur unter GPL-2.0 gehen nicht.
- **Sprache:** Code, Routen, Kommentare, Log-Meldungen (kleingeschrieben), Commits, Pull Requests und
  der CHANGELOG auf Englisch. Die Oberfläche bleibt Deutsch, ihre Texte stehen nur in `web/templates/`.
  Deutsch bleiben dürfen außerdem die Testdaten, die Integrationstests, dieses Wiki und das README. Die
  Regeln zu Sprache, Namen und Kommentaren stehen ausführlich in
  [.claude/rules/code-style.md](../../.claude/rules/code-style.md).

## Claude Code

Die Datei [CLAUDE.md](../../CLAUDE.md) im Projektwurzelverzeichnis enthält die Arbeitsanweisungen für
Claude Code: Arbeitsweise, Befehle, Planung und Subagenten. Die Regeln je Thema (Architektur, Bausteine, Namen und
Kommentare, Sicherheit, Datenbank, Oberfläche, Tests) liegen unter `.claude/rules/` und laden, sobald Claude Code eine
passende Datei liest; die Subagenten stehen unter `.claude/agents/`. Die Regeln gelten genauso für Menschen.

Ein Hook in `.claude/settings.json` prüft jeden Plan, bevor Claude Code ihn zur Freigabe vorlegt: `scripts/check-plan` vergleicht
ihn mit den Pflichtabschnitten aus `.claude/rules/planning.md` und schickt unvollständige Pläne zurück. Der Hook braucht `go` im
`PATH`; fehlt es (etwa in der Flatpak-Sandbox), gibt es nur eine Warnung.

[Zurück zur Übersicht](../README.md)
