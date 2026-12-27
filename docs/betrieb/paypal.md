# PayPal im Betrieb

Respawn kann den Eintritt eines Events per PayPal kassieren (Orders API v2 von PayPal). Eingerichtet wird das
in der Oberfläche unter **Admin → PayPal** ([PayPal](../orga/paypal.md)); Umgebungsvariablen gibt es dafür
nicht. Diese Seite sagt, was der Server dafür braucht und woher die Zugangsdaten kommen.

## Inhalt

- [Was du brauchst](#was-du-brauchst)
- [Zugangsdaten bei PayPal](#zugangsdaten-bei-paypal)
- [Netz: nur ausgehend](#netz-nur-ausgehend)
- [Was im Hintergrund läuft](#was-im-hintergrund-läuft)
- [Ohne Internet](#ohne-internet)
- [Fehlersuche](#fehlersuche)

## Was du brauchst

- **Ein PayPal-Geschäftskonto** für Live-Zahlungen (für die Sandbox reicht ein kostenloses
  Entwicklerkonto).
- **Client-ID und Secret** einer REST-App bei PayPal – getrennt für Sandbox und Live (siehe unten).
- **`APP_SECRET_KEY`** in der `.env`: Das Secret wird damit verschlüsselt gespeichert; ohne den Schlüssel
  lässt es sich nicht speichern ([Konfiguration](konfiguration.md)). Wird der Schlüssel geändert, lässt sich
  das gespeicherte Secret nicht mehr lesen – dann unter Admin → PayPal neu eintragen.
- **Die öffentliche Adresse** unter Admin → Darstellung, so wie Teilnehmer Respawn im Browser öffnen
  ([Darstellung](../orga/darstellung.md#öffentliche-adresse)). Daraus baut Respawn die Rückwege
  `…/events/<id>/payment/return` und `…/payment/cancel`, auf die PayPal nach dem Bezahlen bzw. Abbrechen
  zurückleitet – nie aus dem Host-Header der Anfrage. Ohne öffentliche Adresse erscheint kein Bezahlknopf.
  Die Adresse muss nur für die Browser der Teilnehmer erreichbar sein, nicht für PayPal.
- **Internet für den Server**, ausgehend zu PayPal (siehe [Netz](#netz-nur-ausgehend)).

Respawn spricht PayPal mit der Go-Standardbibliothek an; es kommt kein zusätzlicher Container und keine
Bibliothek von PayPal dazu.

## Zugangsdaten bei PayPal

1. Melde dich unter https://developer.paypal.com mit dem PayPal-Konto an, das das Geld bekommen soll.
2. Öffne **Apps & Credentials**. Oben wählst du zwischen **Sandbox** und **Live** – beide haben eigene Apps
   und eigene Zugangsdaten.
3. Lege mit **Create App** eine App vom Typ **Merchant** an (Name z. B. „Respawn“). In der Sandbox legt
   PayPal dazu ein Test-Händlerkonto an.
4. Kopiere **Client ID** und **Secret** der App und trage sie unter Admin → PayPal ein – mit dem passenden
   Modus (Sandbox oder Live).
5. Für Tests in der Sandbox: Unter **Sandbox → Accounts** findest du ein Test-Käuferkonto (Personal); mit
   dessen E-Mail und Passwort „bezahlst“ du auf der Sandbox-Seite von PayPal.

Webhooks musst du in der App nicht einrichten, und die Rückweg-Adressen trägt Respawn bei jeder Zahlung
selbst ein.

## Netz: nur ausgehend

Respawn ruft PayPal nur von sich aus an:

| Modus | API (vom Server aus) | Bezahlseite (vom Browser aus) |
|---|---|---|
| Live | `https://api-m.paypal.com` | `https://www.paypal.com` |
| Sandbox | `https://api-m.sandbox.paypal.com` | `https://www.sandbox.paypal.com` |

- Der Container muss die **API** über HTTPS (Port 443) erreichen; Proxy oder Firewall entsprechend öffnen.
- **Keine Webhooks, keine eingehende Verbindung:** PayPal muss Respawn nie erreichen. Respawn kann also
  hinter NAT im LAN stehen. Die Bezahlseite öffnet der Browser der Teilnehmer; nur er braucht Internet,
  und nur er kehrt über die öffentliche Adresse zu Respawn zurück.
- Die Content-Security-Policy von Respawn erlaubt Formular-Weiterleitungen nur zu den beiden PayPal-Bezahlseiten
  oben (und zu Discord).

## Was im Hintergrund läuft

Ein **Ticker** prüft jede Minute höchstens 20 Zahlungen bei PayPal, die offenen zuerst:

- Hat jemand bei PayPal bestätigt, ist aber nicht zurückgekommen (Fenster zu, PayPal-App), bucht Respawn ab
  und setzt „bezahlt“ – mit denselben Prüfungen wie beim Rückweg (Platz frei, noch angemeldet, Event nicht
  vorbei).
- Zahlungen, die PayPal noch prüft, werden „bezahlt“ oder „abgelehnt“, sobald PayPal entschieden hat, oder „erstattet“,
  wenn die Orga sie inzwischen in PayPal erstattet hat.
  Respawn gibt sie nie auf, denn PayPal hält dafür schon Geld; nach 72 Stunden schaut der Ticker nur noch
  stündlich nach. Stammen sie aus dem anderen Modus (Sandbox/Live), kann Respawn sie erst wieder prüfen, wenn
  der Modus zurückgestellt ist – bis dahin meldet das Log sie stündlich. Kennt PayPal die Abbuchung nicht (etwa nach
  einem Wechsel des PayPal-Kontos), fragt der Ticker ebenfalls stündlich nach, meldet es im Log und kennzeichnet die
  Zahlung für die Orga ([Status einer Zahlung](../orga/paypal.md#status-einer-zahlung)).
- Zahlungen auf „wartet auf Bestätigung“, die älter als 72 Stunden sind, schaut er noch einmal bei PayPal an, bevor er sie aufgibt
  („abgelaufen“). Hat PayPal das Geld, ohne dass Respawn davon wusste, wird die Zahlung **bezahlt**, auch wenn das Event inzwischen
  voll oder vorbei ist. Eine nur bestätigte Zahlung bucht er nach so langer Zeit nicht mehr ab; das geschieht nur noch, wenn die
  Person selbst von PayPal zurückkommt, bevor er sie aufgegeben hat.
- Stellst du auf die **Sandbox** um, warten offene Live-Zahlungen, bis du zurückstellst: Nur das echte PayPal weiß, ob Geld geflossen
  ist. Stellst du auf **Live** um, verfallen offene Sandbox-Zahlungen innerhalb einer Stunde, denn dort fließt kein echtes Geld.
- Zahlungen, die Respawn **nicht abgebucht** hat, schaut er noch rund 24 Stunden lang alle 10 Minuten an: PayPal kann eine
  Abbuchung, die in die Zeitüberschreitung lief, danach noch ausführen. Findet er dort Geld, kennzeichnet er die Zahlung
  zum Erstatten ([Status einer Zahlung](../orga/paypal.md#status-einer-zahlung)) und schreibt einen Fehler ins Log. Der erste
  Blick nach Ablauf der 24 Stunden ist der letzte. Nach dem Update auf eine Version mit dieser Prüfung bekommt also jede
  ältere solche Zahlung genau einen. Scheitert der letzte Blick, fragt er nicht noch einmal; im Log steht dann
  `checking open payments failed` oder `looking for a late capture failed` mit der Nummer der Zahlung. Such sie in dem Fall
  selbst im PayPal-Konto ([Zahlung zu einer Nummer finden](#zahlung-zu-einer-nummer-finden)); was mit gefundenem Geld geschieht, steht unter
  [Eine Abbuchung, die Respawn nicht kennt](../orga/paypal.md#eine-abbuchung-die-respawn-nicht-kennt). Ausnahme: Waren in derselben
  Runde schon offene Zahlungen an PayPal gescheitert und hat es keine beantwortet, zählt der Blick nicht, und Respawn fragt wieder.

**Wenn PayPal nicht antwortet:** Scheitert der Blick auf eine offene Zahlung, rückt sie ans Ende der Warteschlange, und der
Ticker macht mit der nächsten weiter. So hält eine Zahlung, zu der PayPal immer einen Fehler liefert, die anderen nicht auf.
Nach zwei Ausfällen in einer Runde wartet der Rest auf die nächste Minute. Nach einem längeren Ausfall holt der Ticker die Zahlungen
von selbst nach, auch wenn der Server oder PayPal in Respawn tagelang aus war. Es gibt vier Einschränkungen:

- Zahlungen, die älter als 72 Stunden sind, kommen erst nach bis zu einer Stunde wieder dran.
- Hatte die Person bestätigt, aber PayPal noch nichts abgebucht, bucht der Ticker nach über 72 Stunden nicht mehr ab. Die Zahlung wird
  „abgelaufen“, und die Person muss neu bezahlen.
- Zeigt PayPal die Order einer Zahlung nicht, gibt Respawn irgendwann auf und schreibt eine Warnung mit der Order-ID ins Log
  (`gave up an open paypal payment that paypal does not show`). Weist PayPal die Abfrage der Order ab, geschieht das nach 72 Stunden. Liefert
  PayPal zu ihr nur Fehler, muss die Zahlung älter als 30 Tage sein, und der Fehler muss einen ganzen Tag lang bei jedem Blick gekommen sein,
  obwohl PayPal erreichbar war. Ein Neustart von Respawn beginnt den Tag von vorn. In der Zahlungsliste steht sie dann auf „abgelaufen“ ohne
  Markierung. Sieh selbst im PayPal-Konto nach; ist dort Geld, geht es weiter unter
  [Eine Abbuchung, die Respawn nicht kennt](../orga/paypal.md#eine-abbuchung-die-respawn-nicht-kennt).
- War beim letzten Blick auf eine nicht abgebuchte Zahlung keine offene Zahlung dran, fragt er nach ihr nicht noch einmal (siehe oben).

**Vor einem Wechsel des PayPal-Kontos** (andere Client-ID) such eine ruhige Zeit, in der in keinem Event Zahlungen auf „wartet auf
Bestätigung“ oder „PayPal prüft noch“ stehen. Das neue Konto kennt die alten Zahlungen voraussichtlich nicht:

- **Wartet auf Bestätigung:** Sagt PayPal, dass es die Order nicht kennt, gibt Respawn die Zahlung beim nächsten Blick auf, ohne Warnung im
  Log. Weist es die Abfrage ab, geschieht es nach 72 Stunden mit Warnung. Beides sieht in der Zahlungsliste gleich aus („abgelaufen“).
  Vergleich diese Zahlungen nach dem Wechsel mit dem alten Konto. Findest du dort Geld, geht es weiter unter
  [Eine Abbuchung, die Respawn nicht kennt](../orga/paypal.md#eine-abbuchung-die-respawn-nicht-kennt).
- **PayPal prüft noch:** bleibt stehen, bis du auf das alte Konto zurückstellst. Sieh solange dort nach.
- **Bezahlt:** Respawn erstattet immer über das eingestellte Konto und sieht auch nur dort nach. **Erstatten** und
  [In PayPal erstattet](../orga/paypal.md#in-paypal-erstattet-eintragen) scheitern dann bei allen früheren Zahlungen. Lass deshalb die Orga
  **vor** dem Wechsel eintragen, was sie im alten Konto schon erstattet hat. Will nach dem Wechsel jemand Geld aus einer alten Zahlung zurück,
  erstatte im alten Konto und setz den Status der Person von Hand. In Respawn bleibt die Zahlung **bezahlt**, und ihr Event lässt sich nicht
  löschen, bis du das alte Konto kurz wieder einstellst und die Erstattung einträgst. **Auch das Zurückstellen ist ein Wechsel:** Such dafür
  ebenso eine ruhige Zeit. Das alte Konto kennt die Zahlungen des neuen voraussichtlich nicht, und Respawn gibt jede, die gerade auf
  Bestätigung wartet, dann nach wenigen Minuten auf. Wer gerade bezahlt, muss von vorn anfangen.
- **„Geld eingezogen, bitte in PayPal erstatten“:** ebenso. Erstatte und trag diese Zahlungen vor dem Wechsel ein, sonst bleibt die Markierung stehen.

Solange PayPal ausgeschaltet oder nicht eingerichtet ist, tut der Ticker nichts. Abbuchen (Capture) und
Erstatten passieren in einer Datenbank-Transaktion mit Sperre: Ein Platz wird nicht doppelt vergeben und eine
Anmeldung nicht zweimal belastet, auch nicht, wenn Rückweg und Ticker gleichzeitig laufen. Ausnahme sind Abbuchungen,
von denen Respawn erst später erfährt: Sie können ein Event überbuchen oder stehen als „Geld eingezogen“ in der
Zahlungsliste. Höchstens zwei
Abschlüsse oder Erstattungen laufen gleichzeitig; weitere warten kurz im Server, ohne eine Datenbankverbindung
zu belegen – so bleibt der Rest der Seite flüssig, wenn viele Teilnehmer auf einmal bezahlen. Jede Anfrage
an PayPal trägt eine feste `PayPal-Request-Id`, sodass eine wiederholte Anfrage nach einem Netzfehler nicht
doppelt bucht. Vor jedem Erstatten fragt Respawn außerdem, was von der Zahlung schon zurückging, und überweist nichts, solange davon
etwas keiner Person zugeordnet ist.

## Ohne Internet

Ohne Internet gibt es kein PayPal: Teilnehmer erreichen die Bezahlseite nicht, und Respawn kann nicht
abbuchen. Respawn läuft normal weiter; offene Zahlungen schließt der Ticker ab, sobald die Verbindung wieder da
ist. Was nur bestätigt und noch nicht abgebucht ist, bucht er nach 72 Stunden allerdings nicht mehr von selbst ab
([Wenn PayPal nicht antwortet](#was-im-hintergrund-läuft)). Vor Ort zahlt man bar, die Orga setzt den Status von Hand auf „bezahlt“
([LAN-Betrieb](lan-betrieb.md)).

## Fehlersuche

- Unter Admin → PayPal **Verbindung prüfen**: Respawn holt ein Zugriffstoken und meldet gleich, was schiefging – etwa „PayPal lehnt
  Client-ID oder Secret ab. Stimmt der Modus (Sandbox oder Live)?“ oder „PayPal ist gerade nicht erreichbar.“ Der **Letzte Fehler**
  zeigt den technischen Wortlaut dazu, auch den der Hintergrundprüfung. Nach dem nächsten erfolgreichen Aufruf verschwindet er.
  Steht dort bei „nicht erreichbar“ dauerhaft `api answered 403`, hilft Abwarten nicht: Dann sperrt eine Firewall, ein Proxy oder PayPal
  selbst den Server.
- Kommt ein Letzter Fehler `checking payment <Nummer>: …` über Stunden **immer mit derselben Nummer** wieder, obwohl **Verbindung prüfen**
  gelingt und andere Zahlungen durchgehen, liegt es an dieser einen Zahlung:
  [Zahlung zu einer Nummer finden](#zahlung-zu-einer-nummer-finden). Er kommt jede Minute, bei einer Zahlung, die älter als
  72 Stunden ist, nur noch jede Stunde; dazwischen kann er verschwinden, im Log steht er weiter. Wechseln die Nummern, sind bei PayPal
  gerade alle Zahlungen gestört: abwarten.
- Kein Bezahlknopf? PayPal aktiv, öffentliche Adresse gesetzt, Eintritt im Event, Person mit Status
  „angemeldet“, Event nicht vorbei und nicht ausgebucht?
- Die Zahlungsliste des Events (Verwaltung → Events → Event → **Alle Zahlungen**) zeigt je Zahlung Status, Grund und
  die Order-, Capture- und Refund-ID, mit denen du die Zahlung im PayPal-Konto wiederfindest.
- Im Log (englisch) stehen u. a.:
  - `event payment completed`, `event payment completed by the ticker`, `event payment refunded`, `event payment share refunded` – Erfolg,
  - `refund at paypal recorded`, `payment recorded as declined at paypal` – die Orga hat eingetragen, was direkt in PayPal geschah (wer in `by`,
    Betrag in `refunded_cents`); Respawn hat dabei nichts überwiesen,
  - `money that went back at paypal belongs to nobody of the payment` – beim Eintragen blieb Geld übrig (Betrag in `unassigned_cents`). Meist wurde
    vorher jemand mit weniger eingetragen, als am Ende zurückging, wegen eines Abzugs oder eines zu kleinen Betrags. Dann ist nichts zu tun. Sonst
    im PayPal-Konto nachsehen, warum mehr zurückging,
  - `asking paypal for the refunds of a payment failed` – PayPal sagte vor einem Erstatten oder auf der Seite „In PayPal erstattet“ nicht, was
    schon zurückging (Grund in `error`); es wurde nichts überwiesen und nichts eingetragen. Kennt PayPal die Zahlung nicht, lief sie
    meist über ein anderes PayPal-Konto,
  - `refunding although paypal does not say how much went back` – PayPal nannte nur „teilweise erstattet“ ohne Betrag. Weil Respawn für diese
    Zahlung selbst schon erstattet hatte, ging es weiter: im PayPal-Konto nachsehen, ob dort zusätzlich jemand von Hand erstattet hat,
  - `paypal named a refund that it had made before, no new money went back` – eine frühere Antwort von PayPal war verloren gegangen, das Geld
    ging nur einmal zurück: [prüfen, ob es auch für jemand anderen eingetragen ist](../orga/paypal.md#meldung-es-wurde-nichts-überwiesen),
  - `creating the paypal order failed`, `completing a payment after the return failed`,
    `refunding a payment failed`, `checking open payments failed`, `paypal connection test failed` –
    mit der Fehlermeldung von PayPal (`issue`, `debug_id` für den PayPal-Support),
  - `checking an open payment failed` – der Blick auf eine offene Zahlung ist gescheitert (Nummer in `payment`, Grund in
    `error`). Einmalig ist nichts zu tun, der Ticker fragt wieder. Steht dieselbe Nummer immer wieder da, sieh die Zahlung im
    PayPal-Konto an,
  - `gave up an open paypal payment that paypal does not show` – Respawn hat eine offene Zahlung aufgegeben, ohne zu wissen, ob PayPal
    abgebucht hat (Order-ID in `order`, Grund in `error`): im PayPal-Konto nachsehen und dort gefundenes Geld erstatten oder die Person
    von Hand auf „bezahlt“ setzen ([Eine Abbuchung, die Respawn nicht kennt](../orga/paypal.md#eine-abbuchung-die-respawn-nicht-kennt)). Kommen mehrere solche Zeilen auf
    einmal, liegt es eher am PayPal-Konto oder an den Rechten der App als an den einzelnen Zahlungen,
  - `taking over a paypal capture that was not recorded` – PayPal hatte abgebucht, ohne dass Respawn davon wusste, und Respawn verbucht es
    jetzt. Folgt `event payment completed` oder `event payment completed by the ticker`, ist sie bezahlt, und zu tun ist nichts. Folgt
    `checking an open payment failed` oder `completing a payment after the return failed`, ist das Speichern gescheitert, und der
    Ticker versucht es wieder. Folgt `paypal took the money of a second payment`, hat die Person doppelt bezahlt:
    die Zahlung in PayPal erstatten,
  - `paypal client secret cannot be decrypted` – `APP_SECRET_KEY` wurde geändert, Secret neu eintragen,
  - `payment completed on a fully booked event` – eine Zahlung, die PayPal erst später freigegeben oder von der Respawn erst später
    erfahren hat, hat das Event überbucht,
  - `paypal does not know the capture of a pending payment` – PayPal kennt die Abbuchung einer Zahlung nicht, die noch
    geprüft wird: im PayPal-Konto nachsehen (steht auch in der Zahlungsliste),
  - `paypal captured another amount than the payment` – PayPal hat einen anderen Betrag eingezogen, die Person ist trotzdem
    bezahlt: im PayPal-Konto nachsehen (steht auch in der Zahlungsliste),
  - `a payment was partly refunded at paypal before respawn recorded its capture` – ein Teil ging schon in PayPal zurück,
    die Personen sind trotzdem bezahlt: im PayPal-Konto nachsehen und die Erstattung in der Zahlungsliste
    [eintragen](../orga/paypal.md#in-paypal-erstattet-eintragen),
  - `a payment was refunded at paypal before respawn recorded its capture` – in PayPal ganz erstattet, die Zahlung steht auf
    „erstattet“, zu tun ist nichts,
  - `paypal took the money of a second payment of one registration` (Fehler) – doppelt eingezogen, den Betrag
    im PayPal-Konto erstatten und danach in der Zahlungsliste eintragen (sie markiert die Zeile mit „Geld eingezogen,
    bitte in PayPal erstatten“),
  - `paypal captured a payment that respawn had already given up` (Fehler) – PayPal hat nach der Absage doch noch abgebucht:
    genauso im PayPal-Konto erstatten und eintragen,
  - `looking for a late capture failed` – der Blick auf eine nicht abgebuchte Zahlung ist gescheitert (Grund in `error`). Bis
    24 Stunden nach der Absage fragt Respawn noch einmal, danach nicht mehr: dann im PayPal-Konto nachsehen
    ([Eine Abbuchung, die Respawn nicht kennt](../orga/paypal.md#eine-abbuchung-die-respawn-nicht-kennt)). Steht in
    `error` `late capture not saved`, hat PayPal das Geld (Capture-ID dahinter), und nur das Speichern scheiterte: Respawn
    versucht es in der nächsten Runde wieder.
- Secret, Token und Authorization-Header stehen nie im Log.

### Zahlung zu einer Nummer finden

Die Hintergrundprüfung nennt im Log und im „Letzten Fehler“ die Nummer der Zahlung in Respawn. PayPal kennt sie nicht, dort suchst du
mit Order- oder Capture-ID. Beide und das Event liefert die Datenbank:

```sh
podman compose exec db psql -U respawn -d respawn \
  -c "SELECT event_id, status, paypal_order_id, paypal_capture_id FROM event_payments WHERE id = <Nummer>"
```

In der Verwaltung steht die Zahlung in der Zahlungsliste des Events, an derselben Order-ID zu erkennen. Was die Orga dann tut, hängt
vom `status` ab: bei `created` und `pending` [Eine Zahlung hängt](../orga/paypal.md#eine-zahlung-hängt), bei `not_captured` und `expired`
[Eine Abbuchung, die Respawn nicht kennt](../orga/paypal.md#eine-abbuchung-die-respawn-nicht-kennt).

---

[Zurück zur Übersicht](../README.md)
