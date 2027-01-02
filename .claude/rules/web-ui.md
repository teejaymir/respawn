---
paths:
  - "web/**"
  - "internal/**/*.go"
---

# Oberfläche: HTMX, Templates, Design

Ausführlich: [Design](../../docs/entwicklung/design.md), [Templates](../../docs/entwicklung/architektur.md#templates).

## HTMX-Muster

- Seiten: `render.Page(w, r, status, "seite", web.PageData{…})`; Fragmente: `render.Partial(…)`.
- Bei HTMX-Anfragen nur das Fragment liefern: `web.IsPartial(r)` (berücksichtigt History-Restore); liefert eine
  GET-Adresse je nach Anfrage Seite oder Fragment (Ergebnislisten), stattdessen `web.SelectPartial(w, r)` – setzt
  zusätzlich `Vary: HX-Request`, damit der Browser-Cache beide Antworten trennt.
- **Formularfehler bei HTMX immer mit Status 200** zurückgeben (HTMX swappt 4xx nicht);
  ohne HTMX die ganze Seite mit 422.
- Meldungen: `web.Toast(w, kind, message)` nach HTMX-Aktionen, `web.SetFlash` vor Redirects;
  Fehler über `render.Fail` bzw. `render.Error` (bei HTMX Klartext → Toast).
- Weiterleiten mit `web.Redirect` (setzt bei HTMX `HX-Redirect`).
- **Ein Formular hat einen Absende-Knopf.** Eine andere Aktion bekommt ein eigenes Formular, ihr Knopf verweist mit `form="…"`
  darauf (Vorlage `discord_step_roles`). Enter in einem Feld drückt den ersten Knopf. Grund: So ging ein Passwort an die falsche Route. Brauchen
  mehrere Knöpfe dieselben Felder, steht zuerst ein versteckter Knopf mit der Aktion für Enter oder ein gesperrter leerer (Vorlagen
  `payment_others`, `management_event_seat_pick`). `TestFormsHaveOneSubmitButton` prüft beides.
- **Markdown-Editor:** `app.js` fragt vor dem Verlassen mit ungespeichertem Text nach und sperrt das Formular, solange es speichert. Ein neues Formular mit diesem Editor bekommt beides von selbst, wenn es
  sich beim Speichern ersetzt (`hx-swap="outerHTML"`) oder per `HX-Redirect` weiterleitet, seine Feldfehler `field__error` tragen und seine Felder eine stabile `id` haben.

## Templates

**Templates**: `pages/*.html` definieren `content`; `partials/*.html` enthalten benannte Fragmente.
Seitenspezifische Daten als Struct in `PageData.Data`; Rechte-Flags im Handler vorberechnen.
`PageData.User` ist `web.Viewer`; die Menüs kommen gefiltert als `.MainMenu`, `.AreaMenu` und `.SideMenu`.

**Kündigt eine Seite eine Folge an oder meldet sie, hängt der Text am selben Wert, der die Folge auslöst.** Grund: In #291 stand „auf allen anderen Geräten abgemeldet“ da, obwohl der Link die
Adresse nur bestätigt hatte.

## Design – nur über CSS

- Templates liefern semantisches HTML mit Klassen (BEM-artig: `.news-card__title`, `.btn--primary`).
- Alle Farben, Abstände, Schriften als Tokens in `web/static/css/tokens.css`; keine festen Werte in Komponenten.
- Hell und dunkel: Farben stehen in `tokens.css` je Modus (hell, und dunkel zweimal) – ein neues Farb-Token
  braucht beide Werte; `web/tokens_test.go` prüft das und den Kontrast. Neue Oberflächen in beiden Modi ansehen.
- Cascade Layers in `main.css`: `reset → tokens → base → layout → components → pages → utilities`.
  Neue Bereiche bekommen `css/pages/<feature>.css`.
- Zustände per CSS (`:has()`, `.htmx-request`, `.htmx-swapping`), eigenes JS nur in `web/static/js/app.js`
  und nur, wo CSS/HTMX nicht reichen (Toasts, Burgermenü, Editor-Toolbar, Bild-Upload, Drag & Drop),
  und für den Sitzplan-Editor `web/static/js/seating-editor.js` (nur auf der Editor-Seite geladen).
  `fetch` mit Formularwerten sendet `URLSearchParams` (wie ein Formular) – `FormData` ist multipart
  und wird von `r.ParseForm` nicht ausgewertet; nur Datei-Uploads nutzen `FormData`.
- htmx wird lokal ausgeliefert (LAN ohne Internet) – keine CDNs.
- **Responsiv:** Desktop ab 1100 px muss gut aussehen (Tabellen ohne Scrollen), darunter Elemente
  untereinander; Burgermenü unter `60rem` (neue Hauptmenüpunkte: als Admin nachmessen). Grid-Spalten
  immer `minmax(0, 1fr)` statt `1fr` und einspaltige Grids mit `grid-template-columns: minmax(0, 1fr)`
  – sonst macht langer Inhalt (Tabelle, URL) die ganze Seite breiter als das Smartphone. Tabellen
  stehen in `.table-wrap`.
  Prüfen bei 390, 768, 1100 und 1920 px, auch als Admin (längste Kopfzeile), z. B. mit dem
  Mess-Proxy-Muster: Seitenbreite vs. Fenster.
