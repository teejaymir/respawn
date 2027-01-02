# Respawn – Wiki

Willkommen im Wiki von Respawn. Hier steht, wie man das System benutzt, betreibt und
weiterentwickelt – gegliedert nach Zielgruppe. Such dir unten den Bereich aus, der zu dir passt.

## Was ist Respawn?

Respawn ist eine Web-Anwendung zur Organisation von Lanpartys. Sie läuft auf einem eigenen
Server in Containern (Podman oder Docker) und braucht im Betrieb kein Internet (außer für die optionale
Discord-Anbindung, PayPal und einen Mailserver außerhalb des LANs) – ideal für das Netzwerk vor Ort.

Was Respawn heute kann:

- **Nutzerkonten** mit persönlichen Angaben (Nickname, Name, Anschrift, Geburtsdatum, Clan),
  **Rollen & Rechten** und der **LAN-Card** (RFID-Karte für den Check-in).
- **Events** mit Zeitraum, Teilnehmerlimit, Mindestalter, Anmeldebeginn und Eintritt; Teilnehmer melden sich
  selbst an und ab, die Orga verwaltet den Status (angemeldet, bezahlt, Orga).
- **PayPal** (optional): Teilnehmer bezahlen den Eintritt online und stehen danach automatisch als bezahlt
  in der Liste; die Orga sieht alle Zahlungen und erstattet per Knopf. Respawn muss dafür nicht aus dem
  Internet erreichbar sein.
- **Locations** mit Adresse und Sitzplänen, gezeichnet im **Sitzplan-Editor**.
- **Teamplanung** je Event: Anwesenheitsraster und Schichtplan für das Orga-Team.
- **Check-in-Kasse** für den Einlass: im Vollbild je Event nach Namen suchen oder die LAN-Card scannen, einchecken,
  kassieren, vor Ort anmelden und Angaben korrigieren.
- **Turniere** mit Vorlagen und vielen Modi: Single und Double Elimination, Gruppen mit K.-o.-Runde,
  Schweizer System und Highscore. Teams melden Ergebnisse, die Orga bestätigt.
- **Rundmails:** Mails an Teilnehmer eines Events, das Team, eigene Gruppen oder Rollen – sofort oder zeitlich
  geplant, auch aus einer News, mit Bericht.
- **Inhalte:** News mit Markdown-Editor, Artikel (Impressum, AGB, FAQ …) mit Versionen,
  **Mediathek** und **Bildergalerie**, Teamseite, Sponsoren.
- **Als App installierbar:** Auf dem Handy lässt sich Respawn auf den Startbildschirm legen und startet bei „Meine LAN“;
  ohne Verbindung erscheint eine eigene Seite. Dafür braucht die Lanparty HTTPS mit gültigem Zertifikat.
- **Darstellung:** Seitentitel, öffentliche Adresse, Banner und Favicon lassen sich im Admin-Bereich einstellen;
  Farben, Schriften, Maße und eigene Seiten bringen Themes in einem [Theme-Ordner](betrieb/theme.md) auf dem Server mit.
- **Discord** (optional): Teilnehmer verknüpfen ihr Konto und kommen automatisch auf den Discord-Server,
  Rollen und Nicknames kommen aus Respawn, der Bot schreibt zum Turnierstart und zum nächsten Spiel.
  Dafür braucht der Server Internet.
- **Support-Tickets:** Teilnehmer schreiben Tickets, das Support-Team weist sie zu, antwortet und notiert
  intern; neue Tickets und Antworten meldet auf Wunsch der Discord-Bot oder eine Mail.
- **E-Mail** (optional): Benachrichtigungen zu Turnieren, Tickets, Event-Anmeldungen und Zahlungen per Mail, nur an
  bestätigte Adressen; auf Wunsch zählt eine Adresse erst, wenn sie bestätigt ist, bei der Registrierung und beim Ändern. Unter *Mein Konto* stellt jeder
  ein, worüber und wie er benachrichtigt wird.
- **Web-Push** (optional): dieselben Benachrichtigungen als Mitteilung auf dem Handy oder im Browser, auch bei
  geschlossener Seite; jedes Mitglied schaltet seine Geräte einzeln frei. Dafür braucht die Lanparty HTTPS und
  Internet.

