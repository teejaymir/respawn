# E-Mail

Unter **Admin → E-Mail** richtest du den Mailserver ein, über den Respawn Benachrichtigungen und
Bestätigungsmails verschickt, und siehst, welche Mails rausgegangen sind. Was der Server dafür braucht, steht
unter [E-Mail im Betrieb](../betrieb/e-mail.md).

![Admin → E-Mail](../bilder/admin-e-mail.png)

## Inhalt

- [Recht](#recht)
- [Mailserver einrichten](#mailserver-einrichten)
- [Testmail](#testmail)
- [Bestätigte E-Mail-Adressen](#bestätigte-e-mail-adressen)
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

## Bestätigte E-Mail-Adressen

Mit dem Haken **E-Mail-Adressen müssen bestätigt werden** zählt eine Adresse, die jemand für das eigene Konto einträgt, erst nach dem Klick auf
den Link in der Mail dorthin:

- **Registrieren:** Vorher kann sich die Person nicht anmelden ([E-Mail-Adresse bestätigen](../teilnehmer/konto.md#e-mail-adresse-bestätigen)).
- **E-Mail ändern** unter *Mein Konto*: Die neue Adresse ist nur vorgemerkt. Bis zum Klick gilt überall die bisherige, beim Anmelden, für
  Benachrichtigungen und bei **Passwort vergessen?** ([E-Mail-Adresse ändern](../teilnehmer/konto.md#e-mail-adresse-ändern)).

Der Haken ist nach der Einrichtung aus. Ohne ihn ist man nach dem Registrieren gleich angemeldet, und eine geänderte Adresse gilt sofort. Beide
gelten dann als unbestätigt und bekommen keine Benachrichtigungen. Bis Version `0.7.1` hieß der Haken **Neue Konten müssen ihre E-Mail-Adresse
bestätigen** und galt nur für die Registrierung.

**Empfohlen, wenn Respawn aus dem Internet erreichbar ist.** Ohne den Haken kann jemand ein Konto mit einer fremden Adresse benutzen. Mit ihm kommt
niemand in ein neues Konto mit fremder Adresse hinein, und Respawn löscht es nach 7 Tagen
([Ausnahmen](nutzer-und-rollen.md#nutzer-anlegen-und-bearbeiten)). Bis dahin ist die Adresse belegt. Wem sie wirklich gehört, der kommt über
**Passwort vergessen?** trotzdem an das Konto, die Adresse gilt danach als bestätigt. Eine nur vorgemerkte Adresse belegt nichts: Mit ihr kann sich
weiter jeder registrieren.

**Der Haken betrifft nicht:**

- Adressen, die die Orga unter Admin → Nutzer einträgt, und die aus der Ersteinrichtung. Sie gelten sofort, aber als unbestätigt.
- Adressen, die ein Team-Mitglied in Keycloak ändert. Respawn übernimmt sie beim nächsten Login.
- Adressen, die schon vorher unbestätigt waren. Sie bleiben, wie sie sind.

**Auf einer LAN ohne Internet** nimm den Haken vorher weg: Dort kommen die Mails nicht an. Niemand Neues könnte sich anmelden und niemand seine
Adresse ändern. Konten, die dann schon warten, bleiben gesperrt, siehe unten. Setze ihn nach der LAN wieder.

- Gilt nur, solange der Mailserver aktiv ist.
- Unter Admin → Darstellung muss die **öffentliche Adresse** eingetragen sein. Fehlt sie, lehnt Respawn neue Registrierungen und
  Adressänderungen ab, denn der Link in der Mail ließe sich nicht bauen.
- Wird der Mailserver später ausgeschaltet oder der Haken entfernt, bleiben Konten, die noch auf die Bestätigung warten, gesperrt.
  Abhilfe: unter Admin → Nutzer beim Konto **Als bestätigt markieren**
  ([Nutzer und Rollen](nutzer-und-rollen.md#nutzer-anlegen-und-bearbeiten)). Eine vorgemerkte Adresse bleibt vorgemerkt, bis ihr Link
  abläuft. Eine neue Änderung gilt dann sofort und macht sie hinfällig.
- Gehört eine Standardrolle zum Team, wird bei angebundenem Keycloak auch das Keycloak-Konto erst nach der
  Bestätigung freigeschaltet (siehe [Nutzer und Rollen](nutzer-und-rollen.md#zugang-und-keycloak)).
- **Eine vorgemerkte Adresse** verfällt nach 48 Stunden, mit **verwerfen**, mit jeder anderen neuen Adresse und mit jedem neuen Passwort, das über
  Respawn gesetzt wird. Ein direkt in Keycloak geändertes Passwort beendet sie nicht. Sperrst du das Konto, ruht sie nur und gilt nach dem
  Entsperren bis zum Ablauf wieder. Ebenso, wenn die Orga dem Konto eine andere Adresse gibt und in dieser Zeit die vorige wieder einträgt. War jemand Fremdes im Konto, setze deshalb auch ein neues Passwort.
- **Kommt die Mail an eine neue Adresse nie an,** hilft **Als bestätigt markieren** allein nicht: Es bestätigt die Adresse, die das Konto gerade
  hat, also die alte. Was dann zu tun ist, steht unter
  [Nutzer und Rollen](nutzer-und-rollen.md#jemand-kann-die-neue-adresse-nicht-bestätigen).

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

### Es kommt keine Passwort-Mail

Die Seite antwortet immer gleich, ob eine Mail hinausgeht oder nicht, sonst verriete sie, wer ein Konto hat. Geh deshalb der Reihe nach vor:

1. **Frag, ob in der letzten Stunde schon eine Mail kam,** auch im Spam-Ordner. Jeder Link gilt eine Stunde, auch wenn danach noch weitere kamen. Klappt er, seid ihr fertig.
2. **Such das Konto unter Admin → Nutzer** und vergleiche die Adresse genau:
   - **Es gibt keins:** Die Person hat sich vertippt, oder es gibt sie nur in Keycloak (siehe unten).
   - **Es ist gesperrt:** Dann kommt nie eine Mail, und auch mit einem neuen Passwort bleibt es gesperrt. Klär zuerst, warum.
   - **Es ist der erste Administrator:** Auch er bekommt nie eine Mail. Weiter mit Schritt 5.
3. **Schick eine [Testmail](#testmail) an dich selbst.** Kommt sie nicht an, liegt es am [Mailserver](../betrieb/e-mail.md#fehlersuche). Bis er wieder geht, hilfst du der Person mit Schritt 5 und 6. Las sie dagegen „Zu viele Anfragen“, war es die Grenze je Netz: Die steht
   unter [Admin → Sicherheit](sicherheit.md#aktive-sperren) und lässt sich dort aufheben.
4. **Klappt die Testmail, zeigt nur das [Log der App](../betrieb/fehlersuche.md#logs-lesen), was mit der Mail der Person geschah.** Wer den Server betreut, sucht dort nach `password reset mail` und der `user_id`. Das ist die Zahl am Ende der Adresse, wenn du das Konto unter
   Admin → Nutzer öffnest. Kommst du nicht an das Log, geh gleich zu Schritt 5.

   | Im Log | Bedeutung |
   |---|---|
   | `password reset mail sent` | Sie ging hinaus. Entweder liegt sie im Spam-Ordner, oder der Anbieter der Person hat sie nicht angenommen: weiter mit Schritt 5 |
   | `password reset mail could not be sent` | Der Mailserver hat sie abgelehnt, `error` nennt den Grund: weiter mit Schritt 5 |
   | `password reset mail refused by the limits`, Grund `last reset mail too recent` | Die letzte ist keine fünf Minuten her: kurz warten und noch einmal anfordern |
   | `password reset mail refused by the limits`, Grund `daily limit of reset mails reached` | Fünf Mails in 24 Stunden sind erreicht: weiter mit Schritt 5. Anfordern kann sie jeder für jede Adresse. Hat die Person das nicht selbst getan, hat es jemand anderes getan, vielleicht mit Absicht |

5. **Vergewissere dich, dass wirklich die Person selbst fragt,** am besten im Gespräch. „Setz mir bitte ein neues Passwort“ ist auch ein Weg, an ein fremdes Konto zu kommen.
6. **Setz unter [Admin → Nutzer](nutzer-und-rollen.md#nutzer-anlegen-und-bearbeiten) ein neues Passwort** und gib es der Person. Steht oben beim Konto **Anmelden erst nach der Bestätigung**, klick danach auf **Als bestätigt markieren**: Anders als der Link aus der
   Mail bestätigt dein neues Passwort die Adresse nicht. Die Person meldet sich an und ändert das Passwort gleich unter *Mein Konto*. Alle Sitzungen des Kontos und alle offenen Links enden damit, eine vorgemerkte neue Adresse ist verworfen.

- **Wer das darf:** Für Schritt 6 brauchst du „Nutzer verwalten“ und mindestens dieselben Rechte, wie das Konto sie hat, für den ersten Administrator also einen anderen Administrator. Testmail („Mailserver verwalten“) und Admin → Sicherheit („Sicherheit verwalten“)
  haben nach der Einrichtung nur Administratoren.
- **Team-Mitglieder mit Keycloak-Konto:** Das neue Passwort gilt auch dort ([Einzelheiten](nutzer-und-rollen.md#zugang-und-keycloak)).
- **Personen, die es nur in Keycloak gibt:** Wer Keycloak betreut, setzt ihnen dort ein Passwort, mit **Temporary** aus. Damit melden sie sich bei Respawn an, wenn ihre Adresse in Keycloak bestätigt ist und
  [unbekannte Keycloak-Nutzer das dürfen](../betrieb/keycloak.md#anmeldung-und-konten).
- **Kommen danach weiter Mails,** die niemand angefordert hat: Sie ändern nichts, solange keiner den Link benutzt. Mehr als fünf am Tag werden es nie.

## Welche Mails Respawn verschickt

| Mail | Wann | Wer bekommt sie |
|---|---|---|
| Bestätigung der Adresse | nach der Registrierung (mit Bestätigungspflicht), beim ersten E-Mail-Haken unter *Mein Konto*, auf Anforderung | das Konto selbst |
| Neue E-Mail-Adresse bestätigen | jemand ändert unter *Mein Konto* die eigene Adresse (nur mit Bestätigungspflicht), oder klickt dort auf **erneut senden** | die neue Adresse (direkt, ohne Einstellung). Die Mail nennt weder das Konto noch die alte Adresse, falls sie bei jemand Fremdem landet |
| Passwort zurücksetzen, Passwort geändert | über **Passwort vergessen?** bzw. nach dem Zurücksetzen | das Konto selbst (direkt, ohne Einstellung) |
| E-Mail-Adresse geändert | jemand hat unter *Mein Konto* die eigene Adresse geändert (mit Bestätigungspflicht erst, wenn die neue bestätigt ist), oder ein Team-Mitglied meldet sich zum ersten Mal mit einer in Keycloak geänderten Adresse an (nicht bei einer Änderung durch die Orga) | die bisherige Adresse (direkt, ohne Einstellung) |
| Zwei-Faktor-Anmeldung eingerichtet, entfernt | jemand richtet unter *Mein Konto* einen Code ein oder entfernt ihn, oder die Orga entfernt ihn unter Admin → Nutzer. Höchstens 10 Mails am Tag | das Konto selbst (direkt, ohne Einstellung) |
| Turnierstart, nächstes Spiel | wie auf Discord ([Turnier-Nachrichten](discord.md#nachrichten)) | Teammitglieder mit **Turniere / E-Mail** (ab Werk aus) |
| Team aufgelöst, Aus Team entfernt, Neuer Kapitän | der Kapitän löst sein Turnier-Team auf, entfernt ein Mitglied oder übergibt das Amt (nicht bei Entfernen durch die Orga); der Handelnde bekommt nichts | die betroffenen Mitglieder mit **Turniere / E-Mail** (ab Werk aus) |
| Support-Tickets | Zuweisung, Antwort des Users, Antwort an den User ([Support](support.md#nachrichten-per-e-mail)) | Beteiligte mit **Support / E-Mail** (ab Werk an) |
| Neues Ticket (Support-Team) | jedes neue Ticket | aktive Konten mit Zugang zur Verwaltung und `support.manage` mit **Neue Tickets (Support-Team) / E-Mail** (ab Werk aus), nicht der Autor |
| Event-Anmeldung | eigene Anmeldung (höchstens eine Mail in 24 Stunden je Event) oder Anmeldung durch die Orga, nicht bei Statuswechseln | das angemeldete Konto mit **Events (Anmeldung, Zahlung, Platzwahl) / E-Mail** (ab Werk an) |
| Zahlung eingegangen | eine PayPal-Zahlung des Eintritts ist abgeschlossen ([PayPal](paypal.md)); bei einer Zahlung für mehrere Personen eine Mail mit allen Personen und der Summe | der Zahler, mit **Events (Anmeldung, Zahlung, Platzwahl) / E-Mail** |
| Dein Eintritt wurde bezahlt | jemand anderes hat den Eintritt der Person per PayPal bezahlt; die Mail nennt den Käufer | jede bezahlte Person außer dem Käufer, gleiche Einstellung |
| Zahlung erstattet | die Orga hat einen PayPal-Eintritt [erstattet](paypal.md#erstatten) oder eingetragen, dass er [in PayPal zurückging](paypal.md#in-paypal-erstattet-eintragen); ging weniger als der Eintritt zurück, nennt die Mail beide Beträge; bei einem anderen Zahler steht dabei, dass das Geld an ihn zurückgeht; ist das Event inzwischen frei, steht dabei, dass die Anmeldung gilt | die erstattete Person, gleiche Einstellung |
| Erstattung an dich | die Orga hat den Eintritt einer Person, für die du bezahlt hast, erstattet oder als in PayPal erstattet eingetragen, sonst wie oben | der Zahler, gleiche Einstellung |
| Platzwahl geöffnet | die Platzwahl eines Events beginnt („Platzwahl ab“, [Events](events.md#event-anlegen-oder-bearbeiten)); wird der Zeitpunkt verschoben, noch einmal | Bezahlte ohne Platz, bei einem Event ohne Eintritt alle Angemeldeten ohne Platz, mit **Events (Anmeldung, Zahlung, Platzwahl) / E-Mail** |
| Rundmail | die Orga sendet eine [Rundmail](rundmails.md) oder ihr geplanter Zeitpunkt ist da | die Empfänger der Rundmail mit **Rundmails / E-Mail** (ab Werk an) |
| Platz geändert | die Orga weist in der [Platzvergabe](events.md#platzvergabe) einen Platz zu, setzt um, gibt frei oder gibt alle frei – nicht bei der eigenen Wahl; beim Zuweisen und Umsetzen mit dem optionalen **Grund** der Orga. Auch wenn ein freies Event [nachträglich Eintritt kostet](events.md#mit-oder-ohne-eintritt) und Angemeldete deshalb ihren Platz verlieren, mit diesem Grund | die betroffene Person, mit **Events (Anmeldung, Zahlung, Platzwahl) / E-Mail** |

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
