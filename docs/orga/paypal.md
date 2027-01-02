# PayPal

Teilnehmende können den **Eintritt** eines Events per PayPal bezahlen und stehen danach automatisch als
**bezahlt** in der Teilnehmerliste. Eingerichtet wird PayPal unter **Admin → PayPal**, der Eintritt je Event.
Was der Server dafür braucht und wie du die Zugangsdaten bei PayPal bekommst, steht unter
[PayPal im Betrieb](../betrieb/paypal.md).

![Admin → PayPal](../bilder/admin-paypal.png)

## Inhalt

- [Rechte](#rechte)
- [PayPal einrichten](#paypal-einrichten)
- [Eintritt im Event](#eintritt-im-event)
- [Was Teilnehmende sehen](#was-teilnehmende-sehen)
- [Zahlungen ansehen](#zahlungen-ansehen)
- [Status einer Zahlung](#status-einer-zahlung)
- [Eine Zahlung hängt](#eine-zahlung-hängt)
- [Eine Abbuchung, die Respawn nicht kennt](#eine-abbuchung-die-respawn-nicht-kennt)
- [Erstatten](#erstatten)
- [In PayPal erstattet eintragen](#in-paypal-erstattet-eintragen)
- [Abmelden und Status ändern nach einer Zahlung](#abmelden-und-status-ändern-nach-einer-zahlung)
- [Event löschen](#event-löschen)
- [Sandbox](#sandbox)
- [Barzahlung und andere Wege](#barzahlung-und-andere-wege)

## Rechte

| Recht | Wofür | Ab Werk |
|---|---|---|
| **PayPal verwalten** (`paypal.manage`, Gruppe „PayPal“) | die Seite Admin → PayPal ansehen und die Verbindung prüfen | keiner Rolle zugewiesen |
| **PayPal-Zahlungen erstatten** (`payments.refund`, Gruppe „Events“) | die Knöpfe **Erstatten** (Teilnehmerliste) und **In PayPal erstattet** (Zahlungsliste), zusammen mit **Events verwalten** | keiner Rolle zugewiesen |

Beide Rechte haben nach der Einrichtung nur Administratoren, weil es um echtes Geld geht. Bei Bedarf unter
[Rollen & Rechte](nutzer-und-rollen.md#rollen-und-rechte) vergeben. Die Zahlungsliste eines Events sieht jeder
mit **Events verwalten** (`events.manage`).

**Ändern dürfen die PayPal-Einstellungen nur Administratoren:** Mit anderen Zugangsdaten ginge der Eintritt an ein
anderes PayPal-Konto, und im Sandbox-Modus gälten Anmeldungen ohne echtes Geld als bezahlt. Für alle anderen ist das
Formular gesperrt. Jede Änderung steht mit dem Konto, das sie gemacht hat, im Log des Servers.

## PayPal einrichten

Das können nur Administratoren (siehe [Rechte](#rechte)).

1. Hol dir bei PayPal eine **Client-ID** und ein **Secret** (Anleitung unter
   [PayPal im Betrieb](../betrieb/paypal.md#zugangsdaten-bei-paypal)).
2. Öffne **Admin → PayPal**.
3. Wähle den Modus: **Sandbox (Test)** zum Ausprobieren mit Testkonten oder **Live (echtes Geld)**.
   Client-ID und Secret gehören immer zu einem Modus – Sandbox-Zugangsdaten funktionieren nicht live.
4. Trage **Client-ID** und **Secret** ein und klicke auf **Speichern**.
5. Klicke unter **Verbindung** auf **Verbindung prüfen**. Respawn holt sich dabei bei PayPal ein
   Zugriffstoken; es wird nichts bezahlt. Klappt es, steht dort „Verbindung zu PayPal funktioniert.“
6. Setze den Haken **PayPal aktiv** und speichere. Erst jetzt erscheint bei Events mit Eintritt der Knopf
   **Mit PayPal bezahlen**.

Gut zu wissen:

- Das Secret wird verschlüsselt gespeichert und nie wieder angezeigt. Unter dem Feld steht nur
  „gespeichert – leer lassen, um es zu behalten“. Mit **Gespeichertes Secret entfernen** löschst du es.
- Ohne `APP_SECRET_KEY` lässt sich kein Secret speichern; die Seite weist dann darauf hin
  ([Konfiguration](../betrieb/konfiguration.md)).
- Bezahlen braucht die **öffentliche Adresse** unter [Darstellung](darstellung.md#öffentliche-adresse):
  Dorthin schickt PayPal nach dem Bezahlen zurück. Fehlt sie, zeigt die Seite eine Warnung, und der
  Bezahlknopf erscheint nicht.
- Unter **Verbindung** steht der Stand – **Aktiv**, **Ausgeschaltet** oder **Nicht eingerichtet** – mit
  dem Modus und, falls etwas schiefging, der **Letzte Fehler** mit Zeitpunkt im technischen Wortlaut (englisch,
  z. B. `paypal: api answered 401 invalid_client …` bei falscher Client-ID, falschem Secret oder Modus). Nach einem erfolgreichen Aufruf steht
  dort „Kein Fehler seit dem letzten erfolgreichen Aufruf.“
- PayPal ausschalten blendet den Knopf sofort aus. Zahlungen, die gerade laufen, schließt Respawn erst
  ab, wenn PayPal wieder aktiv ist; Erstatten geht nur mit eingeschaltetem PayPal.

## Eintritt im Event

Im Formular eines Events (Verwaltung → Events → **Bearbeiten**, siehe [Events](events.md#event-anlegen-oder-bearbeiten))
wählst du **Kostet Eintritt** und trägst den Betrag ein, z. B. `25` oder `12,50`. Mit **Eintritt frei** gibt es
nichts zu bezahlen. Erlaubt sind 0,01 bis 1000 €, höchstens zwei Nachkommastellen. Es gibt einen Preis je Event, keine Frühbucher- oder Gruppenpreise und keinen Aufschlag:
Die PayPal-Gebühr trägt der Veranstalter. Der Preis gilt **je Person**; wer für mehrere Personen in einer
Zahlung bezahlt, zahlt einfach das Vielfache (siehe unten).

Jede Zahlung merkt sich ihren eigenen Betrag. Änderst du den Eintritt später, gilt der neue Preis nur für
Zahlungen, die danach beginnen. Was beim Umstellen zwischen frei und kostenpflichtig mit Sitzplätzen und Turnieren
geschieht, steht unter [Mit oder ohne Eintritt](events.md#mit-oder-ohne-eintritt).

### Eintritt nachträglich abschaffen

Stellst du ein Event auf **Eintritt frei** um, erstattet Respawn nichts von selbst. Eine Zahlung, die jemand schon begonnen hat, läuft zu Ende
und wird abgebucht. So gibst du das Geld zurück:

1. Stell **zuerst** das Event um. Erstattest du vorher, verlieren die Leute ihren Sitzplatz und ihre Turniere in der Anmeldephase.
   Sag den Leuten am besten vorher mit einer [Rundmail](rundmails.md) Bescheid, denn von selbst verschickt Respawn beim Umstellen nichts.
2. [Erstatte](#erstatten) danach in der Teilnehmerliste jede Person mit dem Zeichen **PayPal 25,00 €**. Sie steht dann auf **angemeldet** und behält alles, weil das bei einem
   freien Event genügt (Status **Orga** bleibt Orga). Das steht auch in der Mail „Zahlung erstattet“, die sie dazu bekommt. Steht dort **PayPal prüft noch**, warte, bis PayPal entschieden hat.
3. Wer nicht mehr in der Teilnehmerliste steht, fehlt dir in Schritt 2. Filtere deshalb die [Zahlungsliste](#zahlungen-ansehen) des Events nach **bezahlt**. Zahlungen, die erst
   **teilweise erstattet** sind, stehen dort mit dabei. Ist das Konto der Person gelöscht, erstattest du dort in ihrer Zeile. Ist sie nur nicht mehr angemeldet,
   erstatte ihren Betrag in PayPal und trag es [danach ein](#in-paypal-erstattet-eintragen), auch wenn in ihrer Zeile „Erstattung über die Teilnehmerliste“ steht.
4. Wer bar bezahlt hat, bekommt das Geld von dir zurück. Setz die Person danach in der Teilnehmerliste auf **angemeldet**, sonst kann sie sich nicht selbst abmelden.
5. Sieh nach drei Tagen noch einmal in die [Zahlungsliste](#zahlungen-ansehen): So lange kann eine begonnene Zahlung noch ankommen. Ist eine dazugekommen, erstatte sie ebenso.

Fertig bist du, wenn die Zahlungsliste zu diesem Event weder **bezahlt** noch **teilweise erstattet** oder **PayPal prüft noch** zeigt, an keiner Zeile
[„Geld eingezogen, bitte in PayPal erstatten“](#status-einer-zahlung) steht und in der Teilnehmerliste niemand mehr auf **bezahlt** steht. Vorher lässt sich das Event auch nicht löschen.

Rät dir diese Seite weiter unten, jemanden wieder auf **bezahlt** zu setzen oder Platz und Turniere neu einzutragen, entfällt das bei einem freien Event: Dort genügt
**angemeldet**, und durch das Erstatten geht nichts verloren.

## Was Teilnehmende sehen

![Event-Karte mit den Knöpfen „Mit PayPal bezahlen“ und „Clan-Anmeldung“](../bilder/event-bezahlen.png)

Auf der Event-Karte steht „Eintritt 25,00 €“ bzw. „Eintritt frei“. Wer angemeldet ist (Status
**angemeldet**), sieht den Knopf **Mit PayPal bezahlen (25,00 €)**, solange

- PayPal aktiv und die öffentliche Adresse gesetzt ist,
- das Event einen Eintritt hat und nicht vorbei ist,
- noch ein Platz frei ist – bei vollem Event steht dort „Ausgebucht – Bezahlen erst, wenn wieder ein Platz
  frei ist.“,
- keine Zahlung mehr bei PayPal in Prüfung ist – sonst steht dort „PayPal prüft deine Zahlung noch“.

Nach dem Klick geht es zu PayPal. Respawn bucht erst ab, wenn die Person zurückkommt, und nur, wenn in
diesem Moment noch alles passt: Platz frei, noch angemeldet, Event nicht vorbei. Dann steht sie sofort als
**bezahlt** in der Liste und bekommt die Mail „Zahlung eingegangen“. Kommt sie nicht zurück (Fenster
geschlossen, PayPal-App), schließt Respawn die Zahlung innerhalb weniger Minuten von selbst ab.
Wie es für Teilnehmende aussieht, steht unter [Events für Teilnehmer](../teilnehmer/events.md#eintritt-bezahlen).

Orga (Status **Orga**) und bereits Bezahlte sehen keinen Knopf.

**Clan-Anmeldung:** Auf der Event-Karte steht außerdem der Link **Clan-Anmeldung** – für
jeden eingeloggten Nutzer, auch ohne eigene Anmeldung, solange PayPal eingerichtet ist und das Event einen
Eintritt hat, nicht vorbei und nicht ausgebucht ist. Auf der Seite stellt der Zahler eine Liste zusammen
(Nicknames, optional der eigene Eintritt, höchstens 10 Personen) und zahlt sie in **einer** PayPal-Zahlung. Wer
bezahlt wird, muss sich selbst angemeldet haben (Status **angemeldet**). Respawn bucht erst ab, wenn für alle
noch alles passt (angemeldet, nicht schon bezahlt, genug freie Plätze); sonst wird **nichts** abgebucht.
Höchstens 5 Zahlungsversuche je Stunde für denselben Käufer und dasselbe Event. Wie es für Teilnehmende
aussieht, steht unter [Clan-Anmeldung](../teilnehmer/events.md#clan-anmeldung-eintritt-für-andere-bezahlen).
Die Bezahlten sehen auf ihrer Event-Karte und in „Meine LAN“, wer für sie bezahlt hat.

## Zahlungen ansehen

Auf der Admin-Seite eines Events steht – sobald das Event einen Eintritt hat oder es Zahlungen gibt – die
Karte **PayPal-Zahlungen**: Zahl und Summe der bezahlten und erstatteten Zahlungen und wie viele noch offen
sind. **Alle Zahlungen** öffnet die Liste.

![Zahlungsliste eines Events](../bilder/admin-event-zahlungen.png)

Die Liste zeigt alle Zahlungsversuche des Events, die neuesten zuerst, 50 je Seite, oben die Zähler
**Bezahlt (Personen)**, **Erstattet (Personen)**, **Offen** und **Alle Versuche**. Mit der Auswahl darüber
filterst du nach Status. Es gibt **eine Zeile je Zahlung** (nicht je Person):

- **Zeit** des Starts, darunter, wann sie bezahlt wurde,
- **Zahler** (Link zum Konto; „gelöschtes Konto“, wenn das Konto inzwischen gelöscht ist – die Zahlung
  bleibt erhalten),
- **Personen**: alle, für die bezahlt wurde, mit ihrem Betrag; bei einer erstatteten Person „erstattet
  <Zeit> von <Nickname>“ oder, wenn das Geld direkt in PayPal zurückging, „20,00 € von 25,00 € in PayPal erstattet,
  eingetragen <Zeit> von <Nickname>“; „gelöschtes Konto“, wenn das Konto der Person gelöscht ist. Zahlt jemand nur für
  sich selbst, steht dort „für sich selbst“. Mit dem Recht **PayPal-Zahlungen erstatten** steht bei jeder bezahlten
  Person der Knopf [In PayPal erstattet](#in-paypal-erstattet-eintragen),
- **Summe** der Zahlung,
- **Status**, bei „nicht abgebucht“ mit Grund, dazu die Markierungen, bei denen du in PayPal etwas tun musst
  ([Status einer Zahlung](#status-einer-zahlung)),
- **PayPal**: Order-, Capture- und Refund-IDs – damit findest du die Zahlung im PayPal-Konto wieder – und
  das Zeichen **Sandbox** für Testzahlungen.

**Erstattet** zählt, was wirklich zurückging. Hast du von einem Eintritt etwas einbehalten (20 € von 25 €), stehen die
übrigen 5 € weder unter **Bezahlt** noch unter **Erstattet**.

## Status einer Zahlung

| Status | Bedeutung | Geld geflossen? |
|---|---|---|
| **wartet auf Bestätigung** | Die Person ist zu PayPal gegangen und hat noch nicht bestätigt (oder abgebrochen). Respawn schaut regelmäßig nach. Steht sie länger als drei Tage da, siehe [Eine Zahlung hängt](#eine-zahlung-hängt). | normalerweise nein |
| **PayPal prüft noch** | Abgebucht, aber PayPal hält das Geld noch zurück (Prüfung, Lastschrift …). Die Person bleibt **angemeldet**, bis PayPal das Geld freigibt; dann wird sie automatisch **bezahlt**. Respawn gibt solche Zahlungen nie auf, auch nicht nach Tagen. | noch nicht |
| **bezahlt** | Das Geld ist da; die Anmeldung steht auf **bezahlt**. | ja |
| **teilweise erstattet** | Bei einer Zahlung für mehrere Personen sind einige, aber nicht alle erstattet. Die Zahlung gilt erst als **erstattet**, wenn alle erstattet sind. | teilweise zurück |
| **erstattet** | Die Orga hat die Zahlung (bei mehreren Personen: alle Anteile) zurückgezahlt, mit **Erstatten** oder direkt in PayPal. Im zweiten Fall steht bei der Person „in PayPal erstattet, eingetragen …“. Ohne Refund-ID und ohne Zeit: Sie wurde in PayPal erstattet, bevor Respawn sie als bezahlt verbucht hatte. Die Person bleibt dann **angemeldet**, eine Mail gibt es nicht. | zurück |
| **abgelehnt** | PayPal hat die Zahlung abgelehnt, manchmal erst im Nachhinein. | nein |
| **nicht abgebucht** | Die Person hat bei PayPal bestätigt, aber Respawn hat bewusst nicht abgebucht – Grund siehe unten. | nein |
| **abgelaufen** | Nie bestätigt, beim Start von PayPal abgewiesen oder später aufgegeben. Respawn weiß von keiner Abbuchung, außer bei „Geld eingezogen“ (siehe unten). | normalerweise nein. Meldet jemand trotzdem eine: [Eine Abbuchung, die Respawn nicht kennt](#eine-abbuchung-die-respawn-nicht-kennt) |

Gründe für **nicht abgebucht**:

| Grund | Bedeutung |
|---|---|
| **ausgebucht** | In der Zwischenzeit wurden alle Plätze bezahlt. |
| **Event vorbei** | Das Event war zu Ende, als die Person zurückkam. |
| **nicht mehr angemeldet** | Die Person hat sich abgemeldet oder wurde entfernt. |
| **schon bezahlt** | Die Orga hatte sie inzwischen von Hand auf **bezahlt** oder **Orga** gesetzt, oder eine andere Zahlung war schon eingegangen. |

In all diesen Fällen verfällt die Zahlung bei PayPal; dem Zahler wird normalerweise nichts abgebucht
(Ausnahme: „Geld eingezogen“, siehe unten). Bei einer Zahlung für mehrere Personen sind dann **alle** Personen der
Zahlung „nicht abgebucht“; den Grund tragen nur die Personen, die die Abbuchung verhindert haben („nicht mehr angemeldet“, „schon bezahlt“) bzw. alle bei „ausgebucht“.

**„Geld eingezogen, bitte in PayPal erstatten“:** PayPal hat Geld eingezogen, das Respawn nicht als Zahlung annehmen
konnte. Ein roter Hinweis auf der Karte und über der Liste zeigt das auch. Zwei seltene Fälle führen dazu:

- **Doppelt bezahlt:** Respawn hat von einer Abbuchung nichts erfahren, etwa weil PayPal nicht rechtzeitig geantwortet hat,
  und die Person hat inzwischen mit einer zweiten Zahlung bezahlt. Danach findet Respawn die erste.
- **Zu spät abgebucht:** PayPal hat beim Abbuchen nicht rechtzeitig geantwortet, Respawn hat die Zahlung danach abgesagt
  (**nicht abgebucht**, etwa weil das Event inzwischen voll war), und PayPal hat das Geld dann doch eingezogen. Respawn
  schaut deshalb nach einer Absage noch rund 24 Stunden lang alle 10 Minuten nach. Die Absage bleibt gültig: Der Status der
  Person ändert sich nicht, und das Event wird nicht überbucht.

Die Zeile steht auf **abgelaufen**, trägt aber eine Capture-ID. So bringst du sie in Ordnung:

1. Such die Capture-ID im PayPal-Konto. Liegt das Geld noch dort, erstatte es, und zwar den **ganzen** Betrag, auch wenn die
   Zahlung für mehrere Personen war. Der Knopf **Erstatten** in Respawn gilt nur für verbuchte Zahlungen. Hat schon jemand
   erstattet oder hat PayPal die Abbuchung am Ende abgelehnt, geht es gleich mit Schritt 2 weiter.
2. Klick in der Zeile auf **In PayPal erstattet** (Recht **PayPal-Zahlungen erstatten**). Respawn sieht in PayPal nach und trägt
   die Zahlung nach deiner Bestätigung als **erstattet** ein, oder als **abgelehnt**, wenn nie Geld floss. Die Markierung
   verschwindet. Liegt noch ein Teil in PayPal, trägt Respawn nichts ein und nennt den Rest.

Am Status der Personen ändert das nichts, und eine Mail bekommt niemand: Sprich also mit dem Zahler. Wer schon anders bezahlt hat,
bleibt **bezahlt**. Alle anderen können neu bezahlen, solange noch ein Platz frei ist.

**„PayPal kennt die Abbuchung nicht – bitte in PayPal prüfen“:** Die Zahlung steht auf **PayPal prüft noch**, aber PayPal
findet ihre Abbuchung nicht, zum Beispiel nach einem Wechsel des PayPal-Kontos. Die Zeile und ein Hinweis auf der Karte
und über der Liste zeigen das. Such die Capture-ID aus der Zeile im PayPal-Konto:

- Ist das Geld da, setz die Person in der Teilnehmerliste von Hand auf **bezahlt**.
- Ist kein Geld geflossen, sprich mit der Person: Solange die Zahlung geprüft wird, kann sie weder online noch einmal
  bezahlen, noch nimmt die Check-in-Kasse ihren Eintritt an. Kassier dann ohne die Kasse und setz sie danach ebenso von
  Hand auf **bezahlt**.

Respawn fragt stündlich nach. Kennt PayPal die Abbuchung wieder, verschwindet die Markierung von selbst, und die Zahlung
geht normal weiter. Hast du inzwischen bar kassiert und gibt PayPal das Geld doch noch frei, hat die Person doppelt
bezahlt: Erstatte dann ihren PayPal-Anteil in der Teilnehmerliste und setz sie danach wieder auf **bezahlt**.

**„Betrag weicht ab – bitte in PayPal prüfen“:** Bei PayPal liegt nicht genau die **Summe** der Zahlung: Es hat einen
anderen Betrag eingezogen, oder ein Teil wurde direkt in PayPal erstattet, bevor Respawn die Zahlung als bezahlt
verbucht hatte. Auch das zeigt ein Hinweis auf der Karte und über der Liste. Alle Personen der Zahlung sind trotzdem
**bezahlt**, sonst müssten sie ein zweites Mal zahlen. Vergleich den Betrag im PayPal-Konto (die Capture-ID steht in der
Zeile) und kläre den Unterschied mit dem Zahler:

- **Eine Person wurde schon in PayPal erstattet:** Klick bei ihr in der Zahlungsliste auf **In PayPal erstattet** und trag den Betrag
  ein ([Anleitung](#in-paypal-erstattet-eintragen)). Sie steht danach auf **angemeldet**. Kommt sie nicht, melde sie ab. Kommt sie doch,
  bezahlt sie neu: online, oder du kassierst bar und setzt sie von Hand auf **bezahlt**.
- **Nur ein Teil eines Eintritts ging zurück, etwa als Rabatt, und die Person kommt:** Trag nichts ein, sie bleibt **bezahlt**. Die
  Markierung bleibt dann stehen. Will später jemand aus dieser Zahlung sein Geld zurück, erstatte direkt in PayPal und trag es ein:
  **Erstatten** überweist hier nichts, weil Respawn nicht weiß, für wen das erste Geld war.
- **PayPal hat einen anderen Betrag eingezogen, und niemand will Geld zurück:** Kläre den Unterschied mit dem Zahler. Die Personen
  bleiben **bezahlt**, und die Markierung bleibt stehen.
- **PayPal hat weniger, als erstattet werden soll:** **Erstatten** schickt den Betrag aus Respawn zurück, PayPal lehnt das
  ab. Erstatte dann direkt in PayPal und trag es ein.

Die Markierung verschwindet, sobald alles, was in PayPal zurückging, einer Person zugeordnet ist und PayPal genau die Summe der Zahlung
eingezogen hatte. Sind alle Personen der Zahlung erstattet, verschwindet sie immer. Ist die Zahlung einmal verbucht, sucht Respawn nicht von selbst nach Erstattungen in PayPal. Es sieht nur nach, wenn du
**In PayPal erstattet** oder **Erstatten** anklickst.

## Eine Zahlung hängt

Selten antwortet PayPal zu einer einzelnen Zahlung immer mit einem Fehler. Andere Zahlungen laufen dann normal weiter, diese eine
aber bleibt stehen, obwohl die Person bezahlt hat. In der Zahlungsliste ist sie nicht besonders markiert: Meist meldet sich die
Person, oder ein Administrator sieht unter Admin → PayPal einen **Letzten Fehler**, der immer wieder dieselbe Nummer nennt
([Fehlersuche](../betrieb/paypal.md#fehlersuche)). Such die Zahlung im PayPal-Konto mit der Capture-ID aus ihrer Zeile. Steht dort nur
eine Order-ID und findet PayPal damit nichts, such nach Name, Betrag und Tag. Was du tust, hängt vom Status in Respawn ab. Gilt die
Zahlung für mehrere Personen, gelten die Schritte für **alle** Personen der Zahlung.

**Sie steht auf „PayPal prüft noch“:**

- **PayPal hat das Geld:** Setz die Person in der Teilnehmerliste von Hand auf **bezahlt**. Die Zahlung bleibt auf **PayPal prüft
  noch**, bis PayPal Respawn wieder antwortet; dann wird sie von selbst **bezahlt**, und an der Person ändert sich nichts.
- **PayPal prüft wirklich noch:** Warte ab. Muss die Person vorher herein, gehst du vor wie bei
  [„PayPal kennt die Abbuchung nicht“](#status-einer-zahlung).
- **PayPal hat abgelehnt oder das Geld zurückgegeben:** Online kann die Person nicht neu bezahlen, solange die Zahlung hängt, und
  die Check-in-Kasse nimmt ihren Eintritt nicht an. Kassier ohne die Kasse und setz sie danach von Hand auf **bezahlt**. Antwortet
  PayPal wieder, wird die Zahlung **abgelehnt** oder **erstattet**; die Person bleibt **bezahlt**.

Solange die Zahlung auf **PayPal prüft noch** steht, kannst du sie in Respawn nicht erstatten, und das Event
[lässt sich nicht löschen](#event-löschen). Respawn gibt sie nie auf. Will jemand sein Geld zurück, erstatte in PayPal und setz die
Person von Hand auf **angemeldet**, falls sie auf **bezahlt** steht. Ging der ganze Betrag zurück, wird die Zahlung **erstattet**, sobald
PayPal wieder antwortet. Hast du bei mehreren Personen nur einen Teil erstattet, wird sie dagegen **bezahlt** mit „Betrag weicht ab“, und
Respawn setzt auch die erstattete Person wieder auf **bezahlt**. Trag die Erstattung dann mit
[In PayPal erstattet](#in-paypal-erstattet-eintragen) ein: Die Person steht danach wieder auf **angemeldet**, und die Markierung
verschwindet. Kommt sie nicht, melde sie ab.

**Sie steht auf „wartet auf Bestätigung“,** obwohl die Person bei PayPal bestätigt hat:

- **PayPal hat das Geld schon:** Setz die Person von Hand auf **bezahlt**. Antwortet PayPal wieder, wird auch die Zahlung **bezahlt**.
  Bleibt es bei dem Fehler, wartet die Zahlung weiter, bis sie älter als 30 Tage ist; dann gibt Respawn sie auf (**abgelaufen**), wenn PayPal
  sonst erreichbar ist, und die Person bleibt **bezahlt**. Erstatten geht dann nur noch direkt in PayPal, und du setzt die Person danach selbst auf **angemeldet**.
  „Geld eingezogen“ steht an so einer Zeile nicht: Respawn hat von dem Geld nie erfahren. Weist PayPal die Abfrage ab, statt gestört zu
  sein, gibt Respawn schon nach 72 Stunden auf, nach einem [Wechsel des PayPal-Kontos](../betrieb/paypal.md#was-im-hintergrund-läuft)
  womöglich sofort.
- **PayPal hat kein Geld:** Die Person kann sofort noch einmal online bezahlen, oder du kassierst bar und setzt sie auf **bezahlt**.
  Die hängende Zahlung bucht Respawn dann nicht mehr ab: Antwortet PayPal wieder, endet sie als **nicht abgebucht** (schon bezahlt) oder,
  wenn sie älter als 72 Stunden ist, als **abgelaufen**. Bei mehreren Personen gilt das für die ganze Zahlung, sobald **eine** von ihnen
  anders bezahlt hat: Dann müssen alle neu bezahlen. Antwortet PayPal zu ihr weiter nicht, bleibt sie auf **wartet auf Bestätigung** und wird
  erst nach über 30 Tagen **abgelaufen**, wenn PayPal sonst erreichbar ist. An der Person ändert das nichts.
- **Die Sandbox ist gerade eingestellt:** Dann kann Respawn nach Live-Zahlungen nicht fragen, sie warten alle. Lass einen Administrator unter
  Admin → PayPal auf **Live** zurückstellen. Innerhalb einer Stunde sieht Respawn jede davon wieder an. Wenn PayPal antwortet:
    - PayPal hat das Geld: Zahlung und Person werden **bezahlt**. Ist die Person nicht mehr angemeldet, wird nur die Zahlung **bezahlt**.
      Will sie ihr Geld zurück, erstatte es in PayPal und trag es mit [In PayPal erstattet](#in-paypal-erstattet-eintragen) ein. Ist ihr Konto
      gelöscht, geht auch **Erstatten** in der Zahlungsliste.
    - PayPal hat das Geld, und die Person hat inzwischen noch einmal online bezahlt: Die alte Zahlung wird **abgelaufen** mit **„Geld
      eingezogen, bitte in PayPal erstatten“**. Weiter geht es im Absatz „Bucht PayPal danach doch noch ab“ unten.
    - PayPal prüft die Abbuchung noch, hat sie abgelehnt oder das Geld schon zurückgegeben: Die Zahlung bekommt diesen Status, die Person bleibt,
      wie sie ist.
    - Bestätigt, nicht abgebucht und höchstens 72 Stunden alt: Respawn bucht jetzt ab (**bezahlt**, **PayPal prüft noch** oder **abgelehnt**), oder
      sie wird **nicht abgebucht**, etwa weil das Event inzwischen voll ist.
    - Bestätigt, nicht abgebucht und älter: **abgelaufen**, die Person muss neu bezahlen.
    - Nicht bestätigt: Sie bleibt auf **wartet auf Bestätigung** und wird nach 72 Stunden **abgelaufen**.

**Bucht PayPal danach doch noch ab,** weil es eine frühere Abbuchung nachholt, hat die Person doppelt bezahlt. Sieh deshalb nach ein paar
Tagen noch einmal in die Zahlungsliste und ins PayPal-Konto:

- Steht die alte Zahlung auf **bezahlt**, erstatte sie mit **Erstatten** in der Teilnehmerliste und setz die Person danach wieder auf
  **bezahlt**. Bei mehreren Personen erstattest du nur denen, die doppelt bezahlt haben. Beim Erstatten wird ihr Sitzplatz frei, und sie fliegt aus Turnieren in der Anmeldephase: Beides muss sie neu wählen oder
  du trägst es ein.
- Steht **„Geld eingezogen, bitte in PayPal erstatten“** dabei, erstatte in PayPal den ganzen Betrag und klick danach auf **In PayPal
  erstattet** ([Anleitung](#status-einer-zahlung)). Am Status der Personen ändert sich nichts. Wer noch nicht anders bezahlt hat, muss neu
  bezahlen.
- Steht sie auf **abgelaufen** oder **nicht abgebucht** ohne diese Markierung, hat Respawn von einer Abbuchung nichts erfahren. Zeigt das
  PayPal-Konto trotzdem eine und haben alle Personen inzwischen anders bezahlt, erstatte sie dort ganz. Am Status ändert sich nichts, und
  eintragen lässt sich die Erstattung nicht. Hat jemand noch nicht anders bezahlt, gilt der nächste Abschnitt.

## Eine Abbuchung, die Respawn nicht kennt

Öffnet jemand nach dem Bezahlen eine Zahlung, die Respawn schon aufgegeben hat, liest er: „Diese Zahlung ist abgelaufen. Eine Abbuchung ist uns
nicht bekannt.“ Er soll dann bei PayPal nachsehen und sich bei dir melden, wenn dort eine steht. Steht die Zahlung in der Zahlungsliste auf
**wartet auf Bestätigung** oder **PayPal prüft noch**, gilt [Eine Zahlung hängt](#eine-zahlung-hängt) und nicht dieser Abschnitt. Sonst gehst du so vor:

**1. Sieh zuerst im PayPal-Konto nach.** Such mit der Order-ID aus der Zeile der Zahlung, sonst nach Name, Betrag und Tag. Hat Respawn
inzwischen ein anderes PayPal-Konto, such im alten.

- **Dort ist nichts, oder alles ist schon erstattet:** Die Person kann neu bezahlen. Trägt die Zeile die Markierung **„Geld eingezogen“**, klick
  dort noch auf **In PayPal erstattet**, damit sie verschwindet.
- **PayPal prüft die Abbuchung noch:** Warte die Entscheidung ab, und bitte die Person, solange nicht neu zu bezahlen. Der Knopf dafür ist da,
  denn Respawn weiß von der Prüfung nichts. Muss die Person vorher herein, kassier bar und setz sie auf **bezahlt**. Gibt PayPal das Geld später
  frei, erstatte es dort.
- **PayPal hat das Geld:** weiter mit Schritt 2.

**2. Sieh nach, wie die Zahlung in Respawn steht.**

- **„Geld eingezogen, bitte in PayPal erstatten“:** Geh vor wie unter [Status einer Zahlung](#status-einer-zahlung) beschrieben.
- **nicht abgebucht:** Erstatte in PayPal den **ganzen** Betrag, auch bei mehreren Personen, und lass deren Status, wie er ist. Setz niemanden
  deswegen auf **bezahlt**: Bis rund 24 Stunden nach der Absage kann Respawn die Abbuchung noch finden und zum Erstatten markieren, und dann schickt
  jemand anderes das Geld zurück. Wer noch nicht bezahlt hat, kann neu bezahlen, solange Plätze frei sind.
- **abgelaufen** mit dem Zeichen **Sandbox:** Es ist kein echtes Geld geflossen. Setz niemanden auf **bezahlt**, die Person kann neu bezahlen.
- **abgelaufen** ohne Markierung: weiter mit Schritt 3.
- **Es gibt keine Zeile mehr,** weil das Event gelöscht ist: Erstatte in PayPal, mehr ist nicht zu tun.

**3. Entscheide für jede Person der Zahlung einzeln.** Ihr Betrag steht in der Zahlungsliste. Gilt die Zahlung für mehrere, erstatte in PayPal nur
die Beträge der Personen, die ihr Geld zurückbekommen; es geht immer an den Zahler.

| Die Person ist | Was du tust |
|---|---|
| **angemeldet** und hat nicht anders bezahlt | Setz sie in der Teilnehmerliste von Hand auf **bezahlt**. Das geht auch bei vollem Event, es ist dann überbucht. Willst du das nicht oder kommt sie nicht, erstatte ihren Betrag in PayPal; sie bleibt **angemeldet**. Nach dem Event setzt du nur auf **bezahlt**, wer da war. |
| **bezahlt**, und zwar auf anderem Weg (Zeichen **PayPal** in der Teilnehmerliste, bar, Überweisung), oder PayPal prüft eine zweite Zahlung für sie noch | Erstatte ihren Betrag aus der abgelaufenen Zahlung in PayPal. Ihr Status bleibt. |
| **bezahlt**, weil die Orga sie wegen genau dieser Abbuchung von Hand so gesetzt hat | Nichts. Das Geld gehört zu ihrem Eintritt. |
| **Orga** | Erstatte ihren Betrag in PayPal und lass den Status. Ein Wechsel auf **bezahlt** würde ihre Anwesenheit und ihre Schichten löschen. |
| nicht mehr angemeldet, oder ihr Konto ist gelöscht | Erstatte ihren Betrag in PayPal. |

Respawn merkt sich nicht, warum jemand von Hand auf **bezahlt** steht. Frag im Zweifel erst in der Orga nach, bevor du erstattest: Sonst ist die Person
**bezahlt**, ohne bezahlt zu haben.

**Danach** bleibt die Zahlung auf **abgelaufen**, auch wenn die Person jetzt **bezahlt** ist. Eine Mail bekommt niemand, sag dem Zahler also
Bescheid. **Erstatten** und **In PayPal erstattet** gibt es für diese Zahlung nicht: Will die Person ihr Geld später doch zurück, erstatte in PayPal und setz
sie danach von Hand auf **angemeldet**. Solange jemand auf **bezahlt** steht, lässt sich das Event [nicht löschen](#event-löschen).

## Erstatten

In der [Teilnehmerliste](events.md#teilnehmerliste) trägt jede Person mit PayPal-Zahlung ein Zeichen neben
dem Status: **PayPal 25,00 €** für eine bezahlte Zahlung, **PayPal prüft noch** für eine, die PayPal noch
prüft. Hat jemand anderes bezahlt, nennt das Zeichen den Zahler: **PayPal 25,00 € · von <Nickname>** (bei
gelöschtem Konto des Zahlers „von gelöschtem Konto“).

![Teilnehmerliste mit PayPal-Zeichen und „Erstatten“](../bilder/admin-event-teilnehmer.png)

So zahlst du einen Eintritt zurück (Rechte **Events verwalten** und **PayPal-Zahlungen erstatten**):

1. Klicke in der Zeile der Person auf **Erstatten**.
2. Bestätige die Rückfrage („25,00 € an … per PayPal erstatten? Der Status wird auf angemeldet gesetzt.“).
   Hat jemand anderes bezahlt, sagt sie auch, wohin das Geld geht („Das Geld geht an <Nickname> zurück.“). Steht dort
   „Achtung: Der Betrag dieser Zahlung weicht in PayPal ab“, sieh erst im PayPal-Konto nach
   ([„Betrag weicht ab“](#status-einer-zahlung)).

Respawn fragt PayPal zuerst, ob von der Zahlung schon etwas zurückging. Ist davon Geld noch keiner Person zugeordnet, überweist es
nichts, sonst bekäme der Zahler es doppelt ([Meldung „Es wurde nichts überwiesen“](#meldung-es-wurde-nichts-überwiesen)). Sonst passiert:

- PayPal zahlt den **vollen Betrag dieser Person** zurück, und zwar an den **Zahler**: auf demselben Weg, auf
  dem er bezahlt hat. Bei einer Zahlung für mehrere Personen erstattest du **je Person**; die anderen
  bleiben bezahlt, und die Zahlung steht bis zur letzten Erstattung auf **teilweise erstattet**. Kommt die Person
  nicht und du behältst einen Teil ein, erstatte ihr den Rest direkt in PayPal und trag ihn [danach ein](#in-paypal-erstattet-eintragen).
  Kommt sie und bekommt nur einen Rabatt, trag nichts ein, sonst verliert sie bei einem Event mit Eintritt Platz und Turniere
  ([„Betrag weicht ab“](#status-einer-zahlung)).
- Die Person steht in der Zahlungsliste auf **erstattet** (mit Zeit und dem Konto, von dem die Erstattung kam).
- Die Anmeldung geht von **bezahlt** zurück auf **angemeldet**. Bei einem Event mit Eintritt gibt das den Platz frei. Wie bei jedem
  Statuswechsel wird die Person aus Turnieren **in der Anmeldephase** ausgetragen und bekommt ihre Tokens
  zurück ([Status](events.md#status-angemeldet-bezahlt-orga)). Bei einem Event ohne Eintritt behält sie beides.
- Die Person bekommt die Mail „Zahlung erstattet“ (mit dem Hinweis, dass das Geld an den Zahler zurückgeht,
  wenn jemand anderes bezahlt hat); der Zahler bekommt zusätzlich die Mail „Erstattung an dich“.

**Person mit gelöschtem Konto:** Sie steht nicht mehr in der Teilnehmerliste. Ihren Anteil erstattest du in der
Zahlungsliste mit dem Knopf **Erstatten** in der Zeile der Person (Rückfrage „… per PayPal an den Zahler
erstatten? Das Konto der Person wurde gelöscht.“; Recht **PayPal-Zahlungen erstatten**). Das Geld geht auch
hier an den Zahler. Personen mit Konto erstattest du nur in der Teilnehmerliste, dort steht in der
Zahlungsliste „Erstattung über die Teilnehmerliste“.

Lehnt PayPal ab oder ist nicht erreichbar, ändert sich in Respawn nichts; die Meldung sagt, was los ist. War PayPal nicht
erreichbar, versuch es gleich noch einmal: Vielleicht kam nur die Antwort nicht an, und das Geld ist schon unterwegs. Dann meldet
der nächste Klick, dass nichts überwiesen wurde, und du trägst die Erstattung ein, und zwar für **dieselbe Person**.
Stammt die Zahlung aus dem anderen Modus (eine Sandbox-Zahlung, während Live eingestellt ist, oder umgekehrt),
fragt Respawn PayPal gar nicht erst und meldet „Diese Zahlung lief über den anderen PayPal-Modus …“ – zum
Erstatten stellst du unter Admin → PayPal auf den Modus der Zahlung um.
Nach einer Erstattung kann die Person erneut bezahlen, etwa wenn sie doch kommt. Ist das Event inzwischen frei, gibt es nichts mehr zu bezahlen, und sie kommt einfach.

### Meldung „Es wurde nichts überwiesen“

Von der Zahlung ging in PayPal schon Geld zurück, das noch keiner Person zugeordnet ist. PayPal sagt nicht, für wen es war. Sieh im
PayPal-Konto nach, und frag in der Orga, wer dort erstattet hat:

- **Es war für eine Person der Zahlung,** vielleicht für genau diese: Trag es bei ihr [ein](#in-paypal-erstattet-eintragen). Danach geht
  **Erstatten** für die anderen wieder.
- **Es war für niemanden, der erstattet werden soll,** etwa ein Rabatt: Erstatte die Person direkt in PayPal und trag sie dann ein.
- **Es ging gerade erst zurück:** Manche Erstattung braucht in PayPal ein paar Tage. Solange sie läuft, geht weder **Erstatten** noch das Eintragen.
  Die Seite „In PayPal erstattet“ sagt es dir. Warte ab und trag sie danach ein.
- **PayPal nennt keinen Betrag:** Versuch es später noch einmal. Bleibt es dabei, erstatte die Zahlung in PayPal ganz und trag sie
  ein. Danach stehen alle ihre Personen auf **angemeldet**; wer weiter kommt, muss neu bezahlen.

**„Achtung: Dabei floss kein neues Geld“** nach einem **Erstatten** heißt: PayPal hatte diese Erstattung schon früher gemacht, nur die Antwort
kam nicht an. Die Person ist jetzt als erstattet eingetragen. Sieh in der Zahlungsliste nach, ob das Geld vorher schon für jemand anderen aus
derselben Zahlung eingetragen wurde.

Ist **niemand anderes** eingetragen, such im PayPal-Konto die Refund-ID aus der Zeile und prüf, ob die Erstattung wirklich durchging. Ist sie dort
gescheitert, erstatte noch einmal direkt in PayPal. Eintragen lässt sich das nicht mehr, und **Erstatten** überweist für die übrigen Personen der
Zahlung dann nichts: Erstatte sie ebenfalls in PayPal und trag sie ein.

Ist **jemand anderes** eingetragen, sind jetzt zwei Personen **erstattet**, aber nur ein Eintritt ging zurück. Frag die andere Person:

- **Sie will ihr Geld auch zurück:** Erstatte es direkt in PayPal. Einzutragen ist dann nichts mehr.
- **Sie kommt:** Überweis nichts und setz sie von Hand wieder auf **bezahlt**. Platz und Turniere hat sie beim Eintragen verloren, sie muss beides neu
  wählen, oder du trägst es ein. Will sie später doch ihr Geld zurück, erstatte es direkt in PayPal und setz sie auf **angemeldet**.

Solange ihr Geld noch in PayPal liegt, erstattest du weitere Personen dieser Zahlung nur mit **Erstatten**, nicht in PayPal. Eine Erstattung in PayPal
hielte Respawn für ihre und ließe sich für niemand anderen eintragen. Klickst du danach doch auf **Erstatten**, bekommt der Zahler das Geld doppelt.

## In PayPal erstattet eintragen

Hast du einen Eintritt direkt im PayPal-Konto erstattet, weiß Respawn davon nichts: Die Person bleibt **bezahlt**, und das Event lässt sich
nicht löschen. Mit dem Knopf **In PayPal erstattet** in der Zahlungsliste trägst du das nach (Rechte **Events verwalten** und
**PayPal-Zahlungen erstatten**). Respawn **überweist dabei nichts** und trägt nur ein, was PayPal bestätigt. Dafür muss PayPal in Respawn
eingeschaltet sein und auf den Modus und das Konto der Zahlung eingestellt.

1. Öffne die Zahlungsliste des Events (**Alle Zahlungen**) und klick bei der Person auf **In PayPal erstattet**.
2. Respawn sieht in PayPal nach und zeigt, was es eintragen würde:
    - **Alles ging zurück:** Die Seite nennt alle Personen der Zahlung, die noch bezahlt sind, mit ihrem Betrag. Sie werden zusammen
      eingetragen.
    - **Ein Teil ging zurück:** Die Seite nennt den Betrag, der noch niemandem zugeordnet ist. Trag im Feld **Davon für …** ein, was
      davon für diese Person war. Reicht der Betrag für ihren ganzen Eintritt, steht der schon im Feld. War das Geld für zwei Personen,
      trägst du sie nacheinander ein. Prüf dann den Betrag: Gingen für beide zusammen 40 € zurück, gehören zu jeder 20 € und nicht 25 €.
    - **Nichts, oder PayPal ist noch nicht fertig:** Es gibt nichts einzutragen, die Seite sagt, wie es weitergeht.
3. Klick auf **Als erstattet eintragen**.

![Seite „In PayPal erstattet“: 20 € gingen zurück, das Feld für den Betrag und die Warnung, dass es nicht für den ganzen Eintritt reicht](../bilder/admin-event-in-paypal-erstattet.png)

Danach steht die Person in der Zahlungsliste auf „in PayPal erstattet, eingetragen <Zeit> von <Nickname>“. Sonst geschieht dasselbe wie nach
**Erstatten**: Ihre Anmeldung geht von **bezahlt** auf **angemeldet**. Bei einem Event mit Eintritt wird ihr Platz frei, und sie fliegt aus Turnieren in der Anmeldephase. Sie
und der Zahler bekommen die Mails „Zahlung erstattet“ und „Erstattung an dich“. Stand sie auf **Orga** oder ist sie nicht mehr angemeldet,
bleibt das so. Kommt sie nicht, melde sie ab. Kommt sie doch, kann sie neu bezahlen, bei einem freien Event braucht sie nichts weiter.

**Hat sie inzwischen bar bezahlt** und stand deshalb schon wieder auf **bezahlt**, setzt das Eintragen sie trotzdem auf **angemeldet**. Setz sie
danach von Hand wieder auf **bezahlt**, und sag ihr Bescheid: In der Mail steht, dass sie nicht mehr bezahlt hat. Ihren Platz und ihre Turniere muss sie neu wählen, oder du trägst beides ein.

**Mit Abzug:** Hast du nur einen Teil zurückgegeben (20 € von 25 €), warnt die Seite. Trägst du es ein, gilt die Person trotzdem als
**erstattet**, und die Mails nennen beide Beträge. Den Rest kann Respawn ihr nicht mehr erstatten. Gibst du ihn später doch noch in PayPal
zurück, lässt er sich nicht mehr eintragen, und **Erstatten** überweist für die übrigen Personen der Zahlung nichts mehr. Erstatte sie dann
ebenfalls in PayPal und trag sie ein.

**Falsche Person eingetragen:** Zurücknehmen lässt sich das nicht. Angenommen, Anna bekam ihr Geld zurück, eingetragen ist aber Ben:

- Setz Ben in der Teilnehmerliste von Hand auf **bezahlt** und Anna auf **angemeldet**, oder melde sie ab. Sag beiden und dem Zahler Bescheid,
  denn Ben hat eine falsche Mail bekommen.
- Ben hat seinen Platz und seine Turniere in der Anmeldephase verloren. Er muss beides neu wählen, oder du trägst es ein.
- Klick bei Anna **nicht** auf **Erstatten**: Für Respawn ist ihr Eintritt noch bezahlt, der Zahler bekäme das Geld ein zweites Mal. Online
  bezahlen kann sie aus demselben Grund nicht; kommt sie doch, kassier bar und setz sie auf **bezahlt**.
- Will Ben sein Geld später auch zurück, erstatte es in PayPal, trag es bei **Anna** ein und setz ihn von Hand auf **angemeldet**. Damit stimmt die Zahlung wieder.
  Sag Anna vorher Bescheid: Sie bekommt dabei die Mail „Zahlung erstattet“, obwohl es Bens Geld ist. Hat Anna inzwischen bar bezahlt, setz sie danach noch einmal auf **bezahlt**.

Das Event lässt sich erst löschen, wenn auch Annas Eintrag erstattet ist.

**Zu wenig eingetragen** (2 € statt 20 €): Auch das lässt sich nicht ändern. Die Person ist **erstattet**, die Liste nennt den falschen Betrag, und 18 €
bleiben ohne Person. **Erstatten** überweist dann für die übrigen Personen der Zahlung nichts mehr. Erstatte sie direkt in PayPal und trag bei jeder
ihren eigenen Betrag ein, nicht die 18 €. Sind am Ende alle Personen erstattet, steht die Zahlung auf **erstattet**, und das Event lässt sich löschen.

**Meldungen, bei denen nichts eingetragen wird:**

| Meldung | Was du tust |
|---|---|
| **PayPal kennt diese Zahlung nicht** | Meist lief sie über ein anderes PayPal-Konto. Eintragen geht nur, solange das alte Konto eingestellt ist. Setz die Person von Hand auf **angemeldet**. Die Zahlung bleibt **bezahlt**, und das Event lässt sich nicht löschen. Das alte Konto kann ein Administrator kurz wieder einstellen, aber nur in einer ruhigen Zeit ([Wechsel des PayPal-Kontos](../betrieb/paypal.md#was-im-hintergrund-läuft)). |
| **… lief über den anderen PayPal-Modus** | Lass einen Administrator unter Admin → PayPal kurz auf den Modus der Zahlung umstellen. |
| **PayPal ist gerade nicht erreichbar** | Versuch es später noch einmal. Die Person bleibt solange **bezahlt**; du kannst sie von Hand auf **angemeldet** setzen und das Eintragen nachholen. |
| **PayPal meldet eine teilweise Erstattung, nennt aber keinen Betrag** | Sieh später noch einmal nach. Bleibt es dabei, setz die Person von Hand auf **angemeldet**. Die Zahlung bleibt **bezahlt** und lässt sich erst eintragen, wenn sie in PayPal ganz erstattet ist. |

## Abmelden und Status ändern nach einer Zahlung

Wer per PayPal bezahlt hat, kann sich nicht selbst abmelden – das geht nur über die Orga. Das gilt auch,
solange PayPal die Zahlung noch prüft, und wenn du die Person ohne Erstattung auf **angemeldet**
zurückgesetzt hast: Solange PayPal Geld der Anmeldung hält, bleibt sie bestehen. **Abmelden** oder
ein **anderer Status** in der Teilnehmerliste erstattet **nichts** automatisch. Deshalb fragt Respawn bei
solchen Personen nach („… hat per PayPal bezahlt (bezahlt von <Nickname>). Die Zahlung wird nicht automatisch erstattet.“, der
Zusatz nur, wenn jemand anderes bezahlt hat) und
wiederholt den Hinweis danach. Soll die Person ihr Geld zurückbekommen, erst **Erstatten**, dann bei Bedarf
abmelden. Hast du sie schon abgemeldet, steht sie nicht mehr in der Teilnehmerliste: Erstatte dann in PayPal und
trag es in der Zahlungsliste [ein](#in-paypal-erstattet-eintragen).

## Event löschen

Ein Event mit PayPal-Zahlungen, bei denen PayPal das Geld schon hält (**bezahlt** oder **PayPal prüft
noch**), lässt sich nicht löschen: Statt des Knopfs steht dort „Das Event hat PayPal-Zahlungen, die nicht
erstattet sind. Bitte erst erstatten, dann löschen.“ Bezahlte Zahlungen erstattest du vorher; hast du das schon direkt in PayPal getan, trag es mit
[In PayPal erstattet](#in-paypal-erstattet-eintragen) ein. „PayPal prüft
noch“ erledigt sich von selbst, sobald PayPal die Zahlung freigibt oder ablehnt.
Zahlungen, die nur **auf Bestätigung warten**, halten das Löschen nicht auf: Kommt die Person danach von
PayPal zurück, findet Respawn die Zahlung nicht mehr und bucht nichts ab. Wartet eine schon länger als drei Tage, sieh vorher im
PayPal-Konto nach, ob dort Geld liegt ([Eine Zahlung hängt](#eine-zahlung-hängt)): Mit dem Event verschwindet ihre Order-ID. Dasselbe gilt, wenn jemand
[eine Abbuchung meldet, die Respawn nicht kennt](#eine-abbuchung-die-respawn-nicht-kennt): Klär sie vor dem Löschen.
Auch Zahlungen mit „Geld eingezogen“ halten das Löschen **nicht** auf. Erstatte sie vorher in PayPal und trag es ein: Danach steht die
Capture-ID nur noch im Log des Servers, und nach späten Abbuchungen sucht Respawn bei einem gelöschten Event nicht mehr.
Lief eine bezahlte Zahlung über ein PayPal-Konto, das nicht mehr eingestellt ist, kann Respawn sie weder erstatten noch als erstattet eintragen.
Das Event lässt sich dann nur löschen, wenn ein Administrator das alte Konto dafür kurz wieder einstellt. Auch das geht nur in einer ruhigen Zeit, sonst
brechen laufende Zahlungen ab ([Wechsel des PayPal-Kontos](../betrieb/paypal.md#was-im-hintergrund-läuft)).
Zusätzlich gilt wie immer: Ein Event mit bezahlten Teilnehmern lässt sich nicht löschen
([Event löschen](events.md#event-löschen)).

## Sandbox

Im Modus **Sandbox** zahlen Teilnehmende mit Testkonten von PayPal; es fließt kein echtes Geld. Respawn
behandelt Sandbox-Zahlungen trotzdem wie echte: **Sie setzen Teilnehmende auf bezahlt.** Die Seite
Admin → PayPal warnt deshalb, solange die Sandbox eingestellt ist, und die Zahlungsliste kennzeichnet
Testzahlungen mit **Sandbox**. Vor dem echten Event auf **Live** umstellen und Testzahlungen von Hand
zurücksetzen (Status ändern). Testzahlungen, die noch auf Bestätigung warten, gibt Respawn innerhalb einer Stunde nach dem
Umstellen auf Live auf.

Stellst du für einen Test von **Live auf Sandbox**, bleiben offene Live-Zahlungen stehen, egal ob sie auf Bestätigung warten oder PayPal
sie noch prüft: Respawn kann sie erst wieder ansehen, wenn du zurückstellst. Kommt jemand in der Zeit von PayPal zurück, bucht Respawn noch
nicht ab, sondern kündigt an, die Zahlung automatisch noch einmal zu prüfen. Stell deshalb bald zurück: Was dann älter als 72 Stunden und
noch nicht abgebucht ist, verfällt, und die Person muss neu bezahlen. Was danach mit jeder Zahlung geschieht, steht unter
[Eine Zahlung hängt](#eine-zahlung-hängt).

## Barzahlung und andere Wege

PayPal ist ein zusätzlicher Weg, kein Muss. Bar vor Ort, Überweisung oder Freikarte trägst du wie bisher
von Hand ein: Status der Person in der Teilnehmerliste auf **bezahlt** setzen
([Status](events.md#status-angemeldet-bezahlt-orga)). Auch bei vollem Event darfst du so überbuchen.
Ohne Internet gibt es kein PayPal – vor Ort zählt dann nur der Status ([LAN-Betrieb](../betrieb/lan-betrieb.md)).

---

[Zurück zur Übersicht](../README.md)
