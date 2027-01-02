# CLAUDE.md

Arbeitsanweisungen für Claude Code in diesem Projekt. Gilt für alle, die mit dem Repo arbeiten.
Projektdoku: [README.md](README.md) und das Wiki unter [docs/](docs/README.md) (Setup und Betrieb in
`docs/betrieb`, Endpunkte, Architektur und Tests in `docs/entwicklung`, Konfiguration in
`docs/betrieb/konfiguration.md`).

## Projekt

**Respawn** – Lanparty-Management in **Go + HTMX + PostgreSQL**, läuft in Containern: News und Rundmails, Nutzer mit
Rollen und Rechten, Events mit Anmeldung, Platzwahl, Teamplanung und Check-in-Kasse, Turniere, Eintritt per PayPal,
Support-Tickets, Benachrichtigungen per Discord, E-Mail und Push, Anbindung an Keycloak und Discord, Theme-Ordner.

- Was es gibt, mit Paket, Recht und Adresse: [Funktionsumfang](docs/entwicklung/funktionsumfang.md) – vor jedem Plan ansehen
- Wie es gebaut ist: [Architektur](docs/entwicklung/architektur.md), [Datenbank](docs/entwicklung/datenbank.md),
  [Endpunkte](docs/entwicklung/endpunkte.md)

## Sprache

**Code, Kommentare, Log-Meldungen, Commits, Pull Requests und CHANGELOG auf Englisch;
die Oberfläche bleibt Deutsch, ihre Texte stehen nur in `web/templates/`.** Antworten an den User auf
Deutsch. Log-Meldungen sind kleingeschriebenes Englisch (`log.Info("server started", …)`).
Details und Ausnahmen: `.claude/rules/code-style.md`, „Namen → Sprache“.

## Regeldateien

Die Regeln je Thema liegen unter `.claude/rules/`. Sie laden von selbst, sobald eine passende Datei gelesen wird. **Beim Planen
und in Subagenten ausdrücklich lesen**, dann ist noch keine passende Datei offen.

| Datei | Inhalt |
|---|---|
| [planning.md](.claude/rules/planning.md) | wie ein Plan aussieht, was er prüfen muss (immer geladen) |
| [architecture.md](.claude/rules/architecture.md) | Schichten Handler → Service → Store, Paketgrenzen, Checkliste „Neues Feature“ |
| [building-blocks.md](.claude/rules/building-blocks.md) | gemeinsame Bausteine – nicht nachbauen |
| [code-style.md](.claude/rules/code-style.md) | Kommentare, Namen, Sprache |
| [security.md](.claude/rules/security.md) | Sicherheit: Rechte, Objektprüfung, Eingaben, Geheimnisse |
| [database.md](.claude/rules/database.md) | Migrationen, SQL, Transaktionen, Sperrfolgen |
| [web-ui.md](.claude/rules/web-ui.md) | HTMX-Muster, Templates, Design über CSS |
| [media.md](.claude/rules/media.md) | Bilder und Markdown |
| [tests.md](.claude/rules/tests.md) | Unit- und Integrationstests, Negativtests |

## Planung

Jeder Plan folgt [planning.md](.claude/rules/planning.md) mit seinen zehn Pflichtabschnitten. Ein Hook
(`.claude/settings.json` → `scripts/check-plan`) weist beim Verlassen des Planungsmodus Pläne zurück, denen ein Abschnitt fehlt.
Für Kleinigkeiten genügt die Zeile `Kleine Änderung: <Grund>`.

## Subagenten

Subagenten setzen größere Features um, die Hauptsitzung plant, verteilt, prüft und mergt die Teile. Alle drei liegen unter
`.claude/agents/`:

| Agent | Aufgabe | Schreibt |
|---|---|---|
| `respawn-implementer` | setzt einen Teil des freigegebenen Plans in einem Worktree um | ja |
| `respawn-reviewer` | prüft Pläne vor der Freigabe, Diffs vor dem Merge und Funde des Auditors | nein |
| `respawn-auditor` | sucht Sicherheitslücken in einem Bereich | nein |

