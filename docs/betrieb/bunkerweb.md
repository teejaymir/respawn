# BunkerWeb

[BunkerWeb](https://www.bunkerweb.io/) ist ein Reverse Proxy auf Basis von nginx mit Web Application Firewall
(ModSecurity mit dem OWASP Core Rule Set), Ratenbegrenzung, Sperren und Let's Encrypt. Seine Standardwerte passen an
mehreren Stellen nicht zu Respawn: `DELETE` ist gesperrt, es kommt eine zweite Content-Security-Policy dazu, Uploads
enden bei 10 MB, die Fehlerseiten der App werden ersetzt, die Firewall hält Markdown und Passwörter für Angriffe, und
hinter der gemeinsamen Adresse einer Halle sperren die Limits alle Gäste auf einmal.

Dafür liegt im Repo das Template `respawn` – als Datei zum Hochladen in der Weboberfläche
(`deploy/bunkerweb/respawn-ui-template.json`) und als Plugin-Ordner (`deploy/bunkerweb/respawn`). Du installierst es
einmal, wählst es beim Anlegen des Dienstes und trägst nur ein, was bei dir anders ist.

## Inhalt

- [Voraussetzungen](#voraussetzungen)
- [Template installieren](#template-installieren)
- [Dienst anlegen](#dienst-anlegen)
- [Respawn einstellen](#respawn-einstellen)
- [Handgriffe außerhalb des Templates](#handgriffe-außerhalb-des-templates)
- [Lanparty-Netz](#lanparty-netz)
- [Was das Template einstellt](#was-das-template-einstellt)
- [Nach der Einrichtung prüfen](#nach-der-einrichtung-prüfen)
- [Fehlersuche](#fehlersuche)

## Voraussetzungen

- **BunkerWeb 1.6.** Getestet mit 1.6.19 im All-in-one-Container unter Podman, Einrichtung und Limits auch mit 1.6.20;
  die anderen Installationsarten sind nach der Dokumentation von BunkerWeb beschrieben, aber nicht ausprobiert.
- BunkerWeb erreicht den Respawn-Container, am einfachsten über ein gemeinsames Container-Netz.
- Ein Hostname für Respawn (z. B. `lan.example.org`).
- **Arbeitsspeicher:** BunkerWeb (All-in-one) belegt im Leerlauf rund 750 MB. Während eines großen Uploads in die
  Mediathek (10 Bilder, 500 MB) kommen etwa 300 MB dazu. Außerdem legt nginx den Upload kurz auf der Platte ab.

## Template installieren

Es gibt zwei Wege. **Nimm nur einen:** Beide legen das Template `respawn` an.

| Weg | Du brauchst | Das Template danach |
|---|---|---|
| [In der Weboberfläche](#in-der-weboberfläche) | nur die Datei `respawn-ui-template.json` | in der Oberfläche änderbar |
| [Als Plugin-Ordner](#als-plugin-ordner) | eine Shell auf dem Server | in der Oberfläche nur lesbar |

Die Datei `respawn/templates/respawn.json` aus dem Plugin-Ordner lässt sich **nicht** in der Weboberfläche hochladen:
Ihr fehlen die ID und der Inhalt der ModSecurity-Ausnahmen.

### In der Weboberfläche

1. `deploy/bunkerweb/respawn-ui-template.json` aus dem Repo auf deinen Rechner laden.
2. In der Weboberfläche von BunkerWeb **Templates → Create template** öffnen.
3. In die Ansicht **Raw** wechseln, **Upload template JSON** wählen, die Datei hochladen und mit
   **Replace template** bestätigen.
4. **Save**.

**Neue Respawn-Version:** Hat sich das Template geändert (siehe CHANGELOG), das Template `respawn` öffnen, in der
Ansicht **Raw** die neue Datei genauso hochladen und speichern. Dienste, die das Template nutzen, übernehmen die
neuen Werte.

### Als Plugin-Ordner

Den Ordner `deploy/bunkerweb/respawn` aus dem Repo in das Plugin-Verzeichnis des **Schedulers** kopieren und den
Scheduler neu starten:

| Installation | Zielordner | Scheduler neu starten |
|---|---|---|
| All-in-one-Container | `/data/plugins/respawn` | `podman exec <container> supervisorctl restart scheduler` |
| Container-Stack mit eigenem Scheduler | `/data/plugins/respawn` im Scheduler | den Scheduler-Container neu starten |
| Linux-Paket | `/etc/bunkerweb/plugins/respawn` | `sudo systemctl restart bunkerweb-scheduler` |

Beispiel für den All-in-one-Container namens `bunkerweb`, im Ordner des Repos:

```sh
podman exec --user 0 bunkerweb rm -rf /data/plugins/respawn      # nur nötig, wenn es den Ordner schon gibt
podman cp deploy/bunkerweb/respawn bunkerweb:/data/plugins/
podman exec --user 0 bunkerweb chown -R 101:101 /data/plugins/respawn
podman exec bunkerweb supervisorctl restart scheduler
```

- Der Ordner muss dem Benutzer von BunkerWeb (UID 101) gehören und **beschreibbar** sein. Ihn nur lesend
  einzubinden geht nicht: BunkerWeb verschiebt und überschreibt Plugin-Ordner selbst.
- Beim All-in-one **nur den Scheduler** neu starten, nicht den ganzen Container: Beim Start des Containers kann die
  Weboberfläche den Ordner mit der alten Fassung aus der Datenbank überschreiben, bevor der Scheduler die neue
  gesehen hat.
- **Neue Respawn-Version:** Hat sich das Template geändert (siehe CHANGELOG), dieselben Befehle noch einmal
  ausführen. Dienste, die das Template nutzen, übernehmen die neuen Werte.

## Dienst anlegen

In der Weboberfläche von BunkerWeb unter **Services → Create new service** den **Easy mode** wählen und als Template
**Respawn (LAN party management) behind BunkerWeb**. Die Schritte:

| Schritt | Eintragen |
|---|---|
| Domain and Respawn container | `SERVER_NAME`: dein Hostname. `REVERSE_PROXY_HOST`: Adresse des Respawn-Containers, wie BunkerWeb ihn erreicht (Standard `http://respawn-app:8080`) |
| Certificate | siehe unten |
| HSTS | Standard lassen, bis überall HTTPS läuft; `includeSubDomains` und `preload` nur, wenn wirklich jede Subdomain HTTPS spricht |
| Lan party network | Limits und Sperren, siehe [Lanparty-Netz](#lanparty-netz) |
| Reverse proxy, HTTP, ModSecurity | so lassen: Das braucht Respawn |

**Zertifikat** – eine der drei Möglichkeiten:

- **Let's Encrypt über HTTP** (Standard): BunkerWeb muss aus dem Internet auf Port 80 erreichbar sein.
  `EMAIL_LETS_ENCRYPT` eintragen.
- **Let's Encrypt über DNS**, wenn der Server nicht aus dem Internet erreichbar ist (LAN):
  `LETS_ENCRYPT_CHALLENGE=dns`, dazu `LETS_ENCRYPT_DNS_PROVIDER` und `LETS_ENCRYPT_DNS_CREDENTIAL_ITEM` deines
  DNS-Anbieters. Warum das im LAN der Weg ist, steht unter
  [HTTPS → Respawn als App ermöglichen](https.md#respawn-als-app-ermöglichen).
- **Eigenes Zertifikat:** `AUTO_LETS_ENCRYPT=no`, `USE_CUSTOM_SSL=yes`, dann Dateipfade (`CUSTOM_SSL_CERT`,
  `CUSTOM_SSL_KEY`) oder den Inhalt (`CUSTOM_SSL_CERT_PRIORITY=data`, `…_DATA`).

Ohne Weboberfläche, über Umgebungsvariablen:

```sh
MULTISITE=yes
SERVER_NAME=lan.example.org
lan.example.org_USE_TEMPLATE=respawn
lan.example.org_REVERSE_PROXY_HOST=http://respawn-app:8080
lan.example.org_EMAIL_LETS_ENCRYPT=orga@example.org
```

## Respawn einstellen

In der `.env` von Respawn (siehe [Konfiguration](konfiguration.md)):

```sh
APP_COOKIE_SECURE=true
APP_TRUSTED_PROXIES=10.89.0.10      # Adresse von BunkerWeb, wie die App sie sieht
```

- `APP_TRUSTED_PROXIES` **nur auf die Adresse von BunkerWeb** setzen, am besten mit fester Adresse im
  Container-Netz (in der Compose-Datei `ipv4_address`, mit `ip_range` wie in diesem [Beispiel](https.md#was-die-app-vom-proxy-braucht)). Erst dann zählen Anfrage-Protokoll, Sitzungen und
  Login-Sperre den echten Besucher. Nie ein Netz eintragen, aus dem auch Besucher kommen können: Von dort aus lässt
  sich mit dem Header `X-Forwarded-For` jede beliebige Adresse vortäuschen.
- **Prüfe vorher, dass BunkerWeb selbst die echten Adressen sieht.** Steht in seinem Access-Log für alle seine eigene Adresse aus dem Container-Netz, trage nichts ein. Steht sie schon dort, wie es dieses Wiki bis Version `0.7.1` beschrieb, [nimm sie heraus](https.md#unter-app_trusted_proxies-steht-schon-etwas): Sonst kann jeder Besucher
  Respawn mit dem Header `X-Forwarded-For` eine beliebige Adresse vortäuschen, und keine Grenze je Netz greift mehr. So ist es unter rootless Podman, weil die Portweiterleitung des BunkerWeb-Containers alle Adressen ersetzt. Limits und
  Bans von BunkerWeb treffen dann ebenfalls alle zugleich. Abhilfe schafft BunkerWeb direkt auf dem Server (Linux-Paket) statt im Container, mit `REVERSE_PROXY_HOST=http://127.0.0.1:8080` und `APP_PORT=127.0.0.1:8080`. **Ausprobiert haben wir das
  noch nicht.** Danach sieht Respawn die Adresse seines eigenen Containers, weiter mit Schritt 3 unter
  [HTTPS → Sie gehört dem Container `app` selbst](https.md#sie-gehört-dem-container-app-selbst).
- **BunkerWeb auf einem anderen Rechner** als Respawn ist ausprobiert, dort als Container: In seinem Access-Log und bei Respawn standen die echten Adressen der Besucher, und eine vorgetäuschte kam nicht durch.
  Ob BunkerWeb sie sieht, hängt auch hier davon ab, wie sein Container läuft (siehe oben), sieh also zuerst in sein Access-Log. Danach in dieser Reihenfolge:
  1. Beschränke den Port der App mit der Firewall auf den Rechner von BunkerWeb (bei Docker [Schritt 2 hier](https.md#sie-gehört-dem-container-app-selbst) beachten). Von jedem anderen Gerät aus darf `http://<server-ip>:8080` danach nicht mehr antworten.
  2. Sieh im Log von Respawn nach, unter welcher Adresse BunkerWeb ankommt (`client=…` in den Zeilen `request`). Ist es die des Containers `app` selbst, gib ihm zuerst eine feste ([Beispiel](https.md#was-die-app-vom-proxy-braucht)).
  3. Trage erst jetzt genau diese Adresse ein. Vorher könnte jeder, der den Port direkt erreicht, eine beliebige vortäuschen.
- Am Ende [prüfen, ob es stimmt](https.md#prüfen-ob-es-stimmt).
- Den Port der App **nicht** veröffentlichen, solange BunkerWeb im selben Container-Netz läuft (in der Compose-Datei den Block `ports:` des
  Dienstes `app` entfernen), sonst lässt sich BunkerWeb umgehen.
- Unter **Admin → Darstellung** die [öffentliche Adresse](../orga/darstellung.md) auf `https://…` setzen.

## Handgriffe außerhalb des Templates

Diese Einstellungen gelten in BunkerWeb für alle Dienste, ein Template kann sie nicht setzen.

**1. Access-Log ohne Query-String (empfohlen).** Links aus Mails (Adresse bestätigen, Passwort zurücksetzen) und die
Rückwege von PayPal und Discord tragen Einmal-Token in der Adresse. Global setzen:

```sh
LOG_FORMAT=$host $remote_addr - $request_id $bw_log_user [$time_local] "$request_method $uri $server_protocol" $status $body_bytes_sent "$http_referer" "$http_user_agent"
```

**2. Fehlerlog schützen.** nginx schreibt ins Fehlerlog immer die ganze Adresse. Das passiert nur, wenn es etwas zu
melden gibt – eine Regel stört sich an der Anfrage (z. B. fehlender User-Agent) oder die App ist nicht erreichbar –,
dann aber samt Token. Die Token gelten nur einmal und kurz (1 bzw. 48 Stunden); gib den Zugang zu den Logs trotzdem
nur an Personen, denen du die Konten anvertraust.

**3. Audit-Log.** Das Audit-Log von ModSecurity bleibt für Respawn eingeschaltet, auch für Anmeldung und
Zugangsdaten, damit Angriffe dort nachvollziehbar sind. Das Template schreibt nur die Regelmeldungen hinein (keine
Header, also keine Cookies, und keine Inhalte), und Passwort- und Token-Felder prüft keine Regel, sodass keine sie
zitieren kann.

**4. Weiteres.**

- `USE_MODSECURITY_GLOBAL_CRS` auf `no` lassen (Standard): Die Ausnahmen des Templates gelten je Dienst.
- Unter **Podman** muss BunkerWeb den DNS-Server des Container-Netzes kennen, sonst hängen alle Anfragen:
  `DNS_RESOLVERS=<Gateway des Netzes>` (`podman network inspect <netz>`).

## Lanparty-Netz

BunkerWeb zählt Anfragen **je Client-Adresse und Pfad**. Steht der Server außerhalb des LANs, kommt eine ganze Halle
mit **einer** öffentlichen Adresse an: 100 Gäste zählen dann wie ein einziger, sehr fleißiger Besucher. Die
Standardwerte des Templates sind dafür bemessen (rund 100 Gäste). Steht der Server im LAN oder hat jeder Besucher
eine eigene Adresse, darfst du sie im Schritt **Lan party network** enger stellen:

| Einstellung | wofür | Standard (Halle hinter einer Adresse) | Vorschlag bei einer Adresse je Gast |
|---|---|---|---|
| `LIMIT_REQ_RATE` | jeder Pfad ohne eigene Zeile (`/`) | `100r/s` | `20r/s` |
| `LIMIT_REQ_RATE_1` | `/login`, `/register`, `/setup` | `20r/s` | `5r/s` |
| `LIMIT_REQ_RATE_2` | „Passwort vergessen“, Bestätigungsmail erneut | `5r/s` | `2r/s` |
| `LIMIT_REQ_RATE_3` | `/csp-report` | `10r/s` | `2r/s` |
| `LIMIT_CONN_MAX_HTTP1` | gleichzeitige Verbindungen (HTTP/1) | `1000` | `50` |
| `LIMIT_CONN_MAX_HTTP2`, `_HTTP3` | gleichzeitige Streams | `2000` | `200` |
| `BAD_BEHAVIOR_THRESHOLD` | so viele Fehlerantworten in 60 s führen zur Sperre | `300` | `50` |
| `BAD_BEHAVIOR_BAN_TIME` | Dauer der Sperre in Sekunden | `600` | `3600` |

- **Raten immer in Anfragen je Sekunde angeben (`r/s`).** So zählt BunkerWeb: `5r/s` lässt 5 Anfragen auf einmal durch,
  die nächsten bekommen `429`, bis 1 bis 2 Sekunden vergangen sind. Bei gleichmäßigem Verkehr kommt dadurch auf Dauer
  nur etwa die Hälfte des Werts durch. Geh nicht unter `2r/s`: Eine Anmeldung braucht zwei Anfragen (Seite und
  Absenden), mit `1r/s` scheitert schon ein einzelner Gast, dessen Passwortmanager das Formular sofort ausfüllt.
- Diese Raten fangen nur Anfragefluten ab. Gegen das Durchprobieren von Passwörtern, Massenregistrierung und das
  Verschicken vieler Mails schützen die eigenen Grenzen von Respawn (nächste Punkte und
  [Sicherheit](../entwicklung/sicherheit.md)). Sie gelten immer, egal wie hoch die Raten hier stehen.
- Gesperrt wird nach Antworten mit 400, 401, 403, 404, 405 und 444, auch wenn sie von der App kommen. `429`
  (Limit erreicht) zählt absichtlich nicht, sonst würde aus einer kurzen Spitze eine Sperre der ganzen Halle.
- Unabhängig davon sperrt Respawn selbst das Anmelden: nach 5 Fehlversuchen je E-Mail-Adresse und IP und nach 50 je
  IP, jeweils für 10 Minuten, mit eingeschaltetem Keycloak außerdem nach 15 Versuchen je E-Mail-Adresse und IP, für die der Server keine Zeit hatte (nicht in Version `0.7.1`). Hinter einer gemeinsamen Adresse trifft die erste Grenze das Konto in der ganzen Halle und die zweite alle, außer auf
  [bekannten Geräten](../orga/sicherheit.md#bekannte-geräte). Die Limits und Bans von BunkerWeb machen diesen Unterschied nicht.
- Auch die Registrierung hat eine eigene Grenze in Respawn: höchstens 10 neue Konten je Stunde und Client-Adresse
  (IPv6 je /64-Netz). Sie braucht `APP_TRUSTED_PROXIES` – ohne die Variable sieht die App nur die Adresse von BunkerWeb,
  und alle Besucher teilen sich die 10 Konten. BunkerWeb begrenzt die Anfragen je Sekunde (`LIMIT_REQ_RATE_1`),
  Respawn die angelegten Konten je Stunde; beide Grenzen gelten nebeneinander. Stehen alle Gäste hinter einer öffentlichen
  Adresse, lass sie sich **vor der LAN** registrieren (von zu Hause) oder leg die Konten über die Verwaltung an.
- Ebenso höchstens 30-mal je Stunde und Client-Adresse sagt Respawn, ob es zu einer E-Mail-Adresse ein Konto gibt (beim Registrieren und
  beim Ändern der eigenen Adresse zusammen). Auch dafür braucht es `APP_TRUSTED_PROXIES`
  ([Aktive Sperren](../orga/sicherheit.md#aktive-sperren)).
- Die Sperre von BunkerWeb greift mit ein paar Sekunden Verzögerung.
- **Du nutzt das Template schon länger?** Frühere Fassungen gaben drei der Raten je Minute an. Erneuere das Template
  ([in der Weboberfläche](#in-der-weboberfläche) oder [als Plugin-Ordner](#als-plugin-ordner)); Dienste übernehmen die
  neuen Werte von selbst. Raten, die du im Dienst selbst geändert hast, bleiben dabei stehen: Stell sie im Schritt
  **Lan party network** von Hand auf `r/s` um.
- **Sperre von BunkerWeb aufheben:** in der Weboberfläche unter **Bans** oder mit
  `podman exec bunkerweb bwcli unban <ip>` (`bwcli bans` zeigt die Liste). Sperren von Respawn selbst hebst du
  unter **Admin → Sicherheit** auf, siehe [unten](#respawn-sperre-oder-ban-von-bunkerweb).
- **Ohne Internet vor Ort:** `USE_BLACKLIST=no` (die Listen werden aus dem Netz geladen) und ein Zertifikat, das
  lange genug gilt, denn Let's Encrypt braucht zum Erneuern Internet.

## Was das Template einstellt

| Bereich | Einstellung | Warum |
|---|---|---|
| Methoden | `ALLOWED_METHODS=GET\|POST\|HEAD\|DELETE` | Respawn löscht mit `DELETE`; `PUT`, `TRACE` usw. gibt es nicht |
| Größe | `MAX_CLIENT_SIZE=512m` | Mediathek: 10 Bilder zu je 50 MB in einer Anfrage. Alle anderen Anfragen begrenzt die App selbst auf 2 MB |
| Header | `CONTENT_SECURITY_POLICY=` (leer), `KEEP_UPSTREAM_HEADERS=*`, `X_FRAME_OPTIONS=DENY` | Die App setzt ihre Header selbst; eine zweite CSP würde Seiten blockieren |
| Fehlerseiten | `REVERSE_PROXY_INTERCEPT_ERRORS=no` | Besucher sehen die Meldungen der App, nicht die Seiten von BunkerWeb |
| Host | `REVERSE_PROXY_CUSTOM_HOST=$http_host` | Die CSRF-Prüfung vergleicht `Origin` und `Host`, auch bei einem anderen Port als 443 |
| Zeiten | `REVERSE_PROXY_READ_TIMEOUT`, `_SEND_TIMEOUT=300s` | große Uploads über langsame Leitungen |
| Cache | `USE_CLIENT_CACHE=no`, `SERVE_FILES=no` | Die App sagt selbst, was der Browser behalten darf |
| Kompression | `USE_GZIP=yes`, `USE_BROTLI=yes` | spart Bandbreite in der Halle. nginx komprimiert dabei immer auch HTML; das Risiko eines BREACH-Angriffs ist klein (Respawn schreibt keine CSRF-Token in Seiten, das Cookie ist `SameSite=Lax`). Wer es ausschließen will, stellt beides auf `no` |
| Besucherprüfung | `USE_ANTIBOT=no`, `USE_DNSBL=no` | Eine Rätselseite stört App, Rückwege und Push; öffentliche Adressen von Hallen stehen oft auf DNS-Sperrlisten |
| Datenabfluss | `USE_BUNKERNET=no` | BunkerNet meldet blockierte Anfragen samt Feldwerten an die Server von BunkerWeb |
| Firewall | `USE_MODSECURITY=yes`, CRS 4 (Paranoia Level 1) | |
| Firewall, Größe | `MODSECURITY_SEC_REQUEST_BODY_LIMIT=2m`, `…_ACTION=ProcessPartial`, `MODSECURITY_REQ_BODY_NO_FILES_LIMIT=2m` | ModSecurity hält alles, was es liest, mehrfach im Arbeitsspeicher. Es prüft von jeder Anfrage die ersten 2 MB – so viel nimmt die App außerhalb der Upload-Routen überhaupt an – und reicht den Rest durch. Ohne das könnte jeder mit wenigen großen Anfragen BunkerWeb den Speicher nehmen. Uploads prüft die App selbst |
| Firewall, Antworten | `SecResponseBodyAccess Off` | Sonst schneidet BunkerWeb Seiten mittendrin ab, die etwas zeigen, das wie eine durchgesickerte Fehlermeldung aussieht, etwa ein Ticket mit eingefügtem Java-Stacktrace. Respawn zeigt eigene Fehler nie an |
| Firewall, Ausnahmen | `modsec-crs/respawn-exclusions.conf` | Markdown (News, Rundmails, Artikel, Sponsoren, Turnierregeln, Tickets), der Sitzplan-Editor, Passwörter, Geheimnisse und Token werden auf genau ihren Pfaden nicht geprüft; CSP-Berichte und ein eigenes Keycloak unter einer IP-Adresse bekommen eine kleine Ausnahme |
| Audit-Log | `MODSECURITY_SEC_AUDIT_LOG_PARTS=H` | nur Regelmeldungen, keine Header und Inhalte |
| Zertifikat, HSTS | im Assistenten | |

Das Template gilt je Dienst; seine Werte gehen globalen Einstellungen vor. Was du am Dienst selbst änderst, geht dem
Template vor.

Die Fehlerseiten, die BunkerWeb selbst ausliefert (z. B. bei einer blockierten Anfrage), setzen über HTTPS immer
`Strict-Transport-Security` mit `includeSubDomains; preload` – unabhängig von deiner Einstellung unter **HSTS**.

## Nach der Einrichtung prüfen

1. `https://<hostname>/healthz` antwortet mit `ok`.
2. `curl -sI https://<hostname>/ | grep -i -e content-security-policy -e x-frame -e strict-transport` zeigt **genau
   eine** Zeile `content-security-policy`.
3. Abmelden und neu anmelden, ein großes Bild in die Mediathek laden, eine News mit Codeblock speichern und ansehen.
4. Im Log der App (`request … client=…`) und im Access-Log von BunkerWeb steht deine eigene Adresse, nicht die von
   BunkerWeb oder eine interne.
5. `curl -s -o /dev/null -w "%{http_code}\n" "https://<hostname>/news?q=%3Cscript%3Ealert(1)%3C/script%3E"` antwortet
   mit `403`.
6. Die [installierte App](../teilnehmer/app-installieren.md) zeigt „Keine Verbindung“, während der Respawn-Container
   gestoppt ist.

### Respawn-Sperre oder Ban von BunkerWeb?

Beide weisen Besucher ab, wissen aber nichts voneinander. Was der Gast sieht, verrät, wer ihn abweist:

| Anzeichen beim Gast | Wer sperrt | Aufheben |
|---|---|---|
| Seite im Aussehen von Respawn, Meldung wie „Zu viele Fehlversuche“, „sehr viele Versuche, während der Server ausgelastet war“, „zu viele Konten“ oder „zu viele E-Mail-Adressen“ | Respawn | **Admin → Sicherheit → Entsperren** ([Sicherheit](../orga/sicherheit.md)) |
| nüchterne Seite `403 Forbidden` auf jeder Adresse | BunkerWeb (Ban) | `bwcli unban <ip>` |
| nüchterne Seite `429 Too Many Requests`, nach ein paar Sekunden wieder weg | BunkerWeb (Limit) | nicht nötig; Werte im Template prüfen |

Ohne `APP_TRUSTED_PROXIES` sieht Respawn nur die Adresse von BunkerWeb: Dann steht bei jeder Sperre unter
**Admin → Sicherheit** dasselbe Netz, und eine Sperre trifft alle Besucher. Nach genug Anmeldungen steht dort auch der Hinweis
[Gemeinsame Adresse](../orga/sicherheit.md#gemeinsame-adresse).
Ist die Variable gesetzt und der Hinweis rot, stimmt der Eintrag wahrscheinlich nicht ([Schritte](https.md#unter-app_trusted_proxies-steht-schon-etwas)).

## Fehlersuche

**Eine Aktion endet auf der Seite „403 Forbidden“ von BunkerWeb** (bei Aktionen ohne Seitenwechsel passiert scheinbar
nichts):

1. Uhrzeit und Adresse notieren.
2. Im Fehlerlog (`/var/log/bunkerweb/error.log`) die Zeile `ModSecurity: Access denied` zu dieser Zeit suchen. Alle
   Zeilen mit derselben `unique_id` gehören zur Anfrage; sie nennen die Regel (`[id "…"]`) und das Feld
   (``against variable `ARGS:…'``). Nur Zeilen mit `949110` bedeuten: Die Punkte der anderen Regeln haben die Grenze
   erreicht.
3. Ist es ein Fehlalarm, kannst du sofort eine enge eigene Ausnahme anlegen (Custom configs, Typ `modsec-crs`, für den
   Dienst) – nur diese Regel, dieses Feld, dieser Pfad, mit einer ID außerhalb von 7700000–7700999:

   ```
   SecRule REQUEST_FILENAME "@streq /pfad" "id:7800001,phase:1,pass,nolog,ctl:ruleRemoveTargetById=942100;ARGS:feld"
   ```

4. Bitte ein Issue im Repo anlegen, damit die Ausnahme ins Template kommt.

| Anzeichen | Ursache und Abhilfe |
|---|---|
| `429 Too Many Requests` | Limit erreicht, siehe [Lanparty-Netz](#lanparty-netz) |
| `403` auf jeder Seite, auch für harmlose Anfragen | Adresse gesperrt: `bwcli bans`, `bwcli unban <ip>`; Schwelle im Template prüfen |
| `403` beim Speichern einer Adresse mit IP, z. B. `http://192.168.1.10/…` (öffentliche Adresse, [AGPL](../orga/agpl.md)) | Vermutlich hält die Firewall die IP in der Adresse für einen Angriff: einen Namen statt der IP eintragen |
| `502` | BunkerWeb erreicht die App nicht: `REVERSE_PROXY_HOST` und gemeinsames Netz prüfen |
| Anfragen hängen ohne Antwort (Podman) | `DNS_RESOLVERS` fehlt |
| `405` beim Löschen | Der Dienst nutzt das Template nicht, oder `ALLOWED_METHODS` wurde am Dienst überschrieben |
| Template fehlt in der Auswahl (Plugin-Ordner) | Ordner am falschen Ort, nicht beschreibbar oder Scheduler nicht neu gestartet; das Log des Schedulers nennt den Grund |
| Änderungen am Plugin-Ordner greifen nicht | Nur den Scheduler neu starten (siehe [Als Plugin-Ordner](#als-plugin-ordner)) |
| Beim Hochladen „Template ID is required“ oder „Config entries must be objects“ | Falsche Datei: In der Weboberfläche `respawn-ui-template.json` nehmen, siehe [In der Weboberfläche](#in-der-weboberfläche) |
| Beim Speichern „Template respawn already exists“ | Das Template gibt es schon: das vorhandene öffnen und dort die Datei hochladen. Stammt es aus dem Plugin-Ordner, ist es schreibgeschützt; dann den Ordner aktualisieren |
| Beim Speichern „Unknown settings: …“ | Deine BunkerWeb-Version kennt eine Einstellung nicht; das Template ist mit 1.6.19 getestet |

Allgemeine Probleme mit der App: [Fehlersuche](fehlersuche.md).

---

[Zurück zur Übersicht](../README.md)
