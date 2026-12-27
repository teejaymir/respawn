# E-Mail

Unter **Admin → E-Mail** richtest du den Mailserver ein, über den Respawn Benachrichtigungen und
Bestätigungsmails verschickt, und siehst, welche Mails rausgegangen sind. Was der Server dafür braucht, steht
unter [E-Mail im Betrieb](../betrieb/e-mail.md).

![Admin → E-Mail](../bilder/admin-e-mail.png)

## Inhalt

- [Recht](#recht)
- [Mailserver einrichten](#mailserver-einrichten)
- [Testmail](#testmail)
- [Registrierung mit Bestätigung](#registrierung-mit-bestätigung)
- [Passwort vergessen](#passwort-vergessen)
- [Welche Mails Respawn verschickt](#welche-mails-respawn-verschickt)
- [Nachrichten](#nachrichten)

## Recht

Die Seite braucht das Recht **Mailserver verwalten** (`mail.manage`, Gruppe „E-Mail“). Es ist nach der
Einrichtung **keiner Rolle zugewiesen** – nur Administratoren haben es. Bei Bedarf unter
[Rollen & Rechte](nutzer-und-rollen.md#rollen-und-rechte) vergeben.

Mit dem Recht siehst du die Einstellungen und die [Nachrichten](#nachrichten) und kannst eine
[Testmail](#testmail) senden. **Ändern dürfen die Einstellungen nur Administratoren:** Über den Mailserver
laufen auch die Links aus „Passwort vergessen“. Wer ihn umstellt, könnte sie mitlesen und fremde Konten
übernehmen. Für alle anderen ist das Formular gesperrt. Jede Änderung steht mit dem Konto, das sie gemacht
hat, im Log des Servers.

## Mailserver einrichten

Das können nur Administratoren (siehe [Recht](#recht)).

1. Öffne **Admin → E-Mail**.
2. Trage ein:
   - **Server** – Name des Mailservers, z. B. `smtp.example.org`,
   - **Port** – üblich sind 587 mit STARTTLS, 465 mit SSL/TLS, 25 ohne Verschlüsselung,
   - **Verschlüsselung** – **STARTTLS (Pflicht)**, **SSL/TLS** oder **Keine**. Bei STARTTLS sendet Respawn
     nichts, wenn der Server keine Verschlüsselung anbietet. **Keine** nur für einen Server im eigenen Netz,
     weil Benutzername und Passwort dann unverschlüsselt übertragen werden,
   - **Benutzername** und **Passwort** – leer lassen, wenn der Server ohne Anmeldung annimmt,
   - **Absender-Adresse**, optional **Absender-Name** (z. B. „Respawn“) und **Antwort an** (wohin Antworten
     gehen; leer = an die Absender-Adresse).
3. Setze den Haken **Mailserver aktiv** und klicke auf **Speichern**.

Gut zu wissen:

- Das Passwort wird verschlüsselt gespeichert und nie wieder angezeigt. Unter dem Feld steht nur
  „gespeichert – leer lassen, um es zu behalten“. Mit **Gespeichertes Passwort entfernen** löschst du es.
- Änderst du **Server**, **Port** oder **Verschlüsselung**, verwirft Respawn das gespeicherte Passwort – sonst
  ginge es an einen Server, für den es nie gedacht war, oder unverschlüsselt durchs Netz. Gib es dann neu ein
  (mit Benutzername verlangt das Formular es).
- Ist `APP_SECRET_KEY` nicht gesetzt, weist die Seite darauf hin; dann lässt sich nur ein Server ohne
  Passwort speichern ([Konfiguration](../betrieb/konfiguration.md)).
- Ohne **Mailserver aktiv** geht keine Mail hinaus. Beim Einschalten zählt alles, was gerade läuft, als schon
  angekündigt – es kommt keine Flut von Turnier-Mails mitten im Event.
- Links in Mails brauchen die **öffentliche Adresse** unter [Darstellung](darstellung.md#öffentliche-adresse).

## Testmail

Die Karte **Testmail** schickt mit den **gespeicherten** Einstellungen eine Mail an deine eigene Adresse:
**Testmail an mich senden** klicken (geht auch, solange der Mailserver noch nicht aktiv ist). Darunter steht
der Stand – **Aktiv**, **Ausgeschaltet** oder **Nicht eingerichtet** – und, falls etwas schiefging, der
**Letzte Fehler** mit Zeitpunkt und der Meldung des Mailservers. Nach einem erfolgreichen Versand steht dort
„Kein Fehler seit dem letzten erfolgreichen Versand.“ Bricht jemand die Seite ab, während sie auf den Mailserver wartet,
zählt das nicht als Fehler.

## Registrierung mit Bestätigung

Mit dem Haken **Neue Konten müssen ihre E-Mail-Adresse bestätigen** kann sich, wer sich registriert, erst
anmelden, nachdem er auf den Link in der Bestätigungsmail geklickt hat
([E-Mail-Adresse bestätigen](../teilnehmer/konto.md#e-mail-adresse-bestätigen)).

- Gilt nur, solange der Mailserver aktiv ist.
- Nicht betroffen sind der erste Administrator, von der Orga angelegte Konten und bestehende Konten.
- Wird der Mailserver später ausgeschaltet, bleiben Konten, die noch auf die Bestätigung warten, gesperrt.
  Abhilfe: unter Admin → Nutzer beim Konto **Als bestätigt markieren**
  ([Nutzer und Rollen](nutzer-und-rollen.md#nutzer-anlegen-und-bearbeiten)).
- Gehört eine Standardrolle zum Team, wird bei angebundenem Keycloak auch das Keycloak-Konto erst nach der
  Bestätigung freigeschaltet (siehe [Nutzer und Rollen](nutzer-und-rollen.md#zugang-und-keycloak)).

## Passwort vergessen

Der Link **Passwort vergessen?** auf der Anmeldeseite erscheint nur, wenn der **Mailserver aktiv** ist und unter
Admin → Darstellung die **öffentliche Adresse** eingetragen ist – sonst ließe sich kein gültiger Link
verschicken ([Ablauf für Teilnehmer](../teilnehmer/konto.md#passwort-vergessen)).

- Der Link ist eine Stunde gültig und einmalig. Je Adresse höchstens eine Mail alle 5 Minuten und 5 am Tag,
  je Gerät (IP-Adresse) 20 Anfragen pro Stunde.
- **Der erste Administrator** (aus der Ersteinrichtung) kann sein Passwort nicht per Mail zurücksetzen; er
  ändert es angemeldet unter *Mein Konto*. Gesperrte Konten bekommen ebenfalls keine Mail.
- Nach dem Zurücksetzen sind alle Sitzungen des Kontos beendet, eine unbestätigte Adresse gilt als bestätigt,
  und das Konto bekommt die Mail „Passwort geändert“.

## Welche Mails Respawn verschickt

| Mail | Wann | Wer bekommt sie |
|---|---|---|
| Bestätigung der Adresse | nach der Registrierung (mit Bestätigungspflicht), beim ersten E-Mail-Haken unter *Mein Konto*, auf Anforderung | das Konto selbst |
| Passwort zurücksetzen, Passwort geändert | über **Passwort vergessen?** bzw. nach dem Zurücksetzen | das Konto selbst (direkt, ohne Einstellung) |
| E-Mail-Adresse geändert | jemand ändert unter *Mein Konto* die eigene Adresse, oder ein Team-Mitglied meldet sich zum ersten Mal mit einer in Keycloak geänderten Adresse an (nicht bei einer Änderung durch die Orga) | die bisherige Adresse (direkt, ohne Einstellung) |
| Turnierstart, nächstes Spiel | wie auf Discord ([Turnier-Nachrichten](discord.md#nachrichten)) | Teammitglieder mit **Turniere / E-Mail** (ab Werk aus) |
| Team aufgelöst, Aus Team entfernt, Neuer Kapitän | der Kapitän löst sein Turnier-Team auf, entfernt ein Mitglied oder übergibt das Amt (nicht bei Entfernen durch die Orga); der Handelnde bekommt nichts | die betroffenen Mitglieder mit **Turniere / E-Mail** (ab Werk aus) |
| Support-Tickets | Zuweisung, Antwort des Users, Antwort an den User ([Support](support.md#nachrichten-per-e-mail)) | Beteiligte mit **Support / E-Mail** (ab Werk an) |
| Neues Ticket (Support-Team) | jedes neue Ticket | aktive Konten mit Zugang zur Verwaltung und `support.manage` mit **Neue Tickets (Support-Team) / E-Mail** (ab Werk aus), nicht der Autor |
| Event-Anmeldung | eigene Anmeldung (höchstens eine Mail in 24 Stunden je Event) oder Anmeldung durch die Orga, nicht bei Statuswechseln | das angemeldete Konto mit **Events (Anmeldung, Zahlung, Platzwahl) / E-Mail** (ab Werk an) |
| Zahlung eingegangen | eine PayPal-Zahlung des Eintritts ist abgeschlossen ([PayPal](paypal.md)); bei einer Zahlung für mehrere Personen eine Mail mit allen Personen und der Summe | der Zahler, mit **Events (Anmeldung, Zahlung, Platzwahl) / E-Mail** |
| Dein Eintritt wurde bezahlt | jemand anderes hat den Eintritt der Person per PayPal bezahlt; die Mail nennt den Käufer | jede bezahlte Person außer dem Käufer, gleiche Einstellung |
| Zahlung erstattet | die Orga hat einen PayPal-Eintritt [erstattet](paypal.md#erstatten) oder eingetragen, dass er [in PayPal zurückging](paypal.md#in-paypal-erstattet-eintragen); ging weniger als der Eintritt zurück, nennt die Mail beide Beträge; bei einem anderen Zahler steht dabei, dass das Geld an ihn zurückgeht | die erstattete Person, gleiche Einstellung |
| Erstattung an dich | die Orga hat den Eintritt einer Person, für die du bezahlt hast, erstattet oder als in PayPal erstattet eingetragen, sonst wie oben | der Zahler, gleiche Einstellung |
| Platzwahl geöffnet | die Platzwahl eines Events beginnt („Platzwahl ab“, [Events](events.md#event-anlegen-oder-bearbeiten)); wird der Zeitpunkt verschoben, noch einmal | Bezahlte ohne Platz, mit **Events (Anmeldung, Zahlung, Platzwahl) / E-Mail** |
| Rundmail | die Orga sendet eine [Rundmail](rundmails.md) oder ihr geplanter Zeitpunkt ist da | die Empfänger der Rundmail mit **Rundmails / E-Mail** (ab Werk an) |
| Platz geändert | die Orga weist in der [Platzvergabe](events.md#platzvergabe) einen Platz zu, setzt um, gibt frei oder gibt alle frei – nicht bei der eigenen Wahl; beim Zuweisen und Umsetzen mit dem optionalen **Grund** der Orga | die betroffene Person, mit **Events (Anmeldung, Zahlung, Platzwahl) / E-Mail** |

Die Mail zur Event-Anmeldung nennt Event, Zeitraum, Ort, Status und den Link – sie sagt nicht, wer angemeldet
hat. Die Mails zu Zahlungen nennen Event, Zeitraum, Betrag und den Link. Die Mails zur Platzwahl nennen Event,
Zeitraum, das Ende der Platzwahl bzw. den aktuellen Platz und den Link zum Sitzplan; ändert die Orga einen Platz
mehrmals kurz hintereinander, geht nur die Mail zum letzten Stand hinaus, und „Platzwahl geöffnet“ entfällt,
wenn die Person bis zum Versand schon einen Platz hat. Wird der Mailserver eingeschaltet, während eine Platzwahl
schon läuft, kommt für sie keine Mail mehr (wie bei Turnieren). Für das Thema **Events** gibt es
Mails und [Push-Nachrichten](push.md), aber keine Discord-Nachrichten; **Rundmails** gehen nur per Mail. Alle Benachrichtigungen gehen **nur an bestätigte Adressen** und nur, wenn der Empfänger das Thema unter
*Mein Konto* → [Benachrichtigungen](../teilnehmer/konto.md#benachrichtigungen) nicht abgeschaltet hat. Jede
Mail kommt als Text und als schlichtes HTML, ohne externe Bilder und ohne Tracking.

## Nachrichten

![Admin → E-Mail → Nachrichten](../bilder/admin-e-mail-nachrichten.png)

Der Link **E-Mail-Nachrichten** auf der Seite führt zur Warteschlange der Benachrichtigungen. Oben stehen
**Wartend**, **Gesendet (24 Std.)** und **Verworfen (24 Std.)**, darunter die letzten 50 Mails mit **Zeit**,
**Art** (z. B. „Event-Anmeldung“, „Zahlung eingegangen“, „Team aufgelöst“, „Aus Team entfernt“, „Neuer Kapitän“, „Rundmail“), **Empfänger**, **Betrifft** (Turnier,
Ticket, Event oder Rundmail) und **Stand** (gesendet, wartet mit Zahl der Versuche, verworfen mit Grund). Name und Link unter **Betrifft** stehen nur da, wenn
du die Seite dahinter öffnen darfst (z. B. Rundmails mit `circulars.manage` oder `circulars.send`, dazu immer Zugang zur Verwaltung), sonst nur die Art. Bestätigungsmails für Adressen gehen direkt hinaus und stehen nicht hier.

| Grund für „verworfen“ | Bedeutung |
|---|---|
| zu alt | nicht rechtzeitig versendet – Turnierstart und nächstes Spiel nach 2 Stunden, Änderungen am Team, Tickets und Events nach 24 Stunden, Rundmails nach 48 Stunden |
| überholt | Spiel gespielt, Ticket anders zugewiesen, Beitrag gelöscht oder nicht mehr im Support-Team, nicht mehr angemeldet, Zahlung inzwischen geändert (etwa schon erstattet) … |
| Konto gesperrt oder gelöscht | |
| E-Mail-Adresse nicht bestätigt | |
| Thema per E-Mail vom Empfänger ausgeschaltet | |
| Nachrichtenart ausgeschaltet | |
| vom Mailserver abgelehnt | der Server hat Empfänger oder Mail endgültig abgelehnt |

Ist der Server nicht erreichbar, versucht Respawn es nach 1, 2, 5 und dann alle 10 Minuten erneut. Dabei
probiert jeder Durchlauf (jede Minute) nur die erste fällige Mail; scheitert sie an der Verbindung, einer
Zeitüberschreitung, TLS oder der Anmeldung, warten die übrigen Mails unverändert auf den nächsten Durchlauf.
Discord-Nachrichten gehen in dieser Zeit ganz normal hinaus. Je Durchlauf gehen höchstens 50 Mails raus,
persönliche Benachrichtigungen vor Rundmails. Gesendete und verworfene Einträge verschwinden nach 7 Tagen;
die von Rundmails bleiben für deren [Bericht](rundmails.md#bericht) erhalten.

---

[Zurück zur Übersicht](../README.md)
