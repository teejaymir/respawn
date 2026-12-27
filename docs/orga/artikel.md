# Artikel

Artikel sind Seiten ohne Datum: Impressum, AGBs, Datenschutzerklärung, FAQ und Ähnliches. Sie stehen
unter `/articles/<adresse>` und lassen sich in der Fußleiste oder im Menü **Infos** verlinken.
Verwaltet werden sie unter **Admin → Artikel** (Recht **Artikel bearbeiten**; zum Löschen
**Artikel löschen** – beides zunächst nur für Administratoren).

## Inhalt

- [Artikel-Liste](#artikel-liste)
- [Artikel anlegen und bearbeiten](#artikel-anlegen-und-bearbeiten)
- [Adresse](#adresse)
- [Verlinkung: Fußleiste und Menü „Infos“](#verlinkung-fußleiste-und-menü-infos)
- [Reihenfolge](#reihenfolge)
- [Versionen](#versionen)
- [Jemand anderes hat gespeichert](#jemand-anderes-hat-gespeichert)
- [Löschen](#löschen)

## Artikel-Liste

Die Liste zeigt Titel, Adresse, Status, Verlinkung und die letzte Aktualisierung – in der
[Reihenfolge](#reihenfolge), in der die Artikel auch auf der Seite erscheinen. Der Link
**Infos** oben führt zur öffentlichen Übersicht aller veröffentlichten Artikel.

Nach der Einrichtung gibt es schon fünf Artikel mit Platzhaltertext: Impressum, AGBs, Disclaimer und
Datenschutzerklärung in der Fußleiste, das FAQ im Menü **Infos**. Ersetze den Platzhaltertext durch
deine eigenen Texte.

## Artikel anlegen und bearbeiten

1. Klicke auf **Artikel anlegen** oder auf einen bestehenden Artikel.
2. Gib den **Titel** ein (z. B. „Impressum“).
3. Schreibe den **Text** – derselbe Markdown-Editor wie bei den [News](news.md#der-editor), mit Vorschau
   und Bildern, höchstens 100.000 Zeichen.
4. Lege unter **Veröffentlichung** fest:
   - **Status:** **Entwurf** oder **Veröffentlicht**,
   - **Verlinkung** (siehe unten),
   - **Adresse** (siehe unten).
5. Speichere. Verlässt du die Seite vorher, fragt der Browser nach ([mehr dazu](news.md#der-editor)).

## Adresse

Die Adresse ist der letzte Teil des Links, z. B. `impressum` in `/articles/impressum`. Lässt du das
Feld leer, wird sie aus dem Titel gebildet. Erlaubt sind Kleinbuchstaben, Ziffern und Bindestriche.

> Eine Adresse nachträglich zu ändern bricht bestehende Links – auch solche, die andere auf ihre
> Seite gesetzt haben.

## Verlinkung: Fußleiste und Menü „Infos“

| Verlinkung | Wo der Artikel erscheint |
|---|---|
| **Nicht verlinkt** | nur über seine Adresse und die Übersicht **Infos** (`/info`) |
| **Fußleiste** | unten auf jeder Seite hinter dem Copyright und dem [Link zum Quellcode](agpl.md) |
| **Menü „Infos“** | im aufklappenden Hauptmenüpunkt **Infos** |

- Verlinkt werden nur **veröffentlichte** Artikel, jeweils in der [Reihenfolge](#reihenfolge) der Artikel-Liste.
- Der Menüpunkt **Infos** erscheint, sobald es mindestens einen veröffentlichten Artikel gibt. Ein
  Klick darauf öffnet die Übersicht aller veröffentlichten Artikel.

## Reihenfolge

Alle Artikel haben **eine gemeinsame Reihenfolge**: die der Artikel-Liste unter **Admin → Artikel**.
In dieser Reihenfolge stehen sie in der Übersicht **Infos**, im Menü **Infos** und in der Fußleiste –
jeweils die Artikel, die dort verlinkt sind. Liegt das FAQ in der Liste vor dem Impressum, steht es
auch in der Übersicht davor.

- **Ziehen:** Fasse eine Zeile am Griff **⠿** ganz links und lege sie an die neue Stelle. Die
  Reihenfolge wird sofort gespeichert.
- **Pfeile:** **↑** und **↓** verschieben einen Artikel um eine Stelle – auch per Tastatur.
- **Neue Artikel** kommen ans Ende der Liste.

Nach der Einrichtung stehen die Artikel alphabetisch nach Titel; das gilt auch für Artikel, die es schon
vor dieser Funktion gab.

## Versionen

Jedes Speichern, bei dem sich Titel, Text oder eine Einstellung (Status, Verlinkung, Adresse)
ändert, legt eine Version an. Das gilt für Artikel und News gleichermaßen.

**Versionen ansehen**

1. Öffne den Artikel im Editor. Unter dem Text steht die Liste **Versionen**: Nummer, Zeitpunkt,
   wer gespeichert hat und eine Kurzfassung der Änderungen, z. B. „Titel · +3 −1 Zeilen ·
   Status: Entwurf → Veröffentlicht“. Je Seite stehen zehn Versionen, **Weiter** zeigt ältere.
2. Klicke bei einer Version auf **Ansehen**. Du siehst den Vergleich mit der vorherigen Version:
   **grün** ist neu, **rot** entfernt; lange unveränderte Abschnitte sind eingeklappt.
3. Mit den Pfeilen oben blätterst du durch die Versionen; **Zurück zum Editor** führt zurück.

**Version wiederherstellen**

1. Öffne die gewünschte Version mit **Ansehen**.
2. Klicke auf **Diese Version wiederherstellen** und bestätige die Rückfrage.

Übernommen werden nur **Titel und Text**. Status, Verlinkung und Adresse bleiben wie aktuell. Der
Stand vor dem Wiederherstellen bleibt als Version erhalten – es geht nichts verloren.

## Jemand anderes hat gespeichert

Speichert eine andere Person (oder du selbst in einem anderen Tab), während du schreibst, überschreibt dein
Speichern nichts: Es erscheint **Der Eintrag wurde inzwischen geändert …**, dein Text bleibt im Editor stehen.

1. Kopiere deinen Text aus dem Editor.
2. Lade die Seite neu. Jetzt steht dort der neue Stand, dein Text ist aus dem Editor verschwunden.
3. Füge deine Änderungen wieder ein und speichere.

Auch eine Version lässt sich dann nicht wiederherstellen: Lade die Seite neu und klicke noch einmal auf
**Diese Version wiederherstellen**. Ein Tab, der schon vor einem Update von Respawn offen
war, muss ebenfalls einmal neu geladen werden.

## Löschen

Unten im Editor unter **Artikel löschen** → **Löschen**. Der Artikel und seine Versionen sind dann
endgültig weg, Links auf seine Adresse führen ins Leere. Zum vorübergehenden Ausblenden den Status
auf **Entwurf** setzen.

---

[Zurück zur Übersicht](../README.md)
