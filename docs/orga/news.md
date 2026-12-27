# News

News sind Meldungen mit Datum – Ankündigungen, Berichte, Infos zum nächsten Event. Sie erscheinen
öffentlich unter **News** und auf der Startseite. Verwaltet werden sie unter **Verwaltung → News**.

## Inhalt

- [News-Liste](#news-liste)
- [News schreiben](#news-schreiben)
- [Der Editor](#der-editor)
- [Bilder einfügen](#bilder-einfügen)
- [Status und Anpinnen](#status-und-anpinnen)
- [Als Rundmail senden](#als-rundmail-senden)
- [Versionen](#versionen)
- [Löschen](#löschen)

## News-Liste

Die Liste zeigt Titel, Status, Autor und letzte Änderung. Angepinnte News sind mit **angepinnt**
markiert. Über das Suchfeld findest du News nach Titel oder Autor, das Auswahlfeld filtert nach
**Veröffentlicht**, **Geplant** oder **Entwürfe**. Je Zeile gibt es **Ansehen**, **Bearbeiten** und
**Löschen**.

Rechte: **News verfassen** (neue News), **News bearbeiten** (beliebige News ändern), **News löschen**.
Die Orga hat alle drei. Dazu braucht man jeweils **Verwaltung öffnen**.

## News schreiben

1. Klicke unter **Verwaltung → News** auf **News schreiben**.
2. Gib den **Titel** ein.
3. Schreibe den **Text** (siehe [Der Editor](#der-editor)), höchstens 100.000 Zeichen.
4. Wähle unter **Veröffentlichung** den **Status** (siehe unten).
5. Klicke auf **Anlegen**. Danach heißt der Knopf **Speichern**.

## Der Editor

![News-Editor mit Markdown links und Vorschau rechts](../bilder/admin-news-editor.png)

Der Text wird in **Markdown** geschrieben, einer einfachen Schreibweise für Formatierungen. Links
steht der Text (**Markdown**), rechts die **Vorschau**, so wie die News später aussieht.

Die Leiste über dem Text hilft beim Formatieren – markiere Text und klicke:

| Knopf | Wirkung | Markdown |
|---|---|---|
| H2, H3 | Überschrift, Unterüberschrift | `## Überschrift` |
| B, I | fett (Strg+B), kursiv (Strg+I) | `**fett**`, `_kursiv_` |
| S | durchgestrichen | `~~Text~~` |
| `</>` | Code | `` `Code` `` |
| • Liste, 1. Liste | Aufzählung, nummerierte Liste | `- Punkt`, `1. Punkt` |
| ❝ Zitat | Zitat | `> Zitat` |
| Link | Link (Strg+K) | `[Text](https://…)` |
| Bild | Bild hochladen | `![Beschreibung](…)` |
| — | Trennlinie | `---` |

Tabellen sind ebenfalls möglich. HTML im Text wird aus Sicherheitsgründen nicht ausgeführt.

Ein Text darf höchstens 100.000 Zeichen lang sein. Meldet der Editor „zu lang oder zu aufwendig
formatiert“, kürze ihn oder teile ihn auf mehrere Seiten auf: Verkleinere große Tabellen (alle
zusammen höchstens 20.000 Zellen) und trenne lange Absätze durch Leerzeilen. Übliche Texte bleiben
weit unter den Grenzen. Das gilt überall, wo dieser Editor vorkommt, auch bei Artikeln, Rundmails,
Sponsoren und Turniervorlagen.

Verlässt du die Seite mit ungespeicherten Änderungen, fragt der Browser nach. Bleibst du, ist alles noch da; gehst du trotzdem,
ist der ungespeicherte Text weg, auch über „Zurück“. Nicht jeder Browser fragt, vor allem auf dem Handy – speichere längere
Texte deshalb zwischendurch, News, Artikel und Rundmails am besten als **Entwurf**, solange sie nicht fertig sind. Ist deine Sitzung abgelaufen, sagt der Editor das
und behält den Text: Melde dich in einem neuen Tab an und speichere dann noch einmal. Auch das gilt für jeden dieser Editoren.

## Bilder einfügen

Es gibt drei Wege:

- Auf **Bild** klicken und eine Datei wählen,
- ein Bild in das Textfeld **ziehen**,
- ein Bild aus der Zwischenablage mit **Strg+V** einfügen.

Das Bild landet in der [Mediathek](mediathek.md) und wird als Markdown-Zeile in den Text eingefügt.
Ein Bild, das schon in der Mediathek liegt, bindest du ein, indem du in der Mediathek das Bild öffnest
und die Zeile unter **Markdown zum Einfügen in eine News** in den Text kopierst. Den Text in den
eckigen Klammern (`![…]`) ersetzt du am besten durch eine kurze Bildbeschreibung – sie wird
vorgelesen bzw. angezeigt, wenn das Bild nicht lädt.

Zum Hochladen braucht man die Rechte **Bilder hochladen** und **Verwaltung öffnen**, bei [Artikeln](artikel.md) stattdessen
**Admin-Bereich öffnen**.

## Status und Anpinnen

Unter **Veröffentlichung**:

- **Entwurf** – nur für die Redaktion sichtbar.
- **Veröffentlicht** – sofort öffentlich.
- **Geplant** – erscheint automatisch zum Zeitpunkt in **Veröffentlichen am**.
- **Oben anpinnen** – die News steht oben in der Liste, unabhängig vom Datum, und trägt das
  Abzeichen **Angepinnt**.

Daneben stehen Autor, Erstellt, Veröffentlicht und Zuletzt geändert.

## Bei Veröffentlichung benachrichtigen

In der Karte **Veröffentlichung** steht der Schalter **Bei Veröffentlichung benachrichtigen (Push und
Discord)**; bei neuen News ist er an. Erscheint die News zum ersten Mal – sofort oder zum geplanten Zeitpunkt
(dann innerhalb etwa einer Minute) –, bekommen Mitglieder mit eingerichtetem Push eine
[Push-Nachricht](push.md#neue-news), und der Bot postet die News im [Discord-News-Kanal](discord.md),
sofern einer gewählt ist. **Per E-Mail** geht nichts hinaus – dafür gibt es **Als Rundmail senden** (siehe unten).

![Karte „Veröffentlichung“ mit dem Schalter zum Benachrichtigen und dem Hinweis „Bereits angekündigt am …“](../bilder/admin-news-benachrichtigung.png)

- **Jede News wird nur einmal angekündigt.** Bearbeiten, Anpinnen, zurück auf **Entwurf** und erneut
  veröffentlichen lösen nichts Neues aus.
- Der Schalter zählt für die erste Veröffentlichung. Schaltest du ihn erst danach ein, wird die Ankündigung noch
  bis **24 Stunden** nach der Veröffentlichung nachgeholt, später nicht mehr.
- Ist die News angekündigt, steht im Editor **Bereits angekündigt am …**; der Schalter wirkt dann nicht mehr.
- Setzt du die News vor dem Versand zurück auf **Entwurf** oder schaltest den Schalter aus, geht nichts mehr
  raus (in den Nachrichtenlisten der Admins als „überholt“).
- Der Schalter gehört nicht zu den [Versionen](#versionen) der News.

## Als Rundmail senden

Soll eine Meldung auch per Mail ankommen, steht unter dem Editor
veröffentlichter und geplanter News die Karte **Rundmail**: **Als Rundmail senden …** legt aus Titel und Text
einen [Rundmail-Entwurf](rundmails.md#rundmail-aus-einer-news) an. Bei einer geplanten News kann die Mail
zusammen mit ihr rausgehen. Dafür braucht man **Rundmails schreiben** und **News bearbeiten**.

## Versionen

Jedes Speichern mit Änderungen an Titel, Text oder Einstellungen legt eine Version an. Die Liste
**Versionen** steht unter dem Editor; wie du Versionen vergleichst und wiederherstellst, steht bei
den [Artikeln](artikel.md#versionen) – es funktioniert bei News genauso. Hat inzwischen
[jemand anderes gespeichert](artikel.md#jemand-anderes-hat-gespeichert), überschreibst du nichts: Eine zurückgezogene
News wird also nicht durch einen alten Tab wieder veröffentlicht.

## Löschen

Unten im Editor unter **News löschen** → **Löschen**, oder in der Liste. Das entfernt die News samt
Versionen endgültig. Willst du sie nur vorübergehend ausblenden, setze den Status auf **Entwurf**.

---

[Zurück zur Übersicht](../README.md)
