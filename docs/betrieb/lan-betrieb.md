# LAN-Betrieb ohne Internet

Auf einer Lanparty gibt es oft kein oder nur schwaches Internet. Respawn braucht im Betrieb
keins – nur zum **Herunterladen der Images**. Diese Seite zeigt, wie du den Server vorher vorbereitest, wie
die Gäste ihn im Netzwerk erreichen und warum die Uhrzeit wichtig ist.

## Inhalt

- [Was braucht Internet – und was nicht?](#was-braucht-internet--und-was-nicht)
- [Weg A: Server vorher mit Internet vorbereiten](#weg-a-server-vorher-mit-internet-vorbereiten)
- [Weg B: Images auf einem anderen Rechner holen und übertragen](#weg-b-images-auf-einem-anderen-rechner-holen-und-übertragen)
- [Erreichbarkeit im LAN](#erreichbarkeit-im-lan)
- [HTTP oder HTTPS?](#http-oder-https)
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

**Feste Version statt `latest`:** In `.env` steht eine feste Version (z. B.
`RESPAWN_VERSION=0.8.0`, siehe [Welches Image?](installation.md#welches-image)). Dann weißt du genau,
welche Version auf dem Server liegt, und ein versehentliches `pull` kurz vor der Abreise holt keine
ungeprüfte neue Version.

Steht dort noch `latest`, trage die Version ein, die gerade läuft (Admin → Übersicht, Karte „System“), und führe danach **noch mit Internet** einmal
`podman compose pull` und `podman compose up -d --force-recreate` aus. Sonst liegt das Image nur unter dem Namen `:latest` auf dem Rechner, und vor Ort will Compose es aus dem Internet holen.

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
   `.env` nachsehen, dass eine feste Version eingetragen ist, z. B. `RESPAWN_VERSION=0.8.0`.
2. Images holen – die Version wie in `.env`:

   ```sh
   podman pull --arch amd64 docker.io/teejaymir/respawn:0.8.0
   podman pull --arch amd64 docker.io/library/postgres:18-alpine
   ```

3. Beide Images unter ihren Registry-Namen in eine Datei packen:

   ```sh
   podman save -m -o respawn-images.tar docker.io/teejaymir/respawn:0.8.0 docker.io/library/postgres:18-alpine
   ```

   `-m` erlaubt mehrere Images in einer Datei. Die Namen müssen genau so lauten wie in `compose.yaml`
   (Image und Tag aus `.env`), sonst versucht Compose vor Ort, das Image aus dem Internet zu holen.

4. Den Ordner `respawn` (mit `compose.yaml`, `.env`, `respawn-images.tar`) auf einen USB-Stick kopieren.

**Auf dem Server ohne Internet:**

5. Projektordner vom Stick kopieren und hineinwechseln. Images laden:

   ```sh
   podman load -i respawn-images.tar
   ```

   Die Ausgabe nennt `docker.io/teejaymir/respawn:0.8.0` und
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
zugleich: Die App selbst sperrt das Anmelden nach 50 Fehlversuchen je Adresse in 10 Minuten (außer auf
[Geräten, die sie schon kennt](../orga/sicherheit.md#bekannte-geräte)), einzelne E-Mail-Adressen schon früher
([alle Grenzen](../orga/sicherheit.md#aktive-sperren)), ein Proxy wie
BunkerWeb zählt dazu alle Anfragen zusammen. Dazu [BunkerWeb → Lanparty-Netz](bunkerweb.md#lanparty-netz). Steht
der Server im LAN, hat jeder Gast eine eigene Adresse, solange Respawn sie sieht. Läuft Podman ohne Root-Rechte und öffnen die Gäste
den Port der App direkt, sieht Respawn alle unter derselben Adresse. Dann gelten auch die 50 Fehlversuche und je Stunde
die 10 neuen Konten und die 30 Antworten, ob es zu einer E-Mail-Adresse ein Konto gibt
([alle Grenzen](../orga/sicherheit.md#aktive-sperren)), für alle zusammen. Abhilfe: ein Reverse Proxy direkt auf dem Server und `APP_TRUSTED_PROXIES`, siehe
[HTTPS](https.md#wenn-respawn-alle-unter-einer-adresse-sieht). Admin → Sicherheit [weist darauf hin](../orga/sicherheit.md#gemeinsame-adresse), sobald sich genug Leute angemeldet haben.
Erreichen die Gäste den Server über IPv6, zählt Respawn je /64-Netz, also ebenfalls alle zusammen.

**Vor der LAN einmal anmelden:** Orga, Administratoren und am besten auch die Gäste melden sich vorher auf den Geräten an, die sie mitbringen, unter genau der Adresse, die vor Ort gilt.
Dann kommen sie auch hinein, wenn jemand die Anmeldung sperrt. Wer dort noch angemeldet ist, meldet sich einmal ab und wieder an, wenn die letzte Anmeldung vor dem Update von `0.7.1` war
([Bekannte Geräte](../orga/sicherheit.md#bekannte-geräte)).

**Respawn als App auf dem Handy:** Die [App-Installation](../teilnehmer/app-installieren.md) funktioniert nur
über HTTPS mit einem Zertifikat, dem die Handys vertrauen – ein internes Zertifikat reicht dafür nicht. Auf reinem
HTTP fehlen der Installieren-Knopf, die Offline-Seite und [Web-Push](push.md), und im Netz kann [jemand mitlesen](#http-oder-https). Wie du im LAN ein gültiges Zertifikat bekommst
(eigene Domain, DNS-Challenge, lokaler DNS-Eintrag), steht unter
[HTTPS → Respawn als App ermöglichen](https.md#respawn-als-app-ermöglichen).

**Firewall:** Den Port (8080 bzw. 80) freigeben, siehe [Ports und Firewall](installation.md#ports-und-firewall).

## HTTP oder HTTPS?

Respawn läuft im LAN auch ohne HTTPS. Dann kann aber jeder im selben Netz mit etwas Aufwand mitlesen und Seiten unterwegs verändern:

- **Passwörter** beim Anmelden und die **Sitzung**. Mit ihr handelt man bis zu 30 Tage lang als diese Person, ohne das Passwort zu kennen. Das gilt auch für die Orga und
  für Administratoren.
- **Persönliche Daten:** Name, Geburtsdatum und E-Mail-Adresse an der Check-in-Kasse, Anschriften unter „Mein Konto“ und Admin → Nutzer.
- **Was Administratoren eintragen,** zum Beispiel das Secret von PayPal.
- **QR-Code und Ersatzcodes,** wenn jemand dort die [Zwei-Faktor-Anmeldung](../teilnehmer/konto.md#zwei-faktor-anmeldung) einrichtet oder neue Ersatzcodes holt. Wer mitliest, hat dann auch den zweiten Faktor. Richtet Codes deshalb vorher ein, in einem
  Netz ohne Fremde.

**Für wen lohnt sich HTTPS?**

| Eure LAN | Empfehlung |
|---|---|
| Es sind Leute im Netz, die ihr nicht kennt | HTTPS |
| Ihr benutzt [Keycloak](keycloak.md) | immer HTTPS: Dessen Passwort läuft durch Respawn und öffnet auch andere Apps |
| Kleiner Kreis, alle kennen und vertrauen sich | HTTP genügt |

### Mit HTTPS

Am besten ist eine eigene Domain mit echtem Zertifikat. Das geht auch, wenn der Server nur im LAN steht
([Anleitung](https.md#respawn-als-app-ermöglichen)), und es schützt auch die Gäste. Dazu gehört immer:

- **`APP_COOKIE_SECURE=true`**, sonst schickt der Browser die Sitzung weiter unverschlüsselt mit, sobald jemand die Adresse mit `http://` öffnet.
- **`APP_TRUSTED_PROXIES`**, sonst sieht Respawn alle Gäste unter der Adresse des Proxys, und 50 falsche Passwörter sperren die Anmeldung für alle neuen Geräte in der Halle
  ([einrichten](https.md#was-die-app-vom-proxy-braucht), danach immer [prüfen](https.md#prüfen-ob-es-stimmt)).
- **`APP_PORT=127.0.0.1:8080`**, wenn der Proxy auf demselben Server läuft. Sonst bleibt der Weg am Proxy vorbei offen. Die Anmeldung scheitert dort zwar, das Passwort ging dann aber
  schon unverschlüsselt durchs Netz.
- **Die [öffentliche Adresse](../orga/darstellung.md#öffentliche-adresse)** unter Admin → Darstellung mit `https://`, sonst führen Links in Mails weiter zu `http://`.
- **Die Adresse gleich mit `https://` nennen**, auf Aushängen und in Mails. Wer `http://` eintippt, wird zwar umgeleitet, aber genau diese erste Anfrage lässt sich abfangen.

**Ein internes Zertifikat** (bei Caddy `tls internal`) schützt nur Geräte, auf denen sein Stammzertifikat installiert ist. Alle anderen sehen eine Warnung, und wer sie wegklickt, merkt
nicht, wenn sich jemand dazwischenschaltet. Richtig geschützt sind damit also nur Geräte, die ihr selbst einrichtet, etwa die der Orga. Die Gäste müssen trotzdem über HTTPS und die Warnung
wegklicken, denn mit `APP_COOKIE_SECURE=true` klappt die Anmeldung über HTTP nicht. Gegen bloßes Mitlesen hilft ihnen das. Entferne das Stammzertifikat nach der LAN wieder von den Geräten:
Wer den Schlüssel dazu vom Server kopiert, kann ihnen jede Website vortäuschen.

**Vorher zu Hause ausprobieren.** Ist das Zertifikat abgelaufen oder fehlt der DNS-Eintrag, kommt vor Ort niemand auf die Seite, und ohne Internet lässt sich kein neues Zertifikat holen.
`Strict-Transport-Security` (HSTS) setzt du nur, wenn auch die nächste LAN unter dieser Adresse mit HTTPS läuft: Browser merken es sich lange.

### Wenn ihr bei HTTP bleibt

Lass `APP_COOKIE_SECURE=false`, sonst funktioniert die Anmeldung nicht. Ganz schließen lässt sich das Risiko so nicht, aber verkleinern:

- **Ein Passwort nur für Respawn.** Sagt das auch den Gästen.
- **Orga-Geräte und Kasse in ein eigenes Netz ohne Gäste.** Der Server ist dann mit beiden Netzen verbunden. Orga und Administratoren öffnen Respawn nur aus
  diesem Netz, auch auf dem Handy: Wer schon angemeldet ist, schickt die Sitzung bei jedem Aufruf mit.
- **Zugangsdaten vorher eintragen** (PayPal, Mailserver, Discord), nicht vor Ort.
- **Nach der LAN,** in einem Netz ohne Fremde: Orga und Administratoren melden sich zuerst **ab und neu an** und ändern dann ihr Passwort unter **Mein Konto**. Die Reihenfolge zählt: Das neue
  Passwort beendet nur die anderen Sitzungen. Die, mit der ihr es ändert, bleibt gültig, auch für jemanden, der sie mitgelesen hat.
  Wer vor Ort einen Code eingerichtet oder neue Ersatzcodes geholt hat, entfernt den Code danach und richtet ihn neu ein.
- **Danach nachsehen, ob jemand etwas geändert hat,** vor allem: wer Rollen hat (Admin → Nutzer), was die Rollen dürfen (Admin → Rollen & Rechte), die öffentliche Adresse
  (Admin → Darstellung) und die Zugangsdaten unter Admin → PayPal, E-Mail, Discord und Keycloak. Stimmt etwas nicht, stell es zurück, trag die Zugangsdaten neu ein und melde das betroffene
  Konto unter Admin → Nutzer überall ab. Ein neues Passwort allein nimmt nichts zurück.

## Uhrzeit und Zeitzone

Die **Uhrzeit des Servers** muss stimmen. Sie entscheidet unter anderem,

- ob ein Event als laufend oder kommend angezeigt wird und ob die Anmeldung schon offen ist,
- wann die Anmeldephase eines Turniers endet,
- wann ein Highscore-Turnier endet (die App prüft das jede Minute und beendet es zur festgelegten Zeit),
- wann Anmeldungen ablaufen (nach 30 Tagen),
- ob [Codes aus der App](fehlersuche.md#codes-aus-der-app-werden-abgelehnt) stimmen: Schon eine Minute daneben genügt, und keiner gilt mehr.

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
- [ ] Orga und Administratoren haben sich auf ihren Geräten einmal unter der Adresse angemeldet, die vor Ort gilt ([warum](../orga/sicherheit.md#bekannte-geräte)).
- [ ] Event, Location und Turniere angelegt.
- [ ] Ohne Internet vor Ort: Der Haken **E-Mail-Adressen müssen bestätigt werden** unter Admin → E-Mail ist entfernt, und wer noch auf
      die Bestätigung wartet, ist unter Admin → Nutzer **als bestätigt markiert** ([warum](../orga/e-mail.md#bestätigte-e-mail-adressen)).
- [ ] PayPal auf **Live** (nicht Sandbox) oder ausgeschaltet; offene und markierte Zahlungen in der Zahlungsliste geprüft.
- [ ] Aktuelles [Backup](backup-und-updates.md) auf einem zweiten Datenträger.
- [ ] Uhrzeit des Servers stimmt (`timedatectl status`).
- [ ] Feste IP oder Name im LAN geplant, Firewall-Port offen.
- [ ] Entschieden, ob die LAN [HTTP oder HTTPS](#http-oder-https) benutzt, und das Nötige dafür erledigt.
- [ ] Soll Respawn als [App](../teilnehmer/app-installieren.md) installierbar sein: HTTPS mit gültigem Zertifikat
      (vorher erneuert), lokaler DNS-Eintrag, `APP_COOKIE_SECURE=true`, siehe [HTTPS](https.md#respawn-als-app-ermöglichen).

---

[Zurück zur Übersicht](../README.md)
