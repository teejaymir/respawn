# Turniere verwalten

Diese Seite erklärt, wie du als Orga Turniere vorbereitest und durchführst: Turniervorlagen anlegen,
Turniere im Event anlegen, die Anmeldung begleiten, den Zeitplan festlegen, auslosen, das Turnier starten und Ergebnisse bestätigen.
Die Regeln der einzelnen Modi stehen unter [Turniermodi](turniermodi.md), alle Eingriffe während eines
laufenden Turniers unter [Turnierablauf](turnierablauf.md). Was Teilnehmer sehen und tun, beschreibt
[Turniere für Teilnehmer](../teilnehmer/turniere.md).

## Inhalt

- [Überblick: der Weg eines Turniers](#überblick-der-weg-eines-turniers)
- [Recht](#recht)
- [Turniervorlagen](#turniervorlagen)
- [Turnier im Event anlegen](#turnier-im-event-anlegen)
- [Event-Einstellungen für Turniere](#event-einstellungen-für-turniere)
- [Anmeldephase](#anmeldephase)
- [Zeitplan](#zeitplan)
- [Setzliste](#setzliste)
- [Auslosen](#auslosen)
- [Turnier starten](#turnier-starten)
- [Meldungen bestätigen](#meldungen-bestätigen)
- [Nachrichten auf Discord](#nachrichten-auf-discord)
- [Turnierende](#turnierende)
  - [Platzierung](#platzierung)

## Überblick: der Weg eines Turniers

1. **Vorlage anlegen** unter **Verwaltung → Turniere** (Spiel, Regeln, Teamgröße, Modus).
2. Im Event die **Tokens pro Person** festlegen und entscheiden, ob die **Orga teilnehmen** darf.
3. Auf der Admin-Seite des Events **Turnier anlegen** (Vorlage, Start, max. Teams, Kosten).
4. **Anmeldephase:** Bezahlte Teilnehmer (und ggf. Orga) melden sich an, gründen Teams oder treten bei –
   oder die Orga trägt sie am Orga-Tisch ein.
5. Optional den **Zeitplan** anpassen (Rundenzeit, Umbauzeit, Pausen) und eine **Setzliste** anlegen: die
   stärksten Teams setzen und in der Vorschau prüfen, dass sie nicht früh aufeinandertreffen.
6. **Auslosen** – die Anmeldung schließt, Gesetzte kommen auf ihre Plätze, Baum, Gruppen oder erste Runde
   werden für den Rest ausgelost. Nur die Orga sieht den Baum; du kannst noch Paarungen tauschen und
   den Zeitplan verschieben. (Highscore hat keine Auslosung und startet direkt.)
7. **Turnier starten** – der Baum wird für alle sichtbar, Ergebnisse und Benachrichtigungen beginnen.
8. Teams **melden Ergebnisse**, die Orga **bestätigt** sie; der Sieger rückt vor.
9. Je nach Modus: **K.-o.-Runde starten** bzw. **Nächste Runde auslosen**.
10. Ist das Finale (bzw. die letzte Runde oder die Einreichzeit) vorbei – mit dem Spiel um Platz 3, falls
   es eines gibt –, ist das Turnier **beendet** und zeigt die **Platzierung**.

Der Status eines Turniers ist dabei *Anmeldung* → *ausgelost* → *läuft* → *beendet*; außerdem gibt es
*abgebrochen* (siehe [Gefahrenzone](turnierablauf.md#gefahrenzone)). Highscore überspringt *ausgelost*.

## Recht

Alles auf dieser Seite braucht das Recht **`tournaments.manage`** (Gruppe „Turniere“), das die Orga
standardmäßig hat. Die Turniere eines Events verwaltest du auf dessen Admin-Seite – das Recht zum
Verwalten von Events brauchst du dafür nicht.

## Turniervorlagen

Eine Vorlage beschreibt ein Spiel mit seinen Regeln und gilt für beliebig viele Events. Du findest sie
unter **Verwaltung → Turniere** („Turniervorlagen“).

![Turniervorlage bearbeiten](../bilder/admin-turniervorlage.png)

### Vorlage anlegen

1. **Verwaltung → Turniere** öffnen und **Turniervorlage anlegen** wählen.
2. Die Felder ausfüllen (siehe unten).
3. **Anlegen** klicken. Verlässt du die Seite vorher, fragt der Browser nach ([mehr dazu](news.md#der-editor)).

### Felder

| Feld | Bedeutung |
|---|---|
| **Name** | z. B. „Counter-Strike 2 (5 vs. 5)“; 1–100 Zeichen, eindeutig (Groß-/Kleinschreibung zählt nicht) |
| **Teamgröße** | 1–10 Spieler; bei 1 gibt es keine Teams, jeder spielt für sich |
| **Rundenzeit (Minuten)** | 5–600; so lange ist für jede Runde eingeplant, daraus entsteht der Zeitplan |
| **Modus** | Single Elimination, Double Elimination, Gruppenmodus, Schweizer System oder Highscore |
| **Teams je Gruppe** / **Weiter je Gruppe** | nur Gruppenmodus: 3–8 Teams je Gruppe, 1–4 kommen weiter |
| **Runden** / **Teams im K.-o. danach** | nur Schweizer System: Runden (0 = automatisch), Teams im K.-o. (0 = keine K.-o.-Runde, sonst 2–64) |
| **Wertung** / **Dauer (Minuten)** | nur Highscore: „Punkte – höher ist besser“ oder „Zeit – kürzer ist besser“; Einreichzeit 5–4320 Minuten (statt der Rundenzeit) |
| **Unentschieden erlaubt** | Häkchen; gilt nur in Gruppen- und Schweizer Spielen, nie im K.-o. |
| **Spiel um Platz 3** | nur Single Elimination, Gruppenmodus und Schweizer System (dort nur mit K.-o.-Runde): **gleichzeitig mit dem Finale** (Vorgabe; beide Spiele im selben Zeitfenster, braucht zwei Stationen) oder **vor dem Finale** (eigenes Zeitfenster, z. B. für die Liveübertragung; das Finale rückt ein Zeitfenster nach hinten, das Turnier dauert eine Runde länger) |
| **Regeln** | Pflicht, im Markdown-Editor; erscheinen öffentlich auf der Turnierseite |

Im Formular siehst du nur die Einstellungen des gewählten Modus. Was die Modi genau tun, steht unter
[Turniermodi](turniermodi.md).

### Versionen

Vorlagen sind **versioniert**: „Speichern legt eine neue Version an; Turniere behalten ihre bisherige
Version.“ Speicherst du ohne Änderung, entsteht keine neue Version. Die alten Versionen bleiben
unveränderlich und sind auf der Seite der Vorlage unter **Versionen** einsehbar.

Hat inzwischen jemand anderes die Vorlage gespeichert, lehnt Respawn deinen Stand ab, statt die fremde Änderung zu
überschreiben. Lade die Seite dann neu.

Bilder in den Regeln gelten in der [Mediathek](mediathek.md) als verwendet, auch die aus alten Versionen. Löschen lassen
sie sich erst, wenn es die Vorlage nicht mehr gibt.

So kannst du Regeln für das nächste Event anpassen, ohne ein laufendes Turnier zu verändern. Ein Turnier
in der Anmeldephase lässt sich auf die neue Version umstellen (siehe
[Anmeldephase](#auf-eine-neuere-version-umstellen)).

### Vorlage löschen

**Löschen** „entfernt die Vorlage mit allen Versionen endgültig“. Das geht nur, solange **kein Turnier**
auf eine ihrer Versionen verweist.

## Turnier im Event anlegen

1. **Verwaltung → Events** öffnen und das Event wählen.
2. In der Karte **Turniere** auf **Turnier anlegen** klicken.
3. Felder ausfüllen:
   - **Vorlage** – Auswahl zeigt Name, Version, Modus, Teamgröße und Rundenzeit.
   - **Name** – leer = Name der Vorlage.
   - **Start** – Datum und Uhrzeit, muss im Zeitraum des Events liegen.
   - **Max. Teams** – 2–256 (bei Teamgröße 1: Teilnehmer).
   - **Kosten (Tokens pro Person)** – 0–100; jede Person zahlt sie beim Anmelden, Gründen oder Beitreten.
4. **Anlegen** klicken. Du landest auf der Admin-Seite des Turniers.

Bis zum Start kannst du das Turnier **Bearbeiten**. Teamgröße und Modus (über eine andere Vorlage) und
die **Kosten** wechseln nur, solange sich noch niemand angemeldet hat – wer schon angemeldet ist, hat zum
alten Preis gezahlt. **Max. Teams** darf nicht unter die Zahl der schon angemeldeten Teams sinken.

![Admin-Seite eines Turniers](../bilder/admin-turnier.png)

## Event-Einstellungen für Turniere

Im Formular des Events (Verwaltung → Events → Bearbeiten) stehen zwei Einstellungen für alle Turniere des
Events:

- **Tokens pro Person** (0–1000, Standard 10): So viele Tokens darf jede Person bei diesem Event für
  Turniere ausgeben. Mehr als das Budget kann niemand ausgeben.
- **Orga darf an Turnieren teilnehmen** (Standard aus). Ausschalten entfernt die Orga aus Turnieren in der
  Anmeldephase (Tokens erstattet).

Teilnehmen dürfen beim Event **bezahlte** Nutzer, bei einem [Event ohne Eintritt](events.md#mit-oder-ohne-eintritt) alle
Angemeldeten, und – wenn erlaubt – Nutzer mit Status **Orga**. Wird jemand im Event unberechtigt (Status geändert,
abgemeldet, entfernt, oder das Event kostet jetzt Eintritt), verliert er seine Plätze in Turnieren
in der Anmeldephase (Tokens erstattet; als Kapitän wird sein Team aufgelöst). Laufende und beendete
Turniere bleiben unverändert, ebenso ausgeloste. Nimmst du die Auslosung zurück oder setzt das Turnier zurück,
entfernt Respawn alle, die inzwischen nicht mehr teilnehmen dürfen.

Wird das Konto eines Kapitäns gelöscht, löst sich sein Team in Turnieren der Anmeldephase auf (alle
Mitglieder bekommen ihre Tokens zurück). Ist die Anmeldephase vorbei, wird das am längsten eingetragene
Mitglied Kapitän; das Protokoll des Teams vermerkt den Wechsel. Hat das Team sonst niemanden, bleibt es stehen.

## Anmeldephase

Solange das Turnier im Status *Anmeldung* ist, melden sich Teilnehmer auf der öffentlichen Turnierseite an
(siehe [Turniere für Teilnehmer](../teilnehmer/turniere.md)). Die Anmeldung schließt zur Startzeit oder
beim Auslosen bzw. Starten; die Orga kann bis zum Starten noch [selbst eintragen](#teilnehmer-und-teams-selbst-eintragen).

### Anmeldungen und Teams

Die Karte **Teams** (bzw. **Teilnehmer** bei Teamgröße 1) zeigt alle Anmeldungen mit
„(angemeldet / Max. Teams)“:

- **Teamgröße 1:** jeder Teilnehmer einzeln.
- **Teamgröße größer:** Ein Teilnehmer **gründet** ein Team und ist dessen **Kapitän**, andere **treten
  bei**, bis es voll ist. Volle Teams sind als **vollständig** markiert. Die maximale Zahl zählt alle
  Teams; ist sie erreicht, kann man offenen Teams noch beitreten.
- **Team-Passwort:** Beim Gründen entsteht ein 8 Zeichen langes Passwort; beitreten geht nur damit. Der
  Kapitän sieht es in seiner Team-Karte, die Orga auf der Admin-Seite des Turniers – sonst niemand.

### Teilnehmer und Teams selbst eintragen

Steht jemand ohne Gerät, mit vergessenem Passwort oder als Team, das sich erst vor Ort bildet, am
Orga-Tisch, trägst du ihn unter der Karte **Teams** selbst ein – ohne „Nutzer übernehmen“:

- **Teilnehmer eintragen** (Teamgröße 1): im Feld **Nickname suchen** tippen und beim Treffer
  **Eintragen** klicken.
- **Team anlegen** (Teamgröße größer): **Teamname** eingeben, unter **Kapitän suchen** den Kapitän suchen
  und **Als Kapitän anlegen** klicken. Danach öffnet sich die [Teamseite](turnierablauf.md#teamseite), auf
  der du unter **Mitglied hinzufügen** die weiteren Mitglieder einträgst – ohne Team-Passwort. Das
  Team-Passwort entsteht trotzdem, damit weitere Mitglieder auch selbst beitreten können.

Die Suche zeigt nur, wer auch selbst teilnehmen dürfte: Teilnehmer des Events mit Status *bezahlt*, ohne Eintritt alle Angemeldeten (Orga
nur, wenn das Event es erlaubt), nicht gesperrt, noch nicht im Turnier und mit genug freien Tokens – mit
der Zahl der freien Tokens. Die Kosten werden wie bei der Anmeldung gebucht. Eintragen geht in der ganzen
Anmeldephase, auch nach der Startzeit, solange das Turnier nicht gestartet ist. Ist **Max. Teams**
erreicht, steht dort ein Hinweis; unter **Bearbeiten** lässt sich die Zahl erhöhen. Das Protokoll vermerkt,
wer wen eingetragen hat.

### Team oder Person entfernen

- **Entfernen** neben einem Team bzw. Teilnehmer nimmt es aus dem Turnier; die Tokens werden erstattet.
- Bei Teams kannst du auch einzelne Mitglieder entfernen. Entfernst du den **Kapitän**, löst das das ganze
  Team auf (alle erstattet).

Teilnehmer können in der Anmeldephase auch selbst **Team verlassen**, als Kapitän **Team auflösen** oder
das Kapitänsamt mit **Zum Kapitän machen** übergeben (siehe
[Turniere für Teilnehmer](../teilnehmer/turniere.md#team-verlassen-auflösen-und-abmelden)). Löst ein Kapitän
sein Team auf, entfernt er ein Mitglied oder übergibt er das Amt, bekommen die Betroffenen eine Nachricht
(Thema „Turniere“). Wenn die **Orga** jemanden entfernt, kommt noch keine Nachricht.

Teilnehmer, die sich selbst abmelden, solange die Anmeldung offen ist, bekommen ihre Tokens zurück. Nach der Auslosung oder dem Start
geht das nicht mehr selbst.

### Auf eine neuere Version umstellen

Gibt es eine neuere Version der Vorlage, zeigt die Turnierseite den Knopf
**Auf Version N aktualisieren**. Das geht nur in der Anmeldephase. Ändert die neue Version Teamgröße oder
Modus, klappt das nur ohne Anmeldungen.

### Turnier löschen

In der Anmeldephase und im Status *ausgelost* kannst du das Turnier in der **Gefahrenzone** löschen: Es „entfernt das Turnier mit
allen Anmeldungen; alle Tokens werden erstattet.“

## Zeitplan

Bei allen Turnieren außer Highscore steht auf der Admin-Seite zwischen **Teams** und **Turnierablauf** die
Karte **Zeitplan**. Sie legt fest, wann welche Runde beginnt. Bearbeiten kannst du sie in der
Anmeldephase und im Status *ausgelost*; ab dem Start zeigt die Karte nur noch lesend die Werte.

- **Rundenzeit in Minuten** (5–600): so lange ist jede Runde eingeplant. Leer = der Wert der Vorlage (er steht
  als Platzhalter im Feld).
- **Umbauzeit in Minuten** (0–120): Zeit zwischen dem Ende einer Runde und dem Start der nächsten (nicht nach
  einer Pause). Vorgabe 0.
- **Pause hinzufügen:** optional ein **Name** (bis 60 Zeichen), **Beginn** und **Ende**. Eine Pause dauert
  höchstens 24 Stunden, liegt innerhalb des Events, überschneidet keine andere Pause, und ein Turnier hat
  höchstens 10 Pausen. In einer Pause läuft keine Runde: Eine Runde, die in die Pause ragen würde, beginnt
  erst nach deren Ende. Runde 1 beginnt immer zur Startzeit des Turniers. **Entfernen** neben einer Pause
  nimmt sie wieder heraus.

![Karte Zeitplan mit Umbauzeit, Pause und Vorschau der Runden](../bilder/admin-turnier-zeitplan.png)

Unter **Geplante Runden** zeigt die Vorschau jede Runde mit ihrem Beginn, die Pausen dazwischen mit dem
Kennzeichen „Pause“. Sie rechnet mit den vollständigen, nicht disqualifizierten Teams von jetzt und stimmt
mit dem Turnierbaum nach dem Start überein. Beginnt eine Runde nach dem Event-Ende, warnt die Karte
(„Mindestens eine Runde beginnt erst nach dem Ende des Events“, die Runde trägt „nach Eventende“).
Reichen die Teams noch nicht für eine Vorschau, steht dort der Grund.

Bestehende Turniere behalten ihre bisherigen Zeiten (Umbauzeit 0, keine Pausen). Jede Änderung steht im
[Protokoll](turnierablauf.md#protokoll) („Zeitplan geändert“, „Pause hinzugefügt/entfernt“).

### Im Status ausgelost

Nach dem [Auslosen](#auslosen) bleibt die Karte bedienbar: Rundenzeit, Umbauzeit und Pausen lassen sich weiter
ändern. Das **berechnet alle Rundenzeiten ab Runde 1 neu**; einzeln gesetzte Zeiten werden ersetzt (die
Rückfrage sagt das: „Alle Rundenzeiten werden neu berechnet – einzeln gesetzte Zeiten werden ersetzt.
Speichern?“). Runde 1 bleibt bei der Startzeit des Turniers; wurde Runde 1 vorher verschoben, ist diese Zeit
maßgeblich und die späteren Runden folgen ihr.

Statt der Liste „Geplante Runden“ steht dort der Abschnitt **Rundenzeiten**: eine Tabelle aller Runden (Pausen
als Zeilen dazwischen) mit einem Feld für den **Beginn** je Runde und dem Knopf **Rundenzeiten speichern**.

![Karte Zeitplan im Status ausgelost mit der Tabelle der Rundenzeiten](../bilder/admin-turnier-rundenzeiten.png)

- Jede Runde muss nach der Runde davor beginnen und im Zeitraum des Events liegen; die erste Runde ist die
  Startzeit des Turniers. Fehler stehen an der betroffenen Runde.
- Ändert sich nichts, entsteht kein Protokolleintrag.
- Eine Runde nach dem Event-Ende trägt „nach Eventende“, dazu warnt die Karte.
- Nach dem Speichern lädt die Seite neu („Rundenzeiten gespeichert.“). Das Protokoll vermerkt „Rundenzeiten
  einzeln gesetzt“.

Ab dem Start zeigt die Karte die Werte nur noch lesend; Zeiten verschiebst du dann mit
[Zeitplan verschieben](turnierablauf.md#zeitplan-verschieben) im Turnierablauf.

## Setzliste

Ohne Setzliste lost das Auslosen alles aus – dann können die stärksten Teams schon in der ersten Runde
aufeinandertreffen. Mit der **Setzliste** legst du vor dem Auslosen fest, welche Teams gesetzt sind
(Platz 1, 2, 3 …). Es reicht, nur die starken Teams zu setzen; der Rest wird beim Auslosen auf die freien
Plätze gelost.

![Setzliste mit Vorschau des Starts](../bilder/admin-turnier-setzliste.png)

Die Setzliste steht in der Karte **Teams** (bzw. **Teilnehmer**) zwischen „Team anlegen“ und
„Auslosen“ bzw. „Turnier starten“, solange das Turnier in der Anmeldephase ist:

- **Setzen:** Team bzw. Teilnehmer auswählen und **Setzen** klicken – es kommt ans Ende der Liste.
- **Reihenfolge:** am Griff **⠿** ziehen (Drag & Drop) oder mit **↑** und **↓** verschieben.
- **Entfernen** nimmt das Team aus der Setzliste; es bleibt im Turnier und wird beim Auslosen gelost.

Wie die Gesetzten verteilt werden, hängt vom Modus ab:

| Modus | Gesetzte beim Auslosen |
|---|---|
| Single und Double Elimination | Standard-Setzung: 1 und 2 treffen sich frühestens im Finale (bei Double Elimination im Gewinnerbaum), 1–4 frühestens im Halbfinale usw. Freilose gehen zuerst an die Gesetzten. |
| Gruppenmodus | In verschiedene Gruppen, in Schlangenreihenfolge: 1 → A, 2 → B …, die nächsten in umgekehrter Reihenfolge zurück. So bleiben die Gruppen ausgeglichen. |
| Schweizer System | In der ersten Runde spielt die obere Hälfte gegen die untere – Gesetzte treffen dort nicht aufeinander. Die weiteren Runden paaren wie immer nach der Tabelle. |
| Highscore | keine Setzliste – alle reichen ihre Werte selbst ein. |

**Vorschau des Starts:** Sobald jemand gesetzt ist, zeigt die Karte den Baum bzw. die Gruppen, wie das
Auslosen sie anlegen wird: Gesetzte mit ihrem Platz („#1 …“), alle anderen Plätze als **gelost**. Das Auslosen
nutzt dieselbe Berechnung – die Plätze der Gesetzten stehen damit fest, nur wer auf die gelosten Plätze
kommt, entscheidet das Los. Reichen die Teams noch nicht, steht dort der Grund.

Gut zu wissen:

- Unvollständige Teams kannst du setzen; sie sind markiert und fallen beim Auslosen weg, falls sie dann
  noch unvollständig sind. Disqualifizierte Teams werden übersprungen. Die Teams dahinter rücken jeweils
  nach – die Vorschau zeigt immer den aktuellen Stand.
- Die Setzliste sieht nur die Orga; öffentlich erscheint sie nirgends.
- Das Protokoll vermerkt beim Eintrag „Turnier ausgelost“ (bei Highscore „Turnier gestartet“), welche Setzliste verwendet wurde.
- Wird die Auslosung [zurückgenommen](turnierablauf.md#gefahrenzone) oder das Turnier zurückgesetzt, bleibt die Setzliste erhalten.
- Für Korrekturen nach dem Auslosen gibt es weiter [Paarungen tauschen](turnierablauf.md#paarungen-tauschen).

## Auslosen

Bei allen Turnieren außer Highscore folgt auf die Anmeldephase die **Auslosung**. In der Karte **Teams**
steht dafür **Auslosen** (statt „Turnier starten“); du bestätigst die Rückfrage.

Beim Auslosen passiert:

- **Unvollständige Teams werden entfernt** und erstattet (die Rückfrage nennt sie).
- Gesetzte Teams kommen auf ihre Plätze aus der [Setzliste](#setzliste); alle anderen werden **zufällig
  gesetzt**: Baum, Gruppen bzw. erste Schweizer Runde entstehen für sie per Los.
- Fehlende Gegner werden **Freilose** – das Team rückt ohne Spiel weiter.
- Jedes Spiel bekommt sein **Zeitfenster** nach dem [Zeitplan](#zeitplan): Fenster 1 beginnt zur Startzeit,
  die weiteren nach Rundenzeit, Umbauzeit und Pausen. Bereiche, die parallel spielen können, teilen sich
  ein Fenster.
- Das Turnier hat nun den Status *ausgelost*. Die Anmeldung ist geschlossen: Öffentlich (Turnierseite,
  Event-Seite, Meine LAN) steht „Anmeldung geschlossen“ mit der Startzeit, **ohne Baum**. Nur du siehst den
  Baum.

![Ausgeloster Baum in der Karte Teams mit dem Knopf Turnier starten](../bilder/admin-turnier-ausgelost.png)

Im Status *ausgelost* kannst du ändern, was sich ohne Ergebnisse ändern lässt: Paarungen tauschen, den
Zeitplan verschieben, Rundenzeit, Umbauzeit, Pausen und einzelne Rundenzeiten ändern ([Zeitplan](#im-status-ausgelost)), Hinweise zu Spielen setzen, Teams, Mitglieder und Kapitäne ändern. Ergebnisse
eintragen, Disqualifizieren, Absagen und die nächste Schweizer Runde bzw. K.-o.-Phase gibt es erst nach dem
Start. Ist die Startzeit vorbei, steht oben auf der Admin-Seite: „Die Startzeit ist vorbei – das Turnier
ist noch nicht gestartet.“

Mit **Auslosung zurücknehmen** (Gefahrenzone im [Turnierablauf](turnierablauf.md#gefahrenzone)) verwirfst
du den Baum; das Turnier ist wieder in der Anmeldephase. Beim Auslosen entfernte unvollständige Teams
bleiben entfernt, die Setzliste bleibt. Wer inzwischen nicht mehr teilnehmen darf, wird entfernt.

## Turnier starten

1. Admin-Seite des Turniers öffnen.
2. In der Karte **Teams** **Turnier starten** klicken und bestätigen. Bracket-Turniere müssen dafür
   [ausgelost](#auslosen) sein; Highscore startet direkt aus der Anmeldephase.

Beim Start passiert:

- Der ausgeloste Baum wird **live**: Er ist öffentlich sichtbar, Teams können Ergebnisse melden, die
  [Nachrichten](#nachrichten-auf-discord) und Ankündigungen beginnen.
- Beim Highscore werden unvollständige Teams entfernt (und erstattet), und die Einreichzeit beginnt
  (Ende = Start + Dauer).

**Mindestzahlen** (vollständige Teams; gelten für das Auslosen, bei Highscore für den Start):

| Modus | Mindestens |
|---|---|
| Single Elimination | 2 Teams |
| Double Elimination | 3 Teams |
| Gruppenmodus | insgesamt müssen mindestens 2 Teams weiterkommen, und jede Gruppe braucht mehr Teams, als weiterkommen |
| Schweizer System | 4 Teams; mit K.-o.-Runde mindestens so viele, wie die Vorlage dort vorsieht |
| Highscore | 2 Teams |

Reicht es nicht, nennt die Seite den Grund und das Turnier bleibt in der Anmeldephase. Runde 1 beginnt
immer zur Startzeit des Turniers, auch wenn du früher auslost oder startest.

## Meldungen bestätigen

Nach einem Spiel meldet ein Kapitän (bei Teamgröße 1 der Teilnehmer) das Ergebnis. Das Spiel steht dann
auf *gemeldet* – **erst wenn die Orga bestätigt, rückt der Sieger vor** bzw. zählt das Spiel in der
Tabelle.

1. Auf der Turnierseite im Baum bzw. in der Spielliste die Meldung prüfen: Unter dem Spiel steht „gemeldet von …“, daneben das Ergebnis.
2. Dort auf **Bestätigen** klicken.
3. Stimmt die Meldung nicht, auf **Verwalten** klicken und das richtige Ergebnis eintragen (siehe
   [Ergebnis eintragen](turnierablauf.md#ergebnis-eintragen-und-korrigieren)).

Meldet ein Team erneut, überschreibt das die vorige Meldung. Ändert sich dabei das Ergebnis, steht das im
[Protokoll](turnierablauf.md#protokoll) mit dem alten und dem neuen Ergebnis. **Bestätigen** gilt nur für die Meldung, die du
vor dir siehst: Hat ein Kapitän sie inzwischen geändert, sagt die Seite das und speichert nichts. Lade sie dann neu und
prüfe noch einmal.

Auf der Spielseite ist das anders: Die gemeldeten Punkte stehen dort schon in den Feldern, und **Eintragen** speichert, was in den Feldern
steht – auch wenn die Meldung inzwischen eine andere ist.

Kapitäne melden nur gegen den Gegner, den ihre Seite zeigt: Änderst du inzwischen die Paarung (Korrektur im Vorspiel,
[Paarungen tauschen](turnierablauf.md#paarungen-tauschen)), wird nichts gemeldet und sie müssen die Seite neu laden.

Jedes Konto kann die Meldung eines Spiels höchstens **zehnmal** ändern. Danach verweist die Seite das Team an dich; du
trägst das Ergebnis dann selbst ein. Bei Highscore-Turnieren bestätigst du statt
Spielen die eingereichten Werte (siehe [Highscore-Einreichungen](turnierablauf.md#highscore-einreichungen)).

## Nachrichten auf Discord

Ist [Discord](discord.md) angebunden, schreibt der Bot den Teams – ohne dein Zutun, jede Minute geprüft:

- **Turnierstart:** sobald das Turnier läuft **und** sein erstes Zeitfenster begonnen hat. Wer vor der
  Startzeit auf **Turnier starten** klickt, löst die Nachrichten also erst zur Startzeit aus. Jedes Mitglied
  jedes nicht disqualifizierten Teams bekommt eine Direktnachricht (mit dem ersten Spiel, falls es schon
  feststeht; bei Highscore mit dem Ende der Einreichzeit), dazu eine Ankündigung im Ankündigungskanal.
- **Nächstes Spiel:** sobald in einem offenen Spiel beide Teams feststehen **und** sein Zeitfenster begonnen
  hat – typischerweise nach dem Bestätigen eines Ergebnisses. Beide Teams bekommen eine Direktnachricht mit
  Gegner, Runde, Uhrzeit und dem [Hinweis je Spiel](turnierablauf.md#hinweis-je-spiel).
- **Geänderte Paarungen** (Paarungen tauschen, Ergebnis korrigiert, Team geändert) werden als neue Paarung
  noch einmal angekündigt. Nachrichten, die noch nicht raus sind und nicht mehr stimmen, verwirft Respawn
  („überholt“).
- Freilose, kampflos gewertete Spiele und disqualifizierte Teams bekommen nichts. Wird ein Turnier
  zurückgesetzt und neu gestartet, gibt es eine neue Start-Nachricht.

Die Direktnachrichten bekommen nur Teilnehmer, die ihr Konto mit Discord verknüpft und sie nicht abgeschaltet haben.
Turnierstart und nächstes Spiel gehen außerdem per [Push](push.md) (ab Werk an) und [E-Mail](e-mail.md) (ab Werk aus). Was verschickt wurde, steht unter [Admin → Discord → Nachrichten](discord.md#nachrichten).

## Turnierende

Das Turnier springt automatisch auf *beendet*, sobald

- das **Finale** (bzw. im Double Elimination das große Finale oder dessen Rückspiel) bestätigt ist. Gibt es
  ein **Spiel um Platz 3**, muss auch dieses bestätigt sein – erst dann ist das Turnier beendet.
- im **Schweizer System ohne K.-o.-Runde** die letzte Runde entschieden ist,
- beim **Highscore** die Einreichzeit abgelaufen ist (der Server prüft das jede Minute).

Korrigierst du danach ein Ergebnis, läuft das Turnier bei Bedarf wieder. Der Baum bleibt für alle
öffentlich sichtbar.

### Platzierung

Ist das Turnier beendet, zeigt die Turnierseite (öffentlich und im Admin) oben den Kasten **Platzierung**
mit Platz 1, 2 und 3:

- K.-o.-Bäume und Double Elimination: aus den Spielen (Finale und Spiel um Platz 3 bzw. Verliererbaum-Finale).
- Schweizer System ohne K.-o.-Runde: aus der Endtabelle.
- Highscore: aus der Bestenliste nach der Endzeit.

Disqualifizierte Teams erscheinen durchgestrichen. Details zu den Modi stehen unter
[Turniermodi](turniermodi.md).

---

[Zurück zur Übersicht](../README.md)
