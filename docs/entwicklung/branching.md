# Branching und Releases

Respawn wird nach einem **abgespeckten Git Flow** entwickelt: zwei dauerhafte Branches
(`main`, `develop`) und zwei Arten kurzlebiger Branches (`feature/*`, `hotfix/*`). Ein Release entsteht
direkt aus `develop` per Pull Request nach `main` plus Tag. Einen eigenen `release/*`-Branch gibt es nicht.

Das Modell passt für kleine bis mittlere Teams, die versionierte Releases ausliefern, aber immer nur eine
Version gleichzeitig pflegen. Der Preis für die gesparte Komplexität: `develop` muss jederzeit
releasefähig sein. Unfertiges bleibt im Feature-Branch.

Das Konzept gilt ab Version 0.1.0 (9. November 2026). Was davon in diesem Projekt (noch) anders läuft –
CI, Testumgebung, Freigaben –, steht unter [Besonderheiten im Projekt](#besonderheiten-im-projekt).

## Inhalt

- [Überblick](#überblick)
- [Branches](#branches)
- [Feature entwickeln](#feature-entwickeln)
- [Größere Features in Teilen](#größere-features-in-teilen)
- [Release erstellen](#release-erstellen)
- [Hotfix](#hotfix)
- [Versionierung und Tags](#versionierung-und-tags)
- [Namen und Commit-Nachrichten](#namen-und-commit-nachrichten)
- [Branch-Schutz in Gitea](#branch-schutz-in-gitea)
- [Besonderheiten im Projekt](#besonderheiten-im-projekt)
- [Do's and Don'ts](#dos-and-donts)

## Überblick

```mermaid
gitGraph
  commit id: "Release 1.4.0" tag: "v1.4.0"
  branch develop
  checkout develop
  commit id: "Stand develop"
  branch feature/123-login-formular
  checkout feature/123-login-formular
  commit id: "Login-Maske"
  commit id: "Validierung"
  checkout develop
  merge feature/123-login-formular id: "feat: login form"
  checkout main
  branch hotfix/null-pointer-checkout
  checkout hotfix/null-pointer-checkout
  commit id: "Fix"
  checkout main
  merge hotfix/null-pointer-checkout id: "Hotfix 1.4.1" tag: "v1.4.1"
  checkout develop
  merge main id: "Rückmerge aus main"
  commit id: "CHANGELOG 1.5.0"
  checkout main
  merge develop id: "Release 1.5.0" tag: "v1.5.0"
  checkout develop
  merge main id: "Rückmerge nach Release"
```

Features fließen von `develop` ab und wieder zurück. Ein Release ist ein einziger Pull Request von
`develop` nach `main`, danach kommt `main` per Rück-Merge zurück nach `develop`. Ein Hotfix landet zuerst
auf `main` und wird ebenso nach `develop` zurückgemergt.
Der Squash-Merge eines Features ergibt auf `develop` genau einen Commit; das Diagramm zeichnet ihn als
Zusammenführung.

## Branches

`develop` ist der Standard-Branch des Repositorys. Pull Requests landen also standardmäßig dort und nicht
versehentlich auf `main`.

| Branch | Lebensdauer | Abgezweigt von | Gemergt nach | Zweck |
|---|---|---|---|---|
| `main` | dauerhaft | – | – | Produktiver Stand. Jeder Merge ist ein Release und trägt einen Tag. |
| `develop` | dauerhaft | `main` (einmalig) | `main` (beim Release) | Integrations- und Teststand. |
| `feature/*` | Tage, max. ca. 2 Wochen | `develop` | `develop` | Neue Features und normale Bugfixes. |
| `feature/*--*` | Stunden bis Tage | zugehöriger `feature/*` | zugehöriger `feature/*` | Ein Teil eines größeren Features ([Größere Features in Teilen](#größere-features-in-teilen)). |
| `hotfix/*` | Stunden bis Tage | `main` | `main`, danach `main` → `develop` | Dringende Fixes für die Produktion. |

Auf `main` und `develop` wird nie direkt committet. Änderungen kommen ausschließlich per Pull Request.

Für den **Betrieb** heißt das: Server nutzen das Image eines Releases, nie den Stand von `develop`
(siehe [Installation](../betrieb/installation.md) und [Backup und Updates](../betrieb/backup-und-updates.md)).

### Container-Images

Jeder Push auf `develop` und jeder Versions-Tag baut per Gitea Actions ein Image. Ein Push auf `main` baut nichts; `:latest` entsteht mit dem höchsten Versions-Tag und ist dasselbe
Image wie diese Version (Details: [Container-Image](container-image.md)):

| Auslöser | Image-Tag | Registry |
|---|---|---|
| Push auf `develop` | `:develop` | nur Gitea |
| Tag `vX.Y.Z` | `:X.Y.Z` und `:latest` | Gitea und Docker Hub |

Ein Versions-Tag veröffentlicht außerdem den Quellcode auf GitHub, siehe
[Quellcode veröffentlichen](quellcode-veroeffentlichen.md).

## Feature entwickeln

Für neue Features und normale Bugfixes.

1. Aktuellen Stand holen und Branch anlegen:

   ```sh
   git switch develop && git pull
   git switch -c feature/123-login-formular
   ```

2. Klein und regelmäßig committen; jeder Commit baut für sich. Änderungen aus `develop` mindestens
   täglich hereinholen:

   ```sh
   git fetch
   git merge origin/develop      # oder: git rebase origin/develop
   ```

   Ein Rebase schreibt die Commits neu und braucht danach einen Force-Push – nur auf Branches, an denen
   niemand sonst mitarbeitet.
3. Die [Prüfungen](#besonderheiten-im-projekt) lokal ausführen, Branch pushen und einen Pull Request
   gegen `develop` öffnen. Der **Titel des Pull Requests** wird beim Squash-Merge zur Commit-Nachricht
   auf `develop` und folgt deshalb den [Commit-Konventionen](#namen-und-commit-nachrichten)
   (`feat: show sponsors publicly`). In die Beschreibung: was und warum, Ergebnis der Prüfungen.
4. Review abwarten, dann per **Squash-Merge** nach `develop` übernehmen.
5. Feature-Branch löschen. Auf dem Server löscht Gitea ihn nach dem Merge automatisch, lokal:

   ```sh
   git switch develop && git pull --prune
   git branch -D feature/123-login-formular
   ```

   `-D` statt `-d`: Der Squash-Merge übernimmt die einzelnen Commits des Branches nicht, Git hält ihn
   deshalb für ungemergt.

## Größere Features in Teilen

Grundsatz: **Ein Feature kommt mit genau einem Merge nach `develop`.** Teilschritte, die allein keinen
Sinn ergeben, landen nie einzeln dort – sonst wäre `develop` zwischendurch nicht releasefähig.

Braucht ein Feature mehrere Teile, etwa weil mehrere Personen oder Agenten parallel daran arbeiten,
gibt es einen **Feature-Branch** als Sammelstelle und je Teil einen **Teil-Branch**:

```mermaid
gitGraph
  commit id: "Release"
  branch develop
  checkout develop
  commit id: "Stand develop"
  branch feature/keycloak
  checkout feature/keycloak
  branch feature/keycloak--settings
  checkout feature/keycloak--settings
  commit id: "Einstellungen"
  checkout feature/keycloak
  merge feature/keycloak--settings id: "feat: keycloak settings"
  branch feature/keycloak--login
  checkout feature/keycloak--login
  commit id: "Login"
  checkout feature/keycloak
  merge feature/keycloak--login id: "feat: keycloak login"
  checkout develop
  merge feature/keycloak id: "feat: Keycloak (Squash)"
```

Die Teile landen per Merge-Commit im Feature-Branch; nach `develop` geht nur der Feature-Branch, per
Squash als ein einziger Commit.

1. **Schneiden:** Was für sich allein nutzbar ist und ohne den Rest ins Release dürfte, ist ein eigenes
   Feature. Nur was zusammengehört, wird in Teile zerlegt.
2. **Feature-Branch** `feature/<name>` von `develop` anlegen und pushen.
3. **Teil-Branches** `feature/<name>--<teil>` vom aktuellen Feature-Branch abzweigen. Der doppelte
   Bindestrich trennt Feature und Teil; `feature/<name>/<teil>` geht nicht, weil Git neben einem Branch
   `feature/<name>` keinen Branch darunter anlegen kann.
4. **Teil fertig:** Teil-Branch auf den aktuellen Feature-Branch rebasen, Prüfungen ausführen und mit
   Merge-Commit (`git merge --no-ff`) in den Feature-Branch übernehmen. Die Nachricht des Merge-Commits
   ist ein Conventional Commit für den Teil – so zeigt die Commit-Liste des späteren Pull Requests die
   Teile. Teil-Branch danach löschen. Wer einen Teil vorab begutachten will, öffnet dafür einen Pull
   Request in den Feature-Branch.
5. **`develop` hereinholen** per Merge in den Feature-Branch, nicht per Rebase: Teil-Branches bauen auf
   ihm auf, ein Force-Push würde sie abhängen.
6. **Abschluss:** Sind alle Teile drin, Prüfungen auf dem Feature-Branch und **ein** Pull Request nach
   `develop`, Squash-Merge wie bei jedem Feature. Der Titel beschreibt das ganze Feature.

Die Lebensdauer von höchstens etwa zwei Wochen gilt auch hier. Was länger dauert, wird in eigenständige
Features geschnitten.

## Release erstellen

1. Kurzen Freeze auf `develop` ankündigen. Ab jetzt werden nur noch Bugfixes gemergt. Nachsehen, dass die Tokens für Docker Hub und GitHub nicht
   abgelaufen sind: Scheitert nur das Image, steht der Quellcode trotzdem schon auf GitHub.
2. Das Release per Pull Request in `develop` vorbereiten (Branch z. B. `feature/release-1-5-0`). Er enthält drei Dinge:
   - **`make pins`:** holt die aktuellen [Basis-Images](container-image.md#feste-prüfsummen) mit ihren Sicherheitsupdates,
   - **`RESPAWN_VERSION=1.5.0`** in `deploy/.env.example`: Diese Version bekommt jede neue Installation. `go test` verlangt, dass sie zum CHANGELOG passt,
   - **den CHANGELOG.** Die Einträge ergeben sich aus den Commit-Titeln seit dem letzten Tag:

   ```sh
   git fetch --tags
   git log --oneline --no-merges v1.4.1..origin/develop     # v1.4.1 = letzter Tag
   ```

   Eine Versionsnummer im Code gibt es nicht; die Version steht nur im Tag und in
   [CHANGELOG.md](../../CHANGELOG.md). Ab `0.7.0` verlinkt die Überschrift den Tag auf GitHub
   (`[1.5.0]: https://github.com/teejaymir/respawn/tree/v1.5.0` am Ende der Datei).

   Danach muss der letzte Lauf von **container-image** auf `develop` grün sein: Er sucht auch nach privaten Angaben, die nicht
   veröffentlicht werden dürfen.
3. Stand abnehmen – bis es eine Testumgebung gibt im Dev-System auf dem Stand von `develop`. Dazu einmal eine neue Installation mit
   den Dateien aus `deploy/` starten, wie unter
   [Lokal bauen und ausprobieren](container-image.md#lokal-bauen-und-ausprobieren), und in `.env` nur ändern, was dort steht. Grund: In
   `0.7.0` startete eine neue Installation nicht, weil eine Zeile der Vorlage auskommentiert war. Im Dev-System fällt das nicht auf.
4. Pull Request `develop` → `main` öffnen und mit **Merge-Commit** übernehmen, nicht squashen. So bleibt
   die Historie erhalten.
5. Release auf `main` taggen. Die Befehle hängen mit `&&` zusammen, damit nach einem Fehler kein Tag entsteht. `HOMELAB_REPOSITORY`
   ist der Host der eigenen Gitea:

   ```sh
   git switch main && git pull &&
     HOMELAB_REPOSITORY=git.example.org bash scripts/check-private-data.sh HEAD &&
     git tag -a v1.5.0 -m "Release 1.5.0" &&
     bash scripts/check-release-tag.sh refs/tags/v1.5.0 &&
     git push origin v1.5.0
   ```

   Lehnt `check-release-tag.sh` den Tag ab, ist noch nichts passiert: `git tag -d v1.5.0`, den Fehler per Pull Request in `develop` beheben und ab Schritt 4
   weitermachen. **Beim Hotfix** stattdessen per Pull Request in `main` und dann nur diesen Schritt wiederholen, sonst ginge der ganze Stand von `develop` mit hinaus. Nach dem Push gibt es kein Zurück mehr, dann fällt die Version aus.

   > **Der Tag veröffentlicht, und das lässt sich nicht zurückholen:** Er schickt das Image zu Docker Hub und den Quellcode zu
   > GitHub. Vorher prüfen, dass `main` wirklich der abgenommene Stand ist.

6. Unter **Actions** beide Läufe abwarten: **container-image** (Images `:1.5.0` und `:latest`) und **publish-source** (Quellcode).
   Ist einer rot, hilft [Fehlerbilder](container-image.md#fehlerbilder) bzw. [Wenn etwas schiefgeht](quellcode-veroeffentlichen.md#wenn-etwas-schiefgeht).
   **Ist nur container-image rot, eilt es:** Die Vorlage auf GitHub nennt die neue Version schon, und jede neue Installation scheitert, bis ihr Image da ist.
   Danach [vergleichen](container-image.md#ein-veröffentlichtes-image-prüfen), ob das Image wirklich aus diesem Quellcode stammt:

   ```sh
   bash scripts/check-published.sh 1.5.0
   ```

   Dann deployen: auf dem Server `RESPAWN_VERSION=1.5.0` in `.env` setzen, `podman compose pull` und
   `podman compose up -d --force-recreate` (siehe
   [Update auf eine neue Version](../betrieb/backup-und-updates.md#update-auf-eine-neue-version)).
   Danach den Freeze aufheben.
7. **Rück-Merge:** Pull Request `main` → `develop` öffnen und mit **Merge-Commit** übernehmen. Er ändert
   keine Dateien, holt aber den Release-Merge-Commit nach `develop`. Ohne ihn fehlt `develop` dieser Commit,
   und Gitea meldet beim nächsten Release-Pull-Request „Dieser Branch enthält nicht die neusten Commits der
   Basis-Branch“. Den Knopf „Branch aktualisieren“ in Gitea nicht nutzen: Er schreibt direkt auf `develop`.

## Hotfix

Für dringende Fixes der Produktion.

1. Branch von `main` anlegen:

   ```sh
   git switch main && git pull
   git switch -c hotfix/null-pointer-checkout
   ```

2. Fix umsetzen und testen, den Eintrag für die Patch-Version in `CHANGELOG.md` ergänzen, dieselbe Version in `deploy/.env.example`
   eintragen und `make pins` ausführen (wie beim [Release](#release-erstellen), Schritt 2). Pull Request
   gegen `main` öffnen, Review abwarten und mit Merge-Commit mergen. Ändert der Fix `deploy/` mehr als die Version, vorher eine neue Installation damit
   starten (Schritt 3 dort).
3. Patch-Version taggen, z. B. `v1.4.1`, beide Läufe abwarten, vergleichen und deployen (wie beim
   [Release](#release-erstellen), Schritte 5 und 6). Auch dieser Tag veröffentlicht sofort und endgültig, und kein Build von `develop` hat den Stand vorher
   geprüft: `check-private-data.sh` aus Schritt 5 nicht auslassen.
4. `main` per Pull Request nach `develop` mergen (Merge-Commit), damit der Fix im nächsten Release nicht
   wieder verschwindet. Ist `develop` gerade im Freeze, trotzdem sofort mergen.

   **Meldet Gitea Konflikte,** hat `develop` das nächste Release schon vorbereitet. Beide Branches sind geschützt, die Konflikte löst du deshalb auf einem eigenen:

   ```sh
   git switch develop && git pull
   git switch -c feature/back-merge-1-4-1
   git merge origin/main
   ```

   | Datei | Was bleibt |
   |---|---|
   | `CHANGELOG.md` | beide Abschnitte, die höhere Version oben |
   | `deploy/.env.example` | die höhere Version |
   | `Dockerfile` | die Seite mit der höheren Go-Version, bei gleicher eine von beiden, danach `make pins` |

   Dann `git add` und `git commit`, die Prüfungen laufen lassen und statt des ersten Pull Requests einen von diesem Branch nach `develop` öffnen. Auch ihn mit **Merge-Commit** übernehmen. Gitea schlägt Squash vor, damit fehlte `develop` der Commit von `main` wieder.

## Versionierung und Tags

Versionen folgen [Semantic Versioning](https://semver.org/lang/de/) (`MAJOR.MINOR.PATCH`). Tags werden
nur auf `main` gesetzt, immer als annotierte Tags (`git tag -a`).

| Teil | Wird erhöht bei | Quelle | Beispiel |
|---|---|---|---|
| MAJOR | Inkompatiblen Änderungen | Release aus `develop` | `v1.4.0` → `v2.0.0` |
| MINOR | Neuen Features, abwärtskompatibel | Release aus `develop` | `v1.4.0` → `v1.5.0` |
| PATCH | Fehlerbehebungen | Hotfix aus `main` | `v1.4.0` → `v1.4.1` |

Ein veröffentlichter Tag wird nie verschoben oder gelöscht. Ein fehlerhaftes Release wird mit einer neuen
Patch-Version korrigiert.

**Vor 1.0:** Solange Respawn auf keiner echten Lanparty lief, bleibt die Version bei `0.x`.
Nach Semantic Versioning darf dann auch MINOR inkompatible Änderungen enthalten (`v0.1.0` → `v0.2.0`).
`v1.0.0` erscheint zur ersten echten Lanparty.

## Namen und Commit-Nachrichten

Branch-Namen sind kleingeschrieben, Wörter werden durch Bindestriche getrennt, und die Ticketnummer steht
vorne, wenn es eine gibt:

- `feature/123-login-formular`
- `hotfix/null-pointer-checkout`

Commit-Nachrichten folgen [Conventional Commits](https://www.conventionalcommits.org/de/v1.0.0/) und sind
komplett englisch, ebenso Titel und Beschreibung von Pull Requests und der CHANGELOG. Das hält die
Historie lesbar und liefert die Einträge für den CHANGELOG. Commits vor dem 12.11.2026 haben noch
deutschen Text.

| Präfix | Bedeutung | Beispiel |
|---|---|---|
| `feat:` | Neues Feature | `feat: log in with passkey` |
| `fix:` | Fehlerbehebung | `fix: crash in checkout` |
| `docs:` | Dokumentation | `docs: extend setup guide` |
| `refactor:` | Umbau ohne Funktionsänderung | `refactor: split auth service` |
| `test:` | Tests | `test: e2e test for registration` |
| `chore:` | Wartung, Abhängigkeiten, Build | `chore: update dependencies` |

Ein `!` nach dem Präfix (`feat!:`) markiert eine inkompatible Änderung und damit ein MAJOR-Release (vor
1.0 ein MINOR-Release). Commits vor `v0.1.0` tragen noch kein Präfix.

## Branch-Schutz in Gitea

Geschützt werden `main` und `develop`. Feature- und Hotfix-Branches gehören ihren Autoren und bleiben
ungeschützt.

| Regel | `main` | `develop` | Stand im Projekt |
|---|---|---|---|
| Direkter Push | verboten | verboten | |
| Pull Request erforderlich | ja | ja | |
| Mindestanzahl Approvals | 2 (bei sehr kleinen Teams 1) | 1 | 0, solange eine Person entwickelt ([Besonderheiten](#besonderheiten-im-projekt)) |
| CI muss grün sein | ja | ja | noch keine CI – Prüfungen lokal |
| Force-Push | verboten | verboten | |
| Branch löschen | verboten | verboten | |
| Merge-Methode | Merge-Commit | Squash (Features), Merge-Commit (Rückmerge aus `main`) | |
| Wer darf mergen | Maintainer | alle mit Schreibrechten | |

Zusätzliche Einstellungen:

- Standard-Branch auf `develop` setzen.
- Tag-Schutz für `v*`: Nur Maintainer dürfen Release-Tags anlegen, niemand darf sie löschen.
- Head-Branches nach dem Merge automatisch löschen.
- Standard-Merge-Stil **Squash**; Merge-Commit nur von Hand für Releases (`develop` → `main`), Hotfixes
  und den Rückmerge `main` → `develop` (nach jedem Release und jedem Hotfix).
- Optional: `CODEOWNERS`-Datei für kritische Verzeichnisse, damit dort die zuständigen Personen reviewen
  müssen.

Was die beiden Workflows voraussetzen (Runner, Variable, Secrets), steht unter
[Container-Image](container-image.md#voraussetzungen-in-gitea) und
[Quellcode veröffentlichen](quellcode-veroeffentlichen.md#einmalig-einrichten).

## Besonderheiten im Projekt

- **CI:** gibt es noch nicht. Bis dahin heißt „CI grün“, dass lokal alles durchläuft:

  ```sh
  gofmt -l .                 # keine Ausgabe
  go vet ./...
  go vet -tags e2e ./...
  go test ./...
  make lint
  make e2e
  ```

  Das Ergebnis gehört in die Beschreibung des Pull Requests. Mit Gitea Actions laufen bisher nur zwei
  Workflows, die das [Container-Image](container-image.md) bauen und den [Quellcode](quellcode-veroeffentlichen.md) veröffentlichen – ohne Tests. Eine Test-Pipeline wäre ein
  eigenes Feature.
- **Testumgebung:** `develop` wird noch nicht automatisch auf eine Test- oder Staging-Umgebung deployt.
  Abgenommen wird vor einem Release im Dev-System ([Einstieg](einstieg.md)) auf dem Stand von `develop`.
  Eine künftige Testumgebung könnte einfach das Image `:develop` aus der Gitea-Registry nutzen.
- **Feature-Flags:** gibt es im Code nicht. Unfertiges bleibt im Feature-Branch.
- **Freigaben:** Gitea lässt die Person, die einen Pull Request geöffnet hat, ihn nicht selbst freigeben.
  Solange eine Person entwickelt, steht die Mindestanzahl deshalb auf 0 – das Review ist der Blick auf den
  Diff vor dem Merge. Ab zwei Entwicklern gelten die Zahlen aus dem Konzept.
- **Claude Code** arbeitet nach denselben Regeln (siehe [CLAUDE.md](../../CLAUDE.md)): Feature-Branches
  von `develop`, Conventional Commits, Push nach jedem Commit, Prüfungen vor dem Abschluss. Pull Requests
  öffnet Claude Code selbst über die Gitea-API, mit Titel und Beschreibung; **gemergt wird nur vom
  Projektverantwortlichen** in Gitea – nach dem Blick auf den Diff. Releases und Tags nur auf Ansage. Bei
  [Features in Teilen](#größere-features-in-teilen) mergt Claude Code die Teil-Branches selbst und lokal
  in den Feature-Branch, ohne Pull Request in Gitea; nach `develop` geht nur der fertige Feature-Branch.

## Do's and Don'ts

**Do**

- Ein Feature, ein Pull Request nach `develop`; große Features intern in Teile schneiden, deren
  Merge-Commits das Review in Häppchen teilen
- `develop` mindestens täglich in den eigenen Feature-Branch holen
- Unfertige Features hinter Feature-Flags verstecken, wenn sie trotzdem nach `develop` müssen (gibt es
  hier noch nicht – bis dahin bleibt Unfertiges im Branch)
- Nach jedem Release und jedem Hotfix `main` per Rück-Merge zurück nach `develop` bringen
- Branches nach dem Merge löschen

**Don't**

- Direkt auf `main` oder `develop` committen
- Halbfertiges nach `develop` mergen, denn ohne `release/*` geht es von dort direkt ins nächste Release –
  auch keine einzelnen Teile eines Features
- Feature-Branches wochenlang leben lassen
- Force-Push auf Branches, an denen andere mitarbeiten
- Tags verschieben oder löschen

[Zurück zur Übersicht](../README.md)
