# Teamplanung

Mit der Teamplanung organisierst du das Orga-Team eines Events: Wer ist wann da, und wer übernimmt
welche Schicht? Du findest sie unter **Verwaltung → Events → (Event) → Teamplanung öffnen**
(Recht `events.manage`).

## Inhalt

- [Wer gehört zum Team?](#wer-gehört-zum-team)
- [Teamplanung anlegen: das Anwesenheitsfenster](#teamplanung-anlegen-das-anwesenheitsfenster)
- [Anwesenheit des Teams](#anwesenheit-des-teams)
- [Schichtarten](#schichtarten)
- [Schichten hinzufügen](#schichten-hinzufügen)
- [Schichten ändern und löschen](#schichten-ändern-und-löschen)
- [Mitglieder eintragen und austragen](#mitglieder-eintragen-und-austragen)
- [Was das Team sieht](#was-das-team-sieht)

## Wer gehört zum Team?

Zum Team eines Events gehören alle, die dort mit Status **Orga** angemeldet sind. Den Status
vergibst du in der Teilnehmerliste des Events (siehe [Events verwalten](events.md)). Solange
niemand Orga ist, zeigt die Teamplanung „Noch niemand im Team“.

Verliert jemand den Status Orga, verschwinden im selben Moment seine Anwesenheit und seine
Schicht-Einträge bei diesem Event. Bekommt er den Status später wieder, fängt er von vorn an.

## Teamplanung anlegen: das Anwesenheitsfenster

1. Klicke auf der Admin-Seite des Events auf **Teamplanung anlegen**.
2. Gib **Anwesend ab** und **Anwesend bis** ein – den Zeitraum, in dem das Team da sein kann. Er darf
   vor Beginn und nach Ende des Events liegen (Aufbau, Abbau), höchstens 14 Tage.
3. Wähle die **Blocklänge**: 1, 2, 3, 4, 6 oder 12 Stunden (Standard 2).
4. Speichere.

Später ändern: Das Fenster lässt sich nur verkürzen, wenn weder angekreuzte Blöcke noch Schichten
herausfallen. Die Blocklänge lässt sich nur ändern, solange noch niemand etwas angekreuzt hat.

## Anwesenheit des Teams

![Anwesenheitsraster des Teams in Blöcken](../bilder/admin-teamplanung-anwesenheit.png)

Das Raster zeigt je Block, welche Mitglieder da sind, und wie viele aus dem Team anwesend sind.
Ankreuzen tun die Mitglieder selbst auf der Event-Seite. Passt das Raster nicht in die Breite, scrolle
zur Seite – das Datum bleibt links stehen.

Jede Zeile ist ein Tag, gleiche Uhrzeiten stehen untereinander. Die Blöcke laufen in fester Länge
weiter, auch über die Zeitumstellung: Am Tag der Umstellung im Herbst hat der Tag einen Block mehr
(z. B. 02:00 und 03:00), die Zeile bleibt trotzdem eine Zeile, und das Raster bekommt eine Spalte
mehr. Im Frühjahr fehlt die Stunde von 02:00 bis 03:00.

## Schichtarten

Eine Schichtart ist z. B. „Aufbau“, „Einlass“ oder „Theke“. Jede Schichtart hat einen eigenen
**Tab** im Bereich **Schichten**; die Zahl im Tab nennt ihre Schichten.

![Schichten einer Schichtart mit Belegung und Eintragen](../bilder/admin-teamplanung-schichten.png)

So legst du eine an:

1. Klicke auf den Tab **+ Schichtart**.
2. Gib **Name** (1–60 Zeichen, je Event eindeutig) und **Personen je Schicht** (1–50) ein.
3. Lege gleich die ersten Schichten an (Beginn, Dauer, Anzahl – siehe unten).
4. Klicke auf **Schichtart anlegen**.

Dauer und Personenzahl der Schichtart sind nur ein **Vorschlag** für neue Schichten. Im Tab kannst du
Name und **Personen (Vorschlag)** ändern; mit **auch für alle bestehenden Schichten übernehmen** gilt
die neue Personenzahl für alle Schichten dieser Art. **Schichtart löschen** entfernt sie samt
Schichten.

## Schichten hinzufügen

Unten im Tab einer Schichtart:

1. **Beginn** – wann die erste Schicht beginnt.
2. **Dauer (Std.)** – 15 Minuten bis 24 Stunden in Viertelstunden.
3. **Personen** – 1 bis 50 je Schicht.
4. **Anzahl Schichten** – 1 bis 100; mehrere Schichten entstehen **direkt nacheinander**.
5. Klicke auf **Schichten hinzufügen**.

Es entstehen alle Schichten oder keine – etwa wenn eine aus dem Anwesenheitsfenster herausfiele.
Ein Event hat höchstens **50 Schichtarten** und **2000 Schichten**; was darüber hinausginge, wird
mit einer Meldung abgelehnt.
Schichten einer Art dürfen unterschiedlich lang sein und unterschiedlich viele Personen haben.

## Schichten ändern und löschen

- **Ändern** unter der Zeit einer Schicht: neuer **Beginn** (die Länge bleibt) oder neue
  Personenzahl. Unter die aktuelle **Belegung** geht die Personenzahl nie.
  Verschieben geht nur, wenn alle Eingetragenen in der neuen Zeit als anwesend angekreuzt haben und dann in
  keiner anderen Schicht stehen. Sonst bleibt die Schicht, wie sie ist. Bei einer Überschneidung nennt die
  Meldung Person und Schicht: Trage die Person zuerst aus einer der beiden aus. Direkt
  aneinander anschließen dürfen Schichten.
- **Löschen** am Ende der Zeile entfernt die Schicht.

## Mitglieder eintragen und austragen

Die Spalte **Belegung** zeigt z. B. „2 / 4“, **Eingetragen** die Nicknames.

- **Eintragen:** Wähle ein Mitglied in der Auswahl und klicke auf **Eintragen**.
- **Austragen:** Klicke auf das **×** neben dem Nickname.

Eintragen geht nur, wenn die Schicht nicht voll ist, das Mitglied in **allen Blöcken, die die
Schicht berührt,** als anwesend angekreuzt hat und sich die Schicht mit keiner anderen seiner
Schichten überschneidet. Im Admin geht Ein- und Austragen jederzeit, auch nach Beginn der Schicht.

## Was das Team sieht

Nur Mitglieder mit Status Orga sehen auf der Event-Seite die Bereiche „Meine Schichten“,
„Anwesenheit“ und „Schichtplan“. Dort kreuzen sie ihre Anwesenheit an (Block für Block oder mit
**Ganzer Tag** alle Blöcke eines Tages) und tragen sich bis zum Beginn einer Schicht selbst ein oder
aus. Alle anderen sehen davon nichts. Die Anleitung für das Team steht
unter [Teamplanung für Mitglieder](../teilnehmer/teamplanung.md).

---

[Zurück zur Übersicht](../README.md)
