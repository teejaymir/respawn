# Locations und Sitzpläne

Locations sind die Orte, an denen Events stattfinden. Zu jeder Location gehören beliebig viele
Sitzpläne, die du im Sitzplan-Editor zeichnest. Verwaltet wird alles unter **Verwaltung → Locations**
(Recht `locations.manage`, standardmäßig bei der Orga).

## Inhalt

- [Location anlegen](#location-anlegen)
- [Sitzplan anlegen](#sitzplan-anlegen)
- [Der Sitzplan-Editor](#der-sitzplan-editor)
- [Feldtypen](#feldtypen)
- [Platzgruppen und Nummern](#platzgruppen-und-nummern)
- [Plätze sperren](#plätze-sperren)
- [Reservierte Plätze](#reservierte-plätze)
- [Location oder Sitzplan löschen](#location-oder-sitzplan-löschen)

## Location anlegen

1. Öffne **Verwaltung → Locations** und klicke auf **Location anlegen**.
2. Gib **Name** (z. B. „Bürgerhaus Musterstadt“, eindeutig), **Straße und Hausnummer**, **PLZ** und
   **Ort** ein.
3. Trage bei Bedarf die **Website** der Location ein (optional, mit `https://` oder `http://`, höchstens
   500 Zeichen), z. B. die Seite mit Anfahrt, Parken oder Hausordnung. Andere Adressen wie `javascript:` oder
   `ftp://` lehnt Respawn ab.
4. Speichere.

Zum Ändern klickst du auf der Seite der Location auf **Bearbeiten**. Hat jemand anderes (oder du in einem
anderen Tab) die Location gespeichert, seit du das Formular geöffnet hast, speichert Respawn nicht, sondern
meldet „Der Eintrag wurde inzwischen geändert …“. Sichere deine Änderungen und lade die Seite neu.

Die Seite der Location zeigt die Adresse, die Website, die **Sitzpläne** (Name, Größe, Plätze, zuletzt
geändert) und die **Events an dieser Location**.

**Wo die Website erscheint:** Wo die Location bei einem Event steht – auf der Karte (Startseite, **Events**,
Event-Seite) und oben in [Meine LAN](../teilnehmer/meine-lan.md) –, ist ihr **Name ein Link** zur Website
und öffnet sie in einem neuen Tab. Ohne Website bleibt der Name einfacher Text. Auf der Event-Seite der
Verwaltung führt der Name weiter zur Location in der Verwaltung; die Website steht dort in einer eigenen Zeile.
Öffentlich ist nur die Adresse der Website, nichts sonst. Zum Entfernen leerst du das Feld.

![Seite einer Location mit Sitzplänen und Events](../bilder/admin-location.png)

## Sitzplan anlegen

1. Klicke auf der Seite der Location auf **Sitzplan anlegen**.
2. Gib **Name** (z. B. „Halle“, eindeutig je Location), **Breite (Felder)** und **Höhe (Felder)** ein
   – je 5 bis 120.
3. Klicke auf **Anlegen und Editor öffnen**.

Bestehende Sitzpläne öffnest du über **Editor öffnen**.

## Der Sitzplan-Editor

![Sitzplan-Editor mit Werkzeugleiste und Raster](../bilder/admin-sitzplan-editor.png)

Der Sitzplan ist ein **Raster**; jedes Feld hat einen Typ oder ist leer (Boden).

- **Oben:** Name, **Breite** × **Höhe** mit **Größe ändern**, Zoom (**−** / **+**), **Rückgängig** und
  **Speichern**. Daneben die Zahl der **Plätze** und wie viele davon **ohne Gruppe** sind.
- **Links:** das **Werkzeug** – **Malen** (klicken und ziehen) oder **Rechteck** (eine Fläche aufziehen)
  – und darunter die Feldtypen.
- **Rechts:** das Raster.

So zeichnest du:

1. Wähle **Malen** oder **Rechteck**.
2. Wähle einen Feldtyp, z. B. **Wand**.
3. Klicke und ziehe im Raster. Mit dem **Radierer** machst du Felder wieder zu Boden.
4. Klicke auf **Speichern**. Solange etwas nicht gespeichert ist, steht „Ungespeicherte Änderungen“ da.

Tastenkürzel: **R** dreht die Richtung des Pfeils, **Strg+Z** macht rückgängig, **Strg+S** speichert.

Gespeichert wird immer der ganze Plan. Hat jemand anderes (oder du in einem anderen Tab) den Plan
gespeichert, seit du den Editor geöffnet hast, speichert der Editor nicht, sondern meldet „Der
Sitzplan wurde inzwischen geändert … bitte neu laden“ – sonst wären die anderen Änderungen still
überschrieben. Lade die Seite dann neu und zeichne deine Änderungen erneut ein.

## Feldtypen

| Feldtyp | Hinweis |
|---|---|
| **Wand** | verbindet sich automatisch mit benachbarten Wänden, Fenstern und Türen – auch schräg. Ecken, T-Stücke und Kreuze entstehen von selbst. |
| **Fenster**, **Tür** | richten sich nach der Wand daneben aus |
| **Tisch** | Tischfläche |
| **Platz** | ein Sitzplatz; wird gezählt und kann eine Nummer bekommen und [gesperrt](#plätze-sperren) werden |
| **Text** | ein Zeichen pro Feld. Klick auf ein Feld schreibt den Text ab dort, **waagerecht** oder **senkrecht**; Leerzeichen und unsichtbare Zeichen (etwa die Verbinder in zusammengesetzten Emojis) werden Boden. |
| **Pfeil** | mit **Richtung** (oben, rechts, unten, links) |
| **Notausgang**, **Info**, **WC**, **Getränke**, **Gerät** | Symbole zur Orientierung |
| **Radierer** | macht Felder wieder zu Boden |

## Platzgruppen und Nummern

Sitzplätze lassen sich in **Gruppen** einteilen, damit sie Nummern wie **A-01** bekommen.

1. Klicke in der Seitenleiste **Gruppen** auf **Gruppe hinzufügen**. Neue Gruppen heißen `A`, `B`, …;
   der Name darf 1–5 Buchstaben oder Ziffern haben (z. B. `VIP` oder `ORGA`), höchstens 52 Gruppen.
2. Wähle die Gruppe aus. **Neue Plätze kommen in die gewählte Gruppe** und bekommen deren nächste
   freie Nummer.
3. Bestehende Plätze ordnest du mit dem Werkzeug **Gruppe zuweisen** zu.
4. Mit dem Knopf **Nummerieren** in der Zeile einer Gruppe werden alle ihre Plätze neu
   durchgezählt (nach einer Rückfrage, weil sich bisherige Nummern ändern) – *zeilenweise* (links nach
   rechts, dann nächste Zeile) oder *spaltenweise* (oben nach unten), je nach Einstellung der Gruppe.
5. Einzelne Nummern setzt du mit **Nummer ändern** von Hand (1–999).

Die Platzbezeichnung ist `Gruppe-Nummer`: `A-01`, `VIP-12`, ab 100 dreistellig (`A-100`).
**Nummern bleiben fest:** Wird ein Platz gelöscht, bleibt seine Nummer frei – die anderen rutschen
nicht nach. Plätze ohne Gruppe sind erlaubt, haben aber keine Nummer – in der
[Platzwahl](events.md#event-anlegen-oder-bearbeiten) lassen sie sich nicht reservieren.

## Plätze sperren

Plätze, die nie für Gäste gedacht sind (Orga-Tisch, Notausgang, ein kaputter Stuhl), sperrst du **einmal im
Editor** – nicht in jedem Event einzeln.

1. Wähle das Werkzeug **Sperren** (bei den Platz-Werkzeugen unter der Feldtypen-Leiste). Unter den Werkzeugen
   erscheint das Feld **Grund** (optional, höchstens 100 Zeichen, z. B. „Orga-Tisch“).
2. Klicke oder ziehe über Plätze – auch als Rechteck. Gesperrte Plätze sind **schraffiert**, ein Tooltip nennt
   den Grund, die Leiste oben zählt sie („gesperrt: 4“). Nur Plätze lassen sich sperren; **Entsperren** nimmt die
   Sperre wieder weg. Beim Übermalen mit einem anderen Feldtyp oder dem Radierer geht sie mit dem Platz.
3. **Speichern.** Die Sperre gilt **sofort in allen laufenden und kommenden Events**, die diesen Sitzplan
   benutzen – auch bei späteren Änderungen im Editor. In **vergangenen** Events ändert sich nichts.

Teilnehmer können einen gesperrten Platz nie wählen; auf der Event-Seite sehen sie ihn gestreift. Den **Grund**
sieht dort jeder, der eingeloggt ist. Besucher ohne Login sehen nur, dass der Platz gesperrt ist. Die Orga kann
ihn in der [Platzvergabe](events.md#platzvergabe) trotzdem vergeben – das hebt die Sperre für dieses eine Event
auf, der Plan und andere Events behalten sie.

**Nimmst du eine Sperre im Editor weg und setzt sie später neu**, gilt sie wieder in allen laufenden und kommenden
Events – auch dort, wo die Orga sie vorher aufgehoben hatte. Solange der Platz mit derselben
Gruppe und Nummer gesperrt bleibt, bleiben die Aufhebungen stehen, egal was du sonst am Plan änderst. Bekommt er eine
andere Gruppe oder Nummer, gilt die Sperre dort wieder. Ist ein gesperrter Platz in einem Event trotzdem wählbar und
soll es nicht sein: im Editor entsperren, speichern, wieder sperren, speichern.

**Hat jemand den Platz schon**, wenn du ihn sperrst, behält die Person ihn: Die Sperre gilt für freie Plätze
und greift, sobald der Platz frei wird. Der Editor sagt es dir beim Speichern („Schon vergeben ist der Platz
A-05 – er bleibt bei der Person und ist erst nach der Freigabe gesperrt.“).

Sperren nur für ein einzelnes Event legst du weiter in der Platzvergabe an.

## Reservierte Plätze

Ein Platz wird über seine Bezeichnung reserviert (A-12). Damit eine Reservierung nicht ins Leere zeigt,
gilt beim **Speichern im Editor**: Plätze, die ein laufendes oder kommendes Event reserviert oder gesperrt
hat, müssen mit **Gruppe und Nummer** erhalten bleiben. Löschen, Übermalen, Umnummerieren, eine andere
Gruppe oder das Umbenennen der Gruppe lehnt der Editor dann ab, zum Beispiel:

> Nicht gespeichert: „Respawn Testparty“ hat die Plätze A-12, A-13 reserviert oder gesperrt. …

Gib die genannten Plätze vorher in der [Platzvergabe](events.md#platzvergabe) des Events frei. Alles andere (Wände, Tische, freie Plätze, neue Plätze)
lässt sich weiter ändern. Reservierungen **vergangener** Events halten den Plan nicht fest.

## Location oder Sitzplan löschen

- **Sitzplan löschen** (unten im Editor) entfernt den Sitzplan endgültig. Wird er von einem Event
  benutzt, geht das nicht – wähle beim Event vorher einen anderen Sitzplan.
- **Location löschen** (unten auf der Seite der Location) entfernt sie samt allen Sitzplänen. Wird
  sie von Events benutzt, geht das nicht („Die Location wird von Events benutzt und kann nicht
  gelöscht werden.“).

Wie du eine Location einem Event zuordnest, steht unter [Events verwalten](events.md).

---

[Zurück zur Übersicht](../README.md)
