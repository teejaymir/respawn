# Installation

Diese Seite führt Schritt für Schritt durch die Installation von Respawn auf einem
Linux-Server – mit **Podman** oder mit **Docker**. Go-Kenntnisse brauchst du nicht, und gebaut wird
auf dem Server nichts: Das fertige Programm kommt als Container-Image von Docker Hub und läuft zusammen mit der Datenbank in zwei Containern. Auf dem Server brauchst du nur einen
Ordner mit zwei Dateien.

## Inhalt

- [Was wird installiert?](#was-wird-installiert)
- [Voraussetzungen](#voraussetzungen)
- [Welches Image?](#welches-image)
- [Installation mit Podman](#installation-mit-podman)
- [Installation mit Docker](#installation-mit-docker)
- [Ersteinrichtung: der erste Administrator](#ersteinrichtung-der-erste-administrator)
- [Registrierung an- oder abschalten](#registrierung-an--oder-abschalten)
- [Ports und Firewall](#ports-und-firewall)
- [Automatisch starten nach einem Neustart](#automatisch-starten-nach-einem-neustart)
- [Alltag: starten, stoppen, Status](#alltag-starten-stoppen-status)

## Was wird installiert?

Auf dem Server liegt ein Projektordner `respawn` mit zwei Dateien:

| Datei | Vorlage im Repository | Inhalt |
|---|---|---|
| `compose.yaml` | `deploy/compose.example.yaml` | welche Container laufen, Volumes, Ports |
| `.env` | `deploy/.env.example` | deine Einstellungen (Passwort, Version, Port …) |

Ein Klon des Repositorys oder Git ist auf dem Server nicht nötig. `compose.yaml` beschreibt alles,
was läuft:

| Teil | Was es ist | Daten |
|---|---|---|
| `app` | Respawn (Image `docker.io/teejaymir/respawn`, Webserver auf Port 8080 im Container) | Bilder im Volume `respawn_media-data` |
| `db` | PostgreSQL 18 | Datenbank im Volume `respawn_db-data` |

Ein *Volume* ist ein von Podman bzw. Docker verwalteter Speicherbereich. Die Daten darin bleiben
erhalten, auch wenn die Container gelöscht und neu erzeugt werden. Der Projektname `respawn` (Zeile
`name: respawn` in `compose.yaml`) steht vor allen Namen; wer ihn mit `-p <name>` ändert, bekommt
entsprechend andere Volume-Namen.

Die Datenbank ist **nicht** von außen erreichbar, nur die App. Templates, CSS, JavaScript und die
Datenbank-Migrationen stecken im Programm selbst – es gibt keine weiteren Dateien zu pflegen.

## Voraussetzungen

- **Linux-Server** mit x86-64 (amd64) – das Image wird nur für diese Architektur gebaut, z. B. Debian,
  Ubuntu oder Fedora.
- **Ressourcen:** mindestens 1 CPU-Kern und 1 GB RAM, besser 2 GB (große Fotos werden beim Hochladen
  verkleinert, das braucht kurz Speicher). Festplatte: rund 1 GB für Images und Datenbank, dazu Platz
  für die Bilder – jedes Bild wird in drei Größen gespeichert. Das [Log](fehlersuche.md#wie-groß-das-log-wird) belegt mit Podman meist höchstens 10 % der Platte, ein Befehl
  dort zeigt, ob das für dich gilt. Mit Docker schaltest du die Grenze selbst ein ([Schritt 3](#installation-mit-docker)).
- **Anmeldungen zugleich:** Ein Passwort zu prüfen kostet absichtlich viel Rechenzeit. Ein CPU-Kern schafft etwa 4 Anmeldungen je Sekunde, also rund 60 in 15 Sekunden. So lange wartet jemand höchstens, danach bittet Respawn, es noch einmal zu
  versuchen. Für einen Einlass mit mehreren hundert Leuten sind 4 Kerne besser: Mit eingeschaltetem Keycloak sperrt Respawn eine E-Mail-Adresse nach 15 solchen Antworten in 10 Minuten, und das erreicht jemand, der es ohne Pause versucht, sobald der Ansturm fast vier Minuten dauert (rund 900 Leute je Kern; Version `0.7.1` sperrt dabei nicht). Wer schon angemeldet ist, arbeitet normal weiter, nur Passwort und E-Mail-Adresse ändern wartet mit. Schickt jemand absichtlich sehr viele Anmeldungen ab, bekommt jeder Anschluss reihum gleich viel, eine ganze Halle hinter
  einer Adresse dann also nur so viel wie dieser eine ([was dann hilft](fehlersuche.md#gerade-melden-sich-sehr-viele-personen-gleichzeitig-an)).
- **Container-Laufzeit**, eine von beiden:
  - **Podman 5** mit **podman-compose** (damit funktioniert der Befehl `podman compose`; getestet mit
    Podman 5.4 und podman-compose 1.3 – ältere Versionen können gehen, sind aber nicht geprüft), oder
  - **Docker** mit **Compose v2** oder neuer (Befehl `docker compose`, nicht das alte `docker-compose`).
- **Internet beim ersten Start:** Die beiden Beispiel-Dateien kommen von GitHub, die Images von Docker Hub. Beides ist
  öffentlich, eine Anmeldung ist nicht nötig. Für den Betrieb vor
  Ort ohne Internet siehe [LAN-Betrieb](lan-betrieb.md).

> Alle Images sind voll angegeben (`docker.io/library/postgres:18-alpine`), deshalb musst du bei Podman
> keine Such-Registries einrichten.

## Welches Image?

Das Image `docker.io/teejaymir/respawn` entsteht automatisch mit jedem Release und liegt auf
[Docker Hub](https://hub.docker.com/r/teejaymir/respawn). Welche Fassung du nutzt, bestimmt der Tag:

| Tag | Inhalt | Geeignet für |
|---|---|---|
| `X.Y.Z`, z. B. `0.8.0` | eine bestimmte Version (Versions-Tag `vX.Y.Z`, ohne `v`) | **alle, besonders Lanpartys** |
| `latest` | neuestes Release – dasselbe Image wie die höchste Version `X.Y.Z` | Testserver, die immer das Neueste zeigen sollen |

Der Tag steht in `.env`. Die Vorlage nennt schon die Version, mit der sie erschienen ist (nur die Vorlagen bis `v0.7.1` nennen `latest`):

```sh
RESPAWN_VERSION=0.8.0
```

Mit einer festen Version wechselst du nur, wenn du eine neue einträgst. Mit `latest` holt jedes `podman compose pull` unbemerkt die neueste,
auch wenn sie vorher etwas von dir verlangt. **Sicherheitslücken werden nur in neuen Versionen behoben.** Sieh deshalb regelmäßig nach, ob es eine gibt:
[so erfährst du davon](backup-und-updates.md#von-neuen-versionen-erfahren). Was sich jeweils geändert hat, steht in [CHANGELOG.md](../../CHANGELOG.md).

> Die erste Version auf Docker Hub ist `0.7.0`. Ältere Versionen wurden nicht veröffentlicht. Einen Tag für den
> Entwicklungsstand (`develop`) gibt es nur in einer eigenen Registry, nicht auf Docker Hub.

Welche Version gerade läuft, zeigt das Label im Image:

```sh
podman inspect respawn_app_1 --format '{{index .Config.Labels "org.opencontainers.image.version"}}'
```

Bei `latest` und Versions-Images steht dort `X.Y.Z`, bei einem selbst gebauten Image Branch und Commit (z. B.
`main-1a2b3c4`).

## Installation mit Podman

Die Befehle in diesem Abschnitt laufen als normaler Benutzer (Podman „rootless“) – `sudo` brauchst
du nur für die Paketinstallation.

**1. Pakete installieren**

Debian / Ubuntu:

```sh
sudo apt install podman podman-compose
```

Fedora:

```sh
sudo dnf install podman podman-compose
```

Prüfen:

```sh
podman --version
podman compose version
```

`podman compose` gibt bei jedem Aufruf zuerst die Zeile
`>>>> Executing external compose provider "/usr/bin/podman-compose" …` aus. Das ist nur ein Hinweis,
kein Fehler.

**2. Ordner anlegen und Beispiel-Dateien holen**

```sh
mkdir respawn
cd respawn
```

Alle weiteren Befehle führst du in diesem Ordner aus.

Die beiden Vorlagen liegen auf GitHub im Ordner [`deploy/`](https://github.com/teejaymir/respawn/tree/main/deploy). So holst
du sie, gleich unter dem richtigen Namen:

```sh
curl -fL -o compose.yaml https://raw.githubusercontent.com/teejaymir/respawn/main/deploy/compose.example.yaml
curl -fL -o .env https://raw.githubusercontent.com/teejaymir/respawn/main/deploy/.env.example
```

`main` ist immer das neueste Release. Für eine bestimmte Version steht dort stattdessen ihr Tag, z. B. `v0.8.0`. Mit der Vorlage von
`v0.7.0` startet die App unter podman-compose 1.3 nicht, siehe
[Fehlersuche](fehlersuche.md#platzhalter-statt-einstellung).

**3. Konfiguration anpassen**

Erzeuge ein zufälliges Datenbank-Passwort:

```sh
openssl rand -hex 24
```

Öffne `.env` mit einem Editor (z. B. `nano .env`) und trage es bei `POSTGRES_PASSWORD` ein. Ohne eigenes Passwort startet Compose nicht:

```sh
POSTGRES_PASSWORD=<dein-zufaelliges-passwort>
```

> **Nur Buchstaben und Ziffern verwenden.** Das Passwort wird unverändert an die Datenbank übergeben
> und zugleich in die Verbindungsadresse der App eingesetzt. Zeichen wie `@ : / ? # %` brechen diese
> Adresse; URL-kodieren (`%2F`) hilft nicht, weil die Datenbank das Passwort dann wörtlich mit `%2F`
> bekäme und die Anmeldung scheitert. `openssl rand -hex 24` liefert ein passendes Passwort.

Bei `RESPAWN_VERSION` steht schon die Version (siehe [Welches Image?](#welches-image)). Sie und die übrigen
Werte kannst du zunächst lassen. Was jede Einstellung bewirkt, steht unter
[Konfiguration](konfiguration.md).

**4. Starten**

```sh
podman compose up -d
```

Beim ersten Mal lädt das die Images herunter. `-d` startet die Container im Hintergrund.

**5. Prüfen, ob alles läuft**

```sh
podman compose ps
curl http://localhost:8080/healthz
```

`podman compose ps` zeigt beide Container mit `Up`, die Datenbank zusätzlich mit `(healthy)`.
`/healthz` antwortet mit `ok`, sobald die App läuft und die Datenbank erreicht.

Im Log der App siehst du, dass die Datenbank eingerichtet wurde:

```sh
podman compose logs app
```

```
level=INFO msg="migration applied" version=0001_accounts
…
level=WARN msg="no users yet – initial setup at /setup" setup_code=K7QF-M2XH-6RTB-4WNC
level=INFO msg="server started" addr=:8080 env=production
```

Den Wert hinter `setup_code=` brauchst du gleich: Es ist der Einrichtungscode für den ersten Administrator.

Getestet mit Podman 5.4 und podman-compose 1.3: Holen des Images von Docker Hub und Start der Beispiel-Dateien.

Weiter mit der [Ersteinrichtung](#ersteinrichtung-der-erste-administrator).

## Installation mit Docker

Die Schritte entsprechen denen für Podman; nur der Befehl heißt `docker compose`, und Schritt 3 kommt dazu. Getestet mit
Docker 29 und Compose 5 sind die Schritte 3 bis 5, nicht das Installieren von Docker und nicht die übrigen Seiten des Wikis.

**1. Docker installieren** – am besten nach der offiziellen Anleitung für deine Distribution
(<https://docs.docker.com/engine/install/>). Dabei wird auch das Compose-Plugin installiert. Prüfen:

```sh
docker --version
docker compose version
```

Damit dein Benutzer Docker ohne `sudo` nutzen darf, ihn in die Gruppe `docker` aufnehmen und neu
anmelden – oder die folgenden Befehle mit `sudo` ausführen.

**2. Ordner anlegen und `.env` anpassen** – genau wie oben in den Podman-Schritten 2 und 3.

**3. Log begrenzen** – Docker lässt das Log sonst wachsen, bis die Festplatte voll ist. In `compose.yaml` stehen bei `app` und bei `db`
je zwei vorbereitete Zeilen. Entferne überall nur das `#`, dann sieht es beide Male so aus:

```yaml
    logging:
      driver: local
```

`docker compose config -q` gibt nichts aus, wenn die Einrückung stimmt. Fehlen die Zeilen (Beispiel-Datei bis Version `0.7.1`), füge sie unter beiden
`restart: always` ein.

**4. Starten**

```sh
docker compose up -d
```

**5. Prüfen**

```sh
docker compose ps
curl http://localhost:8080/healthz
docker compose logs app
docker inspect respawn-app-1 respawn-db-1 --format '{{.Name}} {{.HostConfig.LogConfig.Type}}'
```

Der letzte Befehl zeigt für beide Container `local`.

In allen weiteren Seiten des Wikis steht `podman compose`; mit Docker ersetzt du es durch
`docker compose`. Die Volumes heißen bei beiden gleich (`respawn_db-data`, `respawn_media-data`), die
Container bei Docker `respawn-app-1` statt `respawn_app_1`.

## Ersteinrichtung: der erste Administrator

Solange es noch kein Konto gibt, führt jede Anmeldung zur Seite **`/setup`**. Dort legt nur jemand den Administrator an, der das
Log der App lesen kann: Die Seite verlangt den Einrichtungscode, den Respawn beim Start ins Log schreibt.

1. Den Einrichtungscode aus dem Log holen:

   ```sh
   podman compose logs app | grep setup_code
   ```

   Jeder Start erzeugt einen neuen Code. Zeigt der Befehl mehrere Zeilen, gilt die letzte. Direkt nach dem Start dauert es ein paar
   Sekunden, bis er erscheint. Bis Version `0.7.1` gibt es noch keinen Code. Fehlt er sonst, siehe
   [Einrichtungscode fehlt oder stimmt nicht](fehlersuche.md#einrichtungscode-fehlt-oder-stimmt-nicht).
2. Im Browser `http://<dein-hostname>:8080/` öffnen und auf **Anmelden** klicken – oder direkt
   `http://<dein-hostname>:8080/setup` aufrufen.
3. Die Seite **Administrator anlegen** zeigt das Formular. Ausfüllen: **Einrichtungscode** (Groß- und Kleinschreibung,
   Leerzeichen und Bindestriche sind egal), **Nickname**, **Vorname**, **Nachname**, **Straße und Hausnummer**, **PLZ**, **Ort**,
   **Geburtsdatum**, optional **Clan**, dazu **E-Mail**, **E-Mail wiederholen**, **Passwort**
   (mindestens 8 Zeichen) und **Passwort wiederholen**.
4. **Einrichtung abschließen** klicken. Du bist angemeldet und landest im Admin-Bereich. Dein Konto hat
   die Rolle **Administrator** und damit alle Rechte.

Danach ist `/setup` gesperrt und leitet zur Anmeldung weiter. Angemeldet wird immer mit
E-Mail-Adresse und Passwort.

> **Vor der Einrichtung das Log nicht weitergeben:** Wer den Code kennt und die Seite erreicht, kann den Administrator anlegen.
> Das Log deshalb nicht öffentlich posten, auch nicht in einem Issue. Landet es in einer zentralen Sammlung, sehen den Code alle, die dort
> lesen dürfen. Sobald es ein Konto gibt, ist der Code wertlos. Ist er vorher bekannt geworden: `podman compose restart app` erzeugt einen neuen.

Läuft die App in mehreren Instanzen, hat jede ihren eigenen Code. Für die Ersteinrichtung nur eine starten.

**Danach als Erstes:** Unter **Admin → Darstellung** die **Öffentliche Adresse** eintragen – so, wie
Teilnehmer Respawn im Browser öffnen (z. B. `https://lan.example.org`). Ohne sie fehlen die Links in Mails
und Discord-Nachrichten, und Bestätigungsmails gehen nicht hinaus (siehe
[Darstellung](../orga/darstellung.md#öffentliche-adresse)). Soll Respawn Mails verschicken, danach den
[Mailserver](e-mail.md) einrichten.

Weitere Konten entstehen über die Registrierung oder werden im Admin-Bereich angelegt
(siehe [Nutzer und Rollen](../orga/nutzer-und-rollen.md)).

## Registrierung an- oder abschalten

Standardmäßig kann sich jeder unter `/register` ein Konto anlegen; neue Konten bekommen die
Standardrolle (z. B. Teilnehmer). Soll das nicht gehen, in `.env` setzen:

```sh
APP_REGISTRATION=false
```

Danach die App neu erzeugen, damit sie den Wert übernimmt:

```sh
podman compose up -d --force-recreate
```

Die Seite `/register` gibt dann „Diese Seite gibt es nicht“ (404) zurück, und der Menüpunkt
**Registrieren** verschwindet.

Ob E-Mail-Adressen bestätigt werden müssen, bevor man sich mit ihnen anmelden kann, stellt ein
Administrator unter Admin → E-Mail ein. Für eine Installation, die aus dem Internet erreichbar ist, ist das empfohlen (siehe
[E-Mail](../orga/e-mail.md#bestätigte-e-mail-adressen)).

## Ports und Firewall

Die App lauscht im Container auf Port 8080. Nach außen gibt `compose.yaml` den Port aus
`APP_PORT` frei (Standard `8080`) – auf **allen** Netzwerkschnittstellen des Servers.

- **Anderer Port:** in `.env` z. B. `APP_PORT=8090`, danach `podman compose up -d --force-recreate`.
- **Nur lokal erreichbar** (wenn ein Reverse Proxy auf demselben Server davorsteht, siehe
  [HTTPS](https.md)): `APP_PORT=127.0.0.1:8080`. Daraus wird die Port-Angabe `127.0.0.1:8080:8080`.
- **Ports unter 1024 mit rootless Podman:** Normale Benutzer dürfen solche Ports nicht öffnen. Statt
  `APP_PORT=80` lieber einen Reverse Proxy nutzen oder die Grenze herabsetzen:

  ```sh
  echo 'net.ipv4.ip_unprivileged_port_start=80' | sudo tee /etc/sysctl.d/90-respawn-ports.conf
  sudo sysctl --system
  ```

**Firewall öffnen** (Beispiel Port 8080):

firewalld (Fedora, RHEL):

```sh
sudo firewall-cmd --permanent --add-port=8080/tcp
sudo firewall-cmd --reload
```

ufw (Ubuntu, Debian):

```sh
sudo ufw allow 8080/tcp
```

> Docker trägt freigegebene Ports selbst in die iptables-Regeln ein und umgeht dabei ufw. Wer den Port
> nicht öffentlich haben will, gibt ihn deshalb bei Docker nur auf `127.0.0.1` frei (siehe oben).

## Automatisch starten nach einem Neustart

Die Container haben in `compose.yaml` die Einstellung `restart: always`: Ein abgestürzter Container
startet neu, und nach einem Neustart des Servers laufen App und Datenbank wieder – auch wenn sie vorher
mit `podman compose stop` angehalten waren. Wer Respawn dauerhaft aus haben will, entfernt
die Container mit `podman compose down`; die Daten bleiben in den Volumes.

**Docker:** Ist der Docker-Dienst aktiv (`sudo systemctl enable --now docker`), starten die Container
nach einem Neustart von selbst.

**Podman:** Podman hat keinen ständig laufenden Dienst. Den Start nach dem Hochfahren übernimmt der
mitgelieferte Dienst `podman-restart.service`: Er startet alle Container mit `restart: always`.

1. Damit Dienste deines Benutzers auch ohne Anmeldung laufen:

   ```sh
   sudo loginctl enable-linger $USER
   ```

2. Den Dienst für deinen Benutzer einschalten:

   ```sh
   systemctl --user enable --now podman-restart.service
   ```

3. Prüfen: `systemctl --user is-enabled podman-restart.service` antwortet `enabled`.

Läuft Podman als root (`sudo podman compose …`), schaltest du stattdessen den Systemdienst ein:
`sudo systemctl enable --now podman-restart.service`.

Der Dienst startet App und Datenbank gleichzeitig, ohne auf die Reihenfolge aus `compose.yaml` zu achten.
Das ist unkritisch: Die App wartet bis zu 30 Sekunden auf die Datenbank und wird andernfalls von Podman
neu gestartet, bis die Datenbank bereit ist.

Getestet ist, dass die Container die Einstellung `always` bekommen und der Befehl des Dienstes
angehaltene Container wieder startet; einen echten Neustart des Servers nicht.

> Wer nach einer älteren Anleitung einen eigenen Dienst `respawn.service` angelegt hat, schaltet ihn mit
> `systemctl --user disable respawn.service` ab und löscht `~/.config/systemd/user/respawn.service`.
> Ohne `--now`, sonst hält er beim Abschalten die Container an.

## Alltag: starten, stoppen, Status

| Befehl | Wirkung |
|---|---|
| `podman compose up -d` | starten (oder fehlende Container anlegen) |
| `podman compose stop` | anhalten, alles bleibt erhalten |
| `podman compose start` | angehaltene Container wieder starten |
| `podman compose down` | Container entfernen – **Daten bleiben** in den Volumes |
| `podman compose ps` | Status anzeigen |
| `podman compose logs -f app` | Log der App live verfolgen (Strg+C beendet nur die Anzeige) |

> **Vorsicht:** `podman compose down -v` löscht zusätzlich die Volumes – also **alle Daten und Bilder**.
> Nur benutzen, wenn du das wirklich willst und ein [Backup](backup-und-updates.md) hast.

Nächste Schritte: [Konfiguration](konfiguration.md), [HTTPS](https.md),
[Backup und Updates](backup-und-updates.md).

---

[Zurück zur Übersicht](../README.md)
