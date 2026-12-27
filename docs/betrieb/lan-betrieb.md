# LAN-Betrieb ohne Internet

Auf einer Lanparty gibt es oft kein oder nur schwaches Internet. Respawn braucht im Betrieb
keins – nur zum **Herunterladen der Images**. Diese Seite zeigt, wie du den Server vorher vorbereitest, wie
die Gäste ihn im Netzwerk erreichen und warum die Uhrzeit wichtig ist.

## Inhalt

- [Was braucht Internet – und was nicht?](#was-braucht-internet--und-was-nicht)
- [Weg A: Server vorher mit Internet vorbereiten](#weg-a-server-vorher-mit-internet-vorbereiten)
- [Weg B: Images auf einem anderen Rechner holen und übertragen](#weg-b-images-auf-einem-anderen-rechner-holen-und-übertragen)
- [Erreichbarkeit im LAN](#erreichbarkeit-im-lan)
- [Uhrzeit und Zeitzone](#uhrzeit-und-zeitzone)
- [Checkliste vor der Abreise](#checkliste-vor-der-abreise)

## Was braucht Internet – und was nicht?

**Braucht Internet (nur beim Herunterladen):**

- das App-Image `docker.io/teejaymir/respawn`,
- das Datenbank-Image `docker.io/library/postgres:18-alpine`.

Beide kommen von Docker Hub. Gebaut wird auf dem Server nichts.

**Braucht kein Internet:**

- Der laufende Betrieb. htmx, CSS, JavaScript, Icons und Schriften liefert die App selbst aus – es gibt
  keine Verweise auf CDNs oder externe Schriftdienste. Templates und Migrationen stecken im Programm.
- Ausnahme: Links, die Nutzer selbst eintragen (z. B. Sponsoren-Webseiten oder Links in News),
  funktionieren natürlich nur mit Internet.
- Ausnahme: die optionale [Discord-Anbindung](discord.md). Der Bot, der Rollenabgleich, die
  Turnier-Nachrichten und „Mit Discord verknüpfen“ brauchen Internet auf dem Server. Ohne Internet läuft
  Respawn normal weiter: Der Bot ist offline und verbindet sich neu, sobald das Netz zurück ist; Rollen
  werden dann nachgezogen, wartende Nachrichten nachgeschickt – Turnierstart und nächstes Spiel verfallen nach
  2 Stunden, alle übrigen nach 24 Stunden.
- Ausnahme: das optionale [Web-Push](push.md). Nachrichten laufen über die Push-Dienste von Google, Mozilla, Apple und
  Microsoft – ohne Internet auf Server **und** Handy kommt nichts an. Respawn läuft weiter, die Nachrichten warten und
  verfallen nach 2 bzw. 24 Stunden.
- Ausnahme: der optionale [Mailserver](e-mail.md), wenn er außerhalb des LANs steht. Ohne Verbindung warten
  Mails in der Warteschlange und gehen später raus (Turnierstart und nächstes Spiel verfallen nach 2 Stunden,
  Rundmails nach 48 Stunden, alle übrigen Mails nach 24 Stunden); Bestätigungsmails scheitern sofort mit einer Meldung.
- Ausnahme: das optionale [PayPal](paypal.md). Bezahlen braucht Internet – auf dem Server (Verbindung zur
  PayPal-API) und im Browser der Teilnehmer (Bezahlseite von PayPal). Ohne Internet erscheint der Knopf zwar,
  aber PayPal ist nicht erreichbar, und es wird nichts abgebucht. Vor Ort zahlt man deshalb bar, und die Orga
  setzt den Status in der Teilnehmerliste von Hand auf „bezahlt“
  ([Events](../orga/events.md#status-angemeldet-bezahlt-orga)). Tipp: Online-Zahlung vor dem Event
  anbieten und PayPal vor Ort unter Admin → PayPal ausschalten, wenn es kein Internet gibt.

Daraus folgt: **Images vorher holen, vor Ort kein `pull`.** `podman compose pull` scheitert ohne
Internet. Vor Ort nur `podman compose up -d` verwenden – das nutzt die bereits vorhandenen Images.

**Feste Version statt `latest`:** Trage in `.env` eine feste Version ein (z. B.
`RESPAWN_VERSION=0.7.0`, siehe [Welches Image?](installation.md#welches-image)). Dann weißt du genau,
welche Version auf dem Server liegt, und ein versehentliches `pull` kurz vor der Abreise holt keine
ungeprüfte neue Version.

## Weg A: Server vorher mit Internet vorbereiten

Der einfachste Weg, wenn der Server selbst zur Lanparty mitkommt.

1. Zu Hause mit Internet nach [Installation](installation.md) einrichten – also einmal
   `podman compose up -d` (holt die Images) bzw. bei einem Update `podman compose pull`. Die Images
   liegen danach auf dem Server.
2. Prüfen, dass die Images für den Betrieb vorhanden sind:

   ```sh
   podman images
   ```

   Es müssen mindestens `docker.io/teejaymir/respawn` (mit dem Tag aus `RESPAWN_VERSION`)
   und `docker.io/library/postgres` (Tag `18-alpine`) dabei sein.
3. Ersteinrichtung, Konten und Inhalte schon zu Hause anlegen.
4. Vor Ort: Server anschließen, starten. Mit dem [Autostart](installation.md#automatisch-starten-nach-einem-neustart)
   läuft alles von selbst, sonst im Projektordner:

   ```sh
   podman compose up -d
   ```

## Weg B: Images auf einem anderen Rechner holen und übertragen

Wenn der Server vor Ort steht und nie Internet hat.

**Auf einem Rechner mit Internet** (das App-Image gibt es nur für x86-64; welche Architektur dieser
Rechner hat, spielt beim Holen keine Rolle, der Server muss aber x86-64 sein):

1. Ordner `respawn` mit `compose.yaml` und `.env` anlegen, wie unter
   [Installation](installation.md#installation-mit-podman) (Schritte 2 und 3) beschrieben, und in
   `.env` eine feste Version eintragen, z. B. `RESPAWN_VERSION=0.7.0`.
2. Images holen – die Version wie in `.env`:

   ```sh
   podman pull --arch amd64 docker.io/teejaymir/respawn:0.7.0
   podman pull --arch amd64 docker.io/library/postgres:18-alpine
   ```

3. Beide Images unter ihren Registry-Namen in eine Datei packen:

   ```sh
   podman save -m -o respawn-images.tar docker.io/teejaymir/respawn:0.7.0 docker.io/library/postgres:18-alpine
   ```

   `-m` erlaubt mehrere Images in einer Datei. Die Namen müssen genau so lauten wie in `compose.yaml`
   (Image und Tag aus `.env`), sonst versucht Compose vor Ort, das Image aus dem Internet zu holen.

4. Den Ordner `respawn` (mit `compose.yaml`, `.env`, `respawn-images.tar`) auf einen USB-Stick kopieren.

**Auf dem Server ohne Internet:**

5. Projektordner vom Stick kopieren und hineinwechseln. Images laden:

   ```sh
   podman load -i respawn-images.tar
   ```

   Die Ausgabe nennt `docker.io/teejaymir/respawn:0.7.0` und
   `docker.io/library/postgres:18-alpine`.

6. Starten:

   ```sh
   podman compose up -d
   ```

Mit Docker heißen die Befehle `docker pull --platform linux/amd64 <image>`,
`docker save -o respawn-images.tar <image> <image>` (ohne `-m`) und `docker load -i respawn-images.tar`.
Weg B ist mit Images aus der Registry noch nicht durchgespielt.

**Daten mitnehmen:** Wurde zu Hause schon eine Installation gepflegt, ihre Daten per
[Backup und Restore](backup-und-updates.md) auf den Server vor Ort übertragen.

## Erreichbarkeit im LAN

**Über die IP-Adresse:** Die Adresse des Servers zeigt

```sh
hostname -I
```

Die Gäste öffnen dann `http://<server-ip>:8080`. Damit sich die Adresse nicht ändert, im Router bzw.
DHCP-Server eine feste Adresse für den Server reservieren.

**Über einen Namen:** Schöner ist ein Name wie `http://respawn.lan`. Möglichkeiten:

- Im DNS des LAN-Routers (bzw. DHCP/DNS-Servers der Lanparty) einen Eintrag `respawn.lan` → Server-IP anlegen.
- Viele Linux-Server sind per mDNS (Avahi) unter `<hostname>.local` erreichbar, z. B.
  `http://respawn-server.local:8080`. Das funktioniert nicht auf jedem Gerät zuverlässig.

**Ohne Portnummer:** Damit Gäste `:8080` nicht eintippen müssen, die App auf Port 80 legen –
`APP_PORT=80` in `.env`. Mit rootless Podman muss dafür die Port-Grenze herabgesetzt werden
(siehe [Ports und Firewall](installation.md#ports-und-firewall)). Alternativ ein Reverse Proxy
(siehe [HTTPS](https.md)).

**Limits hinter einer gemeinsamen Adresse:** Steht der Server außerhalb des LANs, sehen er und ein Proxy davor
alle Gäste unter **einer** öffentlichen IP-Adresse. Ratenbegrenzungen und Sperren gelten dann für die ganze Halle
zugleich: Die App selbst sperrt das Anmelden nach 50 Fehlversuchen je Adresse in 10 Minuten, ein Proxy wie
BunkerWeb zählt dazu alle Anfragen zusammen. Dazu [BunkerWeb → Lanparty-Netz](bunkerweb.md#lanparty-netz). Steht
der Server im LAN, hat jeder Gast eine eigene Adresse, solange Respawn sie sieht. Läuft Podman ohne Root-Rechte und öffnen die Gäste
den Port der App direkt, sieht Respawn alle unter derselben Adresse. Dann gelten auch die 50 Fehlversuche und die 10 neuen Konten je
Stunde für alle zusammen. Abhilfe: ein Reverse Proxy direkt auf dem Server und `APP_TRUSTED_PROXIES`, siehe
[HTTPS](https.md#was-die-app-vom-proxy-braucht).

**HTTP oder HTTPS?** Im abgeschlossenen LAN genügt HTTP. Dann muss `APP_COOKIE_SECURE=false`
bleiben, sonst funktioniert die Anmeldung nicht. Wer HTTPS im LAN will, kann bei Caddy ein internes
Zertifikat verwenden (siehe [HTTPS → Caddy](https.md#caddy)); die Gäste sehen dann eine
Zertifikatswarnung.

**Respawn als App auf dem Handy:** Die [App-Installation](../teilnehmer/app-installieren.md) funktioniert nur
über HTTPS mit einem Zertifikat, dem die Handys vertrauen – ein internes Zertifikat reicht dafür nicht. Auf reinem
HTTP arbeitet die Seite ganz normal, nur ohne Installieren-Knopf. Wie du im LAN ein gültiges Zertifikat bekommst
(eigene Domain, DNS-Challenge, lokaler DNS-Eintrag), steht unter
[HTTPS → Respawn als App ermöglichen](https.md#respawn-als-app-ermöglichen).

**Firewall:** Den Port (8080 bzw. 80) freigeben, siehe [Ports und Firewall](installation.md#ports-und-firewall).

## Uhrzeit und Zeitzone

Die **Uhrzeit des Servers** muss stimmen. Sie entscheidet unter anderem,

- ob ein Event als laufend oder kommend angezeigt wird und ob die Anmeldung schon offen ist,
- wann die Anmeldephase eines Turniers endet,
- wann ein Highscore-Turnier endet (die App prüft das jede Minute und beendet es zur festgelegten Zeit),
- wann Anmeldungen ablaufen (nach 30 Tagen).

Ohne Internet kann der Server die Zeit nicht von selbst abgleichen. Prüfen:

```sh
timedatectl status
```

- `System clock synchronized: yes` – alles gut (z. B. weil der Router im LAN einen Zeitserver anbietet).
- Sonst die Zeit von Hand stellen:

  ```sh
  sudo timedatectl set-ntp false
  sudo timedatectl set-time "2026-11-20 18:00:00"
  ```

  Nach der Lanparty mit `sudo timedatectl set-ntp true` den automatischen Abgleich wieder einschalten.

Die **Zeitzone** für Anzeigen und Formulare legt `APP_TIMEZONE` in `.env` fest (Standard
`Europe/Berlin`), unabhängig von der Zeitzone des Servers – die Zeitzonen-Daten stecken im Programm.
Die Zeitstempel im Log stehen dagegen in UTC (`time=…Z`), also im Winter eine Stunde, im Sommer zwei
Stunden vor der deutschen Uhrzeit.

## Checkliste vor der Abreise

- [ ] In `.env` steht eine feste `RESPAWN_VERSION`, und `podman images` zeigt
      `docker.io/teejaymir/respawn` mit diesem Tag und `docker.io/library/postgres:18-alpine`.
- [ ] `podman compose up -d` startet ohne Internet (testweise Netzwerkkabel ziehen).
- [ ] Ersteinrichtung erledigt, Admin-Zugang bekannt.
- [ ] Event, Location und Turniere angelegt.
- [ ] PayPal auf **Live** (nicht Sandbox) oder ausgeschaltet; offene und markierte Zahlungen in der Zahlungsliste geprüft.
- [ ] Aktuelles [Backup](backup-und-updates.md) auf einem zweiten Datenträger.
- [ ] Uhrzeit des Servers stimmt (`timedatectl status`).
- [ ] Feste IP oder Name im LAN geplant, Firewall-Port offen.
- [ ] Soll Respawn als [App](../teilnehmer/app-installieren.md) installierbar sein: HTTPS mit gültigem Zertifikat
      (vorher erneuert), lokaler DNS-Eintrag, `APP_COOKIE_SECURE=true`, siehe [HTTPS](https.md#respawn-als-app-ermöglichen).

---

[Zurück zur Übersicht](../README.md)
