# HTTPS mit Reverse Proxy

Respawn selbst spricht nur HTTP. Für HTTPS stellst du einen **Reverse Proxy** davor: Er nimmt
die verschlüsselten Verbindungen der Browser an und leitet sie an die App weiter. Diese Seite zeigt
Beispiele für **Caddy** und **nginx**, verweist auf das Template für **BunkerWeb** und erklärt, worauf die App
dabei angewiesen ist.

## Inhalt

- [Was die App vom Proxy braucht](#was-die-app-vom-proxy-braucht)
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

Dann schickt der Browser das Cookie `respawn_session` nur noch über verschlüsselte Verbindungen. Wichtig:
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
vortäuschen.

**Unter rootless Podman reicht das allein nicht.** Die Portweiterleitung ersetzt die Adresse jeder Verbindung durch die des
Containers `app` selbst. Wer den Port der App direkt erreicht, sieht für sie also aus wie der Proxy auf demselben Server. Gib
den Port deshalb nur lokal frei (`APP_PORT=127.0.0.1:8080`, siehe [Vorbereitung](#vorbereitung)).

Die Adresse von `app` kann sich ändern, wenn die Container neu angelegt werden. Gib dem Dienst `app` deshalb in `compose.yaml`
eine feste (das Netz darf es auf dem Server noch nicht geben), danach `podman compose down` und `podman compose up -d`:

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
```

Caddy setzt den Header automatisch, das nginx-Beispiel enthält bereits
`proxy_set_header X-Forwarded-For`. `X-Forwarded-Proto` braucht die App nicht: Sie erzeugt nur relative
Weiterleitungen (`/admin`) und muss das Schema (`https`) nicht kennen.

WebSockets oder Server-Sent Events nutzt die App nicht; normale HTTP-Weiterleitung genügt.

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
        # zeigt dann die Adresse des Besuchers; X-Forwarded-Proto braucht sie nicht
        proxy_set_header X-Forwarded-For   $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;

        # Zeit für große Uploads: Die App verkleinert jedes Bild, bevor sie antwortet
        proxy_read_timeout 300s;
        proxy_send_timeout 300s;
    }
}
```

Hinweise:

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

## Respawn als App ermöglichen

(Dasselbe HTTPS braucht auch [Web-Push](push.md): Browser erlauben Mitteilungen nur auf sicheren Seiten.)

Respawn lässt sich auf dem Handy als [App installieren](../teilnehmer/app-installieren.md): eigenes Symbol, eigenes
Fenster, Start bei „Meine LAN“, und ohne Verbindung eine eigene Seite statt der Fehlerseite des Browsers. Die
App ist dieselbe Seite; die Teile dafür (`/manifest.webmanifest`, `/sw.js`, `/app-icon/…`, `/offline`) liefert Respawn
von selbst.

**Browser installieren und registrieren Service Worker nur über HTTPS** – mit Ausnahme von `localhost`. Auf
reinem HTTP (so wie in vielen Lanpartys im lokalen Netz) bleibt alles wie bisher: Die Seite funktioniert, nur der
Installieren-Knopf fehlt. Für die App im LAN brauchst du also HTTPS **mit einem Zertifikat, dem die Handys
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