## Für Teilnehmer

Du willst dich anmelden, an einem Event teilnehmen oder bei einem Turnier mitspielen?

- [Konto](teilnehmer/konto.md) – registrieren, anmelden, eigene Angaben, E-Mail und Passwort ändern, Zwei-Faktor-Anmeldung, E-Mail-Adresse bestätigen, Discord verknüpfen, Benachrichtigungen (Turniere, Support, Events (Anmeldung, Zahlung, Platzwahl), Rundmails, News) und Push auf deinen Geräten
- [Events](teilnehmer/events.md) – Events ansehen, anmelden und abmelden, Eintritt per PayPal bezahlen, dein Status
- [Meine LAN](teilnehmer/meine-lan.md) – deine persönliche Übersicht: nächstes Spiel, Platz, Tokens, Schichten, offene Tickets
- [Als App installieren](teilnehmer/app-installieren.md) – Respawn auf den Startbildschirm legen (Android, iPhone, Computer)
- [Turniere](teilnehmer/turniere.md) – Team gründen oder beitreten, Ergebnisse melden, Highscores einreichen
- [Support](teilnehmer/support.md) – Tickets an das Support-Team schreiben, Antworten lesen
- [Teamplanung](teilnehmer/teamplanung.md) – für Mitglieder des Orga-Teams: Anwesenheit und eigene Schichten

## Für Orga & Admins

Du pflegst Inhalte, verwaltest Events oder leitest Turniere?

- [Verwaltung und Admin-Bereich](orga/admin-bereich.md) – Überblick und wie Rechte funktionieren
- [Nutzer und Rollen](orga/nutzer-und-rollen.md) – Nutzer verwalten, Rollen & Rechte, LAN-Card, Zwei-Faktor-Anmeldung entfernen, Nutzer übernehmen
- [News](orga/news.md) – Beiträge schreiben und veröffentlichen
- [Rundmails](orga/rundmails.md) – Mails an viele: Empfänger und Gruppen, Testmail, Senden, Planen, Bericht
- [Artikel](orga/artikel.md) – Impressum, AGB, FAQ; Fußleiste und Menü „Infos“; Versionen
- [Mediathek](orga/mediathek.md) – Bilder hochladen und verwalten
- [Galerie](orga/galerie.md) – Alben aus Mediathek-Bildern
- [Team](orga/team.md) – die öffentliche Teamseite
- [Darstellung](orga/darstellung.md) – Seitentitel, Banner, Favicon, Theme-Ordner
- [Events](orga/events.md) – Events anlegen, Teilnehmer und Status, Mindestalter, Anmeldebeginn, Eintritt, Tokens
- [Check-in](orga/check-in.md) – die Kasse am Einlass: LAN-Card scannen, einchecken, kassieren, vor Ort anmelden
- [Locations](orga/locations.md) – Locations, Sitzpläne und Sitzplan-Editor
- [Teamplanung](orga/teamplanung.md) – Anwesenheitsraster, Schichtarten, Schichten
- [Turniere](orga/turniere.md) – Vorlagen, Turnier anlegen, Anmeldung, Starten, Ergebnisse bestätigen
- [Turniermodi](orga/turniermodi.md) – die Regeln aller Modi im Detail
- [Turnierablauf](orga/turnierablauf.md) – Korrekturen, kampflos werten, Disqualifikation, Zeitplan, Protokoll
- [Sponsoren](orga/sponsoren.md) – Sponsoren und Sponsoring-Stufen
- [Support](orga/support.md) – Tickets zuweisen, beantworten, interne Notizen, Kategorien
- [Discord](orga/discord.md) – Einrichtung unter Admin → Discord, Rollen zuordnen, Abgleich, Nachrichten
- [E-Mail](orga/e-mail.md) – Mailserver unter Admin → E-Mail, Testmail, Bestätigung bei der Registrierung, Nachrichten
- [Web-Push](orga/push.md) – Admin → Web-Push einschalten, Kontakt, Testnachricht, neue Schlüssel, Nachrichten
- [PayPal](orga/paypal.md) – Admin → PayPal, Eintritt, Zahlungsliste und ihre Status, Erstatten, Erstattungen aus dem PayPal-Konto eintragen, Sandbox
- [Sicherheit](orga/sicherheit.md) – Admin → Sicherheit: aktive Sperren aufheben, Vorfälle der letzten 90 Tage
- [Zweiten Faktor verlangen](orga/zwei-faktor-pflicht.md) – Codes für Admin und Verwaltung zur Pflicht machen, wie viele schon einen haben
- [AGPL](orga/agpl.md) – die Lizenz von Respawn und der Link zum Quellcode in der Fußzeile

