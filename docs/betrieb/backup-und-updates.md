# Backup und Updates

Alle Daten von Respawn liegen an zwei Stellen: in der **Datenbank** (Konten, Events, Turniere,
News …) und im **Bilder-Volume** (alle hochgeladenen Bilder). Ein vollständiges Backup sichert immer
**beide** – die Datenbank enthält nur Verweise auf die Bilddateien. Ein [Theme-Ordner](theme.md) liegt
neben `compose.yaml` und gehört in dein eigenes Backup. Diese Seite zeigt, wie du sicherst,
zurückspielst und auf eine neue Version aktualisierst.

Die Befehle sind mit Podman durchgespielt. Mit Docker ersetzt du `podman` durch `docker`; alle Befehle
laufen im Projektordner (dort, wo `compose.yaml` und `.env` liegen).

## Inhalt

- [Backup anlegen](#backup-anlegen)
- [Backup automatisch jede Nacht](#backup-automatisch-jede-nacht)
- [Backup zurückspielen (Restore)](#backup-zurückspielen-restore)
- [Von neuen Versionen erfahren](#von-neuen-versionen-erfahren)
- [Update auf eine neue Version](#update-auf-eine-neue-version)
- [Zurück auf eine ältere Version?](#zurück-auf-eine-ältere-version)
- [PostgreSQL aktualisieren](#postgresql-aktualisieren)

## Backup anlegen

Die App darf dabei weiterlaufen.

**1. Ordner für die Sicherung anlegen**

```sh
mkdir -p backup
```

**2. Datenbank sichern**

```sh
podman compose exec -T db pg_dump -U respawn -d respawn > backup/respawn-db.sql
```

- `pg_dump` läuft im Datenbank-Container; die Ausgabe landet als Datei `backup/respawn-db.sql` auf dem Server.
- `-T` ist wichtig: Ohne es reserviert Compose ein Terminal, und die Datei kann unbrauchbar werden.
- Hast du `POSTGRES_USER` oder `POSTGRES_DB` in `.env` geändert, `-U` und `-d` entsprechend anpassen.

**3. Bilder sichern**

```sh
podman run --rm -v respawn_media-data:/data:ro -v "$PWD/backup":/backup:z \
  docker.io/library/postgres:18-alpine tar -C /data -cf /backup/respawn-media.tar .
```

Das startet kurz einen Hilfs-Container (das Postgres-Image ist ohnehin vorhanden und enthält `tar`),
hängt das Bilder-Volume schreibgeschützt ein und packt es nach `backup/respawn-media.tar`. Das Archiv
enthält auch Besitzer und Rechte der Dateien – die App läuft als eigener Benutzer und braucht diese
beim Zurückspielen. `:z` sorgt auf Systemen mit SELinux dafür, dass der Container in den Ordner
schreiben darf; ohne SELinux schadet es nicht.

> Podman kennt auch `podman volume export respawn_media-data --output …`. Dieses Archiv enthält aber
> nicht die Rechte des obersten Ordners; nach dem Zurückspielen in ein neues Volume kann die App dann
> keine neuen Bilder speichern. Deshalb hier der Weg über `tar`, der mit Podman und Docker gleich
> funktioniert.

**4. Prüfen**

```sh
ls -lh backup/
tar -tvf backup/respawn-media.tar | head
```

Die SQL-Datei beginnt mit `-- PostgreSQL database dump`; im Archiv stehen Dateien wie
`./07/82/07829116-….original.png`.

**5. Wegkopieren.** Ein Backup auf demselben Server schützt nicht vor einem Plattendefekt. Den Ordner
`backup/` auf einen anderen Rechner kopieren, z. B.:

```sh
scp -r backup/ <benutzer>@<backup-rechner>:respawn-backup-$(date +%F)/
```

Bewahre auch die Datei **`.env`** sicher auf (getrennt vom Backup, sie enthält das Passwort). Beim
Restore legt die Datenbank Benutzer und Passwort aus `.env` neu an; mit der gesicherten `.env` ist die
neue Installation genauso eingestellt wie die alte. Ohne den bisherigen `APP_SECRET_KEY` daraus sind die Zugangsdaten aus dem Admin-Bereich nicht mehr lesbar, und die Codes aus den Apps der
[Zwei-Faktor-Anmeldung](../teilnehmer/konto.md#zwei-faktor-anmeldung) gelten nicht mehr. Ersatzcodes gehen weiter, wer keine hat, [braucht die Orga](../orga/nutzer-und-rollen.md#jemand-hat-handy-und-ersatzcodes-verloren).

## Backup automatisch jede Nacht

Ein kleines Skript, z. B. `/home/<dein-benutzer>/respawn/backup.sh`, das je Tag einen Ordner anlegt:

```sh
#!/bin/sh
# Nächtliches Backup von Respawn: Datenbank + Bilder in backup/<datum>/
set -e
cd /home/<dein-benutzer>/respawn
target="backup/$(date +%F)"
mkdir -p "$target"
podman compose exec -T db pg_dump -U respawn -d respawn > "$target/respawn-db.sql"
podman run --rm -v respawn_media-data:/data:ro -v "$PWD/$target":/backup:z \
  docker.io/library/postgres:18-alpine tar -C /data -cf /backup/respawn-media.tar .
# Sicherungen älter als 14 Tage löschen
find backup -mindepth 1 -maxdepth 1 -type d -mtime +14 -exec rm -rf {} +
```

Ausführbar machen und mit `crontab -e` jede Nacht um 3 Uhr starten:

```sh
chmod +x backup.sh
```

```
0 3 * * * /home/<dein-benutzer>/respawn/backup.sh >> /home/<dein-benutzer>/respawn/backup/backup.log 2>&1
```

Das Wegkopieren auf einen anderen Rechner gehört ebenfalls dazu (z. B. per `rsync` im selben Skript).

## Backup zurückspielen (Restore)

Ein Restore ersetzt **alle** Daten durch den Stand des Backups. Die Datenbank wird dazu leer neu
angelegt und erst danach gefüllt – die App darf dabei noch nicht laufen, sonst richtet sie sofort eine
leere Datenbank ein und die Sicherung passt nicht mehr hinein.

**Auf einem neuen Server:** zuerst nach [Installation](installation.md) die Schritte 1–3 (Pakete, Ordner
mit `compose.yaml`, `.env`) erledigen – **ohne** `podman compose up`; am besten die gesicherte `.env`
verwenden. Den Ordner `backup/` in den Projektordner kopieren.
Dann ab Schritt 2 unten weitermachen.

**Auf dem bestehenden Server:**

**1. Alles entfernen – auch die Daten**

```sh
podman compose down -v
```

> Das löscht die aktuelle Datenbank und alle Bilder. Vorher sicherstellen, dass das Backup vollständig
> ist (beide Dateien vorhanden, nicht leer).

**2. Nur die Datenbank starten**

```sh
podman compose up -d db
```

**3. Warten, bis sie bereit ist** – den Befehl wiederholen, bis `accepting connections` erscheint:

```sh
podman compose exec -T db pg_isready -U respawn -d respawn
```

**4. Datenbank zurückspielen**

```sh
podman compose exec -T db psql -U respawn -d respawn -v ON_ERROR_STOP=1 -q < backup/respawn-db.sql
```

`ON_ERROR_STOP=1` bricht beim ersten Fehler ab, statt eine halb gefüllte Datenbank zu hinterlassen.
Am Ende erscheinen einige Zeilen `setval` – das ist normal.

**5. Bilder zurückspielen**

```sh
podman run --rm -v respawn_media-data:/data -v "$PWD/backup":/backup:z \
  docker.io/library/postgres:18-alpine tar -C /data -xpf /backup/respawn-media.tar
```

Das Volume `respawn_media-data` wird dabei neu angelegt, `-p` übernimmt Besitzer und Rechte aus dem Archiv.

**6. Alles starten**

```sh
podman compose up -d
```

**7. Prüfen**

```sh
curl http://localhost:8080/healthz
podman compose logs app | tail -n 5
```

`/healthz` antwortet `ok`, im Log steht `server started` – aber **keine** Zeile
`no users yet – initial setup at /setup`. Steht sie da, ist die Sicherung nicht in der Datenbank: unter `/setup` nichts anlegen,
sondern bei Schritt 1 neu beginnen. Sonst im Browser mit einem bekannten Konto anmelden, ein Bild in der
Mediathek öffnen und testweise ein neues hochladen.

> Weil das Bilder-Volume in Schritt 5 außerhalb von Compose entstanden ist, entfernt ein späteres
> `podman compose down -v` es nicht mit. Wer es wirklich löschen will: `podman volume rm respawn_media-data`.

## Von neuen Versionen erfahren

Respawn meldet neue Versionen nicht von selbst. Sicherheitslücken werden nur in der neuesten behoben, also sieh regelmäßig nach, spätestens ein paar Wochen vor einer Lanparty:

- alle Versionen: [Tags auf GitHub](https://github.com/teejaymir/respawn/tags),
- von selbst im Feed-Reader: `https://github.com/teejaymir/respawn/tags.atom`.

Welche Version bei dir läuft, steht unter Admin → Übersicht in der Karte „System“.

## Update auf eine neue Version

**1. Backup anlegen** – wie [oben](#backup-anlegen) beschrieben. Ein Update ändert die Datenbank, und
es gibt keinen Weg zurück außer dem Backup.

**2. Änderungen lesen**

In [CHANGELOG.md](../../CHANGELOG.md) nachlesen, was die neue Version ändert. Welche Version gerade
läuft, zeigt:

```sh
podman inspect respawn_app_1 --format '{{index .Config.Labels "org.opencontainers.image.version"}}'
```

Ändert ein Release die Beispiel-Dateien (z. B. neue Variablen), steht das im CHANGELOG. Dann deine
`compose.yaml` mit `compose.example.yaml` und deine `.env` mit `.env.example` aus dem Ordner
[`deploy/`](https://github.com/teejaymir/respawn/tree/main/deploy) auf GitHub vergleichen und die Änderungen übernehmen.
Neue Variablen immer in beide Dateien: Steht eine nur in `compose.yaml`, startet die App womöglich nicht
([Platzhalter statt Einstellung](fehlersuche.md#platzhalter-statt-einstellung)).

**3. Version wählen**

In `.env` bei `RESPAWN_VERSION` die neue Version eintragen, ohne `v`, z. B. `RESPAWN_VERSION=0.8.0`. **Ohne diesen Schritt ändert Schritt 4 nichts,** und es erscheint auch keine Meldung.
Nur wenn dort `latest` steht, bekommst du das neueste Release von selbst (siehe
[Welches Image?](installation.md#welches-image)).

**4. Image holen und Container neu erzeugen**

Podman:

```sh
podman compose pull
podman compose up -d --force-recreate
```

Docker:

```sh
docker compose pull
docker compose up -d
```

**Bei Podman zuerst die Ausgabe von `pull` ansehen.** Steht dort `Error`, den zweiten Befehl nicht ausführen: podman-compose entfernt dann trotzdem den laufenden Container, und die Seite ist weg. Auch `&&` zwischen
den Befehlen schützt davor nicht. Trage in `.env` bei `RESPAWN_VERSION` wieder den alten Wert ein und suche die [Ursache](fehlersuche.md#image-lässt-sich-nicht-holen).
Ist die Seite schon weg, bringt sie der alte Wert mit `podman compose up -d --force-recreate` zurück. Die Daten bleiben dabei erhalten.

Bei Podman ist `--force-recreate` nötig: Ohne es erzeugt podman-compose die laufenden Container nicht
neu, und die alte Version läuft weiter. Docker erzeugt Container mit geändertem Image von selbst neu.

Während des Neustarts ist die Seite einige Sekunden nicht erreichbar.

**5. Prüfen**

```sh
podman compose logs app | tail -n 20
curl http://localhost:8080/healthz
podman inspect respawn_app_1 --format '{{index .Config.Labels "org.opencontainers.image.version"}}'
```

Der letzte Befehl muss jetzt die neue Version zeigen. Zeigt er noch die alte, fehlt Schritt 3 oder `--force-recreate`. Bringt die neue Version Änderungen an der
Datenbank mit, spielt die App sie beim Start **automatisch** ein; im Log steht dann je Änderung eine
Zeile wie

```
level=INFO msg="migration applied" version=0014_…
```

Danach folgt `server started`. Ohne neue Migrationen fehlt die Zeile einfach.

Mit einem [Theme-Ordner](theme.md#nach-einem-update): unter Admin → Darstellung → Theme-Ordner prüfen, ob
das gewünschte Theme aktiv ist und ob Rückfälle auf die eingebauten Templates gezählt werden.

**6. Alte Images aufräumen** (optional): Das vorherige App-Image bleibt als namenloses Image
(`<none>`) bzw. unter seiner alten Version liegen.

```sh
podman image prune
```

entfernt alle namenlosen Images auf dem Rechner, die kein Container mehr nutzt. Ein Image mit fester
Version entfernst du gezielt mit `podman rmi docker.io/teejaymir/respawn:<version>`.

Durchgespielt sind mit Podman das Holen und Starten eines Images aus einer Registry und der Wechsel einer laufenden Installation von `0.7.1` auf
einen Zwischenstand vor `0.8.0`, samt einer neuen Migration. Der direkte Sprung auf `0.8.0` ist nicht durchgespielt.

**Wie Migrationen funktionieren:** Jede Änderung an der Datenbank ist eine nummerierte Datei im Programm
(`0001_accounts`, `0002_site_settings` …). Welche schon eingespielt sind, merkt sich die Datenbank in
der Tabelle `schema_migrations`. Neue Versionen fügen nur neue Dateien hinzu; bestehende werden nie
geändert. Jede Datei läuft in einer eigenen Transaktion – schlägt sie fehl, bleibt die Datenbank auf dem
vorherigen Stand, und die App startet nicht (Meldung im Log).

## Zurück auf eine ältere Version?

Nicht direkt. Eine ältere Version kennt die neueren Migrationen nicht und verweigert den Start:

```
level=ERROR msg="server stopped" err="database is from another migration state (0014_… unknown) – in production start a matching version or restore a backup (docs/betrieb/fehlersuche.md), in the dev system make dev-reset"
```

Ohne Backup geht es nur, wenn die neue Version schon vor der Datenbank an einer Einstellung gescheitert ist. Im Log steht dann bei `server stopped`
eine Variable wie [`APP_SECRET_KEY`](fehlersuche.md#entwicklungsschlüssel), und keine Zeile `migration applied` der neuen Version. Dann genügen
die ältere Version in `.env`, `podman compose pull app` und `podman compose up -d --force-recreate`.

Sonst gehst du im Betrieb so zurück:

1. In `.env` bei `RESPAWN_VERSION` die ältere Version eintragen (z. B. `0.7.0`).
2. Das **vor dem Update** angelegte Backup nach [Restore](#backup-zurückspielen-restore) zurückspielen –
   dabei vor Schritt 6 `podman compose pull app` ausführen, falls die ältere Version nicht mehr auf dem
   Server liegt.

Alles, was seit dem Update eingetragen wurde, geht dabei verloren.

## PostgreSQL aktualisieren

`compose.yaml` nutzt `docker.io/library/postgres:18-alpine` – also immer die neueste 18er-Version.
Kleine Updates (18.1 → 18.2) holst du so:

```sh
podman compose pull db
podman compose up -d --force-recreate
```

Ein Sprung auf eine neue Hauptversion (18 → 19) geht **nicht** durch einfaches Austauschen des Images –
PostgreSQL kann die Dateien einer älteren Hauptversion nicht lesen. Dafür: Backup anlegen, in
`compose.yaml` die Version ändern, dann den Restore von Schritt 1 an durchführen.

---

[Zurück zur Übersicht](../README.md)
