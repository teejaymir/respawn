# HTTPS mit Reverse Proxy

Respawn selbst spricht nur HTTP. Für HTTPS stellst du einen **Reverse Proxy** davor: Er nimmt
die verschlüsselten Verbindungen der Browser an und leitet sie an die App weiter. Diese Seite zeigt
Beispiele für **Caddy** und **nginx**, verweist auf das Template für **BunkerWeb** und erklärt, worauf die App
dabei angewiesen ist. Ist Respawn aus dem Internet erreichbar, brauchst du HTTPS immer. Ob es sich im LAN lohnt, steht unter
[HTTP oder HTTPS?](lan-betrieb.md#http-oder-https).

## Inhalt

- [Was die App vom Proxy braucht](#was-die-app-vom-proxy-braucht)
- [Wenn Respawn alle unter einer Adresse sieht](#wenn-respawn-alle-unter-einer-adresse-sieht)
- [Vorbereitung](#vorbereitung)
- [Caddy](#caddy)
- [nginx](#nginx)
- [BunkerWeb](#bunkerweb)
- [Sicherheits-Header](#sicherheits-header)
- [Nach der Umstellung prüfen](#nach-der-umstellung-prüfen)
- [Respawn als App ermöglichen](#respawn-als-app-ermöglichen)

## Was die App vom Proxy braucht

**1. Den Host-Header unverändert durchreichen.**
Die App schützt sich gegen Cross-Site-Request-Forgery (CSRF) mit `http.CrossOriginProtection` aus der
Go-Standardbibliothek (eingebunden in `internal/server`). Für jede Anfrage, die etwas ändert
(POST, PUT, DELETE …), prüft sie:

- Schickt der Browser den Header `Sec-Fetch-Site` (alle aktuellen Browser tun das), muss er
  `same-origin` oder `none` lauten. Das hängt nicht vom Proxy ab.
- Fehlt `Sec-Fetch-Site` (ältere Browser, manche Werkzeuge), vergleicht die App den Header `Origin`
  (z. B. `https://respawn.example`) mit dem Header `Host` der Anfrage. Stimmen die Rechnernamen nicht
  überein, lehnt sie die Anfrage mit **403** und der Meldung
  `cross-origin request detected, and/or browser is out of date: Sec-Fetch-Site is missing, and Origin does not match Host`
  ab.

Ein Proxy, der den Host-Header durch die interne Adresse (`127.0.0.1:8080`) ersetzt, würde also
Formulare aus älteren Browsern scheitern lassen. Deshalb: Host-Header **so weitergeben, wie der Browser
ihn geschickt hat**. Caddy tut das von selbst, bei nginx muss man es einstellen.

**2. Das Anmelde-Cookie nur über HTTPS senden.**
Sobald HTTPS läuft, in `.env` setzen:

```sh
APP_COOKIE_SECURE=true
```

Dann schickt der Browser die Cookies von Respawn, auch das der Anmeldung (`respawn_session`), nur noch über verschlüsselte Verbindungen. Wichtig:
Mit `true` funktioniert die Anmeldung über reines HTTP (z. B. `http://<server-ip>:8080`) nicht mehr – der
Browser verwirft das Cookie. Darum gleichzeitig den direkten Zugang sperren (siehe
[Vorbereitung](#vorbereitung)).

**3. Große Uploads zulassen.**
Die Mediathek nimmt bis zu **10 Bilder je Upload** an, jedes höchstens **50 MB**; die App begrenzt eine
Anfrage deshalb auf **501 MB** (`web.MaxUploadBytes`, geprüft in `internal/media` `ParseUploads`). Größere Anfragen
beantwortet sie selbst mit 413 und einer verständlichen Meldung. Der Proxy sollte mindestens so viel
durchlassen, sonst bricht er vorher mit einer eigenen, nichtssagenden Fehlerseite ab. Caddy hat keine
Grenze, nginx erlaubt standardmäßig nur **1 MB**.

**4. `APP_TRUSTED_PROXIES` setzen.**
Die App wertet `X-Forwarded-For` **nur** bei Anfragen aus, die von einem vertrauten Proxy kommen
(`APP_TRUSTED_PROXIES`, siehe [Konfiguration](konfiguration.md)). Setze die Variable **nur auf die Adresse des
Proxys**, damit Login-Sperre, Sitzungsliste und Anfrage-Protokoll den echten Besucher zeigen statt immer den Proxy:

```sh
APP_TRUSTED_PROXIES=10.89.50.10     # Adresse des Proxys, wie die App sie sieht
```

Welche Adresse das ist, steht im Log in der Zeile `request … client=…`, solange die Variable leer ist. Nie ein Netz eintragen,
aus dem auch Besucher kommen können: Von dort aus lässt sich mit dem Header `X-Forwarded-For` jede beliebige Adresse
vortäuschen. **Auch die Adresse des Proxys gehört nur dorthin, wenn er selbst die echten Adressen der Besucher sieht.** Steht in seinem Access-Log für alle seine eigene, wie bei einem Proxy-Container unter Podman ohne Root-Rechte, lies zuerst
[Sie gehört einem Proxy](#sie-gehört-einem-proxy). Am Ende immer [prüfen, ob es stimmt](#prüfen-ob-es-stimmt).

**Unter rootless Podman reicht das allein nicht.** Die Portweiterleitung ersetzt die Adresse jeder Verbindung durch die des
Containers `app` selbst. Wer den Port der App direkt erreicht, sieht für sie also aus wie der Proxy auf demselben Server. Gib
den Port deshalb nur lokal frei (`APP_PORT=127.0.0.1:8080`, siehe [Vorbereitung](#vorbereitung)).

Die Adresse von `app` kann sich bei jedem Neustart ändern. Gib dem Dienst `app` deshalb in `compose.yaml`
eine feste (das Netz darf es auf dem Server noch nicht geben), danach `podman compose down` und `podman compose up -d`. Hängt noch ein
anderer Container in diesem Netz, etwa der Proxy, entferne ihn vorher (`podman compose down` in seinem Ordner) und starte ihn danach wieder.
Anhalten genügt nicht: Dann bleibt das alte Netz bestehen, und `app` startet nicht.

```yaml
services:
  app:
    # … alles andere bleibt
    networks:
      default:
        ipv4_address: 10.89.50.10

networks:
  default:
    ipam:
      config:
        - subnet: 10.89.50.0/24
          ip_range: 10.89.50.128/25   # nur von hier bekommen Container von selbst eine Adresse
```

Lass `ip_range` nicht weg. Ohne die Zeile bekam im Versuch die Datenbank nach einigen Neustarts die feste Adresse, sobald noch ein anderer
Container im Netz hing, und `app` startete nicht mehr (`requested ip address … is already allocated`).

Caddy setzt den Header automatisch, das nginx-Beispiel enthält bereits
`proxy_set_header X-Forwarded-For`. `X-Forwarded-Proto` braucht die App nicht: Sie erzeugt nur relative
Weiterleitungen (`/admin`) und muss das Schema (`https`) nicht kennen.

WebSockets oder Server-Sent Events nutzt die App nicht; normale HTTP-Weiterleitung genügt.

## Wenn Respawn alle unter einer Adresse sieht

Darauf weist [Admin → Sicherheit → Gemeinsame Adresse](../orga/sicherheit.md#gemeinsame-adresse) hin. Ohne den Hinweis erkennst du es im Log: Verschiedene Besucher haben in den Zeilen `request` unter `client` alle dieselbe
Adresse.

**Eine Regel gilt immer:** Unter `APP_TRUSTED_PROXIES` steht nie eine Adresse, unter der Gäste ankommen, weder bei Respawn noch beim Proxy davor. Einzige Ausnahme ist der äußere von [zwei Proxys](#zwei-proxys-hintereinander), sobald der innere dessen Angabe auswertet. Sonst kann jeder Gast mit dem Header `X-Forwarded-For` eine beliebige Adresse vortäuschen, und
keine Grenze je Netz greift mehr.

**Auch wer sich zuerst anmelden darf, hängt daran:** Schicken viele zugleich Anmeldungen ab, bekommt jede Adresse reihum gleich viel. Sehen alle gleich aus, warten alle Gäste zusammen mit dem, der absichtlich sehr viele abschickt. Kann jeder eine beliebige
Adresse vortäuschen, holt er sich so viele Anteile, wie er will.

**Steht dort schon etwas,** kläre zuerst, ob es stimmt ([nächster Abschnitt](#unter-app_trusted_proxies-steht-schon-etwas)).

**Sieh dann nach, wem die Adresse gehört.** Die Adresse eines Containers zeigt `podman inspect <container> | grep IPAddress`, die des Gateways `podman network inspect <netz> | grep gateway`.

### Unter `APP_TRUSTED_PROXIES` steht schon etwas

Ist der Hinweis im Admin-Bereich **rot**, haben sich mindestens 3 Konten unter eingetragenen Adressen angemeldet. Er nennt die häufigste, falsch eingetragen sein kann auch eine andere. Ohne roten Hinweis prüfst du selbst (bis Version
`0.7.1` gibt es ihn nicht):

- Erreichen Gäste den Port der App noch direkt?
- Zeigt das Access-Log des Proxys als Besucher eine Adresse, die dort eingetragen ist oder in einem eingetragenen Netz liegt?

Trifft beides nicht zu und ist der Hinweis nicht rot, lass die Variable stehen. Sonst:

1. **Mach die [Probe](#prüfen-ob-es-stimmt).** Gelingen alle drei Teile, stimmt der Eintrag, und du bist fertig: Die 3 Konten haben sich dann am Server selbst oder am Rechner des Proxys angemeldet.
2. **Sichere das Log,** falls du später nachsehen willst, ob und wann jemand Adressen vorgetäuscht hat: `podman compose logs app > app.log`. Nach Schritt 4 zeigt dieser Befehl es [nicht mehr](fehlersuche.md#wie-groß-das-log-wird).
3. **Schließ die Lücke:**
   - **Sieht der Proxy die Gäste unter verschiedenen Adressen, und nur der Port der App ist noch offen,** dann gib ihn nur noch lokal frei (`APP_PORT=127.0.0.1:8080`) oder beschränke ihn mit der Firewall auf den Proxy. Der Eintrag bleibt.
   - **In jedem anderen Fall, oder wenn du nicht sicher bist,** lösche in `.env` alles hinter `APP_TRUSTED_PROXIES=`. Die Zeile selbst muss stehen bleiben, sonst [startet die App nicht mehr](fehlersuche.md#platzhalter-statt-einstellung).
     Hinter einem Proxy gelten die [Grenzen je Netz](../orga/sicherheit.md#aktive-sperren) danach für alle zusammen, bis er richtig eingetragen ist.
4. **Übernimm es** mit `podman compose up -d --force-recreate`. `podman compose restart` genügt nicht: Der Hinweis wäre weg, die Lücke noch da.
5. **Mach die Probe noch einmal.** Gelingen jetzt alle drei Teile, bist du fertig. Sonst geht es bei dem Abschnitt weiter, zu dem die Adresse im Log gehört.

### Sie gehört dem Container `app` selbst

Dann verdeckt die Portweiterleitung, wer dahinter ist. **Läuft dein Proxy schon als Container,** beginne stattdessen unter [Sie gehört einem Proxy](#sie-gehört-einem-proxy) beim Punkt „Für alle seine eigene“. Sonst halte diese Reihenfolge ein:

1. **Einen Proxy direkt auf dem Server einrichten** ([Caddy](#caddy) oder [nginx](#nginx)), seine Ports in der Firewall öffnen ([Vorbereitung](#vorbereitung)) und von einem anderen Rechner prüfen, dass die Seite darüber erreichbar ist.
   Hast du dort schon einen, vergleiche ihn mit dem Beispiel, bei nginx vor allem die Zeile `X-Forwarded-For`. Belegt die App selbst Port 80, beginne mit Schritt 2. Bleibt ihr
   [bei HTTP](lan-betrieb.md#http-oder-https), genügt dieses Caddyfile, und `APP_COOKIE_SECURE` bleibt `false`:

   ```
   :80 {
   	reverse_proxy 127.0.0.1:8080
   }
   ```

2. **Den Port der App nur noch lokal freigeben:** `APP_PORT=127.0.0.1:8080`, dann `podman compose up -d --force-recreate`. Ab jetzt kommen alle nur noch über den Proxy auf die Seite. Ändert sich dabei der Name in der Adresse und nicht nur der
   Port, müssen sich alle neu anmelden. Prüfe von einem anderen Rechner, dass `http://<server-ip>:8080` nicht mehr antwortet.
   **Haben sich Name oder Port geändert,** trägt ein Administrator sofort danach die neue [öffentliche Adresse](../orga/darstellung.md#öffentliche-adresse) ein. Sonst führen Links in Mails und die Rückkehr von PayPal und Discord ins Leere. Bei
   Discord gehört dann auch die neue [Weiterleitungsadresse](discord.md) ins Developer Portal.
   Läuft der Proxy auf einem **anderen Rechner**, bleibt der Port offen. Beschränke ihn dann mit der Firewall auf genau diesen Rechner. Bei Docker greift ufw dafür [nicht](installation.md#ports-und-firewall), nach dessen Dokumentation gehört die Regel in die
   Kette `DOCKER-USER`. Ausprobiert haben wir das nicht, prüf es also besonders genau.
3. **Dem Container `app` eine feste Adresse geben** ([Beispiel oben](#was-die-app-vom-proxy-braucht)). Ohne sie kann der Eintrag aus Schritt 4 schon nach einem Neustart nicht mehr passen.
4. **Erst jetzt genau diese Adresse** unter `APP_TRUSTED_PROXIES` eintragen und wie in Schritt 2 übernehmen.
5. [Prüfen](#prüfen-ob-es-stimmt).

### Sie gehört dem Gateway des Container-Netzes

Sie endet meist auf `.1` und gehört keinem Container. Dahinter steckt in der Regel ein Proxy direkt auf dem Server, und die Container laufen mit Root-Rechten. Gib den Port nur noch lokal frei (Schritt 2 oben), lege das Netz wie im
[Beispiel oben](#was-die-app-vom-proxy-braucht) mit `subnet` fest, damit die Adresse bleibt, und trage danach die des Gateways ein. Hast du noch keinen Proxy, beginne mit Schritt 1 oben und trage in Schritt 4 die Adresse des
Gateways ein.

### Sie gehört einem Proxy

Gemeint ist ein Proxy in einem anderen Container oder auf einem anderen Rechner. **Sieh zuerst in seinem Access-Log nach, welche Adresse die Besucher dort haben.** Caddy schreibt eines erst mit der Zeile `log` im Block des Hostnamens, die Adresse steht dort unter `remote_ip`.

- **Für alle die eines zweiten Proxys,** oder die Adresse, die Respawn sieht, gehört selbst einem Proxy, der vor einem weiteren steht: weiter unter [Zwei Proxys hintereinander](#zwei-proxys-hintereinander).
- **Andere als seine eigene:** Sorge dafür, dass nur noch er die App erreicht (Port der App nicht veröffentlichen oder mit der Firewall auf ihn beschränken) und dass er die Adresse des Besuchers als `X-Forwarded-For` mitschickt. Caddy tut das von selbst, nginx braucht
  die Zeile aus dem [Beispiel](#nginx). Gib ihm eine feste Adresse und trage danach diese eine ein. Steht in seinem Log für alle die
  Adresse eines Routers oder der Halle, trage den Proxy trotzdem ein, aber nie diese. Weiter geht es dann unter [Router](#sie-gehört-einem-router) oder [öffentlich](#sie-ist-öffentlich).
- **Für alle seine eigene:** Trag nichts ein. Steht seine Adresse schon unter `APP_TRUSTED_PROXIES`, nimm sie heraus. Bei nginx und BunkerWeb gilt sonst, was der Gast selbst als Adresse mitschickt. Läuft der Proxy als Container unter Podman ohne
  Root-Rechte, verdeckt **seine** Portweiterleitung die Gäste. Abhilfe:
  1. Gib den Port der App lokal frei: `APP_PORT=127.0.0.1:8080`. Fehlt beim Dienst `app` der Block `ports:`, nimm ihn aus der [Vorlage](../../deploy/compose.example.yaml) wieder auf.
  2. Lass den Proxy im Netz des Servers laufen: direkt auf dem Server oder als Container mit `network_mode: host` statt `ports:` und `networks:`. Die App erreicht er dann nur noch unter `127.0.0.1:8080`, das muss in seiner Konfiguration stehen. Für die
     Ports 80 und 443 gilt auch dort die [Grenze für rootless Podman](installation.md#ports-und-firewall). BunkerWeb braucht einen [anderen Weg](bunkerweb.md#respawn-einstellen).
  3. Danach sieht Respawn die Adresse des Containers `app`: weiter mit Schritt 3 [oben](#sie-gehört-dem-container-app-selbst).

### Zwei Proxys hintereinander

Der innere Proxy, der Respawn erreicht, sieht alle Besucher unter der Adresse des äußeren. Caddy in der Voreinstellung und unser nginx-Beispiel geben auch nur diese weiter. Dann sieht Respawn alle unter einer Adresse, egal welche der beiden du einträgst.

Halte diese Reihenfolge ein:

1. **Nur der äußere darf den inneren erreichen, und nur der innere den Port der App.** Sonst kommen Gäste am äußeren vorbei. Läuft der innere als Container unter Podman ohne Root-Rechte mit offenem Port, könnte nach Schritt 2 sogar jeder eine beliebige Adresse vortäuschen,
   denn er sieht den äußeren und die Gäste unter derselben Adresse. Dann gilt für ihn zuerst der Punkt „Für alle seine eigene“ [oben](#sie-gehört-einem-proxy).
2. **Der innere muss dem äußeren glauben.** Bei nginx gehört das in den `server`-Block:

   ```nginx
   set_real_ip_from 10.0.0.5;          # Adresse des äußeren Proxys, wie der innere sie sieht
   real_ip_header   X-Forwarded-For;
   ```

   Bei Caddy steht es ganz oben im Caddyfile:

   ```
   {
   	servers {
   		trusted_proxies static 10.0.0.5
   	}
   }
   ```

3. **Der äußere muss die Besucher selbst unterscheiden** und ihre Adresse mitschicken. Für ihn gilt dasselbe wie für einen [einzelnen Proxy](#sie-gehört-einem-proxy).
4. **Trage beide Adressen ein,** mit Komma getrennt: die des inneren, wie Respawn sie sieht (läuft er direkt auf dem Server, ist es die des Containers `app` oder des Gateways), und die des äußeren, wie der innere sie sieht. Steht nur der innere dort, sieht Respawn
   bei Caddy weiter alle unter der Adresse des äußeren.
5. [Prüfen](#prüfen-ob-es-stimmt), auch dass der innere von einem Gerät der Gäste aus nicht direkt antwortet.

Ausprobiert mit nginx 1.31 und Caddy 2.11 als innerem und Caddy als äußerem Proxy, mit BunkerWeb nicht.

### Sie gehört einem Router

Der Router zwischen Gästen und Server ersetzt deren Adressen (NAT). Trage ihn nicht ein, und nimm ihn heraus, wenn er schon dort steht. Abhilfe schafft nur ein anderer Aufbau, zum Beispiel ein WLAN-Router, der nur als Access Point arbeitet, oder der Server im selben Netz wie die Gäste.

### Sie ist öffentlich

Gehört sie dem Internetanschluss der Halle und steht der Server woanders, ist das normal und lässt sich nicht ändern. **Trage sie nie ein,** und nimm sie heraus, wenn sie schon dort steht. Kommen auch Leute, die gerade zu Hause sind, unter genau dieser Adresse an, gehört sie einem Proxy: weiter
unter [Sie gehört einem Proxy](#sie-gehört-einem-proxy).

### Die Adressen der Gäste beginnen alle gleich (IPv6)

Bei IPv6 zählt Respawn alle Adressen mit denselben ersten vier Blöcken zusammen (ein /64-Netz), im LAN also alle Gäste. Der Hinweis im Admin-Bereich erkennt das nicht. Steht der Server im selben Netz wie die Gäste, gib ihnen einen Namen, der nur auf
die IPv4-Adresse des Servers zeigt. Tu das vor der LAN: Unter einem neuen Namen melden sich alle neu an.

### Prüfen, ob es stimmt

1. **Zwei Geräte:** Ruf die Seite von beiden aus auf. Im Log stehen unter `client` zwei verschiedene Adressen, und zwar die der Geräte. Steht für beide dieselbe da:
   - Sie ist **nicht** unter `APP_TRUSTED_PROXIES` eingetragen: Sieh oben nach, wem sie gehört.
   - Sie ist dort eingetragen: Entweder schickt der Proxy `X-Forwarded-For` nicht mit (bei nginx fehlt die Zeile aus dem [Beispiel](#nginx)), oder er sieht selbst alle unter ihr, oder [vor ihm steht noch ein Proxy](#zwei-proxys-hintereinander), oder das Netz der Gäste ist mit eingetragen.
2. **Vortäuschen:** Schick von einem Gerät im Netz der Gäste aus eine erfundene Adresse mit, genau unter der Adresse, die auch die Gäste benutzen (`https://` oder `http://`):

   ```sh
   curl -sS -o /dev/null -H "X-Forwarded-For: 203.0.113.9" https://<dein-hostname>/news
   ```

   Im Log muss dazu eine neue Zeile mit `path=/news` und der Adresse deines Geräts stehen.
   - Steht dort `client=203.0.113.9`, könnte das jeder Gast. Leere `APP_TRUSTED_PROXIES` sofort und beginne von vorn.
   - Fehlt die Zeile, kam die Anfrage nicht an, und die Probe sagt nichts. Bei einem internen Zertifikat hilft `-k`.
3. **Der direkte Weg:** Habt ihr einen Proxy, antwortet `http://<server-ip>:8080` von einem Gerät der Gäste aus nicht. Bei [zwei Proxys](#zwei-proxys-hintereinander) antwortet dort auch der innere nicht.

Dass der Hinweis im Admin-Bereich weg ist, beweist noch nichts: Er braucht nach jedem Neustart erst neue Anmeldungen, der gelbe von 10 verschiedenen Konten, der rote von 3.

## Vorbereitung

1. Der Proxy läuft auf demselben Server. Gib die App dann nur noch lokal frei, damit niemand den Proxy
   umgeht. In `.env`:

   ```sh
   APP_PORT=127.0.0.1:8080
   APP_COOKIE_SECURE=true
   ```

2. Übernehmen:

   ```sh
   podman compose up -d --force-recreate
   ```

3. Firewall: Ports **80** und **443** öffnen, den Port 8080 nicht (mehr) öffnen.

   ```sh
   sudo firewall-cmd --permanent --add-service=http --add-service=https
   sudo firewall-cmd --reload
   ```

   bzw. mit ufw: `sudo ufw allow 80/tcp && sudo ufw allow 443/tcp`.

4. Für ein öffentlich gültiges Zertifikat (Let's Encrypt) braucht der Server einen DNS-Namen, der auf ihn
   zeigt, und Port 80/443 muss aus dem Internet erreichbar sein. Im LAN ohne Internet siehe unten
   „Internes Zertifikat“.

## Caddy

Caddy holt sich Zertifikate von Let's Encrypt selbst und erneuert sie automatisch.

**Installation** (Debian/Ubuntu: Paket `caddy`, Fedora: `sudo dnf install caddy`; sonst
<https://caddyserver.com/docs/install>).

**Konfiguration** `/etc/caddy/Caddyfile`:

```
<dein-hostname> {
	# Weiterleitung an die App; Caddy reicht den Host-Header unverändert durch
	# und setzt keine Größengrenze für Uploads.
	reverse_proxy 127.0.0.1:8080
}
```

Mehr ist nicht nötig. Caddy leitet HTTP automatisch auf HTTPS um.

**Internes Zertifikat** (LAN ohne Internet oder ohne öffentlichen DNS-Namen): Caddy erzeugt dann eine
eigene Zertifizierungsstelle. Die Browser zeigen eine Warnung, bis man deren Stammzertifikat importiert.

```
<dein-hostname> {
	tls internal
	reverse_proxy 127.0.0.1:8080
}
```

**Aktivieren:**

```sh
sudo systemctl reload caddy
sudo journalctl -u caddy -n 50
```

## nginx

nginx braucht ein Zertifikat von außen, z. B. mit `certbot` (Paket `certbot` und
`python3-certbot-nginx`). Die Zeilen mit `# wichtig` sind die, auf die es für Respawn ankommt.

**Konfiguration** `/etc/nginx/conf.d/respawn.conf` (bzw. unter Debian/Ubuntu
`/etc/nginx/sites-available/respawn` mit Link nach `sites-enabled/`):

```nginx
# HTTP → HTTPS umleiten
server {
    listen 80;
    listen [::]:80;
    server_name <dein-hostname>;
    return 301 https://$host$request_uri;
}

server {
    listen 443 ssl;
    listen [::]:443 ssl;
    http2 on;
    server_name <dein-hostname>;

    ssl_certificate     /etc/letsencrypt/live/<dein-hostname>/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/<dein-hostname>/privkey.pem;

    # wichtig: Uploads bis 10 × 50 MB zulassen (die App begrenzt selbst auf 501 MB)
    client_max_body_size 512m;

    location / {
        proxy_pass http://127.0.0.1:8080;

        # wichtig: Host-Header so weitergeben, wie der Browser ihn geschickt hat
        # (inklusive Port). Ohne diese Zeile setzt nginx "127.0.0.1:8080" ein,
        # und die CSRF-Prüfung der App lehnt Formulare älterer Browser ab.
        proxy_set_header Host $http_host;

        # wichtig: Die App liest X-Forwarded-For nur von Proxys aus APP_TRUSTED_PROXIES und
        # zeigt dann die Adresse des Besuchers; X-Forwarded-Proto braucht sie nicht.
        # $remote_addr verwirft, was der Besucher selbst als Adresse mitschickt. Ohne die Zeile reicht nginx genau das weiter
        proxy_set_header X-Forwarded-For   $remote_addr;
        proxy_set_header X-Forwarded-Proto $scheme;

        # Zeit für große Uploads: Die App verkleinert jedes Bild, bevor sie antwortet
        proxy_read_timeout 300s;
        proxy_send_timeout 300s;
    }
}
```

Hinweise:

- Frühere Fassungen dieses Beispiels hatten `$proxy_add_x_forwarded_for` statt `$remote_addr`. Das hängt die Adresse nur an und ist gefährlich, wenn
  nginx [alle unter einer Adresse sieht](#sie-gehört-einem-proxy). Ändere es. Nur wenn vor nginx noch ein Proxy steht, muss nginx dessen Angabe
  auswerten ([Zwei Proxys hintereinander](#zwei-proxys-hintereinander)).
- Ältere nginx-Versionen (vor 1.25.1) kennen `http2 on;` nicht; dort stattdessen
  `listen 443 ssl http2;` schreiben.
- `$http_host` ist der Host-Header des Browsers unverändert. `$host` ginge auch, solange HTTPS auf dem
  Standard-Port 443 läuft – auf einem anderen Port fehlt bei `$host` die Portnummer, und die Prüfung
  schlägt fehl.

**Zertifikat holen und aktivieren:**

```sh
sudo certbot --nginx -d <dein-hostname>
sudo nginx -t
sudo systemctl reload nginx
```

## BunkerWeb

Steht [BunkerWeb](https://www.bunkerweb.io/) (nginx mit Web Application Firewall, Sperren und Limits) vor deinen
Diensten, bringt das Repo dafür das Template `respawn` mit. Es stellt alles ein, was Respawn braucht – die
Standardwerte von BunkerWeb passen an mehreren Stellen nicht. Siehe [BunkerWeb](bunkerweb.md).

## Sicherheits-Header

Die App setzt die Sicherheits-Header selbst: `Content-Security-Policy`, `X-Frame-Options`,
`X-Content-Type-Options: nosniff`, `Referrer-Policy` und `Permissions-Policy`. Der Proxy muss sie
unverändert durchreichen und darf **keine eigene** `Content-Security-Policy` ergänzen, sonst gelten
beide Richtlinien zugleich und können Seiten blockieren.

`Strict-Transport-Security` (HSTS) gehört dagegen in den Proxy, der HTTPS beendet. Es weist Browser
an, die Seite nur noch per HTTPS aufzurufen, und sollte erst gesetzt werden, wenn HTTPS überall
funktioniert, weil Browser den Wert lange merken.

Caddy (im Block des Hostnamens):

```
	header Strict-Transport-Security "max-age=31536000"
```

nginx (im `server`-Block mit `listen 443`):

```
    add_header Strict-Transport-Security "max-age=31536000" always;
```

## Nach der Umstellung prüfen

1. `https://<dein-hostname>/healthz` im Browser oder mit `curl` aufrufen – Antwort `ok`.
2. Abmelden und neu anmelden. Klappt die Anmeldung nicht (man landet wieder auf der Login-Seite), siehe
   [Fehlersuche → Anmeldung klappt nicht](fehlersuche.md#anmeldung-klappt-nicht-cookie-probleme).
3. Im Admin-Bereich ein großes Bild in die Mediathek hochladen.
4. Von einem anderen Rechner prüfen, dass `http://<server-ip>:8080` **nicht** mehr erreichbar ist.
5. [Prüfen, ob es stimmt](#prüfen-ob-es-stimmt): Respawn unterscheidet die Besucher, und niemand kann eine Adresse vortäuschen.

## Respawn als App ermöglichen

(Dasselbe HTTPS braucht auch [Web-Push](push.md): Browser erlauben Mitteilungen nur auf sicheren Seiten.)

Respawn lässt sich auf dem Handy als [App installieren](../teilnehmer/app-installieren.md): eigenes Symbol, eigenes
Fenster, Start bei „Meine LAN“, und ohne Verbindung eine eigene Seite statt der Fehlerseite des Browsers. Die
App ist dieselbe Seite; die Teile dafür (`/manifest.webmanifest`, `/sw.js`, `/app-icon/…`, `/offline`) liefert Respawn
von selbst.

**Browser installieren und registrieren Service Worker nur über HTTPS** – mit Ausnahme von `localhost`. Auf
reinem HTTP (so wie in vielen Lanpartys im lokalen Netz) läuft die Seite ohne Installieren-Knopf, und
[andere im Netz können mitlesen](lan-betrieb.md#http-oder-https). Für die App im LAN brauchst du also HTTPS **mit einem Zertifikat, dem die Handys
vertrauen**:

- **`tls internal` (Caddy) reicht nicht.** Die selbst erzeugte Zertifizierungsstelle kennen die Handys nicht;
  der Browser zeigt eine Warnung und installiert nichts. Das Stammzertifikat auf jedem Gerät zu installieren ist
  für Gäste unrealistisch.
- **Eine eigene Domain mit einem echten Zertifikat** (z. B. von Let's Encrypt) geht auch im LAN, ohne dass
  der Server aus dem Internet erreichbar sein muss – über die **DNS-Challenge**: Die Zertifizierungsstelle prüft
  nicht den Server, sondern einen Eintrag im DNS der Domain, den der Proxy selbst setzt.
  - **Caddy** mit dem Modul des DNS-Anbieters (`xcaddy build --with github.com/caddy-dns/<anbieter>`) und
    `tls { dns <anbieter> … }` im Caddyfile; Anleitung: <https://caddyserver.com/docs/automatic-https#dns-challenge>.
  - **nginx** mit `certbot --manual --preferred-challenges dns` oder einem DNS-Plugin von certbot.
- **Lokaler DNS-Eintrag:** Im DNS des LAN-Routers lässt du den Namen der Domain (z. B. `lan.example.org`) auf die
  LAN-IP des Servers zeigen (siehe [LAN-Betrieb](lan-betrieb.md#erreichbarkeit-im-lan)). Die Gäste rufen dann
  `https://lan.example.org` auf, ganz ohne Portnummer und Warnung.
- **Zertifikat vorher erneuern:** Let's-Encrypt-Zertifikate laufen nach 90 Tagen ab, und die Erneuerung braucht
  Internet. Erneuere es **vor** der Lanparty, solange du online bist; ohne Internet vor Ort bleibt es bis zum
  Ablauf gültig.

Dazu in `.env` `APP_COOKIE_SECURE=true` (siehe oben) und unter **Admin → Darstellung** die
[öffentliche Adresse](../orga/darstellung.md) auf die `https://`-Adresse setzen.

**Prüfen** (Chrome am Rechner, `F12` → *Application*): unter *Manifest* stehen Name, Startseite und zwei Icons
ohne Fehler, unter *Service Workers* ist `/sw.js` als „activated“ eingetragen. Zum Ausprobieren ohne
Zertifikat gilt `http://localhost:8080` als sicherer Kontext.

**Reverse Proxy und die Offline-Seite:** Ist die App nicht erreichbar, antwortet der Proxy selbst mit 502, 503
oder 504. Der Service Worker erkennt das (die App sendet bei jeder Antwort den Header `Respawn-App`, die
Fehlerseite des Proxys nicht) und zeigt die Seite **Keine Verbindung**. Der Proxy darf den Header deshalb weder
entfernen noch selbst an seine Fehlerseiten hängen.

**Favicon:** Das Icon der App ist das Favicon (Admin → Darstellung). Es sollte mindestens 512 × 512 px groß sein;
kleinere werden hochgerechnet.

---

[Zurück zur Übersicht](../README.md)
