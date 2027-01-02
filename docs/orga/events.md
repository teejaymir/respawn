# Events verwalten

Ein Event ist eine Lanparty mit Namen und Zeitraum. Unter **Verwaltung → Events** legst du Events an,
pflegst die Anmelderegeln und verwaltest die Teilnehmerliste. Dafür brauchst du das Recht
**Events verwalten** (`events.manage`), das die Orga standardmäßig hat.

## Inhalt

- [Event anlegen oder bearbeiten](#event-anlegen-oder-bearbeiten)
- [Sichtbarkeit: nur für bestimmte Rollen](#sichtbarkeit-nur-für-bestimmte-rollen)
- [Die Seite eines Events im Admin](#die-seite-eines-events-im-admin)
- [Teilnehmerliste](#teilnehmerliste)
- [Mit oder ohne Eintritt](#mit-oder-ohne-eintritt)
- [Status: angemeldet, bezahlt, Orga](#status-angemeldet-bezahlt-orga)
- [Personen anmelden und entfernen](#personen-anmelden-und-entfernen)
- [Platzvergabe](#platzvergabe)
- [Am Einlass](#am-einlass)
- [Event löschen](#event-löschen)
- [Was Teilnehmer sehen](#was-teilnehmer-sehen)

## Event anlegen oder bearbeiten

1. Öffne **Verwaltung → Events** und klicke auf **Event anlegen** – oder öffne ein Event und klicke auf
   **Bearbeiten**.
2. Fülle das Formular aus:

| Feld | Bedeutung |
|---|---|
| **Name** | z. B. „Respawn 2027“ |
| **Beginn** / **Ende** | Datum und Uhrzeit (Ortszeit des Servers) |
| **Max. Teilnehmer** | 1–10000. Kostet das Event Eintritt, belegen nur **bezahlte** Anmeldungen einen Platz, sonst jede (außer Orga) |
| **Eintritt** | **Kostet Eintritt** oder **Eintritt frei**, siehe [Mit oder ohne Eintritt](#mit-oder-ohne-eintritt) |
| **Eintritt in €** | nur bei **Kostet Eintritt**: 0,01 bis 1000 €, z. B. `25` oder `12,50`. Mit eingerichtetem PayPal zahlen Angemeldete online und gelten danach als bezahlt ([PayPal](paypal.md#eintritt-im-event)) |
| **Mindestalter** | 0 = keins; maßgeblich ist das Alter **zu Beginn des Events** |
| **Anmeldung ab** *(optional)* | ab wann sich Nutzer selbst anmelden können; leer = sofort |
| **Nur für bestimmte Rollen sichtbar** | Ohne Haken ist das Event öffentlich. Mit Haken wählst du die Rollen darunter, siehe [Sichtbarkeit](#sichtbarkeit-nur-für-bestimmte-rollen) |
| **Tokens pro Person** | so viele Tokens darf jede Person bei diesem Event für Turniere ausgeben (0–1000, Standard 10) |
| **Orga darf an Turnieren teilnehmen** | Ausschalten entfernt die Orga aus Turnieren in der Anmeldephase (Tokens werden erstattet) |
| **Location** *(optional)* | wo das Event stattfindet (siehe [Locations](locations.md)) |
| **Sitzplan** *(optional)* | einer der Sitzpläne der gewählten Location |
| **Platzwahl ab** *(optional)* | ab wann bezahlte Teilnehmer (bei freiem Eintritt alle Angemeldeten) ihren Platz im Sitzplan selbst wählen; leer = keine Platzwahl, nur die Orga vergibt Plätze. Geht nur mit Sitzplan und muss vor dem Ende des Events liegen |
| **Platzwahl bis** *(optional)* | danach stehen die Plätze fest; leer = bis zum Ende des Events. Nur zusammen mit „Platzwahl ab“, danach und höchstens bis zum Event-Ende |

3. Speichere das Formular.

Hat jemand anderes (oder du in einem anderen Tab) das Event gespeichert, seit du das Formular geöffnet hast,
speichert Respawn nicht, sondern meldet „Der Eintrag wurde inzwischen geändert …“. Sichere deine Änderungen und
lade die Seite neu. Anmeldungen, Zahlungen und Platzwahl zählen nicht als Änderung.

Die Auswahl **Sitzplan** lädt neu, sobald du eine andere Location wählst – es erscheinen nur die
Sitzpläne dieser Location. Ein Sitzplan geht nur zusammen mit einer Location.

**Sitzplan wechseln:** Sind für das Event schon Plätze reserviert oder gesperrt, lässt sich der Sitzplan
(oder die Location) nicht mehr ändern („Für dieses Event sind Plätze reserviert oder gesperrt …“) – sonst
zeigten die Reservierungen auf Plätze eines anderen Plans. Gib die Plätze vorher frei.

Ob ein Event *demnächst* stattfindet, *läuft* oder *vorbei* ist, ergibt sich automatisch aus der
aktuellen Uhrzeit. Die Selbstanmeldung endet mit dem Ende des Events.

## Sichtbarkeit: nur für bestimmte Rollen

Normalerweise ist ein Event öffentlich. Für eine geschlossene Runde (z. B. eine Orga-LAN) setzt du im Formular
den Haken **Nur für bestimmte Rollen sichtbar** und wählst darunter eine oder mehrere
[Rollen](nutzer-und-rollen.md). Dann sehen das Event nur:

- wer mindestens eine der gewählten Rollen hat,
- wer **Events verwalten** (`events.manage`) oder **Check-in** (`events.check_in`) darf,
- wer bereits **angemeldet** ist – auch wenn die Rolle inzwischen fehlt oder die Orga die Person selbst
  angemeldet hat.

Für alle anderen gibt es das Event nicht: Es steht nicht auf der Startseite, nicht unter **Events**, nicht in
„Meine LAN“ und nicht in der Event-Auswahl der Support-Tickets, und jede Adresse unter `/events/<id>`
antwortet mit „nicht gefunden“ – auch der Name wird nicht verraten. Wer nicht eingeloggt ist, sieht
eingeschränkte Events nie. Außerhalb von Respawn gibt es eine Ausnahme: den Ticket-Kanal auf Discord (siehe unten).

Gut zu wissen:

- **Haken ohne Rolle:** Nur die Event-Verwaltung und Angemeldete sehen das Event. So legst du es an, bevor du
  selbst Personen anmeldest.
- **Rolle gelöscht:** Das Event bleibt eingeschränkt – auch wenn es die letzte gewählte Rolle war.
- **Discord:** Turniere dieses Events werden nicht im Ankündigungs-Kanal gepostet; die Teilnehmer bekommen
  ihre Direktnachrichten weiterhin.
- **Ticket-Kanal auf Discord:** Gehört ein Ticket zu diesem Event, nennt der
  [Post im Ticket-Kanal](support.md#nachrichten-auf-discord) den Namen des Events. Wer den Kanal lesen kann, erfährt
  ihn also. Gib den Kanal deshalb nur für das Support-Team frei.
- **News** richten sich nicht danach: Erwähnst du das Event in einer News, steht der Name öffentlich.
- **Verwaltung:** Turniere, Rundmails, Support und Locations zeigen auch eingeschränkte Events. Wer nur
  dort arbeitet, sieht die öffentliche Event-Seite trotzdem nur mit Rolle oder Anmeldung.

![Formular eines Events mit der Karte „Sichtbarkeit“](../bilder/admin-event-sichtbarkeit.png)

Die Liste unter **Verwaltung → Events** markiert das Event mit **eingeschränkt**, seine Admin-Seite nennt unter
**Sichtbar für** die Rollen, und die Event-Seite zeigt „Nur für: …“.

## Die Seite eines Events im Admin

Ein Klick auf ein Event in der Liste öffnet seine Admin-Seite.

![Admin-Seite eines Events mit Eckdaten, Teamplanung und Turnieren](../bilder/admin-event.png)

Oben stehen die Eckdaten: **Zeitraum**, **Status**, **Plätze** (z. B. „8 / 30 bezahlt“, ohne Eintritt „8 / 30 belegt“, bei vollem
Event „ausgebucht“), **Eintritt**, **Mindestalter**, **Anmeldung ab**, **Sichtbar für**, **Turnier-Tokens**, **Orga in Turnieren**,
**Location** (mit Adresse und, falls angegeben, Website), **Sitzplan** und – mit Sitzplan – **Platzwahl** (ab/bis oder „aus“). Geändert wird nur über **Bearbeiten**;
**Auf der Seite ansehen** öffnet die öffentliche Event-Seite.

Darunter folgen die Bereiche **Teamplanung** (siehe [Teamplanung](teamplanung.md)), **Platzvergabe** (nur
mit Sitzplan, siehe [Platzvergabe](#platzvergabe)), **Turniere**,
**PayPal-Zahlungen** (bei Events mit Eintritt oder Zahlungen; Zähler und Link zur Zahlungsliste, siehe
[PayPal](paypal.md#zahlungen-ansehen)) und die **Teilnehmerliste**.

## Teilnehmerliste

![Teilnehmerliste eines Events mit Suche, Filter und Status-Auswahl](../bilder/admin-event-teilnehmer.png)

- **Suchen** nach Nickname, Name, Clan oder E-Mail.
- **Filtern** nach Status („Alle Status“, angemeldet, bezahlt, Orga).
- Lange Listen lassen sich mit **Zurück** / **Weiter** blättern.

Je Person zeigt die Liste das **Alter** zu Beginn des Events (markiert, wenn es unter dem
Mindestalter liegt), den **Status** als Auswahl, die **E-Mail** und **Angemeldet am**. Wer per PayPal
bezahlt hat, trägt unter dem Status das Zeichen **PayPal 25,00 €** (bzw. **PayPal prüft noch**), bei einem
anderen Zahler mit dem Zusatz **· von <Nickname>**; mit dem
Recht „PayPal-Zahlungen erstatten“ steht in der Zeile der Knopf **Erstatten**
([PayPal](paypal.md#erstatten)).

## Mit oder ohne Eintritt

Im Formular wählst du **Kostet Eintritt** oder **Eintritt frei**. Davon hängt ab, was der Status einer Anmeldung erlaubt:

![Formular eines Events mit der Auswahl „Kostet Eintritt“ und dem Betrag](../bilder/admin-event-eintritt.png)

| Status | Event mit Eintritt | Event ohne Eintritt |
|---|---|---|
| **angemeldet** | belegt keinen Platz, wählt keinen Sitzplatz, spielt in keinem Turnier mit | belegt einen Platz, wählt einen Sitzplatz, spielt in Turnieren mit |
| **bezahlt** | belegt einen Platz, wählt einen Sitzplatz, spielt in Turnieren mit | genauso, der Status ist hier aber nicht nötig |
| **Orga** | belegt keinen Platz, den Sitzplatz vergibt die Orga, Turniere nur mit **Orga darf an Turnieren teilnehmen** | genauso |

**Volles Event ohne Eintritt:** Sind so viele angemeldet, wie **Max. Teilnehmer** erlaubt, kann sich niemand mehr selbst anmelden. Auf der
Event-Karte steht dann „Ausgebucht – im Moment ist kein Platz frei.“ Meldet sich jemand ab, kann sich anmelden, wer zuerst kommt; eine
Warteliste gibt es nicht. Orga und Kasse dürfen weiter anmelden und sehen eine Warnung.

**Von „Eintritt frei“ auf „Kostet Eintritt“ umstellen** nimmt allen mit Status **angemeldet** beim Speichern ihren Sitzplatz und ihre Turniere in
der Anmeldephase (Tokens erstattet). Ist die Person Kapitän, löst sich ihr Team auf, auch für Mitglieder, die bezahlt haben oder zur Orga gehören.
Läuft das Event schon, trifft es auch Eingecheckte; ihr Check-in bleibt. Das Formular warnt vorher, die Meldung danach nennt die Zahlen, zum Beispiel
„3 Sitzplätze freigegeben, 4 Turnier-Einträge entfernt (Tokens erstattet).“ Wer seinen Sitzplatz verliert, bekommt eine Nachricht mit dem Grund
([E-Mail](e-mail.md#welche-mails-respawn-verschickt), [Push](push.md#welche-nachrichten-respawn-schickt)). Wer nur aus einem Turnier fällt, bekommt keine, sag es diesen Leuten selbst.

So geht es danach weiter:

1. Wer dir den Eintritt schon gegeben hat, bekommt in der Teilnehmerliste von Hand den Status **bezahlt**. Vorher geht das nicht: Solange das Event frei ist,
   steht „bezahlt“ dort nicht zur Auswahl.
2. Alle anderen zahlen per PayPal oder bar. Ist PayPal eingerichtet, erscheint der Knopf dafür sofort auf der Event-Karte. Wer schon **eingecheckt** ist und bar zahlt, bekommt den Status
   **bezahlt** von dir in der Teilnehmerliste: Die Kasse zeigt bei dieser Person nur noch **Rückgängig**, sie weist nicht darauf hin, dass noch Geld fehlt. Ohne das Recht **Events verwalten** geht es
   an der Kasse mit **Rückgängig**, **Bezahlt**, **Einchecken**.
3. Mit dem Status **bezahlt** wählen die Leute Sitzplatz und Turniere neu, solange Platzwahl und Anmeldephase offen sind. Ihr alter Sitzplatz kann inzwischen vergeben sein. Ist die Platzwahl
   vorbei, vergibst du den Platz. Ist die Startzeit eines Turniers vorbei, trägst nur noch du Leute ein. Ist es schon ausgelost, geht auch das nicht mehr: Dann
   kommt jemand nur noch in ein bestehendes Team, als Ersatz oder wo jemand fehlt ([Turnierablauf](turnierablauf.md)).

Stellst du wieder auf **Eintritt frei** zurück, kommen Sitzplätze und Turniere nicht von selbst wieder.

**Von „Kostet Eintritt“ auf „Eintritt frei“ umstellen** nimmt niemandem etwas weg. Alle Angemeldeten dürfen sofort einen Sitzplatz wählen und mitspielen. Sind mehr Leute
angemeldet, als Plätze da sind, sagt es die Meldung; es bleiben trotzdem alle angemeldet. Dieselbe Meldung kommt, wenn du bei einem freien Event **Max. Teilnehmer** unter die Zahl der Angemeldeten senkst. Läuft die Platzwahl schon, geht keine Nachricht darüber hinaus. Geld, das schon
bezahlt wurde, erstattet Respawn nicht von selbst, siehe [PayPal](paypal.md#eintritt-nachträglich-abschaffen).

**Ist das Event vorbei,** ändert das Umstellen nichts an Sitzplätzen und Turnieren.

## Status: angemeldet, bezahlt, Orga

Jede Anmeldung hat einen von drei Status:

| Status | Bedeutung |
|---|---|
| **angemeldet** | hat sich angemeldet. Kostet das Event Eintritt, fehlt noch die Zahlung, und die Person belegt keinen Platz. Bei einem Event ohne Eintritt genügt dieser Status für alles |
| **bezahlt** | belegt einen Platz; kann sich nicht mehr selbst abmelden. Setzt Respawn nach einer PayPal-Zahlung selbst (auch wenn jemand anderes für die Person bezahlt hat), sonst die Orga von Hand (bar, Überweisung …). Bei einem Event ohne Eintritt steht er nicht zur Auswahl, außer die Person hat ihn schon |
| **Orga** | gehört zum Team des Events (Teamplanung) |

So änderst du den Status:

1. Wähle in der Zeile der Person den neuen Status in der Auswahl.
2. Die Änderung wird sofort gespeichert.

Was beim Wechsel passiert:

- **Plätze:** Nur „bezahlt“ zählt. Sind alle Plätze bezahlt, zeigt das Event „Ausgebucht“ –
  anmelden geht trotzdem, nur bezahlen übersteigt dann das Limit („überbucht“). Bei einem Event ohne Eintritt
  zählt auch „angemeldet“, und ein volles nimmt keine eigenen Anmeldungen mehr an.
- **Turniere:** Mitspielen dürfen Bezahlte (ohne Eintritt alle Angemeldeten) und – wenn das Event es erlaubt – die Orga. Wer diese
  Berechtigung verliert (anderer Status, abgemeldet, entfernt, oder „Orga darf an Turnieren
  teilnehmen“ wird ausgeschaltet), wird aus allen Turnieren des Events **in der Anmeldephase**
  ausgetragen und bekommt die Tokens zurück; war er Kapitän, wird sein Team aufgelöst (alle Mitglieder
  bekommen ihre Tokens zurück). **Ausgeloste, laufende und beendete Turniere bleiben unverändert.** Nimmst du die Auslosung
  zurück oder setzt du das Turnier zurück, entfernt Respawn alle, die nicht mehr teilnehmen dürfen.
- **Teamplanung:** Wer den Status **Orga** verliert (anderer Status, abgemeldet oder entfernt),
  verliert bei diesem Event seine angekreuzte Anwesenheit und alle Schicht-Einträge.
- **Sitzplatz:** Kostet das Event Eintritt, haben nur **bezahlt** und **Orga** einen Platz im Sitzplan. Wer auf **angemeldet**
  zurückfällt (von Hand oder durch eine Erstattung), verliert seinen Platz – der Hinweis „Platz A-12 freigegeben.“ steht dann
  in der Meldung. Ein Wechsel zwischen bezahlt und Orga behält den Platz, ohne Eintritt jeder Wechsel. Wer abgemeldet oder
  entfernt wird, verliert ihn immer.

## Personen anmelden und entfernen

**Anmelden durch die Orga:**

1. Suche unter **Teilnehmer anmelden** nach Nickname, Name oder E-Mail.
2. Wähle bei der gefundenen Person den Status und klicke auf **Anmelden**.

Dabei gelten Mindestalter, Teilnehmerlimit und Anmeldebeginn **nicht** – du kannst also auch
Minderjährige oder über das Limit hinaus anmelden. Bei Überbuchung erscheint eine Warnung (ohne Eintritt zählt
dafür jede Anmeldung außer Orga). Gesperrte Konten
findet die Suche nicht, und sie lassen sich auch sonst nicht anmelden.

**Entfernen:** Klicke in der Zeile der Person auf **Abmelden**. Die Anmeldung verschwindet samt
Teamplanung-Einträgen.

**Achtung bei PayPal-Zahlungen:** Abmelden oder ein anderer Status erstattet eine PayPal-Zahlung **nicht**.
Respawn fragt bei solchen Personen nach und weist danach noch einmal darauf hin. Soll das Geld zurück, erst
**Erstatten** ([PayPal](paypal.md#abmelden-und-status-ändern-nach-einer-zahlung)). Wer direkt im PayPal-Konto erstattet,
trägt es danach in der Zahlungsliste ein ([Anleitung](paypal.md#in-paypal-erstattet-eintragen)).

## Platzvergabe

Hat das Event einen Sitzplan, steht auf seiner Seite die Karte **Platzvergabe** („7 von 80 Plätzen
vergeben · 18 mit Anspruch“). **Platzvergabe öffnen** führt zur Seite der Platzvergabe. Dafür brauchst du
zusätzlich das Recht **Plätze vergeben** (`seats.manage`), das die Orga standardmäßig hat.

![Platzvergabe mit Sitzplan, Liste und gesperrten Plätzen](../bilder/admin-event-platzvergabe.png)

Die Platzvergabe gilt **immer** – auch vor, nach oder ganz ohne Platzwahl der Teilnehmer:

- **Sitzplan:** wie auf der Event-Seite, mit den Nicknames als Tooltip und den gesperrten Plätzen. Hier
  schaust du ihn nur an; Plätze wählst du auf einer eigenen Seite (**Zuweisen**, **Umsetzen**, **Platz sperren**).
  Gesperrt ist ein Platz, wenn die Orga ihn **für dieses Event** gesperrt hat oder der **Sitzplan** ihn sperrt
  (im [Editor](locations.md#plätze-sperren) gesetzt, gilt für alle laufenden und kommenden Events).
- **Platz zuweisen:** In der Liste **Teilnehmer und Orga** (nur **bezahlt** oder **Orga**, ohne Eintritt alle Angemeldeten – Orga-Mitglieder
  bekommen ihren Platz nur hier) klickst du bei der Person auf **Zuweisen**, hat sie schon einen Platz, auf
  **Umsetzen**. Es öffnet sich eine Seite, die nur den Sitzplan zeigt („Platz für <Nickname> wählen“): Ihr
  jetziger Platz ist lila markiert, alle freien Plätze sind anklickbar – **ein Klick auf einen freien Platz
  weist ihn zu** („… sitzt jetzt auf Platz A-02“, beim Umsetzen „… umgesetzt: von A-02 auf A-03“) und führt
  zurück zur Liste, mit derselben Suche, demselben Filter und derselben Seite wie vorher.
  **Auch gesperrte Plätze lassen sich wählen** (schraffiert): Die Sperre ist damit für dieses Event aufgehoben,
  die Meldung sagt es. Wird der Platz später wieder frei, bleibt er frei. Eine Sperre aus dem Sitzplan gilt in
  anderen Events und im Plan weiter. **Abbrechen** oder der Link **Platzvergabe** über dem Titel führt zurück,
  ohne etwas zu ändern. Ist der Platz inzwischen vergeben, bleibst du auf der Seite und siehst die Meldung.

  ![Seite „Platz wählen“ für eine Person ohne Platz](../bilder/admin-event-platzvergabe-zuweisen.png)

  Im Feld **Grund** (optional, höchstens 100 Zeichen, z. B. „Platz nahe der
  Tür“) sagst du der Person, warum sie diesen Platz bekommt; sie liest ihn in der Mail und der Push-Nachricht
  „Dein Platz: …“. Der Grund wird nirgends sonst gespeichert oder angezeigt. Die Seite funktioniert
  auch ohne JavaScript.
- **Platz sperren:** Unter **Gesperrte Plätze** steht oben rechts der Knopf **Platz sperren**. Er öffnet
  dieselbe Seite mit dem Sitzplan: optional einen Grund eintragen (z. B. „Orga-Tisch“, höchstens 100 Zeichen),
  dann **auf einen freien Platz klicken** – der Platz ist sofort gesperrt. Belegte und schon gesperrte Plätze
  sind nicht anklickbar. Gesperrte Plätze kann niemand wählen; auf der Event-Seite sind sie gestreift. Den Grund
  lesen dort **alle, die eingeloggt sind** – Besucher ohne Login sehen nur, dass der Platz gesperrt ist.

  ![Seite „Platz sperren“](../bilder/admin-event-platzvergabe-sperren.png)

  Die Tabelle unter **Gesperrte Plätze** nennt zu jeder Sperre den Grund und woher sie kommt (*im Event* oder
  *im Sitzplan*), und du hebst sie mit **Entsperren** auf. Bei einer Sperre *im Sitzplan* fragt die Seite nach,
  denn sie wird nur für dieses Event aufgehoben.

  ![Karte Gesperrte Plätze mit dem Knopf Platz sperren](../bilder/admin-event-platzvergabe-gesperrt.png)
- **Teilnehmer und Orga:** alle mit Status bezahlt oder Orga, bei einem Event ohne Eintritt alle Angemeldeten, mit Suche (Nickname, Name, Clan) und Filter
  *mit Platz* / *ohne Platz*. Die Knöpfe stehen rechts in der Zeile: **Zuweisen** bzw. **Umsetzen** (siehe
  oben) und **Freigeben**, das den Platz einer Person freigibt. Auf dem Smartphone wird jede Zeile zu einem
  kleinen Block mit den Knöpfen rechts.

  ![Liste Teilnehmer und Orga mit Zuweisen, Umsetzen und Freigeben](../bilder/admin-event-platzvergabe-liste.png)
- **Alle Plätze freigeben** hebt alle Reservierungen und Sperren des Events auf (mit Rückfrage) – nötig,
  bevor das Event einen anderen Sitzplan bekommt. Sperren aus dem Sitzplan bleiben und gelten danach auch dort
  wieder, wo du sie aufgehoben hattest.

Auch in der **Teilnehmerliste** steht bei Events mit Sitzplan eine Spalte **Platz**. Steht bei einem
vergangenen Event „nicht mehr im Plan“, wurde der Platz nach dem Event im Editor entfernt.

## Am Einlass

Wer da ist, hält die Orga unter **Verwaltung → Check-in** fest – mit Suche und LAN-Card-Scan, Kassieren und
Anmelden vor Ort. Dafür gibt es ein eigenes Recht, siehe [Check-in](check-in.md).

## Event löschen

Unten auf der Admin-Seite steht **Event löschen**. Das entfernt das Event endgültig – alle
Anmeldungen gehen dabei verloren.

**Achtung bei einem Event ohne Eintritt:** Der Schutz unten zählt nur Bezahlte. Ein freies Event mit vielen Angemeldeten, vergebenen Sitzplätzen
und Turnieren ist nach einer einzigen Rückfrage weg.

**Schutz:** Hat das Event **bezahlte Teilnehmer**, lässt es sich nicht löschen („Das Event hat
bezahlte Teilnehmer und kann nicht gelöscht werden.“). Setze sie vorher auf einen anderen Status
oder entferne sie, wenn du das Event wirklich löschen willst. Ebenso geht Löschen nicht, solange
PayPal-Zahlungen bezahlt sind oder PayPal sie noch prüft („Bitte erst erstatten, dann löschen.“, siehe
[PayPal](paypal.md#event-löschen)). Hast du direkt in PayPal erstattet, trag es vorher
[in der Zahlungsliste ein](paypal.md#in-paypal-erstattet-eintragen).

## Was Teilnehmer sehen

Öffentlich erscheinen Events auf der Startseite und unter **Events** ([eingeschränkte](#sichtbarkeit-nur-für-bestimmte-rollen)
nur für Berechtigte): Name, Zeitraum, freie Plätze,
Eintritt, Mindestalter, Anmeldebeginn sowie Name und Adresse der Location (der Name ist ein Link, wenn die
Location eine [Website](locations.md#location-anlegen) hat). Hat das Event einen Sitzplan und
ist die Platzwahl eingerichtet (oder sind schon Plätze vergeben), zeigt die Event-Seite den Sitzplan mit
freien und belegten Plätzen; eingeloggte Nutzer sehen dazu, wer wo sitzt (nur den Nickname). Eingeloggte
Nutzer melden sich dort selbst an und ab, bezahlen den Eintritt per PayPal und wählen – bezahlt oder bei freiem Eintritt – ihren
Platz; Mitglieder mit Status Orga sehen zusätzlich ihre Teamplanung. Wie das aus Sicht der Teilnehmer aussieht, steht unter
[Events für Teilnehmer](../teilnehmer/events.md).

---

[Zurück zur Übersicht](../README.md)