- **Ein Auftrag nennt:** Ziel und den passenden Planabschnitt im Wortlaut, Worktree (absoluter Pfad) und Branch, die zugeteilten
  Dateien, die zu lesenden Regeldateien, Container-Name und Port für `make e2e`, die Attributionszeilen für Commits und was im
  Bericht stehen soll. Agenten kennen den Gesprächsverlauf nicht.
- **Parallel** nur in getrennten Paketen und eigenen Worktrees, höchstens drei gleichzeitig. Gemeinsame Dateien (`server.go`, `areas.go`,
  `menus.go`, `middleware.go`, beide `services.go` (`internal/app`, `internal/server`), `app.go`, `tasks.go`, `Makefile`, `exceptions.txt`, `test/e2e/regression_test.go`, CLAUDE.md, `.claude/`) ändert nur die Hauptsitzung.
- **Jeder Teil-Diff** geht vor dem Merge durch `respawn-reviewer`. Dessen Funde gehen an denselben Agenten zurück, nicht an einen
  neuen. Agenten pushen und mergen nie.

## Arbeitsweise

Branches, Pull Requests und Releases folgen dem Branching-Konzept (abgespeckter Git Flow) in
[docs/entwicklung/branching.md](docs/entwicklung/branching.md). Kurzfassung:

- **Branches:** `main` ist der produktive Stand, jeder Merge dorthin ist ein Release mit Tag. `develop`
  ist der Integrationsstand und Standard-Branch. Auf beiden **nie direkt committen oder pushen** –
  Änderungen kommen nur per Pull Request.
- **Feature oder Bugfix:** eigener Branch `feature/<name>` (kleingeschrieben, Bindestriche, Ticketnummer
  vorn, falls vorhanden) vom aktuellen `develop` (`git switch develop && git pull`). `develop`
  mindestens täglich hereinholen (`git fetch && git merge origin/develop`). Ein Branch lebt höchstens
  etwa zwei Wochen.
- **Ein Feature = ein Merge nach `develop`.** Der User mergt immer ein komplettes Feature, nie
  Teilschritte. Braucht ein Feature mehrere Teile (mehrere Agenten, mehrere Review-Happen), gilt
  „Größere Features in Teilen“ (unten).
- **Commits** in sinnvollen Teilschritten; jeder Commit soll für sich bauen. Nachrichten nach
  Conventional Commits, komplett englisch: `feat: show sponsors publicly`,
  `fix: …`, `docs: …`, `refactor: …`, `test: …`, `chore: …`; `feat!:` bei inkompatiblen Änderungen.
  Commits vor 2026-11-12 haben noch deutschen Text.
- **Pushen** (Sicherung + Weiterarbeit auf anderen Rechnern): Feature-Branches nach jedem Commit
  pushen (`git push -u origin feature/<name>` beim ersten Mal). Ist auf einem Rechner kein Zugang zum
  Remote (HTTPS, Gitea) hinterlegt, pusht der User selbst.
- **Abschluss eines Features:** Wenn alle Prüfungen (unten) grün sind, Branch pushen, den Pull Request
  nach `develop` selbst in Gitea öffnen und dem User nur den Link nennen. Der Titel ist ein Conventional
  Commit, weil er beim Squash-Merge zur Commit-Nachricht auf `develop` wird; die Beschreibung nennt
  was, warum und die Prüfergebnisse. Schließt er mehrere Issues, steht `Closes` vor jeder Nummer. Grund: Gitea schloss bei #305 nur das erste. Geöffnet wird über die Gitea-API
  (`POST /api/v1/repos/teeja/Respawn/pulls`, Zugang aus `git credential fill`, Body als JSON-Datei im
  Scratchpad – Token nie ausgeben oder loggen). **Mergen tut nur der User in Gitea** (Squash) –
  Claude Code mergt nie selbst nach `develop` oder `main`, auch nicht über die API.
  **Teil-Branches in den eigenen Feature-Branch mergt Claude Code dagegen selbst**, lokal mit `git merge`
  und ohne Pull Request in Gitea (siehe „Größere Features in Teilen“).
  Nach dem Merge lokal aufräumen: `git switch develop && git pull --prune` und
  `git branch -D feature/<name>` (`-D`, weil Git squash-gemergte Branches für ungemergt hält).
