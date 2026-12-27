# Turniermodi

Der Modus wird in der Turniervorlage festgelegt (siehe [Turniere verwalten](turniere.md#turniervorlagen)).
Diese Seite erklärt die Regeln jedes Modus im Detail – wie gesetzt, gepaart und gewertet wird. Eine
kürzere Fassung für Teilnehmer steht unter [Turniere für Teilnehmer](../teilnehmer/turniere.md).

## Inhalt

- [Gemeinsame Regeln](#gemeinsame-regeln)
- [Single Elimination](#single-elimination)
- [Double Elimination](#double-elimination)
- [Gruppenmodus](#gruppenmodus)
- [Schweizer System](#schweizer-system)
- [Highscore](#highscore)
- [Unentschieden](#unentschieden)

## Gemeinsame Regeln

- Beim Auslosen werden die Teams **zufällig** gesetzt – außer denen auf der
  [Setzliste](turniere.md#setzliste): Sie kommen auf feste Plätze, wie in den Modi unten beschrieben.
- Ein Spiel zählt erst, wenn die Orga es **bestätigt** hat (oder kampflos gewertet hat).
- Jedes Spiel liegt in einem **Zeitfenster**: Fenster 1 beginnt zur Startzeit, Fenster 2 eine Rundenzeit
  (plus Umbauzeit, ggf. nach einer Pause) später usw. (siehe [Zeitplan](turniere.md#zeitplan)). Die Zeiten lassen sich verschieben (siehe [Zeitplan verschieben](turnierablauf.md#zeitplan-verschieben)).
- **Disqualifizierte** Teams können nicht gewinnen; ihr Spiel geht kampflos an den Gegner.
- **Platzierung:** Ist das Turnier beendet, zeigt die Turnierseite oben den Kasten **Platzierung** mit
  Platz 1, 2 und 3. Disqualifizierte Teams erscheinen dort durchgestrichen. In den Modi unten steht, wie
  sich die Plätze ergeben.

## Single Elimination

Klassischer K.-o.-Baum: Wer verliert, scheidet aus, der Sieger rückt ins nächste Spiel.

![Turnierbaum Single Elimination](../bilder/turnier-single-elimination.png)

- Der Baum hat Platz für die nächste Zweierpotenz an Teams (6 Teams → 8 Plätze, 3 Runden).
- Fehlende Plätze werden **Freilose** in der ersten Runde. Sie sind **gleichmäßig über die Runde verteilt**,
  damit sich in Runde 2 nicht gehäuft Freilos-Gewinner treffen. Wer ein Freilos bekommt, entscheidet das Los.
- **Mit Setzliste** gilt die Standard-Setzung: Platz s trifft in Runde 1 auf Platz „Plätze im Baum + 1 − s“
  (bei 8 Plätzen 1–8, 4–5, 2–7, 3–6). 1 und 2 treffen sich so frühestens im Finale, 1–4 frühestens im
  Halbfinale. Die Freilose gehen zuerst an die Gesetzten (Platz 1, 2 …), die übrigen Plätze werden gelost.
- Runden heißen von hinten **Finale**, **Halbfinale**, **Viertelfinale**, davor „Runde N“.
- Jede Runde ist ein Zeitfenster; Runde r beginnt um Start + (r − 1) × Rundenzeit (ohne Umbauzeit und Pausen; siehe [Zeitplan](turniere.md#zeitplan)).
- Mindestens 2 Teams.

**Spiel um Platz 3**

- Die beiden Verlierer der **Halbfinals** spielen gegeneinander um Platz 3. Der Sieger wird Dritter.
  Das Spiel steht im Baum in einem eigenen Abschnitt „Spiel um Platz 3“.
- Es läuft wie jedes andere Spiel: Ergebnis melden, bestätigen, korrigieren oder kampflos werten.
- Die Vorlage legt das Zeitfenster fest (Feld **Spiel um Platz 3**): **gleichzeitig mit dem Finale**
  (Vorgabe; beide Spiele im selben Zeitfenster, dafür braucht es zwei Stationen) oder **vor dem Finale**
  (eigenes Zeitfenster, z. B. für eine Liveübertragung). Bei der zweiten Option rückt das Finale ein
  Zeitfenster nach hinten, und das Turnier dauert eine Runde länger.
- **Ausnahmen:** Bei 2 Teams gibt es kein Halbfinale, also auch kein Spiel um Platz 3. Bei 3 Teams ist
  ein Halbfinale ein Freilos; dann ist der Verlierer des anderen Halbfinales automatisch Dritter.

## Double Elimination

Jedes Team darf einmal verlieren. Es gibt einen **Gewinnerbaum**, einen **Verliererbaum** und das
**große Finale**.

![Turnierbaum Double Elimination](../bilder/turnier-double-elimination.png)

- Der **Gewinnerbaum** funktioniert wie Single Elimination (inklusive Freilose und Setzliste: 1 und 2
  treffen sich im Gewinnerbaum frühestens in dessen Finale – über den Verliererbaum auch früher).
- Wer im Gewinnerbaum verliert, fällt in den **Verliererbaum**. Wer dort verliert, scheidet aus.
- Fehlt im Verliererbaum ein Gegner (weil im Gewinnerbaum ein Freilos war), bekommt das Team dort
  **automatisch ein Freilos**.
- Im **großen Finale** trifft der Sieger des Gewinnerbaums auf den Sieger des Verliererbaums.
  Gewinnt das Team aus dem Gewinnerbaum, ist das Turnier vorbei. Gewinnt das Team aus dem Verliererbaum,
  hat jetzt jedes Team einmal verloren – es folgt das **Rückspiel** („Großes Finale – Rückspiel“,
  *Bracket-Reset*), dessen Sieger gewinnt.
- **Platz 3:** Es gibt kein Spiel um Platz 3. Dritter ist der Verlierer des Finales im Verliererbaum.
  Die Platzierung zeigt die Turnierseite entsprechend.
- **Zeitfenster:** Gewinner- und Verliererbaum spielen teilweise parallel (z. B. Gewinnerbaum Runde 2
  gleichzeitig mit Verliererbaum Runde 1). Die Zeitplan-Auswahl nennt deshalb beide Runden eines Fensters.
- Mindestens 3 Teams.

## Gruppenmodus

Erst spielen die Teams in Gruppen jeder gegen jeden, danach die Besten jeder Gruppe im K.-o.

![Gruppenmodus mit Tabellen](../bilder/turnier-gruppen.png)

**Gruppen bilden**

- Einstellungen der Vorlage: **Teams je Gruppe** (3–8) und **Weiter je Gruppe** (1–4).
- Die Zahl der Gruppen ergibt sich beim Start: Teams ÷ Teams je Gruppe, aufgerundet. Die Teams werden
  gemischt und reihum verteilt – die Gruppen sind höchstens um ein Team verschieden groß
  (7 Teams à 4 → Gruppe A mit 4, Gruppe B mit 3).
- **Mit Setzliste** kommen die Gesetzten in verschiedene Gruppen, in Schlangenreihenfolge: 1 → A, 2 → B
  usw., dann zurück (bei 2 Gruppen: 1 → A, 2 → B, 3 → B, 4 → A). Die übrigen Teams werden auf die freien
  Plätze gelost; die Gruppengrößen bleiben dieselben.
- Start nur, wenn insgesamt mindestens 2 Teams weiterkommen und jede Gruppe mehr Teams hat, als weiterkommen.

**Gruppenspiele**

- Jeder gegen jeden, jede Paarung genau einmal. Alle Gruppen spielen ihre Runde gleichzeitig.
- Bei ungerader Teamzahl hat in jeder Runde ein Team spielfrei.
- Punkte: **Sieg 3, Unentschieden 1, Niederlage 0**.

**Tabelle – Reihenfolge bei Punktgleichheit**

1. Punkte
2. **Direkter Vergleich** – Punkte nur aus den Spielen der Punktgleichen untereinander
3. **Punktedifferenz** (erzielte minus kassierte Punkte im Spielergebnis)
4. **Erzielte Punkte**
5. **Los** (beim Start festgelegt; mit Setzliste stehen die Gesetzten in ihrer Reihenfolge vorn)

Disqualifizierte Teams stehen am Ende der Tabelle.

**K.-o.-Runde**

- Sind alle Gruppenspiele entschieden („Alle Gruppenspiele sind entschieden.“), startest du sie mit
  **K.-o.-Runde starten**. Sie startet nicht von selbst.
- Gesetzt wird **über Kreuz**: erst alle Gruppenersten (A1, B1, …), dann alle Zweiten usw. Die Besten
  treffen so erst spät aufeinander (z. B. A1 gegen B2, B1 gegen A2).
- Teams derselben Gruppe treffen in der ersten K.-o.-Runde nicht aufeinander. Wo die
  Standard-Setzung das nicht schafft (z. B. bei 3 Gruppen mit je 2 Weiterkommenden), tauscht das System
  den schlechter gesetzten Platz mit dem nächstgelegenen Spiel. Nur bei einer einzigen Gruppe ist das
  naturgemäß nicht möglich.
- Fehlende Plätze sind Freilose für die Bestplatzierten. Für Disqualifizierte rückt niemand nach.
- Die K.-o.-Runde läuft danach wie Single Elimination, inklusive **Spiel um Platz 3** (siehe dort; die
  Einstellung steht in der Vorlage, Ausnahmen wie bei 2 und 3 Teams gelten ebenso).

Korrigierst du später ein Gruppenspiel, ändert sich nur die Tabelle – die K.-o.-Paarungen bleiben
(„Die K.-o.-Runde ist schon gestartet – die Tabelle ändert sich, die Paarungen nicht.“).

## Schweizer System

Alle Teams spielen eine feste Zahl an Runden; in jeder Runde treffen Teams mit ähnlich vielen Punkten
aufeinander. Niemand scheidet vorzeitig aus.

![Schweizer System mit Tabelle](../bilder/turnier-schweizer-system.png)

- **Rundenzahl:** aus der Vorlage; bei 0 automatisch **⌈log₂ Teams⌉** (8 Teams → 3 Runden, 9 Teams → 4).
  Höchstens Teams − 1.
- **Runde 1** wird ausgelost. **Mit Setzliste** spielt die obere Hälfte gegen die untere (bei 6 Teams
  Platz 1 gegen 4, 2 gegen 5, 3 gegen 6; Gesetzte vorn, der Rest gelost) – Gesetzte treffen in Runde 1
  nicht aufeinander. Bei ungerader Zahl hat der letzte Platz das Freilos.
- **Weitere Runden** lost du mit **Nächste Runde auslosen (Runde N von M)** aus, sobald alle Spiele der
  bisherigen Runden entschieden sind. Setzt du ein Spiel einer früheren Runde zurück, wartet die
  Auslosung (ebenso die K.-o.-Runde und das Turnierende), bis es wieder entschieden ist. Gepaart wird
  nach der Tabelle: das beste freie Team gegen den nächstbesten Gegner, gegen den es **noch nicht
  gespielt** hat. Nur wenn es gar nicht anders geht,
  kommt es zu einer Wiederholung.
- **Freilos** bei ungerader Zahl: Es bekommt das schlechteste Team, das noch keines hatte – **jedes Team
  höchstens einmal** (solange möglich). Ein Freilos zählt als **Sieg** (ohne Punkte im Ergebnis).
- Punkte: **Sieg 3, Unentschieden 1, Niederlage 0**.
- Disqualifizierte werden nicht mehr gepaart.

**Tabelle – Reihenfolge bei Punktgleichheit**

1. Punkte
2. **Buchholz** – Summe der Punkte aller bisherigen Gegner (Freilose zählen dafür nicht)
3. **Punktedifferenz**
4. **Los** (beim Start festgelegt; mit Setzliste stehen die Gesetzten in ihrer Reihenfolge vorn)

**Nach der letzten Runde**

- **Teams im K.-o. danach = 0:** Die Endtabelle entscheidet, das Turnier ist beendet.
- **Sonst (2–64):** Die besten X der Tabelle spielen per **K.-o.-Runde starten** einen K.-o.-Baum
  (gesetzt nach Tabellenplatz, Freilose an die Besten). Dort gilt das **Spiel um Platz 3** wie bei
  Single Elimination (siehe [oben](#single-elimination)).

Ohne K.-o.-Runde ergibt die Platzierung sich aus der Endtabelle: Platz 1 bis 3 sind die ersten drei
Teams der Tabelle.

Korrekturen an Schweizer Spielen ändern nur die Tabelle; schon ausgeloste Runden bleiben.

## Highscore

Kein Baum: Jedes Team reicht Werte ein, es gewinnt der beste.

![Highscore-Bestenliste](../bilder/turnier-highscore.png)

- **Wertung** (Vorlage): **Punkte** – höher ist besser, oder **Zeit** – kürzer ist besser
  (Eingabe z. B. `1:23,456`, auch `h:mm:ss,mmm` oder nur Sekunden).
- **Einreichzeit:** vom Start bis Start + **Dauer** (5–4320 Minuten); das Ende muss im Event liegen.
- Teilnehmer (bei Teams der Kapitän) reichen **beliebig viele Werte** ein, optional mit Hinweis.
- Es zählt der **beste von der Orga bestätigte** Wert je Team.
- **Gleichstand:** Wer den Wert **früher eingereicht** hat, steht vorn.
- Disqualifizierte Teams fehlen in der Bestenliste.
- **Automatisches Ende:** Ist die Einreichzeit vorbei, setzt der Server das Turnier innerhalb einer Minute
  auf *beendet* und schreibt den Sieger ins Protokoll („automatisch“). Die Orga kann die Endzeit
  verschieben (siehe [Endzeit verschieben](turnierablauf.md#endzeit-verschieben-highscore)).
- **Platzierung:** Die Plätze 1 bis 3 sind die ersten drei der Bestenliste zum Ende der Einreichzeit.

## Unentschieden

- Ob Unentschieden erlaubt sind, legt die Vorlage fest (**Unentschieden erlaubt**).
- Sie gelten **nur in Gruppen- und Schweizer Spielen** und zählen dort 1 Punkt.
- In **K.-o.-Spielen** (Single, Double Elimination, K.-o.-Runden) gibt es nie ein Unentschieden – ein
  Spiel braucht dort immer einen Sieger.

---

[Zurück zur Übersicht](../README.md)
