# Design

Das Aussehen wird komplett über CSS gesteuert. Templates liefern nur semantisches HTML mit Klassen.

## Inhalt

- [Grundregeln](#grundregeln)
- [Dateien und Cascade Layers](#dateien-und-cascade-layers)
- [Farbschema](#farbschema), darin [Hell und dunkel](#hell-und-dunkel)
- [Schrift](#schrift)
- [Banner, Favicon, Seitentitel](#banner-favicon-seitentitel)
- [Theme-Ordner](#theme-ordner)
- [Maße und Bildschirmgrößen](#maße-und-bildschirmgrößen)
- [Tabellen](#tabellen)
- [JavaScript](#javascript)

## Grundregeln

- **Semantisches HTML mit Klassen**, BEM-artig benannt: `.news-card__title`, `.btn--primary`. CSS-Klassen
  tragen den Namen des Bereichs (`news`, `gallery`).
- **Keine festen Werte in Komponenten:** Alle Farben, Abstände, Schriften und Radien sind CSS-Variablen in
  `web/static/css/tokens.css`. Ein [Theme-Ordner](#theme-ordner) überschreibt sie mit seiner `theme.css`.
- **Zustände per CSS** (`:has()`, `.htmx-request`, `.htmx-added`, `.htmx-swapping`); die HTMX-Zustände
  sind per CSS animiert.
- **Kein CDN:** htmx wird lokal ausgeliefert (`web/static/js/htmx.min.js`), die Schrift Archivo steckt im
  Binary (`web/static/fonts/`), keine externen Webfonts – alles muss im LAN ohne Internet funktionieren.
- Ungenutzte Klassen findet `scripts/unused-css.sh` (Teil von `make lint`).

## Dateien und Cascade Layers

`web/static/css/main.css` bindet alles über **Cascade Layers** ein:

```
reset → tokens → base → layout → components → pages → utilities
```

| Datei | Inhalt |
|---|---|
| `reset.css` | Browser-Standardabstände entfernen, Box-Modell, Bilder und Formularelemente vereinheitlichen |
| `fonts.css` | `@font-face` für Archivo (im Layer `reset` eingebunden, damit die Schrift vor allem anderen bekannt ist) |
| `tokens.css` | alle Design-Tokens (Farben, Abstände, Schriften, Radien, Maße, Pills und Tags: `--radius-pill`, `--pill-padding`, `--pill-count-*`, `--tag-padding`) |
| `base.css` | Grundstile für HTML-Elemente ohne Klassen: Hintergrund, Schrift, Links, Fokus, Formularfelder |
| `layout.css` | Seitenaufbau: Banner, Kopfzeile mit den Kapseln, Inhaltsbereich, Fußzeile, wiederkehrende Raster |
| `components.css` | wiederverwendbare Bausteine (Karten, Buttons, Tabellen, Eckdaten `.facts`, Gefahrenzone `.danger-zone` …) – was mehrere Bereiche nutzen, gehört hierher, nicht in eine Seitendatei |
| `pages/<bereich>.css` | bereichsspezifische Styles, je Bereich eine Datei |
| `utilities.css` | kleine Hilfsklassen |

Neue Bereiche bekommen eine eigene `css/pages/<feature>.css`, die in `main.css` importiert wird.

**Gebündelt ausgeliefert:** Der Server ersetzt die `@import`-Zeilen von `main.css` beim Laden durch die
Inhalte der Dateien (`bundleStylesheet` in `web/static.go`), damit eine Seite nur ein Stylesheet lädt. Dafür
gelten Regeln, deren Verletzung beim Start (und in `go test ./web/`) als Fehler auffällt:

- `main.css` importiert nur in der Form `@import url("pages/news.css") layer(pages);`.
- Die importierten Dateien enthalten kein `@import`, `@charset` und `@namespace` und kein **relatives**
  `url(…)`: Es würde sich auf `main.css` statt auf die Datei beziehen.
- Erlaubt ist ein **absoluter** Verweis auf eine statische Datei in der Form `url("/static/fonts/…woff2")`.
  Der Server hängt dabei wie bei `{{staticURL}}` den Hash an (`?v=<Hash>`), sodass der Browser die Datei ein
  Jahr behält und trotzdem nach einer Änderung die neue holt. Andere `url(…)` (externe Adressen, `data:`)
  bleiben verboten.

## Farbschema

Konzept „LAN-Halle“, bei Nacht und bei Tag: dunkel ein fast schwarzer Grund (`#101010`), hell ein blasses
Violettgrau (`#f6f5f9`) mit weißen Karten. Hauptfarbe ist in beiden Modi Violett `#4706b0` (`--brand-primary`),
Nebenfarbe Grün `#048749` (`--brand-secondary`). Die beiden Farben haben **feste Bedeutungen**, damit sie
lesbar bleiben statt zu dekorieren:

- **Violett = was man tun kann:** Buttons, Links, aktiver Menüpunkt, Fokus, ausgewählte Elemente.
- **Grün = nur Zustände:** läuft, online, angemeldet, bezahlt, Erfolg (`--color-success`, Flächen in
  `--brand-secondary`). Ein Knopf ist nie grün.

Das dunkle Markenviolett ist als Fläche kräftig (weiß darauf 10,9 : 1), als Text oder dünne Linie auf Schwarz
aber kaum zu sehen (1,7 : 1). Deshalb gibt es eigene Tokens: `--color-link` und `--color-accent-2` für Text,
Links und Fokus, `--color-accent-line` für Linien, die einen Zustand zeigen (ausgewählte Karte, aktiver Reiter,
Zitatbalken, angehakte Auswahl) – dunkel aufgehellt, hell nah am Markenviolett. **Faustregel:** Fläche →
`--color-accent`, Linie oder Text → `--color-accent-line` bzw. `--color-link`. Nur die Linie unter dem Banner
bleibt im Markenviolett – sie ist dick genug.

### Hell und dunkel

Die Seite folgt dem Gerät (`prefers-color-scheme`), angemeldet auch der Wahl unter *Mein Konto*
(`data-color-mode` am `<html>`). `tokens.css` besteht dafür aus **vier Regeln** in dieser Reihenfolge:

| Regel | Inhalt |
|---|---|
| `:root` | alles, was in beiden Modi gleich ist (Schrift, Maße, Marke, Banner-Wortmarke, Discord), und Tokens, die nur auf andere zeigen (`--color-accent`, `--color-focus`, `--color-diff-*`, `--glow-accent`) |
| `:root` | die hellen Farben – der Standard |
| `:root:where([data-color-mode="dark"])` | die dunklen Farben, gewählt im Konto |
| `@media (prefers-color-scheme: dark) { :root:where(:not([data-color-mode="light"])) }` | dieselben dunklen Farben, wenn das Gerät dunkel ist |

- Die Attribut-Selektoren stehen in `:where()`, damit jede Regel wie ein schlichtes `:root` zählt: Die
  `theme.css` eines Theme-Ordners, im selben Layer später geladen, gewinnt immer.
- **Ein neues Farb-Token braucht beide Werte** – in der hellen und in beiden dunklen Regeln. `web/tokens_test.go`
  prüft das, hält die beiden dunklen Regeln gleich und rechnet den Kontrast nach (Text mindestens 4,5 : 1,
  Fokus und Zustandslinien mindestens 3 : 1, jeweils auch auf der hervorgehobenen Zeile
  `--color-row-highlight`, die sich außerdem mindestens 1,1 : 1 von der Tabelle abheben muss, und auf der
  getönten Zeile `--color-row-stripe`, die sich mindestens 1,05 : 1 von der Tabelle abhebt, aber schwächer als
  die Hervorhebung bleibt; diese wiederum hebt sich mindestens 1,05 : 1 von ihr ab).
- **Das Banner bleibt in beiden Modi dunkel**, die Discord-Karte in Discords eigenem Look; Menü- und
  Konto-Kapsel werden hell.
- Komponenten kennen keinen Modus: Sie nutzen nur Tokens. Unterscheiden sich zwei Modi in mehr als einer
  Farbe, bekommt das ein Token (`--role-badge-color-share`, `--color-segment-selected`).

![Sitzplan auf der Event-Seite im hellen Modus](../bilder/event-platzwahl-hell.png)

Formen nach Rang: Eintrittskarte `--radius-lg`, Karten `--radius-md`, Bedienelemente `--radius-sm`, Menü und
Konto-Menü als Kapsel (`--radius-pill`). Karten werfen keinen Schatten; nur, was über der Seite schwebt (Kapseln,
Dropdowns, Toasts), hat einen. Beschriftungen stehen in normaler Groß-/Kleinschreibung, nicht in Versalien.

## Schrift

Eine Familie für alles: **Archivo** (variable Schrift mit Gewicht 100–900 und Breite 62–125 %, SIL Open Font
License, Lizenztext in `web/static/fonts/Archivo-OFL.txt`). Sie steckt als zwei `woff2`-Dateien (Latin und
Latin Extended) im Binary und wird über `css/fonts.css` eingebunden – kein Internet nötig. Die **Breite** trennt
die Rollen: Überschriften, Menü und Knöpfe breit und schwer (`--heading-weight`/`--heading-stretch`,
`--control-weight`/`--control-stretch`) wie bei einer Turnierübertragung, Fließtext in normaler Breite. Eine Schrift
ohne Breitenachse (etwa aus einem Theme-Ordner) ignoriert die Breite einfach.

Die Wortmarke im Banner trägt einen harten Schatten in der Hauptfarbe (`text-shadow`), der Teil nach dem ersten
Bindestrich ist grün.

## Banner, Favicon, Seitentitel

Alle drei stellt die Orga unter Admin → Darstellung ein ([Darstellung](../orga/darstellung.md)).
Technisch:

- **Banner:** Bild aus der Mediathek (Auto-Tag `banner`); ohne Bild ein Platzhalter mit dem Seitentitel
  (Teil vor dem ersten Bindestrich weiß, Rest grün, mit violettem Schimmer). Es füllt die Inhaltsbreite und wird höchstens `--banner-height` (220 px) hoch. Die violette Linie
  (`--header-line`) bildet ab 960 px den unteren Rand des Banners.
- **Favicon:** nur dort hochladbar. Wird mittig quadratisch zugeschnitten und als **eine** PNG-Datei mit
  512 × 512 px gespeichert (Medienart `favicon`, ohne Webansicht/Thumbnail) und bekommt dauerhaft den Tag
  `favicon`; die Auswahl zeigt nur Bilder mit diesem Tag. Ohne eigenes Favicon: violetter Kreispfeil (↻) ohne
  Hintergrund als `web/static/favicon.svg`, dazu `favicon.png` (192 × 192 px) für Geräte ohne
  SVG-Favicons (`/favicon.ico`) und `app-icon.png` (512 × 512 px) als Icon der installierten App (siehe
  [Installierbare App](endpunkte.md#installierbare-app)). Das Violett ist aufgehellt (`#8a4dff`), weil das
  dunkle Markenviolett auf einer dunklen Tab-Leiste verschwinden würde; beide Dateien zeigen dieselben Formen.
- **Seitentitel:** Standard „Respawn“; erscheint im Browser-Tab, in der Fußzeile und im
  Banner-Platzhalter.

## Theme-Ordner

Ändern lässt sich das Aussehen nur über ein Theme im Theme-Ordner (`THEME_DIR`, Bedienung:
[Theme-Ordner](../betrieb/theme.md)); im Browser wählt man unter Admin → Darstellung nur das aktive.

- **Reihenfolge der Stylesheets:** `main.css` → `theme.css` des aktiven Themes. Das Fragment `head_assets` in
  `layouts/base.html` bindet `theme.css` ohne Cascade Layer ein – ungeschichtete Regeln gewinnen über die
  Layer von `main.css`, ein Theme überschreibt also die Tokens und Regeln von Respawn.
- **Abgeleitete Tokens** (`--color-accent`, `--color-accent-line`, `--color-banner-glow`, `--glow-accent`,
  `--color-row-highlight`) folgen über `var()` bzw. `color-mix()` automatisch, wenn ein Theme die Hauptfarbe
  ändert.
- **Hell und dunkel:** `theme.PageTheme` bietet die Wahl an, solange keine `theme.css` im Spiel ist oder
  diese Selektoren für beide Modi hat. Eine `theme.css` ohne sie wurde auf das dunkle Aussehen geschrieben –
  unter ihr setzt Respawn fest `data-color-mode="dark"` ([Regeln](../betrieb/theme.md#hell-und-dunkel)).
- **Mails:** `theme.css` wirkt nicht auf Mails. Ihre Farben stehen als Blöcke `mail_color_*` in
  `web/templates/mail/layout.html` und müssen den Tokens in `tokens.css` entsprechen (Test in `internal/mail`);
  ein Theme ersetzt sie mit `templates/mail/layout.html` ([Mails](../betrieb/theme.md#mails)).
- **Farbe der Browser-Flächen:** `<meta name="theme-color">` nennt den Hintergrund des eingebauten Aussehens im
  geltenden Modus, beim Folgen des Geräts je Modus eine; das Manifest der installierten App kennt nur eine und
  nimmt die dunkle (`theme.BuiltInDarkBackgroundColor` / `…LightBackgroundColor`, hält ein Test gleich mit
  `tokens.css`).

## Maße und Bildschirmgrößen

- **Maße für Full HD:** Fließtext 16 px, Bedienelemente 15 px (`--text-ui`), breiter Inhaltsbereich
  (`--container-width`), Textseiten wie News mit begrenzter Lesebreite (`.page-narrow`).
- **Desktop ab 1100 px** im festen Layout – Admin-Tabellen passen ohne Scrollen. Darunter (Tablet,
  Smartphone) stehen Elemente untereinander:
  - unter 960 px (`60rem`) wird das Hauptmenü zum **Burgermenü** (Button links in der Kopfzeile,
    Infos-Artikel eingerückt darunter); ohne JavaScript bleibt das Menü einfach offen. Darunter ist die
    Kopfzeile eine Leiste mit Linie darunter.
  - ab 960 px besteht die Kopfzeile aus **zwei Kapseln** statt eines Streifens: dem Hauptmenü unter der
    Wortmarke und dem Konto-Menü rechts. Die Zeile selbst ist durchsichtig und läuft beim Scrollen mit
    (`position: sticky`), die Kapseln schweben über dem Inhalt. Klicks neben den Kapseln gehen an den Inhalt
    darunter durch (`pointer-events: none` auf der Zeile, `auto` auf den Kapseln). Ab 1280 px (`80rem`) liegt das Menü
    in einem Raster mit drei Spalten genau mittig, dazwischen steht es links und das Konto rechts: Mit allen
    Menüpunkten eines Admins braucht die Zeile rund 820 px plus Nickname, mittig und symmetrisch wären es
    etwa 1240 px. Ein langer Nickname wird mit „…“ gekürzt. Neue Menüpunkte im Hauptmenü kosten Platz –
    danach als Admin nachmessen und den Breakpoint in `web/static/css/layout.css` notfalls anheben.
    `--header-height` ist die Höhe dessen, was oben kleben bleibt; die mitlaufende Admin-Navigation
    (`.area-nav`) beginnt darunter.
  - unter 896 px (`56rem`) steht die Admin-Navigation als wischbare Leiste über dem Inhalt
  - breite Tabellen scrollen in ihrem Rahmen (`.table-wrap`), nie die ganze Seite
  - Team- und Galerie-Raster zeigen auf dem Smartphone zwei Bilder nebeneinander
- **Grid-Spalten** immer `minmax(0, 1fr)` statt `1fr`, einspaltige Grids mit
  `grid-template-columns: minmax(0, 1fr)` – sonst macht langer Inhalt (Tabelle, URL) die ganze Seite
  breiter als das Smartphone. Tabellen stehen in `.table-wrap`.
- **Prüfen** bei 390, 768, 1100 und 1920 px: Die Seite darf nie breiter als das Fenster werden – auch
  angemeldet als Admin, der die längste Kopfzeile hat (Verwaltung, Admin, Benutzermenü).

## Tabellen

Listen stehen als `.table` in einem `.table-wrap`. Der Haupt-Link einer Zeile trägt `.table__link`.

- **Die ganze Zeile ist klickbar**, wenn sie einen solchen Link hat: Er wird per CSS über die Zeile gespannt
  (`components.css`, „Clickable rows“). Der Klick landet auf dem echten `<a>` – neuer Tab mit Strg/Cmd oder
  mittlerer Taste, `hx-get` und Tastaturbedienung bleiben, JavaScript braucht es nicht. Nur diese Zeilen zeigen
  Zeiger und Hervorhebung. Text darin lässt sich nicht durch Darüberziehen markieren.
- **Die Aktion der Zeile gibt es auch als Knopf, immer als erster** in der Spalte der Aktionen (`td.table__actions`):
  gleiche Adresse wie der Zeilen-Link, bei der Kasse mit demselben `hx-get`. Wer keine Maus hat, sieht an der Zeile
  allein nicht, dass sie klickbar ist; Hover gibt es am Touch-Gerät nicht. Beschriftet ist der Knopf nach der Aktion:
  „Bearbeiten“, wo die Zeile den Editor öffnet (News, Artikel), „Editor öffnen“ bei den Sitzplänen, „Ansehen“ bei
  den Versionen, sonst „Öffnen“. Gibt es schon einen Knopf mit demselben Ziel, rückt er nach vorn, statt doppelt zu
  erscheinen; fehlt die Spalte, kommt sie dazu. Hat jemand das Recht für den Zeilen-Link nicht (News ohne
  `news.edit`), fehlt auch der Knopf. `test/e2e/tables_test.go` prüft das über alle Listenseiten.
- **Jede zweite Zeile ist getönt** (`.table tbody tr:nth-child(even)`, Token `--color-row-stripe`), in jeder
  `.table` mit oder ohne Zeilen-Link und ebenso in Markdown-Tabellen (`.prose`). Die Tönung ist ein schwacher
  Schritt der Textfarbe auf dem Tabellengrund (hell 4 %, dunkel 5 %) und liegt unter der Hervorhebung. Nach dem
  Ziehen einer sortierbaren Zeile zählt `:nth-child` neu, und `tr.is-inactive` bleibt gedimmt.
- **Hervorgehoben wird die ganze Zeile**, nicht der Link-Text: Unter dem Zeiger und bei Tastaturfokus auf dem
  Link (zusätzlich zum Fokusring) bekommt sie die Tönung `--color-row-highlight` und links einen Balken in
  `--color-accent-line` der Breite `--row-highlight-line-width`. Der Link behält seine Farbe, weil seine
  gespannte Ebene die ganze Zeile deckt und ein Farbwechsel sonst nur den Text einer Zelle träfe; nur Links in
  `.table--without-row-link` färben sich beim Darüberfahren selbst. Dasselbe gilt für die Treffer
  `.search-hits__item`.
- **Bedienelemente** (Buttons, Eingabefelder, Auswahllisten, weitere Links, der Sortiergriff `.sort-handle`)
  liegen darüber und lösen den Zeilen-Link nie aus. Andere Elemente mit eigener Funktion müssen in diese Regel.
- **Treffer einer Suche**, die etwas öffnen (Check-in-Kasse, „Vor Ort anmelden“), nutzen denselben Mechanismus:
  ein `<a class="search-hits__link">` im `.search-hits__item` wird über den ganzen Treffer gespannt.
- **Ausnehmen** mit `.table--without-row-link` an der Tabelle: wenn eine Zeile mehrere `.table__link` hat oder
  der Link nicht zum Gegenstand der Zeile führt (heute die Benachrichtigungs-Tabellen und die Zahlungsliste).
- **Gesperrte Einträge** (`tr.is-inactive`) werden als ganze Zeile abgeblendet, nicht je Zelle – sonst würden
  spätere Zellen den Link verdecken.

## JavaScript

Eigenes JavaScript nur, wo CSS und HTMX nicht reichen:

- `web/static/js/app.js`: Toasts, Burgermenü, Editor-Toolbar, Bild-Upload im Editor, Sortieren per
  Drag & Drop, Pfeiltasten in der Bildansicht, Scroll-Position über HTMX-Swaps erhalten, Rückfrage bei
  ungespeichertem Editor, Rückfragen im Dialog der Seite (`confirm_dialog`).
- `web/static/js/seating-editor.js`: Sitzplan-Editor, nur auf der Editor-Seite geladen.

**Scroll-Position über Swaps (`data-keep-scroll`):** Ersetzt ein HTMX-Swap per `outerHTML` ein Element, das
selbst scrollt (Anwesenheitsraster, Sitzplan), ist das neue Element ein anderes und beginnt bei 0. Wer so ein
Element ersetzt, setzt deshalb beides: das Attribut `data-keep-scroll` und eine stabile `id`. `app.js` merkt sich
vor dem Swap `scrollLeft`/`scrollTop` je `id` und stellt sie danach wieder her. Klickbare Teile darin (Kacheln)
bekommen ebenfalls eine stabile `id`, damit htmx den Tastaturfokus zurückgibt.

**Rückfrage bei ungespeichertem Editor:** Steht auf der Seite ein Markdown-Editor (`data-markdown-editor`), vergleicht `app.js`
beim Verlassen alle Felder seines Formulars mit dem Stand, den der Server zuletzt geliefert oder angenommen hat, und lässt den
Browser nachfragen (`beforeunload`; den Text gibt der Browser vor). Ein neues Formular mit diesem Editor braucht nichts weiter,
solange es sich beim Speichern selbst ersetzt oder per `HX-Redirect` weiterleitet und seine Feldfehler `field__error` tragen.
Ist die Sitzung abgelaufen, bleibt der Text stehen, und ein Toast sagt, wie er sich retten lässt. Solange das Speichern läuft, ist
das Formular gesperrt (`inert`), weil die Antwort es ersetzt oder weiterleitet und inzwischen Getipptes verloren wäre. Scheitert
das Speichern, ist es wieder frei, und der Cursor steht, wo er war; dafür brauchen die Felder eine stabile `id`.

`fetch` mit Formularwerten sendet `URLSearchParams` (wie ein Formular) – `FormData` ist multipart und wird
von `r.ParseForm` nicht ausgewertet; nur Datei-Uploads nutzen `FormData`.

[Zurück zur Übersicht](../README.md)
