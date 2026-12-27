# Mediathek

In der Mediathek liegen alle Bilder der Website – aus News, Artikeln, Galerie, Team, Sponsoren und
Darstellung. Du findest sie unter **Admin → Medien**.

## Inhalt

- [Rechte](#rechte)
- [Bilder hochladen](#bilder-hochladen)
- [Was beim Hochladen passiert](#was-beim-hochladen-passiert)
- [Suchen und filtern](#suchen-und-filtern)
- [Ein Bild im Detail](#ein-bild-im-detail)
- [Tags](#tags)
- [Verwendungsnachweis](#verwendungsnachweis)
- [Löschen](#löschen)

![Mediathek mit Upload-Feld und Bildern](../bilder/admin-mediathek.png)

## Rechte

| Recht | Erlaubt |
|---|---|
| Mediathek ansehen | Menüpunkt **Medien**, Bilder durchsuchen |
| Bilder hochladen | Bilder in der Mediathek und in den Text-Editoren hochladen |
| Medien verwalten | eigene Tags bearbeiten, ungenutzte Bilder löschen |

Die Orga hat alle drei.

## Bilder hochladen

1. Öffne **Admin → Medien**.
2. Ziehe ein oder mehrere Bilder auf das Feld **Bilder hierher ziehen** – oder klicke darauf und wähle
   Dateien aus.
3. Die Bilder erscheinen nach dem Hochladen in der Liste.

Erlaubt sind **JPEG, PNG, GIF und WebP**, höchstens **50 MB pro Bild** und **10 Bilder auf einmal**.

Bilder kommen auch auf anderen Wegen in die Mediathek: über die Text-Editoren (News, Artikel, Rundmails, Sponsoren, Turniervorlagen), beim
Hochladen in ein Galerie-Album, als Teamfoto, Sponsoren-Logo, Banner oder Favicon.

## Was beim Hochladen passiert

- **EXIF-Daten werden entfernt:** Kameradaten, GPS-Position, XMP, IPTC und Kommentare verschwinden aus
  allen gespeicherten Fassungen, auch aus GIFs und aus Daten, die Smartphones hinter das eigentliche Foto
  hängen. So verrät kein Foto, wo es aufgenommen wurde. Das Original bleibt
  dabei sonst unverändert; nur Fotos, die laut Kamera gedreht werden müssen, werden richtig herum
  gedreht.
- **Drei Fassungen** werden gespeichert:
  - **Original** in voller Auflösung,
  - **Webansicht**, längste Seite höchstens 1920 px – diese erscheint auf der Website,
  - **Vorschaubild**, längste Seite höchstens 480 px – für Listen und die Mediathek.
- Animierte GIFs bleiben in der Webansicht animiert.

## Suchen und filtern

- Das Suchfeld **Dateiname …** sucht nach dem Dateinamen.
- **Alle Tags** filtert nach einem Tag.
- **Nur ungenutzte** zeigt Bilder, die nirgends verwendet werden – praktisch zum Aufräumen.

Jede Karte zeigt Größe in Pixeln, Dateigröße, wie oft das Bild verwendet wird, und seine Tags.

## Ein Bild im Detail

Ein Klick auf ein Bild öffnet seine Seite:

- die Webansicht mit dem Link **Original öffnen**,
- **Details:** Auflösung, Hochgeladen, die **Gespeicherten Fassungen (ohne EXIF)**,
- **Markdown zum Einfügen in eine News** – diese Zeile kopierst du in den Text einer News oder eines
  Artikels.
- **Tags** und **Verwendet in** (siehe unten),
- **Bild löschen**.

Einen Alternativtext (Bildbeschreibung) legst du dort fest, wo das Bild verwendet wird: in News und
Artikeln in den eckigen Klammern der Markdown-Zeile (`![Beschreibung](…)`), beim Banner im Feld
**Alternativtext** unter [Darstellung](darstellung.md).

## Tags

Tags helfen beim Finden. Es gibt zwei Arten:

- **Automatisch** (mit ⚡): ergeben sich aus der Verwendung, z. B. `news`, `gallery`, `team`, `favicon`.
  Sie verschwinden, sobald das Bild dort nicht mehr vorkommt.
- **Eigene Tags:** frei wählbar, z. B. `turnier, siegerehrung`. Mehrere Tags mit Komma trennen und
  auf **Tags speichern** klicken (Recht **Medien verwalten**).

## Verwendungsnachweis

Unter **Verwendet in** steht jede Stelle, die das Bild einbindet – z. B. „News: Willkommen“ oder
„Seitenbanner“ – mit einem Link dorthin. Darfst du den Bereich nicht bearbeiten, steht dort nur die Art
(z. B. „News“), ohne Titel und Link. In News, Artikeln, Rundmails, Sponsoren-Texten und Turniervorlagen zählt auch ein Bild als
Vorschaubild oder Original (`/media/…/thumbnail`, `/media/…/original`) und ein Link auf das Bild. Steht dort „Dieses Bild wird nirgends verwendet.“, kannst du
es gefahrlos löschen.

## Löschen

1. Öffne das Bild.
2. Klicke unter **Bild löschen** auf **Löschen** und bestätige.

Verwendete Bilder lassen sich **nicht** löschen. Entferne das Bild zuerst aus allen Stellen unter
**Verwendet in**. Löschen braucht das Recht **Medien verwalten** und ist endgültig.

---

[Zurück zur Übersicht](../README.md)