- **Release** nur auf Ansage des Users: Freeze auf `develop`, ein Pull Request in `develop` mit CHANGELOG, `make pins` und der neuen `RESPAWN_VERSION` in `deploy/.env.example`,
  Pull Request `develop` → `main` mit Merge-Commit, danach auf `main` `scripts/check-private-data.sh HEAD` und der annotierte Tag `vX.Y.Z`
  (`git tag -a v0.7.0 -m "Release 0.7.0"`, dann `scripts/check-release-tag.sh refs/tags/v0.7.0`, erst danach `git push origin v0.7.0`). **Der Tag veröffentlicht unwiderruflich** (Image auf Docker Hub,
  Quellcode auf GitHub). Sind beide Läufe grün, vergleicht `scripts/check-published.sh 0.7.0` das Image mit dem Quellcode. Zum Schluss Rück-Merge per Pull
  Request `main` → `develop` mit Merge-Commit (ändert keine Dateien, holt aber den Release-Merge-Commit nach
  `develop` – sonst meldet Gitea beim nächsten Release „enthält nicht die neusten Commits“). Bis zur ersten
  echten Lanparty bleibt die Version bei `0.x`. Veröffentlichte Tags nie verschieben oder löschen.
  Alle drei Pull Requests öffnet Claude Code, der User mergt sie; den Tag setzt Claude Code nach dem
  Merge nach `main`.
- **Hotfix:** `hotfix/<name>` von `main`, Pull Request nach `main` (Merge-Commit, ebenfalls mit `make pins` und neuer `RESPAWN_VERSION`), Patch-Tag (veröffentlicht ebenfalls), danach
  Pull Request `main` → `develop` – auch während eines Freeze.
- **Nichts Privates in Dateien:** Jede Datei wird mit dem nächsten Release öffentlich. Host und Domain der eigenen Gitea, private E-Mail-Adressen und
  echte Daten aus dem Vorführsystem stehen in keiner Datei. `scripts/check-private-data.sh` hält sonst den Build an
  ([Quellcode veröffentlichen](docs/entwicklung/quellcode-veroeffentlichen.md)). **Einen Tag aus Gitea nie nach GitHub pushen**, an ihm hängt die ganze private Historie.
- **Stand mehrteiliger Arbeiten:** Er steht in den Gitea-Issues, wie in #197 beschrieben (Plan und Übergabe als
  Kommentar), nicht nur in lokalen Notizen. So kann jeder Rechner und jede Sitzung weitermachen.
- **Vorführsystem mit echten Daten** (seit 2026-11-28): Bestehende Migrationen werden **nie mehr geändert**, jede
  Schemaänderung kommt als neue Migration und übernimmt bestehende Daten (`.claude/rules/database.md`).
  Pull Requests verlangen kein `make dev-reset`; `feat!:` nur bei echten inkompatiblen Änderungen für Nutzer
  oder Betrieb.
- **Container: Podman, nicht Docker.** Compose-Befehle über `podman compose`; Images immer voll
  qualifiziert angeben (`docker.io/library/postgres:18-alpine`), da keine Such-Registries konfiguriert sind.
- **Nie gegen die Dev-Datenbank testen** – sie enthält echte Daten des Users. Für Tests eine
  Wegwerf-Instanz starten und danach entfernen:
  ```sh
  podman run -d --rm --name respawn-e2e -e POSTGRES_USER=respawn -e POSTGRES_PASSWORD=respawn \
    -e POSTGRES_DB=respawn -p 127.0.0.1:25432:5432 docker.io/library/postgres:18-alpine
  ```
  Auch Volumes, Images und Container aus Tests wieder aufräumen.
