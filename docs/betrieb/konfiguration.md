# Konfiguration

Respawn wird ausschließlich über **Umgebungsvariablen** eingestellt. Im Betrieb mit Compose
trägst du sie in die Datei **`.env`** im Projektordner ein; `compose.yaml` reicht sie an die Container
weiter. Diese Seite erklärt jede Einstellung und wie man sie ändert.

## Inhalt

- [Die Datei .env](#die-datei-env)
- [Einstellungen in .env](#einstellungen-in-env)
- [Einstellungen, die compose.yaml fest setzt](#einstellungen-die-composeyaml-fest-setzt)
- [Änderungen übernehmen](#änderungen-übernehmen)
- [Datenbank-Passwort nachträglich ändern](#datenbank-passwort-nachträglich-ändern)
- [Ungültige Werte](#ungültige-werte)

## Die Datei .env

Angelegt wird sie aus der Vorlage `deploy/.env.example` im Repository: Datei herunterladen und im
Projektordner neben `compose.yaml` als `.env` speichern (Schritte unter
[Installation](installation.md#installation-mit-podman)).

Aufbau: eine Einstellung pro Zeile, `NAME=wert`, ohne Leerzeichen um das `=`. Zeilen mit `#` sind
Kommentare.

> **Zeilen der Vorlage nicht löschen oder auskommentieren, sondern leer lassen** (`APP_TRUSTED_PROXIES=`). Fehlt eine Variable, gibt
> podman-compose 1.3 (Debian 13) der App statt des Standards den Platzhalter aus `compose.yaml` weiter, und sie
> [startet nicht](fehlersuche.md#platzhalter-statt-einstellung). Zwei Ausnahmen: `RESPAWN_IMAGE` darf auskommentiert bleiben, und
> `POSTGRES_PASSWORD` braucht immer einen Wert.

Die Datei enthält das Datenbank-Passwort – sie gehört nicht ins Git-Repository (sie steht
in `.gitignore`) und sollte nur für dich lesbar sein:

```sh
chmod 600 .env
```

## Einstellungen in .env

| Variable | Standard | Bedeutung |
|---|---|---|
| `RESPAWN_VERSION` | Version der Vorlage | Tag des App-Images: eine feste Version wie `0.8.0` (empfohlen) oder `latest` (neuestes Release). Die Vorlagen bis `v0.7.1` nennen `latest`, und es gilt auch, wenn die Zeile fehlt. Ein Update beginnt damit, hier die neue Version einzutragen. Siehe [Welches Image?](installation.md#welches-image). |
| `RESPAWN_IMAGE` | `docker.io/teejaymir/respawn` | Name des App-Images ohne Tag. Nur für ein selbst gebautes Image setzen, z. B. ein lokal mit `make image` gebautes (`localhost/respawn` mit `RESPAWN_VERSION=dev`). In der Vorlage auskommentiert. |
| `APP_PORT` | `8080` | Port, unter dem die App auf dem Server erreichbar ist. `127.0.0.1:8080` gibt ihn nur lokal frei (für einen Reverse Proxy auf demselben Server). |
| `APP_TIMEZONE` | `Europe/Berlin` | Zeitzone für alle Datums- und Zeitangaben in der Oberfläche und in Formularen (z. B. Zeitraum eines Events, Startzeit eines Turniers). Namen aus der IANA-Datenbank, z. B. `Europe/Vienna`. |
| `POSTGRES_USER` | `respawn` | Benutzername der Datenbank. |
| `POSTGRES_PASSWORD` | – (**Pflicht**) | Passwort der Datenbank. In der Vorlage leer, ohne eigenen Wert startet Compose gar nicht. Nur Buchstaben und Ziffern verwenden (Begründung unten). Das Passwort früherer Vorlagen (`bitte-aendern`) kennt jeder, Respawn [warnt davor](fehlersuche.md#bekannte-zugangsdaten). |
| `POSTGRES_DB` | `respawn` | Name der Datenbank. |
| `APP_REGISTRATION` | `true` | `true`: Jeder kann sich unter `/register` ein Konto anlegen (es bekommt die Standardrolle). `false`: keine öffentliche Registrierung, Konten legt nur die Orga an. |
| `APP_COOKIE_SECURE` | `false` | `true`: Der Browser schickt die Cookies von Respawn, auch das der Anmeldung, nur über HTTPS. Auf `true` setzen, sobald ein [HTTPS-Proxy](https.md) davorsteht. Bei reinem HTTP (z. B. im LAN) auf `false` lassen – sonst klappt die Anmeldung nicht. Andere im Netz können dann mitlesen ([HTTP oder HTTPS?](lan-betrieb.md#http-oder-https)). |
| `APP_TRUSTED_PROXIES` | leer | Adresse des Reverse Proxys, wie die App sie sieht, z. B. `10.89.0.10`; mehrere mit Komma getrennt. **Nie ein Netz eintragen, aus dem auch Besucher kommen können:** Von dort aus lässt sich mit dem Header `X-Forwarded-For` jede beliebige Adresse vortäuschen. Auch die Adresse des Proxys nur eintragen, wenn er selbst die echten Adressen der Besucher sieht. Steht in seinem Access-Log für alle seine eigene, siehe [Sie gehört einem Proxy](https.md#sie-gehört-einem-proxy). Nur Anfragen, die von diesen Adressen kommen, dürfen die Besucher-IP im Header `X-Forwarded-For` angeben. Sie gilt für die Login-Sperre, die Sitzungsliste und das Anfrage-Protokoll. Die Adresse des Proxys, wie die App sie sieht, steht im Log in der Zeile `request … client=…`, solange die Variable leer ist. Unter rootless Podman haben auch direkte Besucher eines offenen Ports dort eine Adresse aus dem Container-Netz, deshalb gehört `APP_PORT` dann auf `127.0.0.1:8080` ([Grund](https.md#was-die-app-vom-proxy-braucht)). Ein ungültiger Eintrag verhindert den Start. Auch die Grenzen der Registrierung (je Stunde und Client-Netz 10 neue Konten und 30 Antworten, ob es zu einer E-Mail-Adresse ein Konto gibt) rechnen mit dieser Adresse: Ohne die Variable hinter einem Reverse Proxy teilen sich alle Besucher die Adresse des Proxys und damit diese Grenzen. Darauf weist [Admin → Sicherheit](../orga/sicherheit.md#gemeinsame-adresse) hin, bei einem falschen Eintrag in Rot; was dann in welcher Reihenfolge zu tun ist, steht unter [HTTPS](https.md#wenn-respawn-alle-unter-einer-adresse-sieht). |
| `APP_SECRET_KEY` | leer | 64 Hex-Zeichen (`openssl rand -hex 32`). Verschlüsselt Zugangsdaten, die im Admin eingetragen werden: das Keycloak-Client-Secret, Bot-Token und Client Secret für Discord, das Passwort des Mailservers, das PayPal-Secret sowie den privaten Schlüssel von [Web-Push](push.md) und die Schlüssel der Apps für die Zwei-Faktor-Anmeldung; ohne den Schlüssel lassen sich [Keycloak](keycloak.md), [Discord](discord.md), [PayPal](paypal.md) und Web-Push nicht einrichten und ein [Mailserver](e-mail.md) nur ohne Passwort speichern. **Nie ändern, solange verschlüsselte Werte existieren** – sonst müssen sie neu eingetragen werden; Admin → E-Mail, Keycloak, Discord und PayPal zeigen dann einen roten Hinweis „… lässt sich nicht entschlüsseln“; bei Web-Push sind dann neue Schlüssel nötig, und alle Geräte müssen Push neu freischalten. Auch die [Zwei-Faktor-Anmeldung](../teilnehmer/konto.md#zwei-faktor-anmeldung) braucht ihn: Ohne Schlüssel kann sie niemand einrichten. Mit einem neuen gelten die Codes aus den Apps nicht mehr, die Ersatzcodes schon. Jede Person entfernt den Code dann mit zwei Ersatzcodes (einer zum Anmelden, einer zum Entfernen) und richtet ihn neu ein. Wer keine zwei mehr hat, [braucht die Orga](../orga/nutzer-und-rollen.md#jemand-hat-handy-und-ersatzcodes-verloren). **Fehlt der Schlüssel, gilt auch die [Pflicht zum zweiten Faktor](../orga/zwei-faktor-pflicht.md) nicht:** Admin und Verwaltung sind dann offen wie ohne sie, denn niemand könnte einen Code einrichten. Im Log steht beim Start `a second factor is required for an area, but APP_SECRET_KEY is not set`, die Seite Admin → Zwei-Faktor-Anmeldung zeigt es rot. Trag dann denselben Schlüssel wieder ein. Einzige Ausnahme ist der Schlüssel des Entwicklungssystems, den jeder nachlesen kann: Mit ihm startet Respawn im Betrieb nicht, und du [wechselst ihn](fehlersuche.md#entwicklungsschlüssel). Auch ein ungültiger Wert verhindert den Start. |

**Discord** hat keine eigenen Variablen: Die Anbindung wird komplett unter Admin → Discord eingerichtet
(siehe [Discord](discord.md)); gebraucht wird nur `APP_SECRET_KEY`.

**PayPal** ebenso: Zugangsdaten und Modus stehen unter Admin → PayPal (siehe [PayPal](paypal.md)); gebraucht
werden nur `APP_SECRET_KEY` und die öffentliche Adresse unter Admin → Darstellung.

**Zum Passwort:** `compose.yaml` setzt `POSTGRES_PASSWORD` zweimal ein – als Passwort für den
Datenbank-Container und in die Verbindungsadresse der App
(`postgres://<user>:<passwort>@db:5432/<db>`). In dieser Adresse haben Zeichen wie `@ : / ? # %` eine
Bedeutung und brechen sie. URL-Kodieren (`%2F` statt `/`) hilft hier nicht: Die App würde `%2F`
zurückübersetzen, die Datenbank bekäme den Wert aber wörtlich – die Anmeldung scheitert mit
`password authentication failed`. Ein langes Passwort aus Buchstaben und Ziffern ist genauso sicher:

```sh
openssl rand -hex 24
```

**Zu `POSTGRES_USER`, `POSTGRES_PASSWORD` und `POSTGRES_DB`:** Der Datenbank-Container übernimmt diese
Werte nur beim allerersten Start, wenn das Volume `respawn_db-data` noch leer ist. Spätere Änderungen in
`.env` ändern die Datenbank nicht – die App würde sich dann mit falschen Daten anmelden. Wie man das
Passwort richtig ändert, steht [weiter unten](#datenbank-passwort-nachträglich-ändern).

## Einstellungen, die compose.yaml fest setzt

Das Programm kennt noch weitere Variablen. Im Compose-Betrieb setzt `compose.yaml` sie fest; ändern
musst du sie normalerweise nicht.

| Variable | Wert in compose.yaml | Standard im Programm | Bedeutung |
|---|---|---|---|
| `DATABASE_URL` | aus `POSTGRES_*` zusammengesetzt | – (**Pflicht**) | Verbindungsadresse zur Datenbank, mindestens PostgreSQL 18. Fehlt sie, bricht das Programm mit `DATABASE_URL is not set` ab. |
| `APP_ENV` | `production` | `production` | `development` schaltet das Browser-Caching für CSS und JavaScript ab und erlaubt Beispieldaten. Im Betrieb immer `production`. Andere Werte (auch Tippfehler wie `dev`) brechen den Start mit einer Fehlermeldung ab. |
| `APP_ADDR` | `:8080` | `:8080` | Adresse, auf der das Programm **im Container** lauscht. Den Port nach außen bestimmt `APP_PORT`. |
| `MEDIA_DIR` | `/data/media` | `/data/media` | Ordner für hochgeladene Bilder – im Container das Volume `respawn_media-data`. |
| `THEME_DIR` | auskommentiert (`/data/theme`) | leer (kein Theme-Ordner) | Ordner mit eigenen Themes, ein Unterordner je Theme (Templates, `theme.css`, Schriften und Bilder), nur lesend eingehängt; das aktive wählt man unter Admin → Darstellung ([Theme-Ordner](theme.md), **Warnhinweis dort beachten:** Leg nur Themes hinein, die du geprüft hast – ein Theme bestimmt, was auf den öffentlichen Seiten steht, und sein CSS und Layout wirken auch im Admin-Bereich). Fehlt der Ordner, startet die App nicht. |
| `APP_SAMPLE_DATA` | nicht gesetzt | `false` | Legt beim ersten Start Testkonten und Beispiel-Events an. Wirkt nur zusammen mit `APP_ENV=development` und ist nur für die Entwicklung gedacht. |
| `APP_SAMPLE_KEYCLOAK_ISSUER_URL` | nicht gesetzt | leer | **Nur Entwicklung** (`compose.dev.yaml`): Mit den Beispieldaten wird die Keycloak-Anbindung mit dieser Issuer-Adresse eingeschaltet und `orga06`–`10` werden verknüpft. |
| `APP_SAMPLE_KEYCLOAK_INTERNAL_URL` | nicht gesetzt | leer | **Nur Entwicklung:** Adresse, unter der die App Keycloak im Compose-Netz erreicht (z. B. `http://keycloak:8080/realms/respawn`). |

## Änderungen übernehmen

Die Container lesen die Werte nur beim Erzeugen. Nach einer Änderung in `.env`:

```sh
podman compose up -d --force-recreate
```

Mit Docker reicht `docker compose up -d` – Docker erkennt geänderte Werte und erzeugt die betroffenen
Container neu. Die Daten in den Volumes bleiben in beiden Fällen erhalten.

Prüfen, welche Werte die App tatsächlich bekommen hat:

```sh
podman compose config
```

zeigt die Compose-Datei mit eingesetzten Werten (Vorsicht: auch das Passwort).

## Datenbank-Passwort nachträglich ändern

Das Passwort muss zuerst in der Datenbank und danach in `.env` geändert werden.

1. Neues Passwort erzeugen (`openssl rand -hex 24`).
2. In der laufenden Datenbank setzen (Benutzer `respawn` anpassen, falls du `POSTGRES_USER` geändert hast):

   ```sh
   podman compose exec db psql -U respawn -d respawn -c "ALTER USER respawn PASSWORD '<neues-passwort>'"
   ```

3. In `.env` bei `POSTGRES_PASSWORD` das neue Passwort eintragen.
4. Container neu erzeugen:

   ```sh
   podman compose up -d --force-recreate
   ```

5. Prüfen: `curl http://localhost:8080/healthz` liefert `ok`.

## Ungültige Werte

Das Programm prüft die Werte beim Start und bricht bei Fehlern sofort ab, statt später überraschend
falsch zu arbeiten. Die Meldung steht im Log (`podman compose logs app`), z. B.:

| Meldung | Ursache |
|---|---|
| `APP_TIMEZONE "Europe/Berln": unknown time zone Europe/Berln` | Zeitzone falsch geschrieben |
| `APP_REGISTRATION: "ja" is not a boolean (true/false)` | Für Ja/Nein-Werte nur `true`/`false` (auch `1`/`0`) verwenden |
| `DATABASE_URL is not set` | Programm ohne Compose gestartet und Variable vergessen |
| `APP_SECRET_KEY: must be 64 hex characters` | Schlüssel zu kurz, zu lang oder mit anderen Zeichen als `0`–`9` und `a`–`f` |
| `APP_SECRET_KEY: this is the development key …` | Schlüssel aus dem Entwicklungssystem übernommen, siehe [Entwicklungsschlüssel](fehlersuche.md#entwicklungsschlüssel) |

Weitere Fehlerbilder unter [Fehlersuche](fehlersuche.md).

---

[Zurück zur Übersicht](../README.md)
