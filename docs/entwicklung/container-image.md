# Container-Image

Das Produktions-Image von Respawn baut Gitea Actions und legt es in der Container-Registry von
Gitea ab, ein Release zusätzlich auf Docker Hub. Server ziehen es von dort (siehe [Installation](../betrieb/installation.md)). Diese Seite
erklärt, was der Workflow tut, wie man das Image lokal baut und was in Gitea dafür eingerichtet sein muss.

## Inhalt

- [Was der Workflow tut](#was-der-workflow-tut)
- [Das Build-Skript](#das-build-skript)
- [Feste Prüfsummen](#feste-prüfsummen)
- [Ein veröffentlichtes Image prüfen](#ein-veröffentlichtes-image-prüfen)
- [Lokal bauen und ausprobieren](#lokal-bauen-und-ausprobieren)
- [Voraussetzungen in Gitea](#voraussetzungen-in-gitea)
- [Docker Hub absichern](#docker-hub-absichern)
- [Fehlerbilder](#fehlerbilder)

## Was der Workflow tut

Der Workflow `.gitea/workflows/container-image.yaml` startet

- bei jedem Push auf `develop`,
- bei jedem Tag `v*` (gebaut wird nur `vX.Y.Z`),
- von Hand über **Actions → container-image → Workflow ausführen** (`workflow_dispatch`, für `develop`
  oder einen Versions-Tag).

Er baut die Stufe `prod` aus dem `Dockerfile` einmal und pusht das Image

- in die Registry von Gitea als `<registry>/<besitzer>/respawn:<tag>`. Den Host nennt die Variable `HOMELAB_REPOSITORY`. Aus
  `gitea.server_url` lässt er sich nicht ableiten: Im Runner zeigt das auf die interne Adresse
  (`http://gitea:3000`), unter der der Docker-Daemon nichts findet.
- bei einem Versions-Tag danach zu Docker Hub als `docker.io/teejaymir/respawn:<tag>`, dem Namen aus
  `deploy/compose.example.yaml`. **Was dort liegt, ist öffentlich.**

| Auslöser | Image-Tag | Gitea | Docker Hub | Label `version` |
|---|---|---|---|---|
| Push auf `develop` | `:develop` | ja | nein | `develop-<kurz-sha>` |
| Tag `v0.7.0` | `:0.7.0` und `:latest` | ja | ja | `0.7.0` |

Zu Docker Hub geht nur ein Tag, der auf einem Commit von `main` selbst sitzt, eine `LICENSE` enthält und in `deploy/.env.example` seine eigene
Version nennt (`scripts/check-release-tag.sh`).
Ein versehentlicher Tag auf `develop` bricht vor dem Build ab, auch auf einem schon nach `main` gemergten Commit.

In einem Fork läuft der Job nicht (`if: gitea.repository == 'teeja/Respawn'`): Dort fehlen Variable und Secrets.

**Vor dem Build** sucht `scripts/check-private-data.sh` in allen Dateien nach dem Host der eigenen Gitea, nach dessen Domain und nach
E-Mail-Adressen aus den Commits. Bei einem Treffer wird weder gebaut noch gepusht. Das gilt auch für `develop`: So fällt ein neuer
Verweis gleich nach dem Merge auf und nicht erst beim Release. Mehr dazu:
[Quellcode veröffentlichen](quellcode-veroeffentlichen.md#was-privat-bleibt).

`:latest` ist damit immer dasselbe Image wie die neueste Version – gleicher Digest, gleiches Label. Ein
Push auf `main` baut bewusst nichts: Jeder Merge nach `main` wird gleich danach getaggt, und ein eigener
`main`-Build würde `:latest` bis dahin mit einem Stand ohne Versionsnummer belegen (oder, wenn er nach dem
Tag-Build fertig wird, wieder überschreiben). Gibt es schon eine höhere Version, die veröffentlicht werden darf (`scripts/newer-release.sh`), bekommt ein Lauf kein `:latest`: Ein
Hotfix für eine ältere Version und ein wiederholter alter Lauf setzen es also nicht zurück. Die Tags bis `v0.7.1` bringen noch ihr altes Skript mit, das es tut.

**Ein zweiter Lauf für eine schon veröffentlichte Version** scheitert, sobald Docker Hub [Versionen vor dem Überschreiben schützt](#docker-hub-absichern): Der Push der
Version wird abgelehnt, und der Lauf bricht vor `:latest` ab. Auf Docker Hub ändert sich nichts, in der Gitea-Registry liegt danach ein neu gebautes Image aus demselben Quellcode.
Wiederholen hilft also nur, wenn die Version noch nicht auf Docker Hub liegt, etwa nach einem abgelaufenen Token.

Tests laufen im Workflow nicht – er baut nur das Image. Die Prüfungen laufen weiter lokal (siehe
[Branching und Releases](branching.md#besonderheiten-im-projekt)).

Jedes Image trägt OCI-Labels: `org.opencontainers.image.version`, `.revision` (voller Commit-SHA),
`.source` (Repo auf GitHub), `.created` und `.licenses` (`AGPL-3.0-or-later`). So steht fest, aus welchem Stand ein Image stammt:

```sh
podman image inspect --format '{{json .Labels}}' docker.io/teejaymir/respawn:latest
```

Angaben zu Repository und Commit, die Docker sonst selbst anhängt (Provenance), sind abgeschaltet: Darin könnte die Adresse der eigenen
Gitea stehen. `.revision` nennt den Commit in Gitea, auf GitHub gibt es ihn nicht. Zum veröffentlichten Quellcode führt die Version: `0.7.0` gehört
zum Tag `v0.7.0`.

Dieselbe Version steckt im Programm selbst: Das Dockerfile reicht das Build-Argument `IMAGE_VERSION` in der
Build-Stufe als Linker-Wert (`-X respawn/internal/buildinfo.version=…`) an `go build` weiter. Admin → Übersicht
zeigt sie in der Karte „System“ („0.3.0“ bei einem Release, `develop-1a2b3c4` bei einem Branch-Build). Ein Programm, das
nicht über das Image gebaut wurde (`make run`, Dev-Container), nennt stattdessen den Commit aus den Build-Daten von Go
(`dev-1a2b3c4`, mit `-dirty` bei ungesicherten Änderungen) oder, ohne Git-Daten, „dev“.

**Lizenztexte:** Das Image bringt unter `/licenses/` die Lizenz von Respawn (`LICENSE`), die Zusatzerlaubnis für Themes
(`LICENSE-THEME-EXCEPTION.txt`) und die Texte aller eingebauten Bestandteile (`THIRD_PARTY_LICENSES.txt`) mit. Die letzte Datei
erzeugt `make licenses` ([Tests](tests.md#statische-analyse-make-lint)). Das Image hat keine Shell; ansehen lassen sie sich so:

```sh
podman create --name respawn-licenses localhost/respawn:dev
podman cp respawn-licenses:/licenses ./licenses
podman rm respawn-licenses
```

## Das Build-Skript

Die ganze Logik steckt in `scripts/container-image.sh`; der Workflow setzt nur die Werte aus Gitea.
Das Skript bildet aus `GIT_REF` die Tags, baut einmal mit `build --target prod` und allen Tags, meldet
sich bei `PUSH=true` an der Registry von Gitea an und pusht jeden Tag, danach bei einem Release dasselbe mit Docker Hub. Am Ende meldet es
sich überall ab, auch nach einem Fehler. Fehlt ein Wert, bricht es vor dem Build ab. Es nutzt nur `build`, `login`, `push` und `logout`, kein
Buildx – deshalb läuft es mit Docker wie mit Podman.

Wichtige Variablen: `GIT_REF`, `GIT_SHA` (Pflicht), `REGISTRY`, `IMAGE_OWNER`, `IMAGE_NAME`, `IMAGE_TAG`,
`PUSH`, `DRY_RUN`, `CONTAINER_CLI`, `REGISTRY_TOKEN`, `DOCKERHUB_IMAGE`, `DOCKERHUB_USERNAME` und `DOCKERHUB_TOKEN`. Die vollständige Liste steht im Kopfkommentar des
Skripts. Zum Nachsehen, was gebaut würde:

```sh
DRY_RUN=true GIT_REF=refs/tags/v0.7.1 GIT_SHA=$(git rev-parse HEAD) \
  IMAGE_NAME=localhost/respawn DOCKERHUB_IMAGE=docker.io/teejaymir/respawn bash scripts/container-image.sh
```

Die Tests dazu stehen in `scripts/publish_test.go` und laufen mit `make test`.

## Feste Prüfsummen

Alles, was der Build von außen lädt, ist auf genau einen Inhalt festgelegt. Ein Tag lässt sich verschieben, auch von jemandem, der das Konto des Anbieters
übernommen hat, und der nächste Build würde ausführen, was dann dahintersteht.

| Was | Wo | Festgelegt durch |
|---|---|---|
| Basis-Images `golang` und `distroless` | `Dockerfile` | Digest hinter dem Tag (`@sha256:…`), für alle Architekturen zusammen |
| Action `actions/checkout` | beide Workflows | Commit statt Tag, die Version steht als Kommentar dahinter |
| Go-Module | `go.sum` | Prüfsumme je Modul |

`make lint` lehnt ein Image ohne Digest und eine Action ohne Commit ab (`scripts/check-pins`).

**Basis-Images erneuern:** `make pins` fragt nach, wofür jeder Tag gerade steht, schreibt den Digest ins `Dockerfile` und nennt jede Änderung. Das gehört zu
[jedem Release](branching.md#release-erstellen) und jedem Hotfix, denn nur so kommen Sicherheitsupdates von Go in das Image. Eine neue Go-Version trägst du vorher von Hand als Tag ein.

**Die Action erneuern** geht bewusst nur von Hand, denn ein übernommenes Konto würde sonst genau so hereinkommen. Nötig ist es, wenn der Runner sie nicht mehr ausführt oder
eine Schwachstelle bekannt wird:

1. Auf [GitHub](https://github.com/actions/checkout/releases) die Version aussuchen und die Änderungen seit der jetzigen ansehen.
2. Ihren Commit holen. Gibt es für den Tag zwei Zeilen, zählt die mit `^{}` am Ende:

   ```sh
   git ls-remote https://github.com/actions/checkout 'refs/tags/v4.4.0*'
   ```

3. Commit und Version in **beiden** Workflows eintragen. Der nächste Lauf auf `develop` zeigt, ob der Runner damit zurechtkommt.

Nicht festgelegt ist das Image, in dem der Job läuft (`ubuntu-latest`): Das bestimmt der Runner.

## Ein veröffentlichtes Image prüfen

```sh
git fetch --tags
bash scripts/check-published.sh 0.8.0
```

Das Skript baut das Image aus den Dateien des Versions-Tags noch einmal und vergleicht es mit dem auf Docker Hub: jede Datei mit Inhalt, Rechten und Besitzer, dazu Startbefehl,
Benutzer, Variablen und Labels. Außerdem vergleicht es die Dateien des Tags mit denen auf GitHub. Bei der höchsten Version prüft es auch, dass `:latest` dasselbe Image ist und dass
`main` auf GitHub dieselben Dateien hat, denn von dort laden neue Installationen ihre `compose.yaml`. So fällt auf, wenn jemand etwas ausgetauscht oder der Runner etwas anderes gebaut hat.

- **Wann:** nach jedem Release, und jederzeit wieder. Von selbst läuft es nicht. Es dauert etwa eine Minute und endet mit `0.8.0 is what its source says`.
- **Wer:** jeder mit Git und Podman auf einem x86-64-Rechner, nicht als root, auch mit einem Klon von GitHub. Den Commit aus dem Label `revision` gibt es dort nicht, das sagt das Skript.
- **Es hinterlässt nichts.** Die Images liegen in einem eigenen Speicher unter `/var/tmp`, der am Ende gelöscht wird. Auf einem Server mit Respawn ändert sich also kein Image.
- **Was es nicht findet:** eine Versionsnummer, die jemand anders veröffentlicht hat. Dafür die [Liste der Tags](https://hub.docker.com/r/teejaymir/respawn/tags) auf Docker Hub ansehen.
- **Bis `0.7.1`** waren die Basis-Images nicht festgelegt. Sobald eines davon aktualisiert ist, weichen dort Dateien ab, ohne dass jemand etwas verändert hat. Das Skript weist darauf hin.

Der Vergleich ersetzt eine Signatur. Die würde nur schützen, wer in Podman selbst eine Prüfung einrichtet, und sie bräuchte einen Schlüssel, der nie verloren gehen darf.

### Das Skript meldet eine Abweichung

**`NOT CHECKED`** heißt, dass etwas fehlt oder nicht erreichbar war, der Grund steht darüber. Später wiederholen. Bleibt es dabei, ist bei GitHub der Lauf von **publish-source** rot
([Wenn etwas schiefgeht](quellcode-veroeffentlichen.md#wenn-etwas-schiefgeht)), und bei `:latest` kam der Push nie an ([reparieren](#latest-reparieren)).

**`DIFFERENT`** heißt, dass etwas anders ist. Zuerst nach `git fetch --tags` wiederholen, am besten auf einem anderen Rechner. Bleibt es dabei:

| Meldung | Was dahintersteckt |
|---|---|
| nur `:latest is another image` | Die Meldung nennt Digest und Version. In Gitea die Logs von **container-image** ansehen. Ist der Lauf dieser Version beim Push von `:latest` rot geworden, oder steht der Digest im Log einer älteren Version, die später fertig wurde, [`:latest` reparieren](#latest-reparieren). Sonst hat es jemand anders gesetzt: ein Angriff |
| `files on main on GitHub` | Dort liegt ein Commit, der zu keinem Release gehört, siehe [Auf GitHub liegt ein fremder Commit](quellcode-veroeffentlichen.md#auf-github-liegt-ein-fremder-commit) |
| alles andere | Ein Angriff. Nur bis `0.7.1` kann bei `files of the image` ein aktualisiertes Basis-Image der Grund sein, siehe oben. Bei `files of v… on GitHub` nach Schritt 2 auch dort [aufräumen](quellcode-veroeffentlichen.md#auf-github-liegt-ein-fremder-commit) |

**Bei einem Angriff,** in dieser Reihenfolge:

1. **Digest notieren,** den das Skript nennt. Du brauchst ihn in Schritt 5, und nach Schritt 3 ist das Image weg.
2. **Zugang schließen.** Auf Docker Hub das Passwort ändern, den zweiten Faktor prüfen und alle Tokens löschen. Weichen Dateien auf GitHub ab, dort dasselbe, dazu alle SSH-Schlüssel des Kontos und die Deploy Keys
   des Repositorys: Ein neues Passwort entfernt sie nicht.
3. **Das fremde Image wegnehmen,** damit es niemand mehr holt. Liegt es unter einer Versionsnummer, dieses Tag auf Docker Hub löschen (verhindert das der [Schutz der Versionen](#docker-hub-absichern), ihn kurz ausschalten).
   Danach [`:latest`](#latest-reparieren) auf die neueste Version setzen, für die das Skript bei `files` und `settings of the image` `same` meldet. Gibt es keine, auch `latest` löschen.
4. **Alle warnen, die es geholt haben könnten.** Wer es gestartet hat, muss den Server als übernommen betrachten: Das fremde Programm kannte Datenbank, `APP_SECRET_KEY` und alle Zugangsdaten.
5. **Herausfinden, wie es dorthin kam.** Steht der Digest im Log von **container-image**, hat ihn der Runner gebaut, und er selbst ist verdächtig: neu aufsetzen und alles tauschen, was er kannte
   (`DOCKERHUB_TOKEN`, `PUBLISH_GITHUB_TOKEN`, `REGISTRY_TOKEN`). Steht er dort nicht, kam es über Docker Hub. Bei `several images` nennt das Skript mehrere Digests, darunter vielleicht den echten:
   Dann zählt der, der nicht im Log steht.
6. **Erst danach** neue Tokens in Gitea eintragen, eine **neue** Patch-Version veröffentlichen und wieder vergleichen. Bis dahin scheitern neue Installationen, falls in Schritt 3 die Version aus der Vorlage gelöscht wurde.

### :latest reparieren

Nötig, wenn der Push nach der Version und vor `:latest` abgebrochen ist oder `:latest` auf etwas anderes zeigt. Ein zweiter Lauf hilft dann nicht, siehe [oben](#was-der-workflow-tut).
Bei einem Angriff zuerst den Zugang schließen. Das Skript muss vorher für `files` und `settings of the image` der Version `same` melden.

Zum Anmelden ein eigenes Token „Read & Write“ anlegen und danach wieder löschen: Mit zweitem Faktor nimmt Docker Hub hier kein Passwort, und das Token in Gitea lässt sich nicht auslesen.

```sh
podman login docker.io
podman pull docker.io/teejaymir/respawn:0.8.0
podman push docker.io/teejaymir/respawn:0.8.0 docker.io/teejaymir/respawn:latest
podman logout docker.io
bash scripts/check-published.sh --latest 0.8.0
```

`--latest` vergleicht `:latest` auch dann mit dieser Version, wenn es in Git schon eine höhere gibt, etwa weil deren Image gerade gelöscht wurde. Ohne den Schalter lässt das Skript `:latest` in diesem Fall aus
und sagt das in der letzten Zeile.

`:latest` kann danach einen anderen Digest haben als die Version, das Image ist trotzdem dasselbe. Durchgespielt an einer eigenen Registry, mit einem fremden Image als `:latest`.

## Lokal bauen und ausprobieren

`make image` baut mit Podman dasselbe Image als `localhost/respawn:dev`, ohne Push.

Ausprobieren mit den Beispielen aus `deploy/`, ohne das Dev-System zu stören:

1. Image bauen: `make image`
2. Im Projektordner die Beispiele in ein Wegwerf-Verzeichnis kopieren und dorthin wechseln:

   ```sh
   mkdir -p ~/.cache/respawn-image-test
   cp deploy/compose.example.yaml ~/.cache/respawn-image-test/compose.yaml
   cp deploy/.env.example ~/.cache/respawn-image-test/.env
   cd ~/.cache/respawn-image-test
   ```

3. In `.env` setzen: `RESPAWN_IMAGE=localhost/respawn`, `RESPAWN_VERSION=dev` (statt der festen Version), ein freier
   `APP_PORT` (z. B. `18080`) und ein `POSTGRES_PASSWORD`.
4. Mit eigenem Projektnamen starten und unter `http://localhost:18080` prüfen:

   ```sh
   podman compose -p respawn-image-test up -d
   ```

5. Danach Container, Volumes, Verzeichnis und Image entfernen:

   ```sh
   podman compose -p respawn-image-test down -v
   cd - && rm -r ~/.cache/respawn-image-test
   podman rmi localhost/respawn:dev
   ```

Dieser Ablauf ist getestet (mit anderem Projektnamen und Port 18099).

## Voraussetzungen in Gitea

Der Workflow braucht im Repository:

- einen **Runner** mit dem Label `ubuntu-latest`, dessen Jobs Docker nutzen können (Docker-CLI im
  Job-Image und Docker- oder Podman-Socket; das Skript braucht nur `build`, `login`, `push`, `logout`). Für die Prüfungen vor dem Push braucht
  der Job außerdem Git und die ganze Historie (`fetch-depth: 0`),
- die **Variable `HOMELAB_REPOSITORY`** (Einstellungen → Actions → Variablen): nur der Host der Gitea-Registry, ohne `https://` und ohne
  Pfad, z. B. `git.example.org`,
- das **Secret `REGISTRY_TOKEN`**: ein Zugriffstoken des Repo-Besitzers mit dem Recht `write:package`.
  Das eingebaute Actions-Token reicht nicht, es darf je nach Gitea-Version keine Pakete schreiben,
- die **Secrets `DOCKERHUB_USERNAME` und `DOCKERHUB_TOKEN`**: Name des Kontos und ein Zugriffstoken von Docker Hub mit dem Recht
  „Read & Write“. Ohne sie läuft der Build von `develop` weiter, ein Release bricht vor dem Build ab.

Alle Tokens bekommen ein Ablaufdatum. Notiere es: Ist eines abgelaufen, fällt das erst beim nächsten Release auf.

In der Gitea-Registry ist das Image so sichtbar wie das Konto des Besitzers – derzeit privat. Wer `:develop` holt, muss dort
angemeldet sein. Die Releases auf Docker Hub sind öffentlich.

Getestet: Der Workflow hat `:develop` gebaut und in die Gitea-Registry gepusht; Holen des Images mit Podman und Start der
Beispiel-Dateien damit laufen. Die automatischen Tests
(`scripts/publish_test.go`) nutzen ein nachgebautes Container-Programm und pushen nie zu Docker Hub.

## Docker Hub absichern

Wer dort schreiben darf, erreicht jede Installation, die danach aktualisiert. Einmalig einzurichten:

1. **Zweiter Faktor** in den Einstellungen des Kontos. Die Wiederherstellungscodes gehören nicht auf denselben Rechner.
2. **Versionen vor dem Überschreiben schützen:** im Repository unter **Settings → General** bei „Tag mutability settings“ **Specific tags are immutable** wählen und diesen Ausdruck eintragen:

   ```
   ^[0-9]+\.[0-9]+\.[0-9]+$
   ```

   `latest` muss beweglich bleiben, sonst scheitert das nächste Release.
3. **Ein eigenes Token für den Workflow,** „Read & Write“ und mit Ablaufdatum (höchstens ein Jahr). Zuerst das neue mit `podman login docker.io` ausprobieren und in Gitea als `DOCKERHUB_TOKEN` eintragen, dann das alte löschen.
   Ob es auch schreiben darf, zeigt erst das nächste Release.

**Was das nicht abdeckt:** Mit einem gestohlenen Token lassen sich weiter `:latest` austauschen und neue Versionsnummern anlegen. Wer das ganze Konto hat, kann den Schutz ausschalten.
Ein ausgetauschtes Image findet der [Vergleich](#ein-veröffentlichtes-image-prüfen), eine fremde Versionsnummer nur der Blick auf die [Liste der Tags](https://hub.docker.com/r/teejaymir/respawn/tags). Hat jemand die nächste Versionsnummer schon belegt, wird der Lauf beim Push rot, statt das fremde Image weiterzugeben.

## Fehlerbilder

| Fehler im Log | Ursache |
|---|---|
| Job bleibt „Wartend“ | kein freier Runner mit Label `ubuntu-latest` |
| `docker: command not found`, `Cannot connect to the Docker daemon` | Job-Image ohne Docker-CLI bzw. kein Docker-Socket im Job |
| `REGISTRY missing` | Variable `HOMELAB_REPOSITORY` fehlt oder ist als Secret statt als Variable angelegt |
| `HOMELAB_REPOSITORY must be only a host` | Die Variable enthält `https://` oder einen Pfad |
| `REGISTRY_TOKEN missing`, `DOCKERHUB_USERNAME missing`, `DOCKERHUB_TOKEN missing` | Secret fehlt – Name genau so, und als Secret, nicht als Variable |
| `private data: … in <Datei>` | Die Datei nennt die eigene Gitea oder eine private E-Mail-Adresse, siehe [Wenn etwas schiefgeht](quellcode-veroeffentlichen.md#wenn-etwas-schiefgeht) |
| `tag v… is not on main`, `tag v… contains no LICENSE` | Der Tag sitzt auf dem falschen Commit, siehe [Wenn etwas schiefgeht](quellcode-veroeffentlichen.md#wenn-etwas-schiefgeht) |
| `deploy/.env.example in tag v… installs …`, `… must set RESPAWN_VERSION once` | Die Vorlage nennt nicht die Version des Tags, siehe [Wenn etwas schiefgeht](quellcode-veroeffentlichen.md#wenn-etwas-schiefgeht) |
| Das Basis-Image wird nicht gefunden (`not found` beim Laden von `golang` oder `distroless`) | Der Anbieter hat den Stand hinter dem Digest gelöscht. `make pins` holt den neuen, für ein schon getaggtes Release hilft nur eine neue Patch-Version |
| `unauthorized` beim Push zu Gitea | Token ohne `write:package` oder nicht vom Besitzer |
| Anmeldung oder erster Push zu Docker Hub abgelehnt | Auf Docker Hub nachsehen, ob es die Version schon gibt. **Gibt es sie nicht,** ist das Token abgelaufen oder hat nur Leserecht: erneuern und den Lauf gleich wiederholen, denn der Quellcode auf GitHub nennt die Version schon. **Gibt es sie,** war das ein zweiter Lauf, oder jemand anders hat sie angelegt: mit [`check-published.sh`](#ein-veröffentlichtes-image-prüfen) prüfen |
| Push von `:X.Y.Z` gelungen, der von `:latest` nicht | [`:latest` reparieren](#latest-reparieren) |
| `context deadline exceeded` bei `login`/`push` | Der Docker-Daemon des Runner-Rechners erreicht die Registry nicht – ein Netzwerkproblem des Servers (z. B. Destination-NAT der Firewall), nicht des Projekts |

[Zurück zur Übersicht](../README.md)
