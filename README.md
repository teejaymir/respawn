# Respawn

Lanparty-Management-System mit **Go**, **HTMX** und **PostgreSQL**, das komplett in Containern läuft.
Es braucht im Betrieb kein Internet (außer für die optionalen Anbindungen Discord, PayPal und einen externen
Mailserver) und eignet sich damit für das Netzwerk vor Ort.

Ausführliche Doku steht im **[Wiki](docs/README.md)** unter `docs/`. Respawn ist freie Software unter der
[AGPL-3.0](#lizenz). Der Quellcode jedes Releases ab `0.7.0` liegt auf [GitHub](https://github.com/teejaymir/respawn), das
fertige Image auf [Docker Hub](https://hub.docker.com/r/teejaymir/respawn).

> **Mit KI geschrieben:** Das ganze Projekt – Code, Tests und Dokumentation – wurde mit KI (Claude Code von
> Anthropic) geschrieben. Vorgaben, Freigabe der Pläne und Abnahme kommen von einem Menschen. Prüfe selbst, ob
> es für deinen Einsatz geeignet ist, besonders bei Zahlungen und persönlichen Daten.

## Funktionen

- **Nutzerkonten** mit persönlichen Angaben (Nickname, Name, Anschrift, Geburtsdatum, Clan), **Rollen &
  Rechten**, LAN-Card (RFID für den Check-in) und „Nutzer übernehmen“ für die Orga
- **Zwei-Faktor-Anmeldung** für Konten mit Zugang zu Admin oder Verwaltung, je Bereich als Pflicht einstellbar; Codes aus Keycloak zählen auch
- **Events** mit Zeitraum, Teilnehmerlimit, Mindestalter, Anmeldebeginn und Eintritt; An-/Abmelden, Status
  angemeldet/bezahlt/Orga, Teilnehmerliste im Admin
- **Locations** mit Adresse und Sitzplänen, gezeichnet im **Sitzplan-Editor** (Wände, Tische, Plätze,
  Platzgruppen mit Nummern wie `A-01`)
- **Platzwahl** je Event: Bezahlte (bei freiem Eintritt alle Angemeldeten) wählen ihren Platz im Sitzplan selbst, ab einem einstellbaren Zeitpunkt
  und optional bis zu einem Ende; Freigabe beim Abmelden und bei Erstattung; Platzvergabe der Orga mit
  Zuweisen, Umsetzen und gesperrten Plätzen
- **Teamplanung** je Event: Anwesenheitsraster und Schichtplan für das Orga-Team
- **Check-in-Kasse** am Einlass: Vollbild je Event, Suche oder LAN-Card-Scan, einchecken, kassieren, vor Ort
  anmelden und Angaben korrigieren
- **Turniere** mit versionierten Vorlagen und den Modi Single und Double Elimination, Gruppen mit
  K.-o.-Runde, Schweizer System und Highscore; Tokens, Teams mit Kapitän, Ergebnismeldung durch die
  Teams, Bestätigung und umfangreiche Eingriffe durch die Orga
- **Inhalte:** News mit Markdown-Editor, Artikel (Impressum, AGB, FAQ …) in Fußleiste oder Menü „Infos“,
  Versionen mit Vergleich und Wiederherstellen, **Mediathek** (Bilder ohne EXIF), **Galerie**,
  Teamseite, Sponsoren (als Leiste neben dem Inhalt der öffentlichen Seiten)
- **Rundmails:** Mails wie News schreiben und an Teilnehmer eines Events, das Team, eigene Gruppen oder Rollen
  senden – sofort, zeitlich geplant oder zusammen mit einer geplanten News; Bestätigung vorab, Bericht danach,
  jede Person kann sie abbestellen
- **Darstellung:** Seitentitel, öffentliche Adresse (für Links in Mails und Discord), Banner und Favicon im Admin einstellbar; Farbschema in Violett und Grün, hell und dunkel (folgt dem Gerät,
  je Konto wählbar); responsiv vom Smartphone bis Full HD
- **Discord** (optional): Konten mit Discord verknüpfen und automatisch auf den Server holen, Respawn-Rollen
  und Nicknames auf dem Discord-Server, Direktnachrichten zum Turnierstart und zum nächsten Spiel,
  Ankündigungen im Kanal; Einrichtung komplett im Admin
- **PayPal** (optional): Eintritt online bezahlen, danach automatisch „bezahlt“; Zahlungsliste je Event,
  Erstatten per Knopf, Eintragen von Erstattungen aus dem PayPal-Konto, Mails „Zahlung eingegangen/erstattet“; Sandbox und Live, Einrichtung unter
  Admin → PayPal; keine Webhooks, Respawn muss nicht aus dem Internet erreichbar sein
- **E-Mail** (optional): Mailserver unter Admin → E-Mail mit Testmail; Benachrichtigungen zu Turnieren,
  Support-Tickets, neuen Tickets fürs Team, Event-Anmeldungen, Zahlungen und Platzwahl, je Thema und Kanal unter Mein Konto
  einstellbar; Bestätigung der Adresse (Double-Opt-in, auf Wunsch Pflicht bei Registrierung und Adressänderung); ein
  gemeinsamer Benachrichtigungs-Kern für Discord, E-Mail und Push
- **Web-Push** (optional): dieselben persönlichen Benachrichtigungen als Mitteilung auf dem Handy oder im Browser,
  auch bei geschlossener Seite; Einrichtung unter Admin → Web-Push, jedes Mitglied schaltet seine Geräte unter Mein
  Konto frei; braucht HTTPS und Internet; ohne zusätzliche Abhängigkeit (nur Standardbibliothek)

## Screenshots

Die Bilder zeigen Beispieldaten im eingebauten Aussehen. Mehr davon steht im [Wiki](docs/README.md).

| [Startseite mit Events und News](docs/teilnehmer/events.md) | [Platzwahl im Sitzplan](docs/teilnehmer/events.md#platz-wählen) |
|---|---|
| ![Startseite mit Events, eigenem Platz und News](docs/bilder/startseite.png) | ![Sitzplan mit eigenem Platz, freien, belegten und gesperrten Plätzen](docs/bilder/event-platzwahl.png) |

| [Turnierbaum](docs/teilnehmer/turniere.md) | [Check-in-Kasse](docs/orga/check-in.md) |
|---|---|
| ![Laufendes Turnier mit Turnierbaum und Ergebnismeldung](docs/bilder/turnier-single-elimination.png) | ![Check-in-Kasse mit Suchfeld und Liste der Angemeldeten](docs/bilder/check-in-kasse.png) |

| [Sitzplan-Editor](docs/orga/locations.md#der-sitzplan-editor) | [Helles Farbschema](docs/teilnehmer/konto.md#farbschema) |
|---|---|
| ![Sitzplan-Editor mit Werkzeugleiste und Raster](docs/bilder/admin-sitzplan-editor.png) | ![Startseite im hellen Farbschema](docs/bilder/startseite-hell.png) |

| Startseite auf dem Smartphone | Turnierbaum auf dem Smartphone |
|---|---|
| ![Startseite auf dem Smartphone](docs/bilder/smartphone-startseite.png) | ![Turnierbaum mit Ergebnismeldung auf dem Smartphone](docs/bilder/smartphone-turnierbaum.png) |

## Schnellstart Entwicklung

Voraussetzungen: [Podman](https://podman.io) mit `podman compose` (z. B. `sudo apt install
podman-compose`), optional Go ≥ 1.26. Mit Docker: `COMPOSE="docker compose" make …`.

```sh
make dev            # alles im Container mit Hot-Reload → http://localhost:8080 (Adminer: 8081, Keycloak: 8180, Mailpit: 8025)
# oder
make db             # nur PostgreSQL im Container
make run            # App direkt mit go run → http://localhost:8080
```

Beides ist nur auf dem eigenen Rechner erreichbar, weil die Passwörter öffentlich sind. Fürs Handy: `make dev DEV_ADDRESS=0.0.0.0`.

Das Dev-System legt Testkonten an (`admin@respawn.test`, `orga01@…`, `teilnehmer01@respawn.test` …,
Passwort `respawn123`) und Beispieldaten. `make dev-down` stoppt, `make dev-reset` löscht zusätzlich alle
Daten. `orga06`–`10` sind mit Keycloak (http://localhost:8180, admin/admin) verknüpft,
`keycloak01`–`05` gibt es nur dort. Alle Mails landen in Mailpit (http://localhost:8025). Mehr: [Einstieg für Entwickler](docs/entwicklung/einstieg.md).

## Schnellstart Produktion

Das fertige Image `docker.io/teejaymir/respawn` kommt von Docker Hub, eine Anmeldung ist nicht nötig. Auf dem Server
wird nichts gebaut und kein Klon gebraucht, zwei Dateien genügen:

```sh
mkdir respawn && cd respawn
curl -fL -o compose.yaml https://raw.githubusercontent.com/teejaymir/respawn/main/deploy/compose.example.yaml
curl -fL -o .env https://raw.githubusercontent.com/teejaymir/respawn/main/deploy/.env.example
nano .env                       # POSTGRES_PASSWORD setzen
podman compose up -d
```

Danach unter `/setup` das erste Administrator-Konto anlegen. Den Einrichtungscode dafür zeigt nach ein paar Sekunden
`podman compose logs app | grep setup_code`. Updates mit Podman:
die neue Version in `.env` bei `RESPAWN_VERSION` eintragen, dann `podman compose pull` und, wenn dort kein `Error` steht, `podman compose up -d --force-recreate` – vorher ein Backup, siehe
[Backup und Updates](docs/betrieb/backup-und-updates.md). Schritt für Schritt (auch mit Docker):
[Installation](docs/betrieb/installation.md).

## Wiki

| Für | Seiten |
|---|---|
| alle | [Startseite des Wikis](docs/README.md) |
| Teilnehmer | [Konto](docs/teilnehmer/konto.md), [Events](docs/teilnehmer/events.md), [Turniere](docs/teilnehmer/turniere.md), [Support](docs/teilnehmer/support.md), [Teamplanung](docs/teilnehmer/teamplanung.md) |
| Orga & Admins | [Verwaltung und Admin-Bereich](docs/orga/admin-bereich.md), [Nutzer und Rollen](docs/orga/nutzer-und-rollen.md), [Events](docs/orga/events.md), [Turniere](docs/orga/turniere.md), [Turniermodi](docs/orga/turniermodi.md), [Turnierablauf](docs/orga/turnierablauf.md), [Support](docs/orga/support.md), [Discord](docs/orga/discord.md), [E-Mail](docs/orga/e-mail.md), [Web-Push](docs/orga/push.md) und weitere |
| Betreiber | [Installation](docs/betrieb/installation.md), [Konfiguration](docs/betrieb/konfiguration.md), [HTTPS](docs/betrieb/https.md), [BunkerWeb](docs/betrieb/bunkerweb.md), [Backup und Updates](docs/betrieb/backup-und-updates.md), [LAN-Betrieb](docs/betrieb/lan-betrieb.md), [Discord](docs/betrieb/discord.md), [E-Mail](docs/betrieb/e-mail.md), [Web-Push](docs/betrieb/push.md), [Fehlersuche](docs/betrieb/fehlersuche.md) |
| Entwickler | [Einstieg](docs/entwicklung/einstieg.md), [Architektur](docs/entwicklung/architektur.md), [Datenbank](docs/entwicklung/datenbank.md), [Tests](docs/entwicklung/tests.md), [Endpunkte](docs/entwicklung/endpunkte.md), [Design](docs/entwicklung/design.md), [Medien](docs/entwicklung/medien.md), [Neues Feature](docs/entwicklung/neues-feature.md), [Branching und Releases](docs/entwicklung/branching.md), [Container-Image](docs/entwicklung/container-image.md), [Dokumentation](docs/entwicklung/dokumentation.md) |

Arbeitsanweisungen für Claude Code (und Konventionen für alle): [CLAUDE.md](CLAUDE.md), Regeln je Thema unter
`.claude/rules/`.
Versionen und Änderungen: [CHANGELOG.md](CHANGELOG.md).

## Tests und Prüfungen

```sh
make test           # Unit-Tests (go test ./...)
make vet            # go vet
make e2e            # Integrationstests gegen eine Wegwerf-Datenbank (rund 10 Minuten)
make lint           # staticcheck, deadcode, ungenutzte CSS-Klassen, Links, Sprache, Schichten, Lizenztexte
make licenses       # THIRD_PARTY_LICENSES.txt neu schreiben, nach jeder Änderung an Abhängigkeiten
```

Details: [Tests](docs/entwicklung/tests.md).

## Abhängigkeiten

Alle externen Bausteine des Projekts. Bei jeder neuen oder aktualisierten Abhängigkeit
wird diese Liste angepasst und `make licenses` ausgeführt.

### Im Programm (Go-Module)

Genau diese Module werden ins Binary kompiliert (prüfbar mit `go version -m <binary>`).
Module, die `go list -m all` zusätzlich nennt (z. B. testify), stammen nur aus den Tests
anderer Bibliotheken und landen nicht im Programm.

| Modul | Version | Wofür | Lizenz |
|---|---|---|---|
| [github.com/jackc/pgx/v5](https://github.com/jackc/pgx) | v5.13.0 | PostgreSQL-Treiber und Connection-Pool | MIT |
| [github.com/yuin/goldmark](https://github.com/yuin/goldmark) | v1.8.7 | Markdown → HTML (News-Editor) | MIT |
| [github.com/coreos/go-oidc/v3](https://github.com/coreos/go-oidc) | v3.21.0 | ID-Token prüfen (Keycloak) | Apache-2.0 |
| [golang.org/x/crypto](https://pkg.go.dev/golang.org/x/crypto) | v0.59.0 | bcrypt für Passwörter | BSD-3-Clause |
| [golang.org/x/image](https://pkg.go.dev/golang.org/x/image) | v0.48.0 | WebP lesen, hochwertiges Verkleinern (Bildfassungen), Beispiel-Logos zeichnen (Entwicklungssystem) | BSD-3-Clause |
| github.com/go-jose/go-jose/v4 | v4.1.9 | indirekt (go-oidc): JWT/JWS | Apache-2.0 |
| github.com/jackc/pgpassfile | v1.0.0 | indirekt (pgx): `.pgpass`-Unterstützung | MIT |
| github.com/jackc/pgservicefile | v0.0.0-2024… | indirekt (pgx): `pg_service.conf`-Unterstützung | MIT |
| github.com/jackc/puddle/v2 | v2.2.3 | indirekt (pgx): Ressourcen-Pool | MIT |
| golang.org/x/sync | v0.25.0 | indirekt (pgx/puddle) | BSD-3-Clause |
| [golang.org/x/oauth2](https://pkg.go.dev/golang.org/x/oauth2) | v0.38.0 | Token-Endpunkt von Keycloak: Direct Grant und Service-Account | BSD-3-Clause |
| [github.com/coder/websocket](https://github.com/coder/websocket) | v1.8.15 | Websocket-Verbindung zum Discord-Gateway (Bot online, Ereignisse) | ISC |
| [golang.org/x/text](https://pkg.go.dev/golang.org/x/text) | v0.44.0 | Akzente aus Artikel-Adressen entfernen (é → e); außerdem von pgx genutzt | BSD-3-Clause |
| [rsc.io/qr](https://pkg.go.dev/rsc.io/qr) | v0.2.0 | QR-Code beim Einrichten der Zwei-Faktor-Anmeldung | BSD-3-Clause |

Alles Weitere stammt aus der Go-Standardbibliothek (u. a. `net/http` inkl.
`CrossOriginProtection` ab Go 1.25, `html/template`, `log/slog`, `image/jpeg|png|gif`).

### Im Browser

| Bibliothek | Version | Wofür | Lizenz |
|---|---|---|---|
| [htmx](https://htmx.org) | 2.0.11 | Dynamik ohne eigenes Frontend-Framework | 0BSD |
| [Archivo](https://github.com/Omnibus-Type/Archivo) (npm: `@fontsource-variable/archivo`) | 5.3.0 | Schrift der ganzen Seite: variable Schrift mit Gewichts- und Breitenachse, die Breite unterscheidet Überschriften, Menü und Knöpfe (breit) vom Fließtext; zwei woff2-Dateien (`latin`, `latin-ext`) unter `web/static/fonts/`, eingebunden über `web/static/css/fonts.css` | SIL Open Font License 1.1 (Text: `web/static/fonts/Archivo-OFL.txt`) |
| [Space Grotesk](https://github.com/floriankarsten/space-grotesk) (npm: `@fontsource-variable/space-grotesk`) | 5.3.0 | Schrift des Beispiel-Themes `deploy/themes/signal/` (Überschriften, Text): variable Schrift, zwei woff2-Dateien (`latin`, `latin-ext`) unter `assets/fonts/` des Theme-Ordners – **nicht im Binary**, nur wer das Theme einbindet, liefert sie aus | SIL Open Font License 1.1 (Text: `deploy/themes/signal/assets/fonts/SpaceGrotesk-OFL.txt`) |
| [JetBrains Mono](https://github.com/JetBrains/JetBrainsMono) (npm: `@fontsource-variable/jetbrains-mono`) | 5.3.0 | Festbreitenschrift des Beispiel-Themes `deploy/themes/signal/` (Metadaten, Status, Tabellenköpfe): variable Schrift, zwei woff2-Dateien unter `assets/fonts/` des Theme-Ordners – nicht im Binary | SIL Open Font License 1.1 (Text: `deploy/themes/signal/assets/fonts/JetBrainsMono-OFL.txt`) |
| [Discord-Logo](https://discord.com/branding) | Brand-Kit | Logo oben auf der Discord-Karte, in Weiß und in Blau (`web/static/img/discord-logo-white.svg`, `…-blurple.svg`, zwei Dateien, keine Bibliothek) | Marke der Discord Inc., genutzt nach den Brand Guidelines nur für den Verweis auf den eigenen Server |

htmx und Archivo liegen unter `web/static/` im Repo und werden mit ausgeliefert –
keine CDNs, damit alles im LAN ohne Internet funktioniert. Darüber hinaus gibt es nur
eigenen Code (`app.js`, CSS); keine externen Webfonts, keine weiteren Bibliotheken. Die beiden Schriften des
Beispiel-Themes liegen im Theme-Ordner und gehören nicht zum Binary. Das Discord-Logo ist nur ein Bild,
kein Code.

### Container-Images

| Image | Wofür | Wo | Lizenz |
|---|---|---|---|
| `docker.io/library/golang:1.27-alpine`, auf einen Digest festgelegt | Bauen des Binaries, Dev-Container | Dockerfile (`base`, `dev`, `build`) | BSD-3-Clause (Go) |
| `gcr.io/distroless/static-debian12:nonroot`, auf einen Digest festgelegt | Laufzeit-Basis der App (ohne Shell, als `nonroot`); fertig gebaut als `docker.io/teejaymir/respawn` auf Docker Hub | Dockerfile (`prod`), `deploy/compose.example.yaml` | Apache-2.0 |
| `docker.io/library/postgres:18-alpine` | Datenbank | `deploy/compose.example.yaml`, `compose.dev.yaml` | PostgreSQL License |
| `quay.io/keycloak/keycloak:26.8.1` | Identitätsanbieter (Keycloak), **nur Entwicklung** | `compose.dev.yaml` | Apache-2.0 |
| `docker.io/axllent/mailpit:v1.33.0` | Fängt alle Mails der App ab (SMTP 1025 im Compose-Netz, Weboberfläche http://localhost:8025), **nur Entwicklung** | `compose.dev.yaml` | MIT |
| `docker.io/library/adminer:latest` | Datenbank-Oberfläche, **nur Entwicklung** | `compose.dev.yaml` | Apache-2.0 / GPL-2.0 |
| `docker.io/bunkerity/bunkerweb-all-in-one:1.6.20` | Test des BunkerWeb-Templates von Hand, **nur Entwicklung**; kein Teil von Respawn | [BunkerWeb](docs/betrieb/bunkerweb.md) | AGPL-3.0 |

Die beiden Digests stehen im `Dockerfile`, `make pins` erneuert sie vor jedem Release
([Feste Prüfsummen](docs/entwicklung/container-image.md#feste-prüfsummen)).

### Gitea Actions

`.gitea/workflows/container-image.yaml` baut das Image und legt es in der Registry ab,
`.gitea/workflows/publish-source.yaml` veröffentlicht den Quellcode eines Releases auf GitHub (siehe
[Container-Image](docs/entwicklung/container-image.md) und [Quellcode veröffentlichen](docs/entwicklung/quellcode-veroeffentlichen.md)).

| Action | Version | Wofür | Lizenz |
|---|---|---|---|
| [actions/checkout](https://github.com/actions/checkout) | v4.4.0, auf den Commit festgelegt | Quellcode in beiden Workflows holen | MIT |

Das Image, in dem der Job läuft (Label `ubuntu-latest`), stellt der Runner – es ist kein Teil des
Projekts.

### Entwicklungswerkzeuge

Nicht Teil des ausgelieferten Programms.

| Werkzeug | Version | Wofür | Lizenz |
|---|---|---|---|
| Go | ≥ 1.26 (`go.mod`), im Container 1.27 | Compiler, `gofmt`, `go vet`, `go test` | BSD-3-Clause |
| [air](https://github.com/air-verse/air) | v1.61.7 | Hot-Reload im Dev-Container | GPL-3.0 |
| [Podman](https://podman.io) + [podman-compose](https://github.com/containers/podman-compose) | ≥ 5 / ≥ 1.3 | Container und Compose | Apache-2.0 / GPL-2.0 |
| GNU Make | – | Kurzbefehle (`make dev`, `make test` …) | GPL-3.0 |
| [staticcheck](https://staticcheck.dev) (`honnef.co/go/tools`) | v0.8.2 | Statische Analyse, u. a. ungenutzter Code (U1000); `make lint`, per `go run …@v0.8.2` – nicht in `go.mod` | MIT |
| [deadcode](https://pkg.go.dev/golang.org/x/tools/cmd/deadcode) (`golang.org/x/tools`) | v0.52.0 | Unerreichbare Funktionen finden; `make lint`, per `go run …@v0.52.0` – nicht in `go.mod` | BSD-3-Clause |
| [govulncheck](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck) (`golang.org/x/vuln`) | v1.9.0 | Bekannte Schwachstellen in Abhängigkeiten und Standardbibliothek, die der Code erreicht; `make vulncheck`, per `go run …@v1.9.0` – nicht in `go.mod` | BSD-3-Clause |
| [agent-browser](https://github.com/vercel-labs/agent-browser) | 0.45.0 | Headless-Screenshots fürs Wiki (`scripts/docs-screenshots.sh`); Installation per `npm install -g agent-browser` | Apache-2.0 |
| [Chrome for Testing](https://googlechromelabs.github.io/chrome-for-testing/) | 158.0.8127.88 | Browser, den agent-browser steuert; lädt `agent-browser install` nach `~/.agent-browser/browsers/` | Google Chrome Terms of Service (proprietär, auf Basis von Chromium, BSD-3-Clause) |
| Python 3 | ≥ 3.8, getestet 3.13.5 | Cookie-Proxy der Doku-Screenshots (`scripts/docs-screenshots/proxy.py`, nur Standardbibliothek) | PSF-2.0 |

## Entwicklung und Sicherheitslücken

Auf [GitHub](https://github.com/teejaymir/respawn) erscheinen nur die Releases, je Version ein Commit. Entwickelt wird in einem
privaten Repository; Pull Requests lassen sich auf GitHub deshalb nicht mergen. **Sicherheitslücken** bitte nicht
öffentlich melden, sondern über die private Meldefunktion auf GitHub (**Security → Report a vulnerability**). Behoben werden sie nur in der
neuesten Version. Mehr dazu: [SECURITY.md](SECURITY.md).

## Lizenz

Copyright © 2026 Teeja

Respawn ist freie Software: Du darfst es nutzen, weitergeben und ändern, nach den Bedingungen der
**GNU Affero General Public License, Version 3** oder (nach deiner Wahl) jeder späteren Version
(`AGPL-3.0-or-later`). Der Text steht in [LICENSE](LICENSE). Respawn kommt **ohne jede Gewährleistung**.

- **Unverändert betreiben:** Du musst nichts weiter tun. Die Fußzeile verlinkt den Quellcode von Respawn.
- **Geändert betreiben:** Wer deine Seite nutzt, muss den Quellcode **deiner** Fassung bekommen können (§ 13).
  Trage seine Adresse unter **Admin → System → AGPL** ein, siehe [AGPL](docs/orga/agpl.md).
- **Eigene Themes** sind ausgenommen: Ein [Theme-Ordner](docs/betrieb/theme.md) darf unter einer Lizenz deiner Wahl
  stehen und muss nicht veröffentlicht werden, auch wenn er Teile der eingebauten Templates oder des CSS
  enthält. Das regelt eine Zusatzerlaubnis nach § 7: [LICENSE-THEME-EXCEPTION.txt](LICENSE-THEME-EXCEPTION.txt).

**Fremde Bestandteile** behalten ihre eigenen Lizenzen. Die Texte zu allem, was im Programm steckt, stehen in
[THIRD_PARTY_LICENSES.txt](THIRD_PARTY_LICENSES.txt) und im Container-Image unter `/licenses/`. Nicht unter der AGPL
stehen außerdem:

- die Schriften des Beispiel-Themes Signal (SIL Open Font License 1.1, Texte neben den Dateien),
- das Discord-Logo, eine Marke der Discord Inc. (siehe [Im Browser](#im-browser)).

Neue Abhängigkeiten müssen zur AGPL-3.0 passen. Bausteine nur unter GPL-2.0 (`GPL-2.0-only`) gehen nicht.
