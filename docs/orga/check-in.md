# Check-in am Einlass

Unter **Verwaltung → Check-in** hält die Orga am Eingang fest, wer da ist, und erledigt dort auch Zahlungen,
Anmeldungen vor Ort und falsche Angaben. Dafür brauchst du das Recht **Check-in-Kasse bedienen**
(`events.check_in`), das die Orga standardmäßig hat. Das Recht „Events verwalten“ ist nicht nötig – Helfer
am Einlass brauchen nur „Verwaltung öffnen“ und dieses Recht. Verlangt die Verwaltung [einen zweiten Faktor](zwei-faktor-pflicht.md), brauchen auch sie
einen Code. Lass ihn vor der LAN einrichten und auf jedem Gerät der Kasse einmal anmelden.

## Inhalt

- [Kasse öffnen](#kasse-öffnen)
- [Suchen und LAN-Card scannen](#suchen-und-lan-card-scannen)
- [Schritt für Schritt einchecken](#schritt-für-schritt-einchecken)
- [Check-in zurücknehmen](#check-in-zurücknehmen)
- [Vor Ort anmelden](#vor-ort-anmelden)
- [Angaben korrigieren](#angaben-korrigieren)
- [Interne Notiz](#interne-notiz)
- [Gut zu wissen](#gut-zu-wissen)

## Kasse öffnen

1. Öffne **Verwaltung → Check-in**. Läuft gerade genau ein Event, bist du sofort an dessen Kasse, sonst
   wählst du ein laufendes oder kommendes Event. Beendete Events haben keine Kasse mehr.
2. Die Kasse zeigt die ganze Seite: oben nur den Eventnamen, den Zähler (z. B. „42 von 120 eingecheckt“),
   **Vollbild** und **Beenden**.
3. **Vollbild** blendet auch die Leisten des Browsers aus (Esc beendet es). **Beenden** führt zurück.

![Check-in-Kasse mit Suchfeld und Liste der Angemeldeten](../bilder/check-in-kasse.png)

Mehrere Laptops oder Tablets können gleichzeitig an der Kasse arbeiten. Der Zähler aktualisiert sich alle
30 Sekunden, die Liste bei der nächsten Suche oder Aktion. Wer zweimal eingecheckt wird, behält die erste
Uhrzeit.

Der Zähler nennt, wie viele von den erwarteten Personen da sind: bezahlt und Orga, bei Events ohne Eintritt
alle Angemeldeten.

## Suchen und LAN-Card scannen

Der Cursor steht im Suchfeld. Du kannst sofort tippen oder scannen.

- **Suchen** nach Nickname, Vorname, Nachname oder Clan; die Liste folgt der Eingabe.
- **Person öffnen:** Klicke (oder tippe) auf ihre Zeile oder auf **Öffnen** am Zeilenende. Die Liste führt sonst nichts
  aus – alles passiert in der geöffneten Person, damit am Tablet nichts versehentlich ausgelöst wird.
- **LAN-Card scannen:** Der Kartenleser tippt die Nummer und drückt Enter. Gehört die Karte zu einer
  angemeldeten Person, öffnet sie sich, und der nächste Schritt ist ausgewählt – ein weiteres Enter führt ihn aus.
- **Filtern:** Alle, Noch nicht da, Eingecheckt.

Die Liste ist nach Nickname sortiert und zeigt 50 Personen je Seite. Die Spalte **Check-in** nennt die Uhrzeit,
die Zeile wird dann grün.

Meldet die Liste **Karte unbekannt**, hat noch kein Konto diese Nummer. Such die Person über den Namen,
öffne sie und scanne die Karte im Panel in das Feld **LAN-Card** ([Angaben korrigieren](#angaben-korrigieren)).

## Schritt für Schritt einchecken

In der geöffneten Person steht immer genau ein Knopf: der nächste Schritt. Kein Schritt löst den nächsten
mit aus.

| Die Person ist … | Knopf | Was passiert |
|---|---|---|
| noch nicht angemeldet | **Anmelden** | Status „angemeldet“ ([Vor Ort anmelden](#vor-ort-anmelden)) |
| angemeldet, Event mit Eintritt | **Bezahlt** | Rückfrage mit dem Betrag, dann Status „bezahlt“ |
| bezahlt, Orga oder Event ohne Eintritt | **Einchecken** | Uhrzeit wird festgehalten |
| eingecheckt | **Rückgängig** | siehe [Check-in zurücknehmen](#check-in-zurücknehmen) |

![Check-in-Kasse mit geöffneter Person und dem Knopf für den nächsten Schritt](../bilder/check-in-person.png)

Sind alle Plätze bezahlt, steht vor **Anmelden** und **Bezahlt** der Hinweis „Achtung: Alle Plätze sind
bezahlt (20 / 20).“ über dem Knopf, und die Rückfrage zu **Bezahlt** beginnt mit demselben Satz. Bei einem Event ohne
Eintritt belegt jede Anmeldung einen Platz, dort steht vor **Anmelden** „… sind belegt (20 / 20).“ Gesperrt wird
nichts: Du kannst trotzdem anmelden und kassieren. Vergibt eine andere Kasse den letzten Platz, während du die
Person schon offen hast, meldet es erst der Hinweis nach **Bezahlt**, bei einem Event ohne Eintritt nach **Anmelden**.

Kassiere den Eintritt, bevor du **Bezahlt** bestätigst. Steht **PayPal prüft noch** dabei, ist der Knopf
gesperrt – die Person hat schon gezahlt, kassiere nicht noch einmal. Ausnahmen:
[Eine Zahlung hängt](paypal.md#eine-zahlung-hängt) oder [PayPal kennt die Abbuchung nicht](paypal.md#status-einer-zahlung).
Respawn führt kein Kassenbuch.

Nach **Anmelden** und **Bezahlt** bleibt die Person offen und der nächste Knopf ist ausgewählt: Mit Tastatur
oder Kartenleser reicht ein Enter je Schritt. Nach **Einchecken** schließt sich die Person, und der Cursor steht
im Suchfeld; der alte Text ist markiert, die nächste Eingabe ersetzt ihn.

## Check-in zurücknehmen

Hast du die falsche Person erwischt, öffne sie, klicke auf **Rückgängig** und bestätige die Rückfrage. In dieser
Rückfrage ist **Abbrechen** ausgewählt: Ein Kartenscan kann sie nicht versehentlich bestätigen.

## Vor Ort anmelden

Kommt jemand, der noch nicht angemeldet ist:

1. Suche unter **Vor Ort anmelden** nach Nickname, Name oder E-Mail. (Dieselben Treffer erscheinen auch,
   wenn die Suche oben oder ein Kartenscan niemanden in der Liste findet.)
2. Klicke auf den Treffer. Die Person öffnet sich wie jede andere, zeigt aber nur Name, Alter zum Eventbeginn,
   Clan, LAN-Card und eine vorhandene [interne Notiz](#interne-notiz) – ändern kannst du hier nichts.
3. Klicke auf **Anmelden**, danach geht es wie oben weiter (**Bezahlt**, **Einchecken**).

![Check-in-Kasse mit Treffern unter „Vor Ort anmelden“ und einer noch nicht angemeldeten Person](../bilder/check-in-vor-ort.png)

Die Person bekommt die übliche Anmeldebestätigung. Teilnehmerlimit und Mindestalter halten dich nicht auf,
Respawn warnt aber: beim Limit schon, wenn alle Plätze bezahlt sind (in der geöffneten Person und im Hinweis
nach dem Anmelden), und nach jedem Schritt, sobald mehr Personen bezahlt haben als Plätze da sind. Bei einem Event
ohne Eintritt zählen dafür alle Angemeldeten. Beim Alter
steht ein Zeichen wie **unter 18**. Ein neues Konto legt die Kasse nicht an – dafür muss sich die Person selbst
registrieren oder die Nutzerverwaltung helfen.

## Angaben korrigieren

Eine geöffnete, angemeldete Person zeigt Name, Geburtsdatum mit Alter zum Eventbeginn, Clan, E-Mail,
Status, Sitzplatz, LAN-Card und wann wer sie eingecheckt hat. Darunter korrigierst du **Vorname**, **Nachname**, **Geburtsdatum** und **LAN-Card** und klickst auf
**Speichern**. Vorname, Nachname und Geburtsdatum sind Pflicht; eine Karte gehört immer nur zu einem Konto.
Alles andere an einem Konto ändert die [Nutzerverwaltung](nutzer-und-rollen.md).

Nur ansehen kannst du Konten mit Rechten, die du selbst nicht hast, und alle Konten während einer
[Nutzer-Übernahme](nutzer-und-rollen.md#nutzer-übernehmen).

## Interne Notiz

Hat die Orga zu einem Konto eine [interne Notiz](nutzer-und-rollen.md#interne-notiz) hinterlegt, steht sie
farbig hervorgehoben ganz oben in der geöffneten Person – auch bei Personen, die noch nicht angemeldet sind,
damit ein „nicht einlassen“ vor dem **Anmelden** auffällt. Von einer langen Notiz zeigt die Kasse gut fünf
Zeilen, damit der Knopf für den nächsten Schritt sichtbar bleibt; den Rest erreichst du durch Scrollen in der
Notiz. Schreibe das Wichtigste deshalb nach oben.

Bei angemeldeten Personen änderst du sie unter den Angaben im Feld **Interne Notiz** und klickst auf
**Notiz speichern**. Dafür gelten dieselben Grenzen wie bei [Angaben korrigieren](#angaben-korrigieren). Die
Liste der Kasse zeigt die Notiz nicht, und die Person selbst sieht sie nie.

## Gut zu wissen

- **Events ohne Eintritt:** Der Status bleibt beim Einchecken „angemeldet“, und das genügt auch für Platzwahl und
  Turniere ([Mit oder ohne Eintritt](events.md#mit-oder-ohne-eintritt)).
- **Teilnehmer sehen den Check-in nicht** und bekommen dazu keine Nachricht.
- **Abmelden entfernt den Check-in** mit der Anmeldung. Ein anderer Status ändert ihn nicht.
- **Die Kasse schließt mit dem Event.** Ist das Ende erreicht, lädt sich eine offene Kasse binnen 30 Sekunden neu und
  zeigt nur noch einen Hinweis; auch ein Klick davor ändert nichts mehr. Den Status einer Anmeldung änderst du danach in
  der [Teilnehmerliste](events.md#status-angemeldet-bezahlt-orga) (Recht „Events verwalten“), Angaben in der
  [Nutzerverwaltung](nutzer-und-rollen.md). Dauert das Event länger, verschiebe sein Ende – dann geht die Kasse wieder.