- **Den Dev-Stack des Users nie anfassen.** Live-Tests mit `compose.dev.yaml` laufen immer unter einem
  eigenen Projektnamen, damit eigene Volumes entstehen:
  `podman compose -p respawn-claude-test -f compose.dev.yaml up -d …` und zum Aufräumen derselbe Befehl
  mit `down -v`. `down -v`, `make dev-down`, `make dev-reset` und `podman volume rm` nie auf dem Projekt
  `respawn-dev` ausführen – auch nicht, wenn kein Container läuft: Nach `make dev-down` oder Ctrl+C liegen
  die Volumes mit Dev-Datenbank und Medien weiter da. Vorher prüfen, ob die Ports 8080, 5432, 8081, 8180
  und 8025 frei sind; läuft der Stack des Users, den Live-Test auslassen und das melden. Prompts für Agenten
  enthalten diese Regel wörtlich.
- Vor dem Abschluss: `gofmt -l .`, `go vet ./...`, `go vet -tags e2e ./...`, `go test ./...`, `make lint`,
  `make vulncheck` (braucht Internet) und `make e2e`. Solange es keine CI gibt, ist das die „grüne CI“
  aus dem Branching-Konzept.
- **Abhängigkeiten dokumentieren:** Jede neue, aktualisierte oder entfernte Abhängigkeit (Go-Modul,
  JS-Bibliothek, Container-Image, Entwicklungswerkzeug) im README-Abschnitt „Abhängigkeiten“
  nachtragen – mit Version, Zweck und Lizenz – und `make licenses` ausführen. Die Lizenz muss zur AGPL-3.0 passen (kein `GPL-2.0-only`). Was wirklich im Binary steckt: `go version -m <binary>`.

### Größere Features in Teilen

Ein Feature mit mehreren Teilen bekommt einen **Feature-Branch** als Sammelstelle und je Teil einen
**Teil-Branch**. Nach `develop` geht nur der Feature-Branch, mit einem einzigen Pull Request.

- **Schneiden:** Was für sich allein nutzbar ist und auch ohne den Rest ins Release dürfte, ist ein
  eigenes Feature mit eigenem Pull Request. Was nur zusammen Sinn ergibt, sind Teile eines Features.
  Der Plan an den User nennt den Feature-Branch, die Teile und ihre Reihenfolge.
- **Namen:** Feature-Branch `feature/<name>`, Teil-Branches `feature/<name>--<teil>` (doppelter
  Bindestrich; `feature/<name>/<teil>` geht nicht, weil Git dann `feature/<name>` nicht anlegen kann),
  z. B. `feature/keycloak` und `feature/keycloak--login`.
- **Anlegen:** Feature-Branch von `develop` anlegen und pushen. Jeder Teil-Branch zweigt vom aktuellen
  Feature-Branch ab. Aufeinander aufbauende Teile nacheinander, unabhängige parallel in eigenen
  Worktrees: `git worktree add -b feature/<name>--<teil> .claude/worktrees/<teil> feature/<name>`. Die
  Agent-Option `isolation: worktree` zweigt von `develop` ab und passt hier nicht.
- **Teil fertig:** Teil-Branch auf den aktuellen Feature-Branch rebasen, volle Prüfkette (unten),
  dann mergt Claude Code ihn selbst und ohne Rückfrage in den Feature-Branch, lokal und nicht über Gitea:
  `git switch feature/<name> && git merge --no-ff -m "<Conventional Commit des Teils>" feature/<name>--<teil>`.
  Durch das Rebase ist der Stand nach dem Merge genau der geprüfte. Feature-Branch pushen, Teil-Branch
  lokal und auf dem Remote löschen (`git push origin --delete feature/<name>--<teil>`), Worktree
  entfernen. Der User bekommt je Teil nur eine kurze Statusmeldung, keinen Pull Request. Will er einen
  Teil vorab prüfen, öffnet Claude Code dafür einen Pull Request in den Feature-Branch, nicht nach `develop`.
