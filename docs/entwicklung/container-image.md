# Container-Image

Das Produktions-Image von Respawn baut Gitea Actions und legt es in der Container-Registry von
Gitea ab, ein Release zusätzlich auf Docker Hub. Server ziehen es von dort (siehe [Installation](../betrieb/installation.md)). Diese Seite
erklärt, was der Workflow tut, wie man das Image lokal baut und was in Gitea dafür eingerichtet sein muss.

## Inhalt

- [Was der Workflow tut](#was-der-workflow-tut)
- [Das Build-Skript](#das-build-skript)
- [Lokal bauen und ausprobieren](#lokal-bauen-und-ausprobieren)
- [Voraussetzungen in Gitea](#voraussetzungen-in-gitea)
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

Zu Docker Hub geht nur ein Tag, der auf einem Commit von `main` selbst sitzt und eine `LICENSE` enthält (`scripts/check-release-tag.sh`).
Ein versehentlicher Tag auf `develop` bricht vor dem Build ab, auch auf einem schon nach `main` gemergten Commit.

In einem Fork läuft der Job nicht (`if: gitea.repository == 'teeja/Respawn'`): Dort fehlen Variable und Secrets.

**Vor dem Build** sucht `scripts/check-private-data.sh` in allen Dateien nach dem Host der eigenen Gitea, nach dessen Domain und nach
E-Mail-Adressen aus den Commits. Bei einem Treffer wird weder gebaut noch gepusht. Das gilt auch für `develop`: So fällt ein neuer
Verweis gleich nach dem Merge auf und nicht erst beim Release. Mehr dazu:
[Quellcode veröffentlichen](quellcode-veroeffentlichen.md#was-privat-bleibt).

`:latest` ist damit immer dasselbe Image wie die neueste Version – gleicher Digest, gleiches Label. Ein
Push auf `main` baut bewusst nichts: Jeder Merge nach `main` wird gleich danach getaggt, und ein eigener
`main`-Build würde `:latest` bis dahin mit einem Stand ohne Versionsnummer belegen (oder, wenn er nach dem
Tag-Build fertig wird, wieder überschreiben). Das setzt voraus, dass Versions-Tags nur auf `main` und nur
aufsteigend entstehen (siehe [Branching und Releases](branching.md)). Wer einen älteren Tag von Hand neu
baut, setzt `:latest` damit auf diese Version zurück, auch auf Docker Hub. Dann den Lauf des neuesten Tags wiederholen.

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
DRY_RUN=true GIT_REF=refs/tags/v0.7.0 GIT_SHA=$(git rev-parse HEAD) \
  IMAGE_NAME=localhost/respawn DOCKERHUB_IMAGE=docker.io/teejaymir/respawn bash scripts/container-image.sh
```

Die Tests dazu stehen in `scripts/publish_test.go` und laufen mit `make test`.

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

3. In `.env` setzen: `RESPAWN_IMAGE=localhost/respawn`, `RESPAWN_VERSION=dev`, ein freier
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

In der Gitea-Registry ist das Image so sichtbar wie das Konto des Besitzers – derzeit privat. Wer `:develop` holt, muss dort
angemeldet sein. Die Releases auf Docker Hub sind öffentlich.

Getestet: Der Workflow hat `:develop` gebaut und in die Gitea-Registry gepusht; Holen des Images mit Podman und Start der
Beispiel-Dateien damit laufen. Die automatischen Tests
(`scripts/publish_test.go`) nutzen ein nachgebautes Container-Programm und pushen nie zu Docker Hub.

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
| `unauthorized` beim Push zu Gitea | Token ohne `write:package` oder nicht vom Besitzer |
| Anmeldung oder Push zu Docker Hub abgelehnt | Token abgelaufen oder nur mit Leserecht. In der Gitea-Registry liegt das Image dann schon; Token erneuern und den Lauf wiederholen |
| `context deadline exceeded` bei `login`/`push` | Der Docker-Daemon des Runner-Rechners erreicht die Registry nicht – ein Netzwerkproblem des Servers (z. B. Destination-NAT der Firewall), nicht des Projekts |

[Zurück zur Übersicht](../README.md)
