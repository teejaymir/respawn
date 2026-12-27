# Web-Push

Unter **Admin → Web-Push** schaltest du Push-Nachrichten ein: Benachrichtigungen, die als Mitteilung auf dem Handy
oder im Browser erscheinen – nächstes Spiel, Turnierstart, Antworten auf Tickets, Anmeldung, Zahlung, Platz, neue News. Was der
Server und die Geräte dafür brauchen (HTTPS, Internet), steht unter [Web-Push im Betrieb](../betrieb/push.md).

![Admin → Web-Push](../bilder/admin-push.png)

## Inhalt

- [Recht](#recht)
- [Einschalten](#einschalten)
- [Testnachricht](#testnachricht)
- [Was die Mitglieder sehen](#was-die-mitglieder-sehen)
- [Welche Nachrichten Respawn schickt](#welche-nachrichten-respawn-schickt)
- [Neue News](#neue-news)
- [Neue Schlüssel](#neue-schlüssel)
- [Nachrichten](#nachrichten)

## Recht

Die Seite braucht das Recht **Web-Push verwalten** (`push.manage`, Gruppe „Web-Push“). Es ist nach der
Einrichtung **keiner Rolle zugewiesen** – nur Administratoren haben es, weil Push im Namen der ganzen Seite
sendet. Bei Bedarf unter [Rollen & Rechte](nutzer-und-rollen.md#rollen-und-rechte) vergeben.

## Einschalten

1. Öffne **Admin → Web-Push**. Steht oben der Hinweis zu `APP_SECRET_KEY`, trägt der Betreiber ihn zuerst ein
   ([Konfiguration](../betrieb/konfiguration.md)).
2. Trage einen **Kontakt** ein: `mailto:` mit einer E-Mail-Adresse (`mailto:orga@example.org`) oder eine
   `https://`-Adresse. Die Push-Dienste von Google, Mozilla, Apple und Microsoft können sich damit melden, wenn
   etwas schiefläuft. Der Kontakt geht nur an die Push-Dienste, nicht an die Mitglieder.
3. Setze den Haken **Web-Push aktiv** und klicke auf **Speichern**.

Gut zu wissen:

- Beim ersten Einschalten erzeugt Respawn die Schlüssel, mit denen es sich bei den Push-Diensten ausweist. Du
  siehst sie nicht – die Seite sagt nur, dass sie angelegt sind.
- Einschalten schickt **keine** Nachrichten nach, die vorher fällig waren; es zählt, was ab jetzt passiert (wie
  bei [Discord](discord.md) und [E-Mail](e-mail.md)).
- Ausschalten pausiert den Weg; Geräte und Schlüssel bleiben. Was schon in der Warteschlange stand, geht nach dem
  Wiedereinschalten noch hinaus, wenn es nicht verfallen ist (ebenso bei Discord und E-Mail).

## Testnachricht

**Testnachricht an mich senden** geht an deine eigenen Geräte. Ein Gerät fügst du unter *Mein Konto →
Benachrichtigungen* hinzu ([Konto](../teilnehmer/konto.md#benachrichtigungen)). Die Testnachricht klappt auch
vor dem Einschalten, sobald Kontakt und Schlüssel gespeichert sind.

Der **Status** darunter zeigt, ob Push aktiv ist, wie viele Geräte mit gültiger Anmeldung es insgesamt gibt und den
**letzten Fehler** im technischen Wortlaut (englisch, z. B. `webpush: cannot reach the push service …`). Er verschwindet mit der nächsten erfolgreichen
Zustellung. Ist nur die Adresse eines einzelnen Geräts nicht erreichbar, steht das nicht dort: Es betrifft niemanden sonst.

## Was die Mitglieder sehen

Unter *Mein Konto → Benachrichtigungen* erscheint eine Spalte **Push** und der Block **Push auf deinen Geräten**.
Jedes Mitglied schaltet jedes Gerät einzeln frei (**Auf diesem Gerät aktivieren**, dann die Frage des Browsers
bestätigen) und sieht seine Geräte mit Namen („Chrome (Android)“), Datum und Zeitpunkt der letzten Nachricht.
Bis zu **10 Geräte** je Konto. Ein Gerät gehört zur Anmeldung: Wer sich abmeldet oder wessen Anmeldung abläuft, verliert das Gerät.

Push ist **voreingestellt an** für alle Themen (auch **News**) – wer ein Gerät freischaltet, will Nachrichten. Ohne Gerät gehen keine
Push-Nachrichten hinaus.

## Welche Nachrichten Respawn schickt

Dieselben persönlichen Nachrichten wie per E-Mail, kürzer: Titel und eine Zeile; dazu die News (nur per Push).

| Thema | Nachricht |
|---|---|
| Turniere | Turnier hat begonnen (dringend), Dein nächstes Spiel (dringend), Dein Team wurde aufgelöst, aus dem Team entfernt, neuer Kapitän |
| Support | Ticket zugewiesen, neue Antwort im Ticket, Antwort auf dein Ticket, neues Ticket (nur Support-Team) |
| Events | Du bist angemeldet, Zahlung eingegangen, Dein Eintritt wurde bezahlt, Zahlung erstattet, Erstattung an dich, Platzwahl geöffnet, Dein Platz / Platz freigegeben |
| News | Neue News (an alle Mitglieder mit Gerät) |

Bei Tickets steht nur Nummer und Betreff in der Nachricht, **nie der Text** – eine Mitteilung erscheint auch auf dem
Sperrbildschirm. Ein Tipp auf die Mitteilung öffnet die passende Seite in Respawn.

Dringende Nachrichten (Turnierstart, nächstes Spiel) weisen den Push-Dienst an, auch ein schlafendes Handy zu
wecken. Nachrichten, die zu spät kämen, verfallen wie bei E-Mail: Turnierstart und nächstes Spiel nach
2 Stunden, alle übrigen (auch Änderungen am Team) nach 24.

## Neue News

Das Thema **News** gibt es nur per Push. Wird eine News zum ersten Mal veröffentlicht und ist im Editor
[**Bei Veröffentlichung benachrichtigen**](news.md#bei-veröffentlichung-benachrichtigen) an, bekommen alle
aktiven Konten eine Mitteilung, die mindestens ein Gerät haben und das Thema **News** unter *Mein Konto*
nicht abgeschaltet haben (voreingestellt an). Die Mitteilung heißt **Neue News**, der Text ist der Titel der News
mit einem kurzen Auszug; ein Tipp öffnet die News. Weil die Mitteilung auf dem Sperrbildschirm erscheinen kann,
gehört der Auszug zur News – sie ist öffentlich. News-Nachrichten gehen nach den persönlichen Nachrichten
(nächstes Spiel, Tickets) hinaus und verfallen nach 24 Stunden.

## Neue Schlüssel

**Neue Schlüssel erzeugen** (nach einer Rückfrage) ersetzt das Schlüsselpaar und **entfernt alle Geräte** aller
Mitglieder – ein Abo gilt nur für den Schlüssel, mit dem es angelegt wurde. Jedes Mitglied muss Push danach unter
*Mein Konto* neu freischalten. Das brauchst du nur, wenn der private Schlüssel nicht mehr lesbar ist (roter
Hinweis nach geändertem `APP_SECRET_KEY`) oder in falsche Hände geraten sein könnte.

## Nachrichten

**Admin → Web-Push → Push-Nachrichten** zeigt die Warteschlange: Zähler und die letzten 50 Nachrichten mit Art,
**Empfänger**, **Betrifft** und **Stand**. Worum es geht, steht nur da, wenn du die Seite dahinter öffnen darfst (z. B. News mit
`news.edit`, dazu immer Zugang zur Verwaltung), sonst nur die Art wie „News“. Der Stand ist **gesendet** (der Push-Dienst hat sie von mindestens einem Gerät angenommen), **wartet**
(neuer Versuch) oder **verworfen** mit Grund:

| Grund | Bedeutung |
|---|---|
| zu alt | Die Nachricht konnte nicht rechtzeitig gesendet werden |
| überholt | Spiel gespielt, Paarung geändert, Team wieder geändert, abgemeldet, Zahlung geändert, News zurück auf Entwurf oder Schalter ausgeschaltet … |
| Konto gesperrt oder gelöscht | |
| Thema per Push vom Empfänger ausgeschaltet | |
| kein Gerät (mehr) hinzugefügt | Beim Versand gab es kein Gerät mehr: entfernt, abgemeldet, Anmeldung abgelaufen oder dem Push-Dienst nicht mehr bekannt |
| vom Push-Dienst abgelehnt | Siehe *Letzter Fehler* und [Fehlersuche](../betrieb/push.md#fehlersuche) |

Gesendete und verworfene Einträge verschwinden nach 7 Tagen.

---

[Zurück zur Übersicht](../README.md)