## Für Betreiber

Du installierst Respawn auf einem Server und hältst ihn am Laufen?

- [Installation](betrieb/installation.md) – Voraussetzungen, Installation mit Podman oder Docker, Ersteinrichtung
- [Konfiguration](betrieb/konfiguration.md) – alle Einstellungen in der Datei `.env`
- [Keycloak](betrieb/keycloak.md) – optionale Anbindung an Keycloak einrichten
- [Discord](betrieb/discord.md) – optionaler Discord-Bot: Developer Portal, Rechte, Betrieb, Fehlersuche
- [E-Mail](betrieb/e-mail.md) – Mailserver, öffentliche Adresse, Absender-Domain, Fehlersuche
- [Web-Push](betrieb/push.md) – HTTPS, Push-Dienste der Browser, Internet, Schlüssel, Fehlersuche
- [PayPal](betrieb/paypal.md) – Zugangsdaten bei PayPal, Netz (nur ausgehend, keine Webhooks), Ticker, Fehlersuche
- [HTTPS](betrieb/https.md) – Reverse Proxy mit Caddy oder nginx
- [BunkerWeb](betrieb/bunkerweb.md) – Template für BunkerWeb: Web Application Firewall, Limits, Zertifikat,
  Fehlersuche
- [Backup und Updates](betrieb/backup-und-updates.md) – Datenbank und Bilder sichern, zurückspielen, neue Version einspielen
- [Theme-Ordner](betrieb/theme.md) – eigene Themes mit Templates, CSS und Schriften einbinden (`THEME_DIR`)
- [LAN-Betrieb](betrieb/lan-betrieb.md) – Betrieb vor Ort ohne Internet
- [Fehlersuche](betrieb/fehlersuche.md) – Logs, Health-Check, typische Fehler und ihre Lösung

## Für Entwickler

Du willst am Code mitarbeiten?

- [Einstieg](entwicklung/einstieg.md) – Dev-Umgebung, Testkonten, Beispieldaten, Befehle
- [Funktionsumfang](entwicklung/funktionsumfang.md) – was es gibt, mit Paket, Recht und Adresse
- [Architektur](entwicklung/architektur.md) – Schichten, Pakete und ihr Zusammenspiel, Middleware, HTMX-Muster
- [Datenbank](entwicklung/datenbank.md) – Migrationen und ihre Regeln
- [Tests](entwicklung/tests.md) – Unit-Tests, Integrationstests, statische Analyse
- [Endpunkte](entwicklung/endpunkte.md) – alle Routen mit Rechten
- [Design](entwicklung/design.md) – CSS-Architektur, Tokens, responsives Verhalten
- [Medien](entwicklung/medien.md) – Bildverarbeitung, Ablage, Verwendungsnachweis
- [Sicherheit](entwicklung/sicherheit.md) – Bedrohungsmodell, Schutzmaßnahmen mit Fundstellen, Prüfung
- [Neues Feature](entwicklung/neues-feature.md) – Checkliste
- [Branching und Releases](entwicklung/branching.md) – Branches, Pull Requests, Releases, Hotfixes, Commit-Nachrichten
- [Container-Image](entwicklung/container-image.md) – Image-Build mit Gitea Actions, Docker Hub, lokal bauen, Runner, Variable und Secrets einrichten
- [Quellcode veröffentlichen](entwicklung/quellcode-veroeffentlichen.md) – wie ein Release nach GitHub kommt und was privat bleibt
- [Dokumentation](entwicklung/dokumentation.md) – Aufbau des Wikis, Stilregeln, Screenshots, Link-Prüfung

Die Projektbeschreibung mit Schnellstart steht in der [README des Projekts](../README.md).
