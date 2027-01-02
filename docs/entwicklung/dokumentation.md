# Dokumentation

Diese Seite beschreibt, wie das Wiki unter `docs/` aufgebaut ist, nach welchen Regeln es geschrieben wird
und wie Screenshots und Links geprüft und erneuert werden.

## Inhalt

- [Aufbau](#aufbau)
- [Stilregeln](#stilregeln)
- [Screenshots neu erzeugen](#screenshots-neu-erzeugen)
- [Link-Prüfung](#link-prüfung)

## Aufbau

| Ort | Inhalt | Zielgruppe |
|---|---|---|
| `README.md` | Kurzbeschreibung, Screenshots, Schnellstart, Wegweiser, Abhängigkeiten | alle |
| `docs/README.md` | Startseite des Wikis mit allen Seiten | alle |
| `docs/teilnehmer/` | Konto, Events, Turniere, Teamplanung aus Sicht der Teilnehmer | Teilnehmer |
| `docs/orga/` | Admin-Bereich und alle Verwaltungsseiten | Orga, Admins |
| `docs/betrieb/` | Installation, Konfiguration, HTTPS, Backup, LAN, Fehlersuche | Betreiber |
| `docs/entwicklung/` | Code, Datenbank, Tests, Endpunkte, Design, Medien | Entwickler |
| `deploy/` | Beispiel-Dateien für den Betrieb (compose, `.env`) | Betreiber |
| `docs/bilder/` | Screenshots (PNG), erzeugt per Skript | – |
| `CLAUDE.md` | Arbeitsanweisungen für Claude Code (gilt auch für Menschen) | Entwickler |
| `.claude/rules/`, `.claude/agents/` | Regeln je Thema und Subagenten für Claude Code | Entwickler |
| `SECURITY.md` | Welche Version Sicherheits-Updates bekommt und wie man eine Lücke meldet; englisch mit deutscher Kurzfassung, GitHub zeigt sie unter „Security“ | alle |
| `CHANGELOG.md` | Änderungen je Version, gepflegt beim Release ([Branching und Releases](branching.md#release-erstellen)) | alle |

Das Wiki ist reines Markdown und lässt sich direkt in Gitea und auf GitHub lesen. Seiten verlinken sich
relativ (`../orga/events.md`); jede Seite endet mit „Zurück zur Übersicht“.

## Stilregeln

- **Sprache:** Inhalte deutsch, klar, ohne Füllwörter. Datei- und Ordnernamen deutsch in Kleinbuchstaben
  ohne Umlaute (`docs/orga/turniere.md`); Bezeichner im Code bleiben englisch.
- **Tauglich für Gitea und GitHub:** nur relative Links (`../betrieb/installation.md`), Bilder relativ (`../bilder/…`),
  keine HTML-Tricks. Jede Seite beginnt mit `# Titel`, einer kurzen Einleitung und – bei langen Seiten –
  einem Inhaltsverzeichnis; unten „Zurück zur Übersicht“.
- **Bedienungs-Texte** nennen Menüpunkte, Knöpfe und Felder genau so wie in der Oberfläche (aus den
  Templates prüfen), Abläufe als nummerierte Schritte, Regeln als kurze Listen; keine Code-Details in den
  Handbüchern – die gehören nach `docs/entwicklung`.
- **Getestet vs. ungetestet:** Beispiele, die nicht echt durchgespielt wurden (z. B. Docker, Reverse
  Proxy), werden im Text nicht als „getestet“ ausgegeben.
- **Screenshots** als PNG mit 1100 px Breite (Desktop) bzw. 390 px (Smartphone, nur wo es etwas zeigt),
  per Skript erzeugt und komprimiert, nicht von Hand; Ablage `docs/bilder/`. Die README zeigt eine Auswahl daraus,
  keine eigenen Bilder.
- Wer ein Feature ändert, pflegt die passende Seite mit (siehe [Neues Feature](neues-feature.md)).

## Screenshots neu erzeugen

```sh
scripts/docs-screenshots.sh
```

Das Skript baut ein frisches System mit Beispieldaten und fotografiert die Seiten:

1. startet eine Wegwerf-Postgres (Container `respawn-docs`, Port 25434),
2. baut die App und startet sie mit Beispieldaten auf `127.0.0.1:18090` – als Doku-Server
   `scripts/docs-screenshots/server`: dieselbe App wie `cmd/server`, aber gegen einen Fake-Discord
   (`internal/discord/discordtest`), damit die Discord-Seiten Inhalt haben, einen Fake-SMTP-Server
   (`internal/mail/mailtest`) und ein Fake-PayPal (`internal/paypal/paypaltest`); Internet, Bot-Token und
   PayPal-Zugangsdaten sind nicht nötig,
3. meldet sich mit curl als Admin, Orga und Teilnehmer an,
4. erzeugt Inhalte: Turniere starten, Ergebnisse eintragen und melden, Highscores, ein Galerie-Album,
   die Discord-Anbindung mit verknüpften Konten und Nachrichten, ein Support-Ticket, den Mailserver,
   PayPal mit echten Zahlungsabläufen gegen den Fake (bezahlt, erstattet, wartend), Zahlungen in den
   übrigen Status, Web-Push mit einem Gerät des Teilnehmers (es wird nie etwas gesendet), ein
   Rundmail-Entwurf mit Empfängerquellen, gesperrte Anmeldungen und Vorfälle (Absender sind Adressen aus den für
   Dokumentation reservierten Bereichen),
5. startet je Nutzer einen Cookie-Proxy (`scripts/docs-screenshots/proxy.py`) und fotografiert die
   Seiten mit [agent-browser](https://github.com/vercel-labs/agent-browser) im Headless-Modus – ein
   Browser in einer eigenen Sitzung für alle Bilder,
6. komprimiert die PNGs nach und kopiert sie nach `docs/bilder/`.

Am Ende (auch bei Fehlern) beendet es alle gestarteten Prozesse, schließt seine Browser-Sitzung, stoppt
den Container und löscht sein Arbeitsverzeichnis. Andere agent-browser-Sitzungen, die Dev-Datenbank und
die Container `respawn-dev_*` werden nie berührt. Ein zweiter Lauf ersetzt die Bilder.

**Voraussetzungen:** `go`, `podman`, `curl`, `python3` und agent-browser mit seinem Browser (Chrome for
Testing):

```sh
npm install -g agent-browser
agent-browser install
```

Fehlt agent-browser, bricht das Skript gleich am Anfang mit diesem Hinweis ab.

**Laufzeit:** gut eine Minute für rund 60 Bilder – der Browser bleibt für alle Screenshots offen.

## Link-Prüfung

```sh
bash scripts/check-docs-links.sh
```

Das Skript prüft in `README.md`, `CLAUDE.md`, `SECURITY.md`, `.claude/rules/`, `.claude/agents/` und allen `docs/**/*.md` jeden relativen
Markdown-Link und jedes Bild:
Die Zieldatei muss existieren. Links auf `http(s)://` und `mailto:` sowie alles in Code-Blöcken und
Inline-Code wird übersprungen. Danach prüft `scripts/check-docs-anchors` (Go, vom Skript aufgerufen) die
Anker: Bei `#abschnitt` und `datei.md#abschnitt` muss die Zielseite eine passende Überschrift haben.
Anker bildet Gitea wie GitHub: Kleinbuchstaben, Satzzeichen fallen weg, jedes Leerzeichen wird zu `-`,
Umlaute bleiben – „Event löschen“ wird zu `#event-löschen`, nicht `#event-loschen`. Kaputte Links und
Anker erscheinen als `Datei:Zeile: Ziel`; dann endet das Skript mit Exit-Code 1. Es läuft auch in
`make lint`.

[Zurück zur Übersicht](../README.md)
