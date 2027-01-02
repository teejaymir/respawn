# E-Mail im Betrieb

Respawn kann Benachrichtigungen und Bestätigungsmails per E-Mail verschicken. Dafür braucht es einen
Mailserver, der Mails annimmt und weiterleitet (SMTP). Eingerichtet wird er in der Oberfläche unter
**Admin → E-Mail** ([E-Mail](../orga/e-mail.md)); Umgebungsvariablen gibt es dafür nicht. Diese Seite sagt,
was der Server dafür braucht.

## Inhalt

- [Was du brauchst](#was-du-brauchst)
- [Absender-Domain](#absender-domain)
- [Ohne Internet](#ohne-internet)
- [Fehlersuche](#fehlersuche)
- [Entwicklung: Mailpit](#entwicklung-mailpit)

## Was du brauchst

- **Einen Mailserver mit SMTP-Zugang:** Name, Port und Verschlüsselung – meist Port 587 mit STARTTLS, 465 mit
  SSL/TLS. Ohne Verschlüsselung (Port 25) nur für einen Server im eigenen Netz.
- **Zugangsdaten**, falls der Server eine Anmeldung verlangt. Das Passwort wird mit `APP_SECRET_KEY`
  verschlüsselt gespeichert – ohne den Schlüssel geht nur ein Server ohne Passwort
  ([Konfiguration](konfiguration.md)). Wird der Schlüssel geändert, lässt sich das gespeicherte Passwort nicht
  mehr lesen; Admin → E-Mail weist darauf hin – dann das Passwort neu eintragen.
- **Eine Absender-Adresse**, die der Mailserver für dich versenden darf.
- **Die öffentliche Adresse** unter Admin → Darstellung, so wie Teilnehmer Respawn im Browser öffnen. Daraus
  entstehen die Links in Mails, und Respawn nennt sie dem Mailserver als eigenen Namen. Ohne sie gehen keine
  Bestätigungsmails hinaus, und Benachrichtigungen warten
  ([Darstellung](../orga/darstellung.md#öffentliche-adresse)).
- Der Container muss den Mailserver über das Netz erreichen (ausgehende Verbindung auf den gewählten Port).

Respawn verschickt mit der Go-Standardbibliothek; es kommt kein zusätzlicher Container dazu.

## Absender-Domain

Damit Mails nicht im Spam landen, muss die Domain der Absender-Adresse den Mailserver als Absender erlauben.
Das regeln DNS-Einträge der Domain: **SPF** (welche Server senden dürfen), **DKIM** (Signatur der Mails) und
**DMARC** (was mit Mails passiert, die beides nicht bestehen). Bei einem Mail-Anbieter stehen die nötigen
Werte in dessen Hilfe; Respawn selbst signiert nichts – das übernimmt der Mailserver.

## Ohne Internet

Steht der Mailserver außerhalb des LANs, gehen ohne Internet keine Mails hinaus. Respawn läuft normal weiter:
Benachrichtigungen warten in der Warteschlange und werden nachgeschickt (Turnierstart und nächstes
Spiel verfallen nach 2 Stunden, Rundmails nach 48 Stunden, alle übrigen Mails nach 24 Stunden). Ein Mailserver, der nicht antwortet, hält dabei nichts
auf: Je Durchlauf versucht Respawn nur eine Mail (höchstens 30 Sekunden), und Discord wird unabhängig davon
bedient. Bestätigungsmails schickt Respawn direkt; sie scheitern
sofort mit einer Meldung und lassen sich später neu anfordern. Siehe auch [LAN-Betrieb](lan-betrieb.md).

## Fehlersuche

- **Testmail** unter Admin → E-Mail senden; der **Letzte Fehler** zeigt die Antwort des Mailservers.
- Admin → E-Mail → Nachrichten zeigt je Mail, ob sie gesendet wurde, wartet oder verworfen wurde (mit Grund).
- Im Log stehen Zeilen wie `mail server unavailable, the other mails wait for the next run`,
  `notification mail not sent, trying again later`, `mail server rejected a notification` oder
  `confirmation mail could not be sent` mit der Fehlermeldung.
- Kommt eine Bestätigungsmail nie an, kann die Orga (Recht „Nutzer verwalten“) die Adresse unter Admin → Nutzer
  **Als bestätigt markieren**. Das bestätigt die Adresse, die das Konto gerade hat. Bei einer neuen, die jemand unter *Mein Konto* eingetragen hat und
  die noch vorgemerkt ist, trägt sie die Orga vorher ein
  ([Schritte](../orga/nutzer-und-rollen.md#jemand-kann-die-neue-adresse-nicht-bestätigen)).

## Entwicklung: Mailpit

Im Dev-Stack (`compose.dev.yaml`) fängt der Container **Mailpit** alle Mails ab und zeigt sie unter
http://localhost:8025; nichts verlässt den Rechner. Mailpit ist **nur für die Entwicklung** gedacht, nicht für
den Betrieb. Einzelheiten: [Einstieg](../entwicklung/einstieg.md).

---

[Zurück zur Übersicht](../README.md)