- **`develop` hereinholen:** mit `git merge origin/develop` in den Feature-Branch – kein Rebase und kein
  Force-Push, weil Teil-Branches darauf aufbauen. Laufende Teil-Branches danach auf den Feature-Branch
  rebasen.
- **Abschluss:** Sind alle Teile drin, volle Prüfkette auf dem Feature-Branch und den Pull Request
  `feature/<name>` → `develop` öffnen (wie oben, Link an den User). Der Titel beschreibt das ganze
  Feature (`feat!:`, wenn ein Teil inkompatibel ist), die Beschreibung listet die Teile, nötige Hinweise
  für den Betrieb und die Prüfergebnisse. Der User mergt per Squash; danach lokal aufräumen wie oben.
- **Lebensdauer:** Auch ein Feature in Teilen lebt höchstens etwa zwei Wochen. Was länger dauert, wird
  in eigenständige Features geschnitten.

### Falls VSCodium als Flatpak läuft

Dann sind `go`, `podman` & Co. in der Sandbox nicht sichtbar. Host-Befehle über
`flatpak-spawn --host sh -lc '…'` ausführen (Login-Shell, damit `/usr/local/go/bin` im PATH ist).
Das `/tmp` der Sandbox ist für den Host unsichtbar – gemeinsam genutzte Dateien unter `~/.cache/…` ablegen.

## Befehle

| Befehl | Zweck |
|---|---|
| `make dev` / `make dev-down` / `make dev-reset` | Dev-Stack (Hot-Reload mit air), stoppen, inkl. Daten löschen |
| | Dev-System startet mit Testkonten (Login per E-Mail): `admin@respawn.test`, `orga01@…`–`orga10@…`, `teilnehmer01@…`–`teilnehmer20@respawn.test`, Passwort `respawn123`, Keycloak unter http://localhost:8180 (admin/admin), Rollen als Gruppen unter /Respawn, `orga06–10` verknüpft, `keycloak01–05` nur in Keycloak, drei Beispiel-Events (eines nur für die Rolle Orga), Beispiel-Location mit Sitzplan „Halle“, `teilnehmer19/20` minderjährig, Mails landen in Mailpit unter http://localhost:8025 (`internal/sampledata`) |
| `make db` + `make run` | nur Postgres im Container, App lokal mit `go run` (Bilder in `./data/media`) |
| `make psql` | psql-Shell in der Dev-DB |
| `make test` / `make vet` / `make fmt` | Tests, Vet, Formatierung |
| `make lint` | staticcheck, deadcode (fest versioniert), `scripts/unused-css.sh` (ungenutzte CSS-Klassen), `scripts/check-docs-links.sh` (Links und Anker in Wiki, README und Regeln), `scripts/check-docs-names` (Funktions- und Typnamen in Wiki und Regeln), `scripts/check-language` (deutscher Text außerhalb von `web/templates/`), `scripts/check-architecture` (Schichten, Datei- und Funktionslängen), `scripts/check-licenses` (Lizenztexte aller eingebauten Bestandteile) und `scripts/check-pins` (Prüfsummen von Basis-Images und Actions) |
| `make licenses` | `THIRD_PARTY_LICENSES.txt` neu schreiben, nach jeder Änderung an Abhängigkeiten |
| `make pins` | aktuelle Digests der Basis-Images ins `Dockerfile` schreiben, vor jedem Release und Hotfix (braucht Internet) |
| `make vulncheck` | govulncheck über alle Pakete: bekannte Schwachstellen in Abhängigkeiten und Standardbibliothek, die unser Code erreicht (braucht Internet, deshalb nicht in `make lint`) |
| `make e2e` | Integrationstests (`test/e2e`, Build-Tag `e2e`): eigene Wegwerf-Postgres `respawn-e2e-go` auf 25433, App im Prozess über `internal/app`, Container wird danach immer gestoppt |
| `make image` | Produktions-Image lokal bauen (`localhost/respawn:dev`); Betrieb über `deploy/compose.example.yaml` + Image von Docker Hub |
