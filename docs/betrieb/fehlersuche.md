# Fehlersuche

Wenn Respawn nicht startet oder sich seltsam verhält, helfen meist zwei Dinge: das **Log der
App** und der **Health-Check**. Diese Seite zeigt, wo du nachschaust, und beschreibt typische Fehler
mit ihrer Lösung.

## Inhalt

- [Erste Schritte](#erste-schritte)
- [Logs lesen](#logs-lesen)
  - [Wie groß das Log wird](#wie-groß-das-log-wird)
- [Health-Check /healthz](#health-check-healthz)
- [Typische Fehler](#typische-fehler)
  - [POSTGRES_PASSWORD in .env setzen](#postgres_password-in-env-setzen)
  - [Platzhalter statt Einstellung](#platzhalter-statt-einstellung)
  - [Entwicklungsschlüssel](#entwicklungsschlüssel)
  - [Bekannte Zugangsdaten](#bekannte-zugangsdaten)
  - [Image lässt sich nicht holen](#image-lässt-sich-nicht-holen)
  - [Datenbank nicht erreichbar](#datenbank-nicht-erreichbar)
  - [Datenbank stammt von einem anderen Migrationsstand](#datenbank-stammt-von-einem-anderen-migrationsstand)
  - [Container-Name schon in Benutzung](#container-name-schon-in-benutzung)
  - [Einrichtungscode fehlt oder stimmt nicht](#einrichtungscode-fehlt-oder-stimmt-nicht)
  - [Anmeldung klappt nicht (Cookie-Probleme)](#anmeldung-klappt-nicht-cookie-probleme)
  - [Codes aus der App werden abgelehnt](#codes-aus-der-app-werden-abgelehnt)
  - [Der einzige Administrator kommt nicht hinein](#der-einzige-administrator-kommt-nicht-hinein)
  - [Alle sind aus Admin und Verwaltung ausgesperrt](#alle-sind-aus-admin-und-verwaltung-ausgesperrt)
  - [Gerade melden sich sehr viele Personen gleichzeitig an](#gerade-melden-sich-sehr-viele-personen-gleichzeitig-an)
  - [Formular abgelehnt: cross-origin request detected](#formular-abgelehnt-cross-origin-request-detected)
  - [Log-Zeile csp violation](#log-zeile-csp-violation)
  - [Upload zu groß](#upload-zu-groß)
  - [Neue Bilder lassen sich nicht speichern](#neue-bilder-lassen-sich-nicht-speichern)
  - [Die Festplatte ist voll](#die-festplatte-ist-voll)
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
| `no users yet – initial setup at /setup setup_code=…` | Es gibt noch kein Konto. Der Code dahinter gehört auf die Seite `/setup`, siehe [Ersteinrichtung](installation.md#ersteinrichtung-der-erste-administrator) |
| `initial setup refused reason="wrong setup code"` | Jemand hat `/setup` mit einem falschen Code abgeschickt. Warst du das nicht, hat jemand anderes die Seite gefunden; ohne den Code aus dem Log entsteht kein Konto |
| `server started addr=:8080 env=production` | App läuft |
| `level=WARN … published source code … see=docs/betrieb/fehlersuche.md` | Respawn benutzt Zugangsdaten, die jeder nachlesen kann, siehe [Bekannte Zugangsdaten](#bekannte-zugangsdaten) |
| `request method=GET path=/ status=200 duration=…` | eine Anfrage (Health-Check und statische Dateien werden nicht protokolliert). Eine gescheiterte Anmeldung (`path=/login`, Status 401, 403, 409 oder 503) dauert mit Absicht mindestens eine Sekunde (bis Version `0.7.1` kürzer). Steht bei `method=POST path=/login` Status 200, stimmte das Passwort, und Respawn fragt jetzt nach dem [Code](../teilnehmer/konto.md#zwei-faktor-anmeldung) |
| `initial setup completed email=…` | erster Administrator angelegt |
| `shutting down …` | App wurde gestoppt (z. B. `podman compose stop`) und beendet laufende Anfragen, höchstens 10 Sekunden lang |
| `level=ERROR msg="server stopped" err=…` | App konnte nicht starten oder ist abgestürzt – der Grund steht bei `err` |

Die Zeitstempel stehen in UTC (Endung `Z`).

### Wie groß das Log wird

Fast jede Anfrage schreibt eine Zeile mit rund 140 Zeichen. Rufen 200 Gäste an einem Tag je 500 Seiten und Bilder ab, sind das etwa 14 MB (geschätzt). Ob etwas die Größe begrenzt, hängt davon ab, wohin das Log geht:

```sh
podman inspect respawn_app_1 --format '{{.HostConfig.LogConfig.Type}}'   # mit Docker: docker inspect respawn-app-1 …
```

| Ausgabe | Wo | Grenze |
|---|---|---|
| `journald` | Podman auf den meisten Systemen: Das Log liegt im Journal des Servers | Das Journal begrenzt sich selbst, zusammen mit allen anderen Programmen auf 10 % der Platte und höchstens 4 GB. Du musst nichts tun |
| `k8s-file` | Podman ohne dauerhaftes Journal, also ohne systemd oder ohne den Ordner `/var/log/journal` | **keine**, [schalte sie ein](#podman-ohne-journal-grenze-einschalten) |
| `json-file` | Docker ohne Einstellung | **keine**, [schalte sie ein](#docker-grenze-einschalten) |
| `local` | Docker mit der Einstellung aus `compose.yaml` | je Container fünf Dateien zu höchstens 20 MB, die ältesten Zeilen fallen weg. Im Versuch blieben die neuesten 680.000 Zeilen |

- **Wer absichtlich sehr viele Anfragen schickt, verdrängt ältere Zeilen,** und das Journal lässt bei so einer Flut auch neue weg. Willst du einen Vorfall untersuchen, sichere das Log deshalb zuerst: `podman compose logs app > app.log`. Sperren und Vorfälle unter
  [Admin → Sicherheit](../orga/sicherheit.md) stehen in der Datenbank und bleiben.
- **Die Zeilen enthalten die IP-Adressen der Besucher.** Im Journal bleiben sie oft monatelang, auch nach `podman compose down`. Kürzer geht es, wenn du in `/etc/systemd/journald.conf` unter `[Journal]` zum Beispiel `MaxRetentionSec=30day` einträgst und
  `sudo systemctl restart systemd-journald` ausführst. Das löscht die älteren Zeilen aller Programme.
- **Sehr lange Werte kürzt Respawn** und setzt `…` dahinter. Bis Version `0.7.1` konnte eine einzige Anfrage eine Zeile von 1 MB schreiben.

#### Zeilen vor dem letzten Update

`podman compose logs` zeigt nur den jetzigen Container, und jedes Update erzeugt einen neuen. Bei `journald` stehen die älteren Zeilen noch im Journal, bei allen anderen sind sie weg:

```sh
journalctl --user CONTAINER_NAME=respawn_app_1 --since "30 days ago" -o cat
```

Läuft Podman als root, heißt es `sudo journalctl` ohne `--user`.

#### Docker: Grenze einschalten

1. In `compose.yaml` bei `app` **und** `db` das `#` vor den beiden Zeilen `logging:` und `driver: local` entfernen. Fehlen sie (Beispiel-Datei bis Version `0.7.1`), füge sie unter `restart: always` ein:

   ```yaml
       restart: always
       logging:
         driver: local
   ```

2. Brauchst du das bisherige Log noch, sichere es mit `docker compose logs app > app.log`. Der nächste Schritt löscht es.
3. `docker compose up -d` erzeugt beide Container neu, die Seite ist dabei einige Sekunden weg. Die Daten bleiben. Meldet der Befehl `no space left on device`, geh nach [Die Festplatte ist voll](#die-festplatte-ist-voll) vor.
4. Prüfen: `docker inspect respawn-app-1 respawn-db-1 --format '{{.Name}} {{.HostConfig.LogConfig.Type}}'` zeigt beide Male `local`.

Mit Podman lass diese Zeilen auskommentiert: Es kennt `local` nicht und erzeugt den Container dann gar nicht (`invalid log driver`).

#### Podman ohne Journal: Grenze einschalten

1. Mit `mkdir -p ~/.config/containers` den Ordner anlegen und in `~/.config/containers/containers.conf` eintragen (läuft Podman als root, in `/etc/containers/containers.conf`). Gibt es den Abschnitt `[containers]` dort schon, kommt nur die zweite Zeile dazu:

   ```toml
   [containers]
   log_size_max = 104857600
   ```

   Das sind 100 MB je Container. **Ist die Grenze erreicht, beginnt das Log von vorn, alle älteren Zeilen sind dann weg.**
2. Brauchst du das bisherige Log noch, sichere es mit `podman compose logs app > app.log`. Der nächste Schritt löscht es.
3. `podman compose up -d --force-recreate` erzeugt beide Container neu. `podman inspect` zeigt die Grenze nicht an, sie gilt trotzdem.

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
Compose startet gar nicht, weil das Datenbank-Passwort fehlt. In der Vorlage ist die Zeile absichtlich leer.

**Lösung:**

- **Neue Installation:** `.env` aus der Vorlage `deploy/.env.example` anlegen und bei `POSTGRES_PASSWORD` ein eigenes Passwort eintragen, siehe
  [Installation](installation.md#installation-mit-podman) und [Konfiguration](konfiguration.md).
- **Die Installation lief schon,** und du hast `.env` durch die neue Vorlage ersetzt: Trag die bisherigen Werte wieder ein, auch
  `APP_SECRET_KEY`. Ein neues Passwort in `.env` allein kennt die Datenbank nicht. Hast du das alte nicht mehr, trag ein neues ein und mach bei
  [Datenbank-Passwort nachträglich ändern](konfiguration.md#datenbank-passwort-nachträglich-ändern) mit Schritt 2 weiter. Der
  Datenbank-Container muss dafür laufen, sonst vorher `podman compose start db` (nach einem `down`: `podman compose up -d db`).
- Der Befehl muss im Projektordner laufen, sonst findet Compose die Datei `.env` nicht.

### Platzhalter statt Einstellung

```
level=ERROR msg="server stopped" err="APP_TRUSTED_PROXIES \"${APP_TRUSTED_PROXIES:-}\": netip.ParsePrefix(\"${APP_TRUSTED_PROXIES:-}\"): no '/'"
```

In `.env` fehlt eine Zeile der Vorlage, oder sie ist auskommentiert. podman-compose 1.3 (Debian 13) gibt dann den Platzhalter
`${…}` aus `compose.yaml` wörtlich an den Container weiter, statt den Standard einzusetzen. Die App oder die Datenbank kann damit
nichts anfangen und startet immer wieder neu. In der Vorlage der Version `0.7.0` war `APP_TRUSTED_PROXIES` auskommentiert.

**Lösung:** Deine `.env` mit der [Vorlage](https://github.com/teejaymir/respawn/blob/main/deploy/.env.example) vergleichen und die
fehlende Zeile ergänzen, ohne `#` davor. Ein leerer Wert (`APP_TRUSTED_PROXIES=`) bedeutet den Standard. Nur `RESPAWN_IMAGE` darf
fehlen, und `POSTGRES_PASSWORD` braucht einen Wert. Danach die Container neu erzeugen:

```sh
podman compose up -d --force-recreate
```

Welche Zeile fehlt, zeigt das Log der App:

| Im Log | Fehlende Zeile |
|---|---|
| eine Einstellung mit `${…}` als Wert | die genannte |
| `APP_SECRET_KEY: must be 64 hex characters` | `APP_SECRET_KEY`. Steht sie da, ist ihr Wert falsch, siehe [Konfiguration](konfiguration.md#einstellungen-in-env). |
| `database not reachable: … connection refused`, und `podman compose up -d` kehrt nicht zurück | `POSTGRES_USER`. Mit Strg+C abbrechen, dann die Zeile ergänzen. |
| `database "respawn" does not exist` bei einer neuen Installation | `POSTGRES_DB`. Die Datenbank ist schon unter falschem Namen angelegt, siehe unten. |

Fehlte `POSTGRES_DB` beim allerersten Start, legst du nach dem Neuerzeugen die richtige Datenbank noch an, hier mit den Namen aus
der Vorlage. Die App findet sie beim nächsten Versuch von selbst und schreibt den Code für die
[Ersteinrichtung](installation.md#ersteinrichtung-der-erste-administrator) ins Log:

```sh
podman compose exec db createdb -U respawn respawn
```

Lief die Installation schon einmal, ist das der falsche Weg: Die App bekäme eine leere Datenbank. Dann hat sich `POSTGRES_DB`
geändert, siehe [Datenbank nicht erreichbar](#datenbank-nicht-erreichbar).

### Entwicklungsschlüssel

```
level=ERROR msg="server stopped" err="APP_SECRET_KEY: this is the development key from the published source code – set a key of your own (openssl rand -hex 32), steps in docs/betrieb/fehlersuche.md"
```

In `.env` steht bei `APP_SECRET_KEY` der Schlüssel des Entwicklungssystems (`0123456789abcdef`, viermal hintereinander). Er steht im
öffentlichen Quellcode. Wer an deine Datenbank oder ein Backup kommt, liest damit alle gespeicherten Zugangsdaten. Deshalb startet
Respawn damit nicht, und deine Datenbank ist noch unverändert. Bis Version `0.7.1` startet es damit und meldet nichts. Steht der
Schlüssel dort in deiner `.env`, gelten dieselben Schritte.

**Gerade läuft eine Lanparty?** Dann geh zuerst zurück und wechsle den Schlüssel danach:

1. In `.env` `RESPAWN_VERSION=0.7.1` eintragen, nicht `latest`. Das ist die letzte Version, die mit diesem Schlüssel startet.
2. `podman compose pull app` und `podman compose up -d --force-recreate`.

Das geht ohne Backup nur, solange noch keine neuere Version mit einem anderen Schlüssel gestartet ist. Danach lies
[Zurück auf eine ältere Version?](backup-und-updates.md#zurück-auf-eine-ältere-version).

**Schlüssel wechseln:** Mit dem neuen Schlüssel kann Respawn keine gespeicherten Zugangsdaten mehr lesen. Du trägst sie neu ein, deshalb
nicht während einer Lanparty.

1. **Zugangsdaten bereitlegen** für alles, was du benutzt. Läuft Respawn noch (Version `0.7.1`), sichere auch das Log: `podman compose logs app > app.log`. Nach dem nächsten Schritt zeigt dieser Befehl es
   [nicht mehr](#wie-groß-das-log-wird). War die Datenbank oder ein Backup je in fremden Händen, oder weißt du es nicht,
   erzeuge sie dort neu, statt die alten abzulesen.

   | Verbindung | Was du brauchst |
   |---|---|
   | Keycloak | Client-Secret: in Keycloak *Clients* → dein Client → *Credentials* |
   | PayPal | Secret, siehe [Zugangsdaten bei PayPal](paypal.md#zugangsdaten-bei-paypal) |
   | E-Mail | Passwort des Mailservers |
   | Discord | Bot-Token und Client Secret. Discord zeigt das Token nicht noch einmal an, *Reset Token* erzeugt ein neues ([Im Developer Portal](discord.md#im-developer-portal)) |
   | Web-Push | nichts, die Schlüssel erzeugt Respawn |

2. **Eigenen Schlüssel setzen:** `openssl rand -hex 32` ausführen, das Ergebnis in `.env` bei `APP_SECRET_KEY` eintragen, dann
   `podman compose up -d --force-recreate`. Bewahre ihn so sicher auf wie deine Backups: Ohne ihn sind die Zugangsdaten darin nicht lesbar.
3. **Mit dem ersten Administrator anmelden** (dem Konto aus der Ersteinrichtung). Ihn prüft Respawn immer selbst, ohne Keycloak. Hat er eine [Zwei-Faktor-Anmeldung](../teilnehmer/konto.md#zwei-faktor-anmeldung) eingerichtet, gelten mit dem
   neuen Schlüssel nur noch seine Ersatzcodes. Hat er keinen mehr, [entferne den Code auf dem Server](#der-einzige-administrator-kommt-nicht-hinein). Nach dem Anmelden entfernt er den Code mit einem weiteren Ersatzcode und richtet ihn neu ein. Für alle anderen mit eigenem Code gilt [dasselbe](#codes-aus-der-app-werden-abgelehnt). Team-Mitglieder mit
   Keycloak-Konto lesen bis zum nächsten Schritt „E-Mail-Adresse oder Passwort ist falsch.“, außer Respawn hat eine
   [Kopie ihres Passworts](keycloak.md#verbindung-in-respawn-eintragen).

   **Stehen unter Admin → Nutzer Konten mit `@respawn.test`,** stammt auch die Datenbank aus dem Entwicklungssystem. Dann mach zuerst mit
   [Bekannte Zugangsdaten](#bekannte-zugangsdaten) weiter und danach hier mit dem, was noch fehlt.
4. **Neu eintragen, in dieser Reihenfolge:**
   1. **Admin → Keycloak:** Client-Secret eintragen, speichern, **Verbindung testen**. Hat sich jemand vorher ausgesperrt:
      [Eine Sperre aufheben](../orga/sicherheit.md#eine-sperre-aufheben). Wer in der Zwischenzeit sein Passwort geändert hat, setzt es noch
      einmal, denn ab jetzt gilt wieder das aus Keycloak.
   2. **Admin → PayPal:** Secret eintragen und Verbindung prüfen. Offene Zahlungen haben gewartet, Respawn schließt sie danach von selbst ab.
   3. **Admin → E-Mail:** Passwort eintragen und eine Testmail senden. Wartende Mails gehen dann hinaus, zu alte verwirft Respawn.
   4. **Admin → Discord:** Bot-Token (Schritt 1) und Client Secret (Schritt 4) eintragen.
   5. **Admin → Web-Push:** *Neue Schlüssel erzeugen*. Alle Geräte sind damit abgemeldet, und jedes Mitglied schaltet Push unter *Mein Konto*
      neu frei. Sag es den Leuten.
5. **Prüfen:** Unter **Admin → Übersicht** steht auf der Karte „System“ kein „nicht lesbar“ mehr. Nennt sie noch etwas, das du nicht benutzt,
   entferne dort die alten Zugangsdaten:
   - **Keycloak:** Anbindung ausschalten, Issuer-URL, Interne URL und Client-ID leeren, speichern.
   - **PayPal:** ausschalten, **Gespeichertes Secret entfernen** ankreuzen, speichern.
   - **E-Mail:** **Mailserver aktiv** abwählen, Benutzernamen leeren, **Gespeichertes Passwort entfernen** ankreuzen, speichern.
   - **Web-Push:** neue Schlüssel erzeugen.
   - **Discord:** Das geht dort nicht. Ist die Anbindung aus, darf die Meldung stehen bleiben.

Wer beim Wechsel gerade das Registrierungsformular offen hatte, wird einmal abgewiesen und schickt es noch einmal ab.

### Bekannte Zugangsdaten

Respawn warnt, wenn es Zugangsdaten benutzt, die im öffentlichen Quellcode stehen: beim Start im Log, unter **Admin → Sicherheit** und auf
der Karte „Sicherheit“ unter **Admin → Übersicht**. In der Oberfläche sehen das nur Administratoren.

| Im Log | Bedeutung | Wer es ausnutzen kann |
|---|---|---|
| `accounts of the sample data are active` | Testkonten mit `@respawn.test` sind aktiv, darunter vielleicht ein Administrator. Ihr Passwort ist `respawn123`, falls es niemand geändert hat | jeder, der deine Seite erreicht |
| `the keycloak client secret is the one from the published source code` | Das Client-Secret stammt aus dem Beispiel-Realm. Damit lassen sich in Keycloak Konten anlegen und Passwörter ändern | jeder, der dein Keycloak erreicht |
| `the database password is one from the published source code` | Das Passwort der Datenbank stammt aus der Vorlage (`bitte-aendern`) oder dem Entwicklungssystem (`respawn`) | nur, wer schon im Netz der Container ist |

Steht nur das Datenbank-Passwort da, geh gleich zu [Schritt 4](#4-datenbank-passwort).

**Stammt die Datenbank aus dem Entwicklungssystem und enthält noch nichts Eigenes?** Dann fang neu an, das ist am schnellsten:
`podman compose down -v` (**löscht die Datenbank und alle Bilder**), in `.env` ein eigenes `POSTGRES_PASSWORD` und einen eigenen
`APP_SECRET_KEY` eintragen, `podman compose up -d`. Weiter mit der [Ersteinrichtung](installation.md#ersteinrichtung-der-erste-administrator).
Dein Keycloak bleibt dabei, wie es ist. Hast du den Beispiel-Realm dort importiert, mach zusätzlich [Schritt 3](#3-client-secret-von-keycloak). War dein eigener
Realm in Respawn schon eingetragen, lösch darin die Konten mit `@respawn.test`.

#### 1. War schon jemand da?

Sieh das zuerst nach und erzeuge die Container vorher nicht neu, denn danach zeigt `podman compose logs` das bisherige Log nicht mehr. Aus demselben Grund reicht es
dort nur bis zum letzten Update zurück. Ältere Zeilen stehen vielleicht noch [im Journal](#zeilen-vor-dem-letzten-update).

- **Admin → Nutzer**, Suche `@respawn.test`: Die Spalte **Letzter Login** zeigt, ob sich jemand mit einem Testkonto angemeldet hat. Auch eure
  eigenen Versuche stehen dort.
- **Admin → Nutzer**, Filter **Administrator**: Kennst du jedes Konto?
- Im Log steht bei Änderungen an Verbindungen, Rollen, Zahlungen und der Pflicht zum zweiten Faktor hinter `by` die Nummer des Kontos. Es ist die Zahl in der Adresse, wenn du das
  Konto unter **Admin → Nutzer** öffnest. Wer ein Konto bearbeitet hat (Rollen, Passwort, Adresse, Sperre), steht nicht im Log, deshalb der Filter davor:

  ```sh
  podman compose logs app | grep ' by='
  journalctl --user CONTAINER_NAME=respawn_app_1 -o cat | grep ' by='   # auch vor dem letzten Update, wenn es ein Journal gibt
  ```

War es niemand Fremdes, weiter mit Schritt 2. War jemand Fremdes als Administrator angemeldet, hatte diese Person Zugriff auf alle Daten der
Teilnehmer und konnte alles ändern:

- Hast du ein [Backup](backup-und-updates.md#backup-zurückspielen-restore) von vor diesem Login, spiel es zurück und mach danach mit Schritt 2
  weiter, denn es enthält dieselben Zugangsdaten. Keycloak holt es nicht zurück: Benutzt du es, sieh auch dort nach
  ([Schritt 3](#3-client-secret-von-keycloak), Punkt 3) und setze die Passwörter der Team-Mitglieder neu.
- Sonst gib zuerst dem ersten Administrator ein neues Passwort (Schritt 2), das meldet ihn überall ab. Sperre dann alle fremden Konten
  (**Konto aktiv** abwählen, speichern) und erledige die Testkonten (Schritt 2, Punkt 2 bis 4). Prüf danach unter **Admin → Rollen & Rechte** die Rechte jeder Rolle, auch der Standardrolle, und bei jedem
  übrigen Konto mit Rechten die Rollen und die E-Mail-Adresse. Setze dort ein neues Passwort. Prüf die öffentliche Adresse sowie E-Mail, PayPal,
  Keycloak und Discord im Admin-Bereich und trag neue Zugangsdaten ein.
  Sieh unter **Admin → Zwei-Faktor-Anmeldung** nach, ob die Schalter noch so stehen wie vorher. Öffne dann unter **Admin → Nutzer** jedes Konto mit Zugang zu Admin oder Verwaltung: Steht in der Karte **Zwei-Faktor-Anmeldung** „eingerichtet am …“,
  frag die Person, ob sie das selbst war. Bei deinem eigenen Konto fehlt die Karte, sieh dort unter *Mein Konto* nach. War es jemand anderes: erst ein neues Passwort setzen, dann den Code
  [entfernen](../orga/nutzer-und-rollen.md#jemand-hat-handy-und-ersatzcodes-verloren). Im Log helfen `second factor requirement saved` und `one-time code removed`. Bis Version `0.7.1` gibt es beides nicht.
  Weiter mit Schritt 2, Punkt 5.
- Hat jemand das Passwort des ersten Administrators geändert, setzt ein anderer Administrator unter **Admin → Nutzer** ein neues. Gibt es
  keinen, setzt du es [auf dem Server](#jemand-fremdes-hat-den-code-eingerichtet).
- Fremder Zugriff auf die Daten der Teilnehmer ist eine Datenpanne. Muss sie der Datenschutzbehörde gemeldet werden, hast du dafür 72 Stunden.

#### 2. Testkonten

**Halte die Reihenfolge ein.** Trägst du dein eigenes Keycloak ein, solange Testkonten mit Team-Rolle aktiv sind, legt der Abgleich sie dort an, und
ihr bekanntes Passwort öffnet auch andere Apps.

1. **Passwort des ersten Administrators** (`admin@respawn.test`): Melde dich mit ihm an und ändere es unter **Mein Konto**. Lass die Adresse noch, wie
   sie ist: Mit ihr verschwindet die Warnung, auch wenn das bekannte Passwort noch gilt. Sperren oder löschen lässt sich dieses Konto nicht.
2. **Altes Keycloak trennen:** Steht unter **Admin → Keycloak** eine Adresse mit `localhost:8180`, schalte die Anbindung aus, leere Issuer-URL,
   Interne URL und Client-ID und speichere. Sonst lehnt Respawn vieles ab, was du an `orga06` bis `orga10` änderst.
3. **Benutzt jemand von euch ein Testkonto,** trag dort unter **Admin → Nutzer** ein neues Passwort und die eigene Adresse der Person ein. Für `orga06`
   bis `orga10` leg stattdessen ein neues Konto an, sie hängen noch am alten Keycloak.
4. **Alle übrigen sperren:** Konto öffnen, **Konto aktiv** abwählen, speichern. Beginne mit `orga01` bis `orga05`, sie haben Rechte. `orga06` bis
   `orga10` löschst du sofort, statt sie zu sperren, sonst meldet ein späterer Abgleich sie als Problem. War dein eigenes Keycloak schon eingetragen, sind
   die Testkonten auch dort: Lösch sie alle in Respawn, dann in Keycloak unter *Users* (Suche `@respawn.test`).
5. **Eigene Verbindungen eintragen:** die [öffentliche Adresse](../orga/darstellung.md#öffentliche-adresse) (steht noch auf `localhost`), den
   [Mailserver](../orga/e-mail.md#mailserver-einrichten) (steht noch auf `mailpit`) und, falls du es benutzt,
   [Keycloak](keycloak.md#verbindung-in-respawn-eintragen). Der Haken **Respawn steuert Gruppen und Konten in Keycloak** ist noch vom Entwicklungssystem
   gesetzt. Lies vorher, [was er bewirkt](keycloak.md#rollen-und-konten-in-keycloak).
6. **Adresse des ersten Administrators** unter **Mein Konto** ändern. Müssen [Adressen bestätigt werden](../orga/e-mail.md#bestätigte-e-mail-adressen), gilt
   die neue erst mit dem Klick auf den Link in der Mail. Öffnest du ihn in einem anderen Browser, meldest du dich danach mit der neuen Adresse neu an.
7. **Willkommens-News löschen** (**Verwaltung → News**): Sie nennt alle Testkonten und das Passwort, für jeden lesbar. Auch die
   Beispiel-Events, Turniere und Sponsoren gehören nicht in den Betrieb.

Der Hinweis auf die Testkonten verschwindet, sobald keins mehr aktiv ist.

#### 3. Client-Secret von Keycloak

**Du benutzt Keycloak:** Zwischen den ersten beiden Schritten kann sich niemand mit einem Keycloak-Konto anmelden, mach sie direkt nacheinander.

1. In Keycloak: *Clients* → dein Client → *Credentials* → *Regenerate*. Damit ist das bekannte Secret wertlos.
2. In Respawn unter **Admin → Keycloak** eintragen, speichern, **Verbindung testen**. Der Hinweis ist sofort weg.
3. **In Keycloak nachsehen, nicht in Respawn:** Wer das Secret kannte, konnte dort direkt Konten anlegen, einschalten, Passwörter ändern und Rollen
   vergeben, ohne dass Respawn davon erfährt. Prüf unter *Users*, ob du jeden kennst, und bei jedem Konto mit Rechten das *Role mapping*.
   Prüf ebenso die Gruppen, denn auch sie können in anderen Apps Rechte geben.
   Ob jemand Passwörter geändert hat, zeigen nur die *Admin events*, falls sie eingeschaltet waren (Respawns eigene Änderungen stehen auch
   darin). Im Zweifel bekommen alle ein neues Passwort.
4. **Beispielkonten löschen:** erst in Respawn, sonst meldet der Abgleich sie als verschwunden, dann in Keycloak alle übrigen mit `@respawn.test`.
   Sie haben dort dasselbe bekannte Passwort und kommen damit auch in andere Apps.
5. Stammt der ganze Realm aus dem Beispiel, prüf auch seine Einstellungen: Er verlangt kein HTTPS und hat keine Passwort-Richtlinie. Die richtigen
   stehen unter [Realm und Client einrichten](keycloak.md#realm-und-client-einrichten).

**Du benutzt kein Keycloak:** Unter **Admin → Keycloak** die Anbindung ausschalten, Issuer-URL, Interne URL und Client-ID leeren und speichern. Damit löscht
Respawn auch das Secret. Ausschalten allein genügt nicht. Läuft das Keycloak mit dem Beispiel-Realm noch irgendwo, lösch dort den Realm, sonst bleibt er offen.

#### 4. Datenbank-Passwort

Folge [Datenbank-Passwort nachträglich ändern](konfiguration.md#datenbank-passwort-nachträglich-ändern). Der Hinweis ist weg, sobald die
Container neu erzeugt sind.

#### Prüfen

Nach dem letzten Schritt die Container einmal neu erzeugen (`podman compose up -d --force-recreate`). Danach fehlt unter
**Admin → Sicherheit** der Abschnitt „Bekannte Zugangsdaten“, und dieser Befehl findet nichts mehr:

```sh
podman compose logs app | grep 'published source code'
```

**Was Respawn nicht bemerkt:**

- ein Testkonto, das schon eine eigene Adresse hat, aber noch das Passwort `respawn123`,
- Konten aus dem Beispiel-Realm, mit denen sich noch niemand bei Respawn angemeldet hat. Sie stehen nur in Keycloak,
- das Client-Secret, wenn es nach einem neuen `APP_SECRET_KEY` nicht mehr lesbar ist. In Keycloak gilt es trotzdem weiter,
- einen Server, der mit `APP_ENV=development` läuft. Im Betrieb steht dort immer `production`
  ([Konfiguration](konfiguration.md#einstellungen-die-composeyaml-fest-setzt)),
- alles davon bis Version `0.7.1`: Dort gibt es diese Warnungen noch nicht. Sieh dann selbst nach, ob unter **Admin → Nutzer** Konten mit
  `@respawn.test` stehen, ob das Client-Secret in Keycloak `respawn-dev-secret` heißt und was in `.env` bei `POSTGRES_PASSWORD` steht.

### Image lässt sich nicht holen

`podman compose up -d` oder `podman compose pull` bricht beim App-Image
`docker.io/teejaymir/respawn` ab. **Ist die Seite nach einem Update weg,** trage zuerst in `.env` bei `RESPAWN_VERSION` wieder den alten Wert ein und führe
`podman compose up -d --force-recreate` aus, die Daten sind noch da. Die Meldung zeigt die Ursache:

| Meldung enthält | Ursache | Lösung |
|---|---|---|
| `requested access to the resource is denied` | Dieses Image gibt es auf Docker Hub nicht, meist ein Tippfehler im Namen | `RESPAWN_IMAGE` in `.env` auskommentieren oder berichtigen und die Zeile `image:` in `compose.yaml` mit der Vorlage vergleichen |
| `toomanyrequests` | Docker Hub begrenzt, wie oft ein Anschluss ohne Anmeldung herunterladen darf | später noch einmal versuchen oder mit `podman login docker.io` an einem eigenen, kostenlosen Konto anmelden |
| `manifest unknown` / `not found` | Diesen Tag gibt es nicht | `RESPAWN_VERSION` in `.env` prüfen: Versionen ohne `v` (`0.7.0`, nicht `v0.7.0`); Versionen vor `0.7.0` und `develop` gibt es auf Docker Hub nicht, siehe [Welches Image?](installation.md#welches-image). **Ist die Version ganz neu,** kommt ihr Image einige Minuten nach dem Quellcode: später noch einmal versuchen. Fehlt es am nächsten Tag noch, [melde es](https://github.com/teejaymir/respawn/issues) |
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
| `no such host` / `connection refused` | Der Datenbank-Container läuft nicht. `podman compose ps` und `podman compose logs db` prüfen, dann `podman compose up -d`. Bei einer neuen Installation siehe [Platzhalter statt Einstellung](#platzhalter-statt-einstellung). |
| `database "…" does not exist` | `POSTGRES_DB` wurde nach dem ersten Start geändert. Alten Wert wieder eintragen. Bei einer neuen Installation siehe [Platzhalter statt Einstellung](#platzhalter-statt-einstellung). |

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

### Einrichtungscode fehlt oder stimmt nicht

Die Seite `/setup` verlangt den Code aus dem Log der App, siehe
[Ersteinrichtung](installation.md#ersteinrichtung-der-erste-administrator).

**„Dieser Einrichtungscode stimmt nicht“:** Nach jedem Start gilt ein neuer. Steht `setup_code` mehrmals im Log, die letzte Zeile nehmen:

```sh
podman compose logs app | grep setup_code | tail -n 1
```

Stimmt auch der nicht, stammt er von einem früheren Start: Gibt es beim Start schon ein Konto, schreibt Respawn keinen Code ins Log.
Dann weiter wie ohne Code.

**Kein Code im Log:** Zuerst `/setup` im Browser öffnen, direkt nach dem Start erst nach ein paar Sekunden.

| Die Seite | Bedeutung und Lösung |
|---|---|
| leitet zur Anmeldung weiter | Es gibt schon ein Konto, die Ersteinrichtung ist vorbei. Kennst du es nicht, siehe unten. |
| zeigt das Formular ohne das Feld **Einrichtungscode** | Es läuft Version `0.7.1` oder älter. Dort gibt es noch keinen Code, und wer die Seite erreicht, kann den Administrator anlegen. In `.env` bei `RESPAWN_VERSION` eine neuere Version eintragen, dann `podman compose pull` und `podman compose up -d --force-recreate`. Geht das gerade nicht, die Einrichtung sofort abschließen. |
| zeigt das Formular mit dem Feld | Beim Start gab es noch Konten, inzwischen keins mehr. Waren dort Daten, die du brauchst: ein [Backup zurückspielen](backup-und-updates.md#backup-zurückspielen-restore). Sonst schreibt `podman compose restart app` einen neuen Code ins Log. |
| lädt nicht | Die App läuft nicht. Der Grund steht im Log bei `server stopped`. |

**Es gibt schon ein Konto, das du nicht kennst:** Zuerst nachsehen, wem es gehört (Benutzer und Datenbank anpassen, falls du sie in `.env`
geändert hast):

```sh
podman compose exec db psql -U respawn -d respawn -c "SELECT email, created_at, is_first_admin FROM users ORDER BY id LIMIT 5"
```

- **Deine Adresse oder die von jemandem aus der Orga:** Die Einrichtung ist erledigt, vielleicht kam nur die Antwort nicht bei dir an. Mit
  diesem Konto anmelden bzw. die Person fragen.
- **Eine fremde Adresse mit `is_first_admin` = `t`:** Jemand anderes hat die Ersteinrichtung gemacht, ist Administrator und hatte Zugriff auf
  alles, was seitdem eingetragen wurde. Bei einer neuen Installation ohne eigene Daten mit `podman compose down -v` neu beginnen (**löscht
  die Datenbank und alle Bilder**), danach `podman compose up -d`. Zugänge, die schon eingetragen waren (Mailserver, PayPal, Discord,
  Keycloak), dort ändern.
- **Kein Konto mit `t`:** Jemand hat die Konten von Hand aus der Datenbank gelöscht, die Anbindung an Keycloak blieb stehen, und danach hat
  sich jemand über Keycloak angemeldet. Dieses Konto hat keine Administratorrechte, aber `/setup` ist damit zu. Einen Administrator bekommst
  du zurück, indem du ein vollständiges [Backup zurückspielst](backup-und-updates.md#backup-zurückspielen-restore). Gibt es keins und auch
  keine Daten, die du brauchst, wie oben mit `podman compose down -v` neu beginnen.

### Anmeldung klappt nicht (Cookie-Probleme)

Anzeichen: Nach **Anmelden** landet man wieder auf der Login-Seite oder ist beim nächsten Klick
abgemeldet – ohne Fehlermeldung.

| Situation | Ursache | Lösung |
|---|---|---|
| Zugriff über `http://…`, `APP_COOKIE_SECURE=true` | Der Browser speichert das Cookie nur über HTTPS | Über HTTPS zugreifen. Nur im LAN ohne HTTPS: `APP_COOKIE_SECURE=false` setzen ([HTTP oder HTTPS?](lan-betrieb.md#http-oder-https)) |
| Zugriff über `https://…` hinter einem Proxy, alles andere stimmt | meist kein Fehler der App – Browser-Cookies für die Seite löschen und neu anmelden | – |
| Seite ist über mehrere Adressen erreichbar (IP und Name) | Cookies gelten je Adresse; nach dem Wechsel ist man dort nicht angemeldet, und das Gerät gilt dort wieder als [neu](../orga/sicherheit.md#bekannte-geräte) | Allen eine Adresse nennen |
| `Zu viele Fehlversuche. Bitte versuche es in einigen Minuten erneut.` | Nach mehreren falschen Passwörtern oder Codes ist die Anmeldung für diese Kombination aus E-Mail-Adresse und Besucher-Adresse kurz gesperrt – nach sehr vielen Fehlversuchen (50 in 10 Minuten, auch für verschiedene Konten) für die ganze Besucher-Adresse. Auf einem Gerät, auf dem man sich schon einmal angemeldet hat, kommt man trotz der Fehlversuche anderer hinein | einige Minuten warten oder die Sperre unter **Admin → Sicherheit** aufheben ([Sicherheit](../orga/sicherheit.md#eine-sperre-aufheben)). Kommt sie sofort wieder, siehe [Jemand sperrt absichtlich immer wieder](../orga/sicherheit.md#jemand-sperrt-absichtlich-immer-wieder) |
| `Hier gab es gerade sehr viele Versuche, während der Server ausgelastet war. Bitte versuche es in einigen Minuten erneut.` | Mit dieser E-Mail-Adresse kam von derselben Besucher-Adresse 15-mal in 10 Minuten „Gerade melden sich sehr viele Personen gleichzeitig an … in einer Minute noch einmal“. Das gibt es nur mit eingeschaltetem Keycloak und nicht in Version `0.7.1` | Erst [nachsehen, warum der Server ausgelastet ist](#gerade-melden-sich-sehr-viele-personen-gleichzeitig-an), dann einige Minuten warten oder die Sperre unter **Admin → Sicherheit** aufheben ([Sicherheit](../orga/sicherheit.md#eine-sperre-aufheben)). Bei einem Team-Mitglied mit Keycloak-Konto hängt es davon ab, ob Keycloak antwortet ([Schritte](../orga/sicherheit.md#eine-sperre-aufheben)) |

Nach einer Änderung an `APP_COOKIE_SECURE`: `podman compose up -d --force-recreate`, siehe
[Konfiguration](konfiguration.md#änderungen-übernehmen).

### Codes aus der App werden abgelehnt

Betrifft es eine einzelne Person, hilft ihr [diese Liste](../teilnehmer/konto.md#ein-code-wird-abgelehnt). Betrifft es alle, die eine Zwei-Faktor-Anmeldung eingerichtet haben, liegt es am Server. Ersatzcodes gehen in beiden Fällen weiter.
Bis Version `0.7.1` nimmt Respawn keine Codes an, auch nicht die aus Keycloak.

| Ursache | Woran du sie erkennst | Lösung |
|---|---|---|
| **Die Uhr des Servers geht falsch.** Der Code rechnet mit der Uhrzeit, mehr als eine halbe Minute daneben ist zu viel. Auf einer LAN ohne Internet stellt sich die Uhr nicht von selbst | `date` auf dem Server mit einer Uhr vergleichen, die stimmt, auf die Sekunde. Die Zeitzone spielt keine Rolle | [Uhr stellen](lan-betrieb.md#uhrzeit-und-zeitzone). Die Container übernehmen sie sofort. Ging sie vor, gilt ein neuer Code erst, wenn die richtige Uhrzeit den zuletzt benutzten Code überholt hat. So lange helfen Ersatzcodes |
| **`APP_SECRET_KEY` ist ein anderer oder fehlt** | Im Log steht `the secret of a one-time code cannot be decrypted` | Den alten Schlüssel wieder eintragen. Gibt es ihn nicht mehr, entfernt jede Person ihren Code mit zwei Ersatzcodes (einer zum Anmelden, einer zum Entfernen) und richtet ihn neu ein. Wer keine hat, [braucht die Orga](../orga/nutzer-und-rollen.md#jemand-hat-handy-und-ersatzcodes-verloren) |

Auf einer LAN ohne Internet stellen auch Handys ihre Uhr nicht immer von selbst. Der Code selbst braucht kein Internet, weder auf dem Handy noch auf dem Server.

### Der einzige Administrator kommt nicht hinein

Hat das Konto aus der Ersteinrichtung (der erste Administrator) eine Zwei-Faktor-Anmeldung und sind Handy und Ersatzcodes weg, kann nur ein anderer Administrator den Code entfernen. Gibt es keinen, geht es auf dem Server. „Passwort vergessen?“ gibt es für dieses Konto nicht.

**Prüf zuerst, ob es wirklich am Code liegt:** Kommt nach dem Passwort die Seite „Code eingeben“, stimmt das Passwort. Geht die [Uhr des Servers](#codes-aus-der-app-werden-abgelehnt) falsch oder sind [Codes gesperrt](../orga/sicherheit.md#eine-sperre-aufheben), hilft das Stellen der Uhr oder eine Stunde Warten.

Die Befehle laufen im Ordner mit der `compose.yaml`. Mit Docker heißt es `docker compose` statt `podman compose`; Benutzer und Datenbank passt du an, falls du sie in `.env` geändert hast. Durchgespielt sind sie mit Podman, mit Docker nicht.

**Hat vielleicht jemand Fremdes den Code eingerichtet,** etwa weil du eine Mail dazu bekommen hast, geh gleich zum [nächsten Abschnitt](#jemand-fremdes-hat-den-code-eingerichtet). Sonst:

1. **Code entfernen und das Konto überall abmelden:**

   ```sh
   podman compose exec db psql -U respawn -d respawn -c "DELETE FROM user_second_factors WHERE user_id = (SELECT id FROM users WHERE is_first_admin); DELETE FROM sessions WHERE user_id = (SELECT id FROM users WHERE is_first_admin)"
   ```

   In der ersten Zeile muss `DELETE 1` stehen. Bei `DELETE 0` war kein Code eingerichtet, dann liegt es am Passwort: Weiter mit dem nächsten Abschnitt, Schritt 1.
2. **Melde dich gleich mit dem Passwort an,** ohne Code. Bis zum nächsten Schritt schützt nur das Passwort das Konto. Heißt es „Zu viele Fehlversuche“, warte zehn Minuten.
3. **Richte den Code neu ein** und bewahre die Ersatzcodes getrennt vom Handy auf. Gib am besten einer zweiten Person die Rolle Administrator, dann braucht es diesen Weg nicht wieder.

#### Jemand Fremdes hat den Code eingerichtet

Dann kennt er auch das Passwort. **Das Passwort kommt deshalb zuerst:** Wäre der Code zuerst weg, genügte dazwischen das alte. Derselbe Weg hilft, wenn das Passwort des ersten Administrators vergessen oder geändert ist.

Ein Passwort lässt sich nicht direkt in die Datenbank schreiben, dort steht nur sein Hash. Du legst es deshalb an einem anderen Konto fest und überträgst es.
Bis Version `0.7.1` gibt es keine eigenen Codes, dort entfällt Schritt 3.

1. **Konto mit dem neuen Passwort anlegen:** Registriere dich auf der Seite mit einer anderen E-Mail-Adresse und dem Passwort, das der erste Administrator bekommen soll. Die Adresse musst du nicht bestätigen. Ist die Registrierung
   aus, setz in `.env` für diesen Schritt `APP_REGISTRATION=true`, dann `podman compose up -d --force-recreate`. Ein Teilnehmer-Konto, dessen Passwort du kennst, geht ebenso.
2. **Passwort übertragen und den ersten Administrator überall abmelden,** mit der Adresse aus Schritt 1 statt `neu@example.org`:

   ```sh
   podman compose exec db psql -U respawn -d respawn -c "UPDATE users SET password_hash = helper.password_hash FROM users AS helper WHERE users.is_first_admin AND lower(helper.email) = lower('neu@example.org') AND helper.password_hash IS NOT NULL; DELETE FROM sessions WHERE user_id = (SELECT id FROM users WHERE is_first_admin)"
   ```

   In der ersten Zeile muss `UPDATE 1` stehen. Bei `UPDATE 0` hat sich nichts am Passwort geändert, **mach dann nicht weiter:** Die Adresse ist vertippt, oder das Konto gehört zum Team und sein Passwort liegt in Keycloak. Nimm ein Konto ohne Team-Rolle.
   Ab jetzt kommt der Fremde nicht mehr hinein, du aber auch noch nicht.
3. **Code entfernen** mit dem Befehl aus dem [Abschnitt darüber](#der-einzige-administrator-kommt-nicht-hinein), Schritt 1. `DELETE 0` heißt hier nur, dass keiner eingerichtet war.
4. **Melde dich an.** Die Adresse des Kontos zeigt, falls der Fremde sie geändert hat:

   ```sh
   podman compose exec db psql -U respawn -d respawn -c "SELECT email FROM users WHERE is_first_admin"
   ```

   Berichtige sie unter **Mein Konto**, setz dort ein Passwort, das du sonst nirgends benutzt, und richte deinen eigenen Code ein.
5. **Räum auf:** Lösche unter **Admin → Nutzer** das Konto aus Schritt 1, wenn du es nur dafür angelegt hast, und nimm `APP_REGISTRATION=true` wieder zurück, falls du es gesetzt hast.
6. **Der Fremde war als Administrator angemeldet.** Was er ändern konnte und was du jetzt prüfst, steht unter [War schon jemand da?](#1-war-schon-jemand-da) in der Liste am Ende. Fang mit
   **Admin → Nutzer**, Filter **Administrator** an: Er kann sich dort ein eigenes Konto angelegt haben, das nach Schritt 2 weiter gilt. Die Testkonten in dieser Liste gibt es nur auf Entwicklungssystemen.

### Alle sind aus Admin und Verwaltung ausgesperrt

Die Anmeldung klappt, aber statt des Bereichs kommt die Seite **Zwei-Faktor-Anmeldung**: Er [verlangt einen zweiten Faktor](../orga/zwei-faktor-pflicht.md), und diese Anmeldung hat keinen. Bis Version `0.7.1` gibt es das nicht. Klappt schon die
Anmeldung nicht, geht es unter [Codes aus der App werden abgelehnt](#codes-aus-der-app-werden-abgelehnt) weiter.

1. **Trifft es alle oder nur einige?** Betrifft es eine Person, hilft [diese Tabelle](../orga/zwei-faktor-pflicht.md#jemand-kommt-nicht-in-den-bereich).
2. **Trifft es alle, die ihren Code in Keycloak haben?** Dann nennt Keycloak ihn nicht mehr. Meist fehlt der Mapper oder ein Referenzwert, etwa nach einem Import des Realms oder einem neuen Client. Prüf die drei Schritte unter
   [Respawn sagen, dass der Code geprüft wurde](keycloak.md#respawn-sagen-dass-der-code-geprüft-wurde), trag ein, was fehlt, und mach die Proben. Danach melden sich alle ab und mit dem nächsten Code wieder an. In Respawn ist nichts zu ändern.
3. **Ist Keycloak gerade ausgefallen,** zählt die Anmeldung mit der lokalen Kopie nicht als zweiter Faktor. Es hilft, dass Keycloak wieder antwortet, oder Schritt 4.
4. **Muss es schneller gehen, schalte die Pflicht aus.** Kommt noch ein Administrator hinein, macht er es unter **Admin → Zwei-Faktor-Anmeldung**. Der erste Administrator (das Konto aus der Ersteinrichtung) hängt nicht an Keycloak, sein Code
   oder ein Ersatzcode genügt. Hat er noch keinen, kann er ihn auf der Seite, auf der er landet, sofort einrichten.
5. **Kommt kein Administrator mehr hinein,** geht es auf dem Server, im Ordner mit der `compose.yaml`. Mit Docker heißt es `docker compose` statt `podman compose`; Benutzer und Datenbank passt du an, falls du sie in `.env` geändert hast.
   Durchgespielt sind die Befehle mit Podman, mit Docker nicht.

   ```sh
   podman compose exec db psql -U respawn -d respawn -c "UPDATE second_factor_settings SET is_required_for_admin = false, is_required_for_management = false, updated_at = now()"
   podman compose restart app
   ```

   In der ersten Zeile muss `UPDATE 1` stehen. Der Neustart ist nötig, weil Respawn die Schalter nur beim Start liest. Angemeldete bleiben angemeldet, die Seite ist einige Sekunden weg.
6. **Prüf es:** Ein Konto ohne Code öffnet den Bereich. Ab jetzt schützt den Bereich nur noch die Anmeldung: das Passwort und bei Konten mit Code auch der Code. Behebe die Ursache und schalte die Pflicht danach wieder [ein](../orga/zwei-faktor-pflicht.md#einschalten).

Fehlt `APP_SECRET_KEY`, sperrt die Pflicht niemanden aus, sie gilt dann nicht ([Konfiguration](konfiguration.md)). Ist er nur ein anderer als vorher, gelten die Codes aus den Apps nicht mehr, Ersatzcodes schon.

### Gerade melden sich sehr viele Personen gleichzeitig an

Das ist keine Sperre und steht nicht unter **Admin → Sicherheit**. Ein Passwort zu prüfen kostet absichtlich viel Rechenzeit. Wer 15 Sekunden lang nicht drankommt, liest diese Meldung
([wie viele Anmeldungen ein Server schafft](installation.md#voraussetzungen)). Sie kann auch beim Registrieren kommen, beim Ändern von Passwort oder E-Mail-Adresse, nach einem Passwort-Link und beim Speichern eines Passworts unter Admin → Nutzer. Gespeichert
wurde dann nichts, ein Passwort-Link gilt weiter, und wer angemeldet ist, bleibt es.

1. **Warte eine Minute und versuch es noch einmal.** War es der Ansturm am Einlass, ist es damit erledigt. Versuch es nicht ohne Pause: Ist Keycloak eingeschaltet, sperrt Respawn eine E-Mail-Adresse nach 15 solchen Meldungen in 10 Minuten für diese
   Besucher-Adresse, dann steht [diese Sperre](../orga/sicherheit.md#aktive-sperren) dort (nicht in Version `0.7.1`).
2. **Hört es nicht auf,** sieh auf dem Server nach, woher die Anfragen kommen:

   ```sh
   podman compose logs --tail 5000 app | grep -E 'method=POST path=/(login|register|account/(password|email|reset-password)) ' | grep -o 'client=[^ ]*' | sort | uniq -c | sort -rn | head
   ```

   Vorn steht, wie viele der letzten Anfragen von dieser Adresse kamen. Bei IPv6 gehören Adressen mit denselben ersten drei Blöcken meist zu einem Anschluss.

| Was du siehst | Was hilft |
|---|---|
| wenige Adressen mit sehr vielen Anfragen | Prüf zuerst, ob hinter der Adresse die eigene Halle sitzt. Sonst sperre sie in der Firewall oder im Proxy. Vor Ort such das Gerät und nimm es vom Netz |
| alle Besucher haben dieselbe Adresse | Steht ein Proxy davor, nennt sein Zugriffs-Log die echten Adressen: Sperre die auffällige dort. Kennt auch er nur eine, bleibt vor Ort, das Gerät zu suchen. Auf Dauer hilft nur, dass Respawn die Gäste [auseinanderhält](https.md#wenn-respawn-alle-unter-einer-adresse-sieht) |
| sehr viele Adressen aus dem eigenen LAN, mehr als Gäste da sind | Dann gibt sich wahrscheinlich ein einziges Gerät viele Adressen. Steht der Server im selben Netz, zeigt dort `ip neigh`, ob zu ihnen dieselbe Hardware-Adresse gehört (hinter `lladdr`). Such das Gerät und nimm es vom Netz |
| sehr viele Adressen aus dem Internet | Das kann Respawn nicht abwehren, nur ein Schutz davor, etwa vom Anbieter des Servers. Steht der Server vor Ort, kannst du ihn vom Internet trennen, [siehe unten](#server-vom-internet-trennen) |
| nur wenige Anfragen insgesamt | Dann fehlt dem Server Rechenzeit. Sieh mit `top` nach, was ihn auslastet |

Ein Neustart der App hilft nicht, das Skript macht danach weiter. Bis Version `0.7.1` kommt eine Anmeldung nach der anderen dran: Dort hält schon ein einzelner Anschluss alle auf, die Schritte sind dieselben.

Fast gleich klingt „Gerade melden sich sehr viele Personen gleichzeitig an. Bitte versuche es **gleich** noch einmal.“ Dann laufen aus einem Netz mehr als 200 Anmeldungen zugleich oder für dieselbe E-Mail-Adresse mehr als 5. Im Log steht dazu höchstens einmal je
Minute und Netz `too many logins at the same time`. Auch das ist nach einem Moment vorbei, sonst gelten dieselben Schritte.

#### Server vom Internet trennen

Das hilft nur gegen Angriffe von außen. Prüf vorher, ob die Gäste ihn über das [Netz der Halle](lan-betrieb.md#erreichbarkeit-im-lan) erreichen und nicht über seine Adresse im Internet, sonst ist er auch für sie weg. Solange er getrennt
ist, gehen PayPal, Discord, Push und Mails über einen Mailserver im Internet nicht ([was Internet braucht](lan-betrieb.md#was-braucht-internet--und-was-nicht)). Müssen Adressen bestätigt werden, kommt deshalb niemand Neues hinein, bis die Orga das Konto **als bestätigt markiert**. Steht auch Keycloak
im Internet, melden sich Team-Mitglieder nur an, wenn Respawn eine Kopie ihres Passworts hat. Melde dich deshalb an, bevor du trennst.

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

### Die Festplatte ist voll

Seiten erscheinen dann oft noch, und auch `/healthz` antwortet `ok`. Speichern endet aber früher oder später mit „Da ist etwas schiefgelaufen.“, und im Log der App oder der Datenbank steht `No space left on device`.

**1. Nachsehen, ob es stimmt:** `df -h`. Steht bei keiner Platte 100 %, ist es etwas anderes.

**2. Nachsehen, was sie füllt.** Läuft Podman als root, gehört vor jeden Befehl mit `podman`, `du` und `truncate` ein `sudo`.

| Befehl | Zeigt |
|---|---|
| `sudo du -sh /var/lib/docker/containers` | Docker: die Logs aller Container |
| `podman inspect respawn_app_1 respawn_db_1 --format '{{.HostConfig.LogConfig.Path}}'` | Podman: wo die Logs von App und Datenbank liegen, die Größe zeigt `du -h <Pfad>`. Kommen nur leere Zeilen, liegen sie im Journal |
| `journalctl --disk-usage` | das [Journal](#wie-groß-das-log-wird) mit den Logs aller Programme, höchstens 4 GB |
| `podman system df` bzw. `docker system df` | Images (`Images`), Datenbank und Bilder (`Local Volumes`) |
| `du -sh ~/respawn` | dein Projektordner, etwa mit alten Backups |

- **Es ist ein Log von Docker oder von Podman ohne Journal:** weiter mit Schritt 3.
- **Das Journal:** `sudo journalctl --vacuum-size=500M` löscht die ältesten Zeilen aller Programme. Brauchst du die von Respawn noch, sichere sie vorher auf eine andere Platte.
- **Alte Backups:** auf einen anderen Rechner kopieren, dort prüfen, dann hier löschen.
- **Alte Images:** `podman image prune -a` bzw. `docker image prune -a` löscht alle, zu denen es keinen Container gibt, auch die anderer Programme. Mach das nur, solange App und Datenbank laufen, dann bleiben ihre Images. Die übrigen lassen sich wieder holen, aber
  nur mit Internet. Meldet Podman selbst `no space left on device`, schaff zuerst mit einem der anderen Punkte etwas Platz.
- **Datenbank und Bilder:** Lösch in der [Mediathek](../orga/mediathek.md), was niemand mehr braucht, oder nimm eine größere Platte.

War es kein Log, erholt sich die Datenbank danach meist von selbst. Prüfe es wie in Schritt 6. Klappt es nicht, hilft `podman compose restart`.

**3. Das Log sichern,** wenn du wissen willst, wer es gefüllt hat. Das Ziel muss auf einer anderen Platte liegen, etwa auf einem USB-Stick. Mit Podman heißt es ab hier `podman compose`:

```sh
docker compose logs --tail 500000 app > /media/usb/app.log
```

**4. Container samt Log entfernen.** Die Seite ist danach bis Schritt 6 weg. Nur `docker compose up -d` scheitert auf einer vollen Platte.

- **Docker:** `docker compose down`
- **Podman ohne Journal:** Auf einer vollen Platte kann Podman keine Container entfernen, deshalb zuerst beide Logs leeren:

  ```sh
  for container in respawn_app_1 respawn_db_1; do
    truncate -s 0 "$(podman inspect $container --format '{{.HostConfig.LogConfig.Path}}')"
  done
  podman compose down
  ```

**Nie `down -v`:** Das löscht auch Datenbank und Bilder. Lösch bis Schritt 6 auch sonst keine Volumes, etwa mit `volume prune`.

**5. Die Grenze einschalten,** sonst passiert es wieder: jeweils Schritt 1 unter [Docker](#docker-grenze-einschalten) oder [Podman ohne Journal](#podman-ohne-journal-grenze-einschalten).

**6. Starten und prüfen:**

```sh
docker compose up -d
docker compose ps
```

Beide Container müssen laufen (`Up`). Speichere dann in Respawn etwas, zum Beispiel den Entwurf einer News, und lösch ihn wieder. Klappt beides, bist du fertig.

**7. Wer hat es gefüllt?** Zähl im gesicherten Log die Anfragen je Adresse:

```sh
sed -n 's/.* client=\([^ ]*\) status=.*/\1/p' /media/usb/app.log | sort | uniq -c | sort -rn | head
```

Verteilen sie sich auf viele Adressen und viele Tage, ist das Log einfach nie begrenzt gewesen. Sonst hilft dieselbe Tabelle wie bei [zu vielen Anmeldungen](#gerade-melden-sich-sehr-viele-personen-gleichzeitig-an).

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
- **Codes aus der App gelten nicht:** siehe [Codes aus der App werden abgelehnt](#codes-aus-der-app-werden-abgelehnt).
- **Zeiten im Log weichen ab:** normal, das Log schreibt in UTC.

---

[Zurück zur Übersicht](../README.md)
