# Fehlersuche

Wenn Respawn nicht startet oder sich seltsam verhält, helfen meist zwei Dinge: das **Log der
App** und der **Health-Check**. Diese Seite zeigt, wo du nachschaust, und beschreibt typische Fehler
mit ihrer Lösung.

## Inhalt

- [Erste Schritte](#erste-schritte)
- [Logs lesen](#logs-lesen)
- [Health-Check /healthz](#health-check-healthz)
- [Typische Fehler](#typische-fehler)
  - [POSTGRES_PASSWORD in .env setzen](#postgres_password-in-env-setzen)
  - [Image lässt sich nicht holen](#image-lässt-sich-nicht-holen)
  - [Datenbank nicht erreichbar](#datenbank-nicht-erreichbar)
  - [Datenbank stammt von einem anderen Migrationsstand](#datenbank-stammt-von-einem-anderen-migrationsstand)
  - [Container-Name schon in Benutzung](#container-name-schon-in-benutzung)
  - [Anmeldung klappt nicht (Cookie-Probleme)](#anmeldung-klappt-nicht-cookie-probleme)
  - [Formular abgelehnt: cross-origin request detected](#formular-abgelehnt-cross-origin-request-detected)
  - [Log-Zeile csp violation](#log-zeile-csp-violation)
  - [Upload zu groß](#upload-zu-groß)
  - [Neue Bilder lassen sich nicht speichern](#neue-bilder-lassen-sich-nicht-speichern)
  - [Seite nicht erreichbar](#seite-nicht-erreichbar)
  - [App lässt sich nicht installieren](#app-lässt-sich-nicht-installieren)
  - [Falsche Uhrzeiten](#falsche-uhrzeiten)

## Erste Schritte

Im Projektordner:

```sh
podman compose ps
podman compose logs --tail 30 app
curl http://localhost:8080/healthz
```

1. Laufen beide Container (`Up`)? Steht beim App-Container `Restarting` oder ein kurzer `Up`-Zeitraum
   (wenige Sekunden), startet die App immer wieder neu – der Grund steht im Log.
2. Die letzte Zeile mit `level=ERROR msg="server stopped"` nennt den Fehler. Unten nachschlagen.

## Logs lesen

```sh
podman compose logs app          # gesamtes Log der App
podman compose logs --tail 50 app  # nur die letzten 50 Zeilen
podman compose logs -f app       # live mitlesen, Strg+C beendet die Anzeige
podman compose logs db           # Log der Datenbank
```

Jede Zeile hat die Form `time=… level=… msg="…" schlüssel=wert …`:

| Meldung | Bedeutung |
|---|---|
| `migration applied version=0001_…` | Datenbankänderung beim Start eingespielt |
| `no users yet – initial setup at /setup` | Es gibt noch kein Konto, siehe [Ersteinrichtung](installation.md#ersteinrichtung-der-erste-administrator) |
| `server started addr=:8080 env=production` | App läuft |
| `request method=GET path=/ status=200 duration=…` | eine Anfrage (Health-Check und statische Dateien werden nicht protokolliert) |
| `initial setup completed email=…` | erster Administrator angelegt |
| `shutting down …` | App wurde gestoppt (z. B. `podman compose stop`) und beendet laufende Anfragen, höchstens 10 Sekunden lang |
| `level=ERROR msg="server stopped" err=…` | App konnte nicht starten oder ist abgestürzt – der Grund steht bei `err` |

Die Zeitstempel stehen in UTC (Endung `Z`).

## Health-Check /healthz

```sh
curl -i http://localhost:8080/healthz
```

| Antwort | Bedeutung |
|---|---|
| `200` und `ok` | App läuft und erreicht die Datenbank |
| `503` und `db unavailable` | App läuft, aber die Datenbank antwortet nicht – `podman compose logs db` prüfen |
| `Connection refused` / `Recv failure` / keine Antwort | App läuft nicht oder startet gerade – Log prüfen |

`/healthz` eignet sich auch für Monitoring-Werkzeuge (z. B. Uptime Kuma). Der App-Container selbst hat
keinen eingebauten Health-Check, weil sein Image bewusst keine Shell und kein `curl` enthält.

## Typische Fehler

### POSTGRES_PASSWORD in .env setzen

podman-compose bricht mit einem Python-Fehler ab, dessen letzte Zeilen lauten:

```
RuntimeError: POSTGRES_PASSWORD in .env setzen
Error: executing /usr/bin/podman-compose up -d: exit status 1
```

Docker meldet sinngemäß `required variable POSTGRES_PASSWORD is missing a value: POSTGRES_PASSWORD in .env setzen`.
Compose startet gar nicht, weil das Datenbank-Passwort fehlt.

**Lösung:** `.env` aus der Vorlage `deploy/.env.example` anlegen und `POSTGRES_PASSWORD` setzen, siehe
[Installation](installation.md#installation-mit-podman) und [Konfiguration](konfiguration.md). Der
Befehl muss im Projektordner laufen, sonst findet Compose die Datei `.env` nicht.

### Image lässt sich nicht holen

`podman compose up -d` oder `podman compose pull` bricht beim App-Image
`docker.io/teejaymir/respawn` ab. Die Meldung zeigt die Ursache:

| Meldung enthält | Ursache | Lösung |
|---|---|---|
| `requested access to the resource is denied` | Dieses Image gibt es auf Docker Hub nicht, meist ein Tippfehler im Namen | `RESPAWN_IMAGE` in `.env` auskommentieren oder berichtigen und die Zeile `image:` in `compose.yaml` mit der Vorlage vergleichen |
| `toomanyrequests` | Docker Hub begrenzt, wie oft ein Anschluss ohne Anmeldung herunterladen darf | später noch einmal versuchen oder mit `podman login docker.io` an einem eigenen, kostenlosen Konto anmelden |
| `manifest unknown` / `not found` | Diesen Tag gibt es nicht | `RESPAWN_VERSION` in `.env` prüfen: Versionen ohne `v` (`0.7.0`, nicht `v0.7.0`); Versionen vor `0.7.0` und `develop` gibt es auf Docker Hub nicht, siehe [Welches Image?](installation.md#welches-image) |
| `no such host` / `connection refused` / Zeitüberschreitung | kein Internet bzw. Docker Hub nicht erreichbar | Netzwerk prüfen; vor Ort ohne Internet die Images vorher holen, siehe [LAN-Betrieb](lan-betrieb.md) |

### Datenbank nicht erreichbar

```
level=ERROR msg="server stopped" err="database not reachable: failed to connect to `user=respawn database=respawn`: … failed SASL auth: FATAL: password authentication failed for user \"respawn\" (SQLSTATE 28P01)"
```

Die App versucht 30 Sekunden lang, die Datenbank zu erreichen, und gibt dann auf (danach startet der
Container neu und versucht es erneut). Die Ursache steht hinter `database not reachable:`:

| Ursache im Log | Lösung |
|---|---|
| `password authentication failed` | Das Passwort in `.env` passt nicht zur Datenbank. Häufig: Sonderzeichen oder URL-Kodierung (`%2F`) im Passwort, oder das Passwort wurde nach dem ersten Start in `.env` geändert. Siehe [Konfiguration → Datenbank-Passwort nachträglich ändern](konfiguration.md#datenbank-passwort-nachträglich-ändern). Bei einer frischen Installation ohne Daten geht es schneller: `podman compose down -v`, Passwort aus Buchstaben und Ziffern setzen, neu starten. |
| `no such host` / `connection refused` | Der Datenbank-Container läuft nicht. `podman compose ps` und `podman compose logs db` prüfen, dann `podman compose up -d`. |
| `database "…" does not exist` | `POSTGRES_DB` wurde nach dem ersten Start geändert. Alten Wert wieder eintragen. |

### Datenbank stammt von einem anderen Migrationsstand

```
level=ERROR msg="server stopped" err="database is from another migration state (0014_… unknown) – in production start a matching version or restore a backup (docs/betrieb/fehlersuche.md), in the dev system make dev-reset"
```

Die Datenbank wurde von einer Version eingerichtet, die Migrationen kennt, die das laufende Programm
nicht hat. Die App bricht ab, bevor sie etwas ändert – so bleibt die Datenbank unbeschädigt.

Typische Ursachen:

- **Zurück auf eine ältere Version** (z. B. ältere `RESPAWN_VERSION` in `.env` eingetragen). Lösung: wieder die
  neuere Version starten, oder das Backup von vor dem Update zurückspielen, siehe
  [Zurück auf eine ältere Version?](backup-und-updates.md#zurück-auf-eine-ältere-version).
- **Sehr alte Installation:** Die Migrationen wurden im November 2026 einmalig neu aufgesetzt.
  Datenbanken von vorher passen nicht mehr und müssen neu aufgesetzt werden.

Der Hinweis `make dev-reset` in der Meldung gilt nur für Entwickler-Systeme – im Betrieb **nicht**
blind `podman compose down -v` ausführen, das löscht alle Daten.

### Container-Name schon in Benutzung

```
Error: creating container storage: the container name "respawn_app_1" is already in use by …
```

Kommt bei Podman nach einem neuen Image (`podman compose pull`) oder nach einer Änderung in `.env`: podman-compose
erzeugt laufende Container nicht von selbst neu. Die alte Version läuft weiter.

**Lösung:**

```sh
podman compose up -d --force-recreate
```

Die Daten bleiben erhalten.

### Anmeldung klappt nicht (Cookie-Probleme)

Anzeichen: Nach **Anmelden** landet man wieder auf der Login-Seite oder ist beim nächsten Klick
abgemeldet – ohne Fehlermeldung.

| Situation | Ursache | Lösung |
|---|---|---|
| Zugriff über `http://…`, `APP_COOKIE_SECURE=true` | Der Browser speichert das Cookie nur über HTTPS | Über HTTPS zugreifen oder `APP_COOKIE_SECURE=false` setzen |
| Zugriff über `https://…` hinter einem Proxy, alles andere stimmt | meist kein Fehler der App – Browser-Cookies für die Seite löschen und neu anmelden | – |
| Seite ist über mehrere Adressen erreichbar (IP und Name) | Cookies gelten je Adresse; nach dem Wechsel ist man dort nicht angemeldet | Allen eine Adresse nennen |
| `Zu viele Fehlversuche. Bitte versuche es in einigen Minuten erneut.` | Nach mehreren falschen Passwörtern ist die Anmeldung für diese Kombination aus E-Mail-Adresse und Besucher-Adresse kurz gesperrt – nach sehr vielen Fehlversuchen (50 in 10 Minuten, auch für verschiedene Konten) für die ganze Besucher-Adresse | einige Minuten warten oder die Sperre unter **Admin → Sicherheit** aufheben ([Sicherheit](../orga/sicherheit.md#eine-sperre-aufheben)) |

Nach einer Änderung an `APP_COOKIE_SECURE`: `podman compose up -d --force-recreate`, siehe
[Konfiguration](konfiguration.md#änderungen-übernehmen).

### Formular abgelehnt: cross-origin request detected

Beim Absenden eines Formulars erscheint eine leere Seite mit

```
cross-origin request detected, and/or browser is out of date: Sec-Fetch-Site is missing, and Origin does not match Host
```

oder `cross-origin request detected from Sec-Fetch-Site header` (Status 403).

Das ist der CSRF-Schutz der App. Ursachen:

- Ein **Reverse Proxy ändert den Host-Header** (bei nginx fehlt `proxy_set_header Host $http_host;`).
  Siehe [HTTPS](https.md#was-die-app-vom-proxy-braucht).
- Das Formular wurde wirklich von einer **fremden Seite** abgeschickt – dann arbeitet der Schutz richtig.
- Ein sehr alter Browser. Aktualisieren.

### Log-Zeile csp violation

`level=WARN msg="csp violation" document=… directive=… blocked=… source=… line=…` bedeutet: Eine Seite
wollte ein Skript, einen Stil oder ein Bild laden, das die Content Security Policy verbietet; der
Browser hat es blockiert und die App benachrichtigt. Typisch nach einer Änderung an einem Template mit
Inline-JavaScript (`<script>`, `onclick=`, `hx-on`). Lösung: den Code nach `web/static/js/app.js`
verlegen. Wurde das Bootstrap-Skript in `web/templates/layouts/base.html` geändert, den Hash in
`internal/server/security.go` neu berechnen (`inlineScriptHash`). Einzelne Meldungen von
Browser-Erweiterungen sind harmlos.

Dieselben Verstöße stehen zusammengefasst unter **Admin → Sicherheit** ([Vorfälle](../orga/sicherheit.md#vorfälle)). Die
Adressen erscheinen dort und im Log ohne den Teil nach dem `?`, weil er in Links aus Mails ein Geheimnis enthält.

### Upload zu groß

| Meldung | Ursache | Lösung |
|---|---|---|
| `Das Bild ist zu groß (höchstens 50 MB).` | eine einzelne Datei über 50 MB | Bild verkleinern |
| `Zu viele oder zu große Dateien auf einmal (insgesamt max. 500 MB).` | mehr als 10 große Bilder auf einmal | in mehreren Durchgängen hochladen |
| `413 Request Entity Too Large` als Seite von **nginx** | Proxy-Grenze kleiner als die der App | `client_max_body_size 512m;` setzen, siehe [HTTPS → nginx](https.md#nginx) |
| `504 Gateway Time-out` beim Hochladen vieler Bilder | Proxy wartet nicht lange genug | `proxy_read_timeout 300s;` setzen |

### Neue Bilder lassen sich nicht speichern

Upload schlägt mit `Upload fehlgeschlagen.` fehl, im Log steht `saving medium` mit
`permission denied`. Das Bilder-Volume gehört nicht dem Benutzer, unter dem die App läuft (UID 65532) –
meist nach einem Restore mit einem Archiv ohne Rechte.

**Lösung:** Rechte im Volume korrigieren:

```sh
podman run --rm -v respawn_media-data:/data docker.io/library/postgres:18-alpine chown -R 65532:65532 /data
```

Künftig Bilder wie unter [Backup](backup-und-updates.md#backup-anlegen) beschrieben sichern.

### Seite nicht erreichbar

1. Auf dem Server selbst: `curl http://localhost:8080/healthz`. Klappt das, läuft die App – das Problem
   liegt im Netzwerk.
2. Port prüfen: `podman compose ps` zeigt z. B. `0.0.0.0:8080->8080/tcp`. Steht dort
   `127.0.0.1:8080`, ist die App absichtlich nur lokal erreichbar (`APP_PORT` in `.env`).
3. Firewall: Port freigeben, siehe [Ports und Firewall](installation.md#ports-und-firewall).
4. Nach einem Neustart des Servers läuft nichts? Bei Podman den
   [Autostart](installation.md#automatisch-starten-nach-einem-neustart) einrichten bzw. prüfen:
   `systemctl --user is-enabled podman-restart.service` muss `enabled` antworten, und
   `podman inspect respawn_app_1 --format '{{.HostConfig.RestartPolicy.Name}}'` muss `always` zeigen.
   Steht dort noch `unless-stopped`, stammen die Container aus einer älteren Version – einmal
   `podman compose up -d --force-recreate` ausführen.

### App lässt sich nicht installieren

Es gibt keinen Installieren-Knopf, und der Browser bietet „App installieren“ nicht an.

1. **Beginnt die Adresse mit `https://`?** Auf reinem HTTP registrieren Browser keinen Service Worker, also
   gibt es nichts zu installieren (Ausnahme `localhost`). Siehe
   [HTTPS → Respawn als App ermöglichen](https.md#respawn-als-app-ermöglichen).
2. **Zeigt der Browser eine Zertifikatswarnung?** Dann installiert er auch nichts. Ein internes Zertifikat (Caddy
   `tls internal`) reicht für Handys nicht.
3. **Chrome am Rechner, `F12` → *Application*:** unter *Manifest* steht, was fehlt (Icon, Startseite); unter
   *Service Workers* muss `/sw.js` „activated“ sein. Schlägt `GET /sw.js` mit einer anderen Antwort als 200
   fehl, leitet ein Proxy die Adresse nicht an die App weiter – `/sw.js`, `/manifest.webmanifest`, `/app-icon/…`
   und `/offline` müssen wie alles andere durchgereicht werden.
4. Ein **anderer Pfad als `/`** vor der App (z. B. `https://host/respawn/`) geht nicht: Die App liegt immer
   an der Wurzel der Adresse.

### Falsche Uhrzeiten

- **Alle Zeiten um eine oder zwei Stunden verschoben:** `APP_TIMEZONE` prüfen, siehe
  [Konfiguration](konfiguration.md).
- **Highscore-Turnier endet zu früh oder zu spät, Event zeigt falschen Status:** Die Uhr des Servers geht
  falsch, siehe [LAN-Betrieb → Uhrzeit und Zeitzone](lan-betrieb.md#uhrzeit-und-zeitzone).
- **Zeiten im Log weichen ab:** normal, das Log schreibt in UTC.

---

[Zurück zur Übersicht](../README.md)
