# Medien

Diese Seite beschreibt, wie hochgeladene Bilder verarbeitet und abgelegt werden und wie andere Bereiche
melden, welche Bilder sie verwenden. Die Bedienung steht unter [Mediathek](../orga/mediathek.md).

## Inhalt

- [Ablage](#ablage)
- [Verarbeitung](#verarbeitung)
- [Verwendungsnachweis](#verwendungsnachweis)
- [Bilder in eigenen Bereichen einbinden](#bilder-in-eigenen-bereichen-einbinden)

## Ablage

Jedes hochgeladene Bild wird in drei Fassungen unter `MEDIA_DIR` abgelegt (im Container `/data/media`,
Volume `media-data`); die Datenbank enthält nur Metadaten:

```
/data/media/74/7b/747bd026-….original.jpg   volle Auflösung
/data/media/74/7b/747bd026-….web.jpg        längste Seite max. 1920 px – wird in News eingebunden
/data/media/74/7b/747bd026-….thumbnail.jpg  längste Seite max. 480 px – Mediathek
```

- Unterordner aus den ersten Zeichen der UUID, damit kein Ordner zu groß wird.
- Dateinamen bestehen nur aus der UUID – **Nutzereingaben werden nie in Pfade übernommen**.
- Geschrieben wird atomar (temporäre Datei → fsync → rename).
- Ausgeliefert werden die Fassungen unter `/media/{id}`, `/media/{id}/thumbnail` und
  `/media/{id}/original`, öffentlich und dauerhaft gecacht.
- Für ein Backup braucht es Datenbank **und** Volume, siehe
  [Backup und Updates](../betrieb/backup-und-updates.md).

## Verarbeitung

- **Keine Metadaten:** EXIF (Kamera, GPS …), XMP, IPTC und Kommentare werden aus allen Fassungen entfernt.
  Beim Original geschieht das verlustfrei (Bilddaten bleiben unverändert, siehe
  `internal/media/exif.go`). Bei JPEG fällt alles hinter dem Bildende weg (angehängte Zweitbilder vom
  Smartphone, Hersteller-Daten), bei GIF bleiben nur Bilddaten, Bildsteuerung und die Schleifenangabe
  der Animation (`NETSCAPE2.0`); nur Fotos, die laut EXIF gedreht werden müssen, werden richtig herum gedreht
  und neu kodiert (JPEG-Qualität 95). Bei PNG und WebP bleiben nur Blöcke, die zum Bild, seinen Farben oder seiner
  Animation gehören (Erlaubnislisten in `exif.go`); alles andere kann private Daten tragen.
- Fotos werden als JPEG, PNG/GIF und Bilder mit Transparenz als PNG verkleinert. Animierte GIFs behalten
  in der Webansicht ihre Animation.
- Grenzen je Bild: 50 MB (`web.MaxUploadMegabytes`), 60 Megapixel und 65.535 Pixel je Seite (mehr kann JPEG nicht).
- **Höchstens 20 Scans je JPEG:** Jeder Scan geht über das ganze Bild, eine kleine Datei mit Tausenden davon belegte sonst einen der
  zwei Verarbeitungsplätze für Minuten. Übliche Dateien haben 1 bis 18. Metadaten vor dem ersten Scan (etwa ein
  Farbprofil für den Druck) zählen nicht mit, siehe `internal/media/jpeg_scans.go`.
- **Dateinamen** dienen nur der Anzeige und der Suche: ohne Steuerzeichen, höchstens 200 Zeichen, die Endung bleibt.
- **Favicons** sind eine Ausnahme: eine einzige quadratische PNG-Datei (512 × 512 px) ohne Webansicht und
  Thumbnail, siehe [Design](design.md#banner-favicon-seitentitel).

## Verwendungsnachweis

Bereiche, die Bilder einbinden, melden beim Speichern, welche sie verwenden:

```go
media.SyncUsagesInTx(ctx, tx, "news", post.ID, post.Title, "/management/news/42", media.IDsInMarkdown(post.Body))
media.SyncSingleUsageInTx(ctx, tx, "team", member.UserID, member.Nickname, "/admin/team/42", photoMediaID) // höchstens ein Bild
```

Daraus entstehen der Verwendungsnachweis in der Mediathek (Tabelle `media_usages`, mit Link auf die
Seite zum Bearbeiten) und ein automatischer Tag (= `sourceType`, z. B. `news`). **Verwendete Bilder lassen sich
nicht löschen.** `media.IDsInMarkdown` findet Bilder und Links auf `/media/<id>`, `/media/<id>/thumbnail`
und `/media/<id>/original` (auch als Referenz, Query und Fragment werden ignoriert).

**Quelle anmelden:** Jeder Bereich legt den Namen seiner Quelle beim Paketstart mit den Rechten fest, die Titel und Link zeigen:
`var mediaUsageSource = media.DefineUsageSource("news", PermCreate, PermEdit, PermDelete)`. Wer keines davon hat, sieht
in der Mediathek nur die Art („News“), denn Titel von Entwürfen gehören nicht zum Recht `media.view`. Ohne Anmeldung sieht
auch der Administrator nur die Art.

**Melden in derselben Transaktion,** als Letztes darin: So machen es News, Artikel, Rundmails, Albumbilder, Banner, Favicon, Sponsoren-Logos, Teamfotos und Turniervorlagen, und so
gehört es in jeden neuen oder umgebauten Bereich. Zeigt eine Zeile per Fremdschlüssel auf das Bild, ist es Pflicht. `Store.Delete` sperrt das Bild zuerst
(`FOR UPDATE`) und prüft die Verwendung danach; so kann ein Bild nicht zwischen Speichern und Melden
gelöscht werden, und `ON DELETE CASCADE` entfernt es nie still aus einem Album. Banner, Favicon und Gruppenfoto stehen
ohne Fremdschlüssel in `site_settings`; dort hält `media.LockInTx` das Bild fest.
Turniervorlagen (Quelle `tournaments`) melden die Bilder **aller** Versionen, weil Turniere auch auf alte Versionen verweisen.
Wird ein Konto gelöscht, entfernt ein Hook (`auth.OnUserDeletion`, registriert in `internal/team`) in der
Transaktion des Löschens die Verwendung seines Teamfotos.

## Bilder in eigenen Bereichen einbinden

- **Im Markdown-Text:** Der Markdown-Editor (`web.NewMarkdownEditor`) bietet Bild-Upload (Knopf,
  Drag & Drop, Strg+V, nur mit `media.upload`). Der Bereich gibt dem Editor seine eigene Adresse für
  Vorschau und Upload: Den Upload-Handler `media.EditorUpload` hängt er unter einer eigenen Route ein,
  geschützt mit dem Recht des Bereichs und `media.upload`, und trägt die Route in `uploadRoutePatterns`
  (`internal/server`) ein. Editoren im Admin-Bereich (Artikel) nutzen `POST /admin/media`. Beim
  Speichern `media.IDsInMarkdown(body)` an `media.SyncUsagesInTx` übergeben.
- **Einzelnes Bild** (Foto, Logo, Banner): Auswahl mit `library.LoadPickerPage(ctx, media.ReadPickerRequest(r), perPage, pickerURL, resultsID)`
  in einem `media.SinglePicker` (Zweck, Ziel des Knopfs, aktuelles Bild; Fragment `media_single_picker`) und `library.GetSelected(ctx, media.ReadSelectedID(r))` (Feld `media_id`); Upload mit
  `media.UploadFirst(library, w, r, userID)`. Die Verwendung mit `SyncSingleUsageInTx` in der Transaktion speichern, die das
  Bild einträgt; zeigt sie nicht per Fremdschlüssel auf das Bild, hält `media.LockInTx` es vorher fest. Hochladen braucht zusätzlich das Recht
  `media.upload`.
- Markdown wird mit goldmark ohne `WithUnsafe` gerendert – Roh-HTML bleibt verboten.

### Grenzen für Markdown

goldmark selbst begrenzt nichts. Kurze Tabellenzeilen füllt es auf die volle Spaltenzahl auf, und Gegenstücke von Auszeichnungen, Klammern und Codestellen
sucht es im ganzen Absatz. `internal/markdown/limits.go` zählt deshalb jeden Text in einem Durchgang, **bevor** er geparst wird:

| Grenze | Wert |
|---|---|
| Zeichen | 100.000 |
| Tabellenzellen, alle Tabellen zusammen | 20.000 |
| Listen- und Zitatzeichen am Anfang einer Zeile | 100 |
| größte Verschachtelung × Zeilen | 250.000 |
| maskierte Striche `\|` | 1.000 |
| geschätzte Suchschritte (Auszeichnungen, Klammern, Codestellen, Zeilen je Absatz, Adressen) | 250 Mio. |
| Linkziele und -titel zusammen, auch mehrfach benutzte | 500.000 Byte |

Direkt an einer Grenze dauert ein Text wenige Zehntelsekunden. Darüber liefert `markdown.CheckLimits` den Fehler `ErrTooComplex`: Formulare melden ihn am
Textfeld (`common.text_too_complex`), die Vorschau zeigt dieselbe Meldung. Schon gespeicherte Texte über der Grenze erscheinen als escapter Klartext ohne
Bilder und Links, und `media.IDsInMarkdown` findet ihre Bilder weiter. Codeblöcke zählen mit, weil die Messung kein Markdown versteht: Ein sehr langes
Log mit vielen eckigen Klammern kann deshalb abgelehnt werden.

[Zurück zur Übersicht](../README.md)
