# Theme-Ordner

Wer das Aussehen ändern will – Farben, Schriften, Maße, eigenes Layout, eigene Startseite, eigenes CSS –,
legt einen **Theme-Ordner** an und bindet ihn in den Container ein. Jeder Unterordner darin ist ein
**Theme**, beliebig viele können nebeneinander liegen. Dafür braucht es Zugriff auf den Server; im Browser
lässt sich unter [Admin → Darstellung](../orga/darstellung.md#theme-ordner) nur das aktive Theme wählen und
der Ordner neu laden, Dateien lassen sich dort nicht hochladen oder bearbeiten.

> [!CAUTION]
> **Ein Theme bestimmt, was auf den Seiten steht – nur aus vertrauenswürdiger Quelle einbinden.**
>
> Wer eine Seite bedient, handelt mit **seinen eigenen Rechten**. Ein manipuliertes Theme kann einen
> Administrator dazu bringen, etwas auszulösen, ohne es zu merken. Die Rechteprüfung des Servers hilft
> dagegen nicht, die Anfrage ist ja erlaubt.
>
> Respawn setzt [feste Regeln](#was-ein-theme-darf) durch: Admin-Bereich und Verwaltung lassen sich nicht
> überschreiben, und Theme-Templates dürfen **keine Formulare** und keine htmx-Attribute zum Ändern enthalten.
> Ein Theme, das dagegen verstößt, wird gar nicht geladen.
>
> **Ganz verhindern die Regeln es nicht.** [Bekannt sind mehrere Wege](#was-die-regeln-nicht-verhindern): Es genügt, etwas
> mit der Maus zu ziehen, ein Bild in ein Textfeld einzufügen oder auf einen umgestalteten Knopf zu klicken. So lässt sich zum Beispiel eine
> Zahlung erstatten oder jemand auf allen Geräten abmelden. Deshalb:
>
> - **Theme-Dateien wie Programmcode behandeln:** nur aus vertrauenswürdiger Quelle, vor dem Einspielen
>   lesen, Änderungen nachvollziehbar halten (z. B. in einem Git-Repository).
> - **Das gilt für jedes Theme im Ordner**, auch für ungenutzte: Wer „Darstellung verwalten“ darf, kann jedes
>   davon im Browser einschalten.
> - **Den Ordner nur lesend einhängen** (`:ro`) und nur Personen schreiben lassen, die ohnehin vollen
>   Zugriff auf den Server haben.

## Inhalt

- [Aufbau des Ordners](#aufbau-des-ordners)
- [Einbinden](#einbinden)
- [Theme auswählen](#theme-auswählen)
- [Eigenes Template anlegen: Schritt für Schritt](#eigenes-template-anlegen-schritt-für-schritt)
- [Templates überschreiben](#templates-überschreiben)
- [Was ein Theme darf](#was-ein-theme-darf)
- [Eigenes CSS und Schriften](#eigenes-css-und-schriften)
- [Hell und dunkel](#hell-und-dunkel)
- [Mails](#mails)
- [Beispiel-Theme Signal](#beispiel-theme-signal)
- [Änderungen übernehmen](#änderungen-übernehmen)
- [Nach einem Update](#nach-einem-update)
- [Sicherheit](#sicherheit)

## Aufbau des Ordners

```
theme/                         der Theme-Ordner (THEME_DIR)
├── signal/                    ein Theme = ein Unterordner; der Ordnername ist der Name des Themes
│   ├── templates/
│   │   ├── layouts/*.html     Blöcke des Seitenrahmens, z. B. "base" (ganze Seite) oder "site_footer"
│   │   ├── partials/*.html    Fragmente, z. B. "event_card" oder "news_feed_page"
│   │   ├── pages/<seite>.html der Inhalt einer Seite ("content"), z. B. pages/home.html für die Startseite
│   │   └── mail/layout.html   Aussehen aller HTML-Mails
│   ├── theme.css              eigenes CSS (höchstens 1 MB)
│   └── assets/                Schriften und Bilder für theme.css
└── mein-event/
    └── theme.css
```

Alle Teile eines Themes sind freiwillig – ein Unterordner nur mit `theme.css` ist ein gültiges Theme.

**Namen:** Groß- und Kleinbuchstaben (ohne Umlaute), Ziffern, `-` und `_`, beginnend mit Buchstabe oder Ziffer,
höchstens 64 Zeichen. Die Schreibweise zählt: `Signal` und `signal` sind zwei verschiedene Themes. `templates`
und `assets` sind in keiner Schreibweise Theme-Namen. Unterordner mit einem anderen Namen (etwa mit Leerzeichen
oder Punkt) sind keine Themes und erscheinen als [Hinweis](#theme-auswählen) unter Admin → Darstellung.
Dateien und versteckte Ordner wie `.git` übergeht Respawn still. Angeboten werden höchstens 50 Themes.

## Einbinden

In `compose.yaml` beim Dienst `app` den Ordner **nur lesend** einhängen und `THEME_DIR` setzen
(die Zeilen stehen auskommentiert in `deploy/compose.example.yaml`):

```yaml
    environment:
      THEME_DIR: /data/theme
    volumes:
      - media-data:/data/media
      - ./theme:/data/theme:ro,z
```

Danach `podman compose up -d --force-recreate`. Fehlt der Ordner oder ist er nicht lesbar, startet die App
nicht und nennt den Grund im Log (`opening theme directory (THEME_DIR)`). Zuerst gilt das eingebaute
Aussehen, bis du ein Theme [auswählst](#theme-auswählen).

## Theme auswählen

Unter **Admin → Darstellung → Theme-Ordner** steht in der Auswahl **Theme wählen** jedes gefundene Theme und
**Eingebautes Theme (kein Ordner)**. Mit **Übernehmen** gilt die Wahl sofort für alle – ohne Neustart. Dafür
braucht es das Recht **Darstellung verwalten**. Welches Theme gilt, merkt sich Respawn in der Datenbank.

- **Neue Themes** erscheinen nach **Neu laden** (oder einem Neustart).
- **Fehlt ein Theme in der Auswahl**, nennt der Hinweis **Übersprungen wegen ungültigem Namen** unter
  „Theme-Ordner“ die betroffenen Unterordner (höchstens zehn, lange Namen gekürzt) und die
  [Namensregel](#aufbau-des-ordners). Den Ordner umbenennen und **Neu laden** klicken.
- **Die Schreibweise zählt:** Wird der Ordner des aktiven Themes nur in der Groß-/Kleinschreibung umbenannt,
  gilt es als verschwunden – das Theme neu auswählen.
- **Verschwindet der Ordner** des aktiven Themes (gelöscht oder umbenannt), läuft Respawn mit dem eingebauten
  Aussehen weiter, auch nach einem Neustart, und Admin → Darstellung meldet „nicht gefunden“. Die Wahl bleibt
  gespeichert: Ist der Ordner wieder da, gilt das Theme nach **Neu laden** wieder.

## Eigenes Template anlegen: Schritt für Schritt

Beispiel: eine eigene Startseite mit Begrüßung über den Events.

**1. Theme im Entwicklungssystem ausprobieren** – nie zuerst auf dem Server. Einen Theme-Ordner außerhalb des
Repositorys mit einem Theme anlegen und die App lokal damit starten (`make db` muss laufen), dann unter
**Admin → Darstellung → Theme-Ordner** `mein-theme` [auswählen](#theme-auswählen):

```sh
mkdir -p ~/respawn-themes/mein-theme/templates/pages
THEME_DIR=~/respawn-themes make run
```

**2. Eingebaute Fassung kopieren.** Jede Seite hat ihre Datei unter `web/templates/pages/`, die Startseite
ist `home.html`. Kopiere sie mit gleichem Namen in dein Theme (dein Theme darf trotzdem unter einer Lizenz deiner Wahl
stehen, siehe [LICENSE-THEME-EXCEPTION.txt](../../LICENSE-THEME-EXCEPTION.txt)):

```sh
cp web/templates/pages/home.html ~/respawn-themes/mein-theme/templates/pages/home.html
```

**3. Anpassen.** Die Datei definiert den Block `content`. Zum Beispiel eine Begrüßung vor den Events:

```html
{{define "content"}}
<div class="page-narrow home">
  <section class="card home__section">
    <h1 class="page-title">Willkommen bei {{siteTitle}}!</h1>
    <p>Alle Termine findest du unter <a href="/events">Events</a>.</p>
  </section>
  {{with .Data}}
    {{range .EventCards}}{{template "event_card" .}}{{end}}
  {{end}}
</div>
{{end}}
```

Eigene Klassen gestaltest du in `theme.css`; vorhandene Klassen und Fragmente (`event_card`,
`news_feed_page` …) kannst du weiter nutzen.

**4. Daten nachsehen.** Welche Felder eine Seite hat, zeigt im Entwicklungssystem `{{dump .}}` – vorübergehend
in den Block schreiben, Seite neu laden, danach wieder entfernen. Im Betrieb gibt `dump` nichts aus.

**5. Neu laden und prüfen.** Unter **Admin → Darstellung → Theme-Ordner** auf **Neu laden** klicken. Dort steht,
ob das Theme geladen ist und welche Blöcke und Seiten es ersetzt. Ein Fehler – Tippfehler, unbekannte
Seite oder ein Verstoß gegen die [Regeln](#was-ein-theme-darf) – steht unter **Templates nicht geladen**,
die Seite zeigt dann die eingebaute Fassung. Prüfe die Seite angemeldet und abgemeldet, auf dem Smartphone und am großen Bildschirm.

**6. Auf den Server bringen.** Den Ordner `mein-theme` in den Theme-Ordner auf dem Server kopieren (am besten
aus einem Git-Repository), den Theme-Ordner [einbinden](#einbinden) bzw. dort **Neu laden** und das Theme
[auswählen](#theme-auswählen).

## Templates überschreiben

Respawn nutzt Go-Templates (`html/template`). Jede Datei im Theme wird **nach** den eingebauten Templates
gelesen: Ein `{{define "name"}}…{{end}}` ersetzt den eingebauten Block gleichen Namens, alles andere bleibt
wie es ist. Die eingebauten Templates stehen im Repository unter `web/templates/` – am einfachsten kopierst
du die Datei, die du ändern willst, und passt sie an.

- **Ganze Seite:** `templates/layouts/theme.html` mit `{{define "base"}}…{{end}}`. Das eingebaute Layout
  (`web/templates/layouts/base.html`) besteht aus Blöcken, die du einzeln ersetzen oder in deinem `base`
  aufrufen kannst:

  | Block | Inhalt | Ersetzbar |
  |---|---|---|
  | `html_start` | das Start-Tag `<html lang="de">`, mit dem [Farbschema](#hell-und-dunkel) des Kontos als `data-color-mode` | nein – muss anstelle eines eigenen `<html>`-Tags aufgerufen werden |
  | `head_assets` | Favicon, CSS (auch `theme.css`), htmx, app.js | nein – muss im `<head>` aufgerufen werden |
  | `impersonation_bar` | rote Leiste bei einer Nutzer-Übernahme | nein – muss aufgerufen werden |
  | `site_main` | Inhaltsbereich `<div class="container site-body">` mit `<main id="main">` (Inhalt der Seite) und dem Block `site_sidebar`, dazu der Bereich für Meldungen | nein – muss aufgerufen werden |
  | `site_sidebar` | Seitenleiste neben dem Inhalt: die Discord-Karte (`.DiscordCard`, Block `discord_server_card`) über der Sponsoren-Leiste (`.Sponsors`); `site_main` ruft sie auf | ja – auch leer, dann gibt es keine Seitenleiste |
  | `site_banner` | Banner bzw. Seitentitel | ja |
  | `site_header` | Kopfzeile mit `nav_toggle`, `main_nav` und `user_menu` | ja |
  | `nav_toggle` | Knopf für das Burgermenü auf dem Smartphone | ja, aber ein Theme kann keine Knöpfe schreiben – aufrufen |
  | `app_reload` | Knopf **Seite neu laden** der installierten App (nur dort sichtbar); `user_menu` ruft ihn auf | ja, aber ein Theme kann keine Knöpfe schreiben – aufrufen |
  | `main_nav` | Hauptmenü mit „Infos“ und den Bereichen | ja |
  | `user_menu` | Knopf `app_reload`, Nickname, Support, **Abmelden** bzw. Anmelden, Registrieren | ja, aber Abmelden ist ein Formular – aufrufen |
  | `site_footer` | Fußzeile mit `source_link` und den Artikel-Links | ja – eine eigene Fußzeile sollte `source_link` aufrufen |
  | `source_link` | Link zum Quellcode aus [Admin → AGPL](../orga/agpl.md), Klasse `source-link`; `site_footer` ruft ihn auf | ja, aber nur für das Aussehen: Die AGPL verlangt den Link, wenn du Respawn selbst geändert hast |

- **Eine Seite:** `templates/pages/home.html` mit `{{define "content"}}…{{end}}`. Der Dateiname muss eine
  eingebaute öffentliche Seite treffen (`web/templates/pages/`, nicht `admin_*` oder `management_*`).
- **Ein Fragment:** `templates/partials/<name>.html` mit dem `{{define}}` aus `web/templates/partials/`.
  Fragmente aus `admin.html`, `management.html` und `*_admin.html` sind gesperrt.

**Pflichten für ein eigenes `base`:** Es muss `html_start` (anstelle eines eigenen `<html>`-Tags),
`head_assets` (im `<head>`), `impersonation_bar` und `site_main` aufrufen – sonst lädt Respawn das Theme
nicht. Damit sitzt jede Seite, auch jede Admin-Seite, im Inhaltsbereich, für den sie gebaut ist, und die
Wahl unter „Mein Konto“ geht nicht verloren.

**Link zum Quellcode:** Ein eigenes `base` ruft am besten `site_footer` auf, darin steht der Link. Baut es seine Fußzeile selbst,
gehört `{{template "source_link" .}}` hinein. Fehlt er, lädt das Theme trotzdem und Respawn meldet nichts; hast du Respawn
geändert, verlangt die [AGPL](../orga/agpl.md) ihn aber.

**Seiten ohne Rahmen:** Die [Check-in-Kasse](../orga/check-in.md) nutzt den ganzen Bildschirm (`.IsFullScreen`):
Das eingebaute Layout lässt dort Banner, Kopf- und Fußzeile weg. Ein eigenes `base` sollte das übernehmen,
z. B. mit `{{if not .IsFullScreen}}{{template "site_header" .}}{{end}}`.

Das Gerüst:

```html
{{define "base"}}<!doctype html>
{{template "html_start" .}}
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>{{if .Title}}{{.Title}} · {{end}}{{siteTitle}}</title>
  {{template "head_assets" .}}
</head>
<body>
  <a class="skip-link" href="#main">Zum Inhalt springen</a>
  {{template "impersonation_bar" .}}
  {{template "site_banner" .}}
  {{template "site_header" .}}
  {{template "site_main" .}}
  {{template "site_footer" .}}
</body>
</html>
{{end}}
```

Weiter gilt:

- Der Seitenaufbau ist ein Raster mit vier Zeilen für die Elemente direkt in `<body>`: Banner, Kopf,
  Inhalt, Fußzeile (`body` in `web/static/css/layout.css`). Hat dein Layout dort andere Elemente,
  passe das Raster in `theme.css` an, z. B. `body { grid-template-rows: auto 1fr auto; }` für Kopf,
  Inhalt und Fußzeile.
- Den Link „Zum Inhalt springen“ (`<a class="skip-link" href="#main">`) und `user_menu` solltest du
  übernehmen; ohne `user_menu` gibt es kein Abmelden.
- Klassen, die das CSS von Respawn kennt (`.container`, `.card`, `.btn` …), gestaltest du in `theme.css`
  um – so sehen eigene und eingebaute Seiten (etwa der Admin-Bereich) gleich aus. Neue Klassen nur in
  eigenen Templates zu nutzen, führt zu einem Bruch zwischen beiden.

**Was ein Template sieht:** Seiten bekommen `web.PageData`:

| Feld | Inhalt |
|---|---|
| `.Title` | Seitentitel |
| `.IsFullScreen` | die Seite will den ganzen Bildschirm (Check-in-Kasse): ohne Banner, Kopf- und Fußzeile |
| `.User` | angemeldeter Nutzer (`nil` ohne Login): `.ID`, `.Nickname`, `.Email`, `.Can "recht"`, `.IsImpersonating`, `.ImpersonatorNickname` |
| `.MainMenu` | Links des Hauptmenüs (`.URL`, `.Label`, `.IsCurrent`) |
| `.AreaMenu` | Links zu Verwaltung und Admin – nur die, die der Nutzer öffnen darf |
| `.SideMenu` | Seitenmenü im Admin-Bereich und in der Verwaltung (Gruppen mit `.Heading` und `.Links`) |
| `.Data` | die Daten der Seite (je Seite verschieden) |
| `.DiscordCard` | die Karte des Discord-Servers für die Seitenleiste (`.Name`, `.IconURL`, `.BannerURL`, `.MemberCount`, `.OnlineCount`, `.Action` mit `join`, `open`, `connect`, `reconnect` oder leer, `.ActionURL`); leer ohne Karte und auf Seiten ohne Seitenleiste. Der Block `discord_server_card` (Fragment `partials/discord_server_card.html`) gestaltet sie; die Knöpfe `connect` und `reconnect` sind ein Formular, das ein Theme nicht schreiben darf – dort bleibt nur der eingebaute Block oder ein Link nach `/account` |
| `.Sponsors` | aktive Sponsoren für die Leiste (`.Name`, `.WebsiteURL`, `.LogoURL`); leer auf Seiten ohne Leiste (Admin, Verwaltung, Anmelde- und Fehlerseiten) und ohne aktive Sponsoren |
| `.Flash`, `.Theme` | Meldung nach einer Aktion, Stylesheets des Themes |

Dazu die Funktionen der eingebauten Templates (`siteTitle`, `banner`, `articleLinks`, `formatDate` …).
Was genau in `.Data` steckt, zeigt im Entwicklungssystem (`APP_ENV=development`) die Funktion
`{{dump .}}`: Sie gibt alles aus, was ein Template erreichen kann. Im Betrieb liefert sie nichts.

## Was ein Theme darf

Respawn prüft die Templates beim Laden und bei „Neu laden“. Verstößt eine Datei gegen eine Regel, nutzt
die Seite **alle** eingebauten Templates und Admin → Darstellung nennt Datei, Block und Grund. Die Regeln
hier gelten für die Templates der Seiten; für `templates/mail/layout.html` gelten [eigene, strengere
Regeln](#regeln-für-das-mail-layout). Beides wird getrennt geladen: Ein Fehler im Mail-Layout lässt die Seiten
des Themes in Kraft und umgekehrt.

**Admin-Bereich und Verwaltung sind gesperrt:**

- Seiten `admin_*` und `management_*` lassen sich nicht ersetzen, ihre Fragmente (aus `admin.html`,
  `management.html` und `*_admin.html`) weder ersetzen noch aufrufen.
- Diese Seiten bekommen vom Theme nur das Layout (`templates/layouts/`) – ihr Inhalt, auch jedes Fragment
  darin (Rollen-Abzeichen, Blättern …), bleibt eingebaut. Aussehen gibt es über `theme.css`.

**Keine Formulare in Theme-Templates:**

- Verboten sind `<form>`, Formularfelder (`<input>`, `<select>`, `<textarea>`, `<button>`), die
  Attribute `form=` und `formaction`, die htmx-Attribute `hx-post`, `hx-put`, `hx-patch`, `hx-delete`
  (auch mit `data-` davor) sowie `<script>`, `<base>`, `<iframe>`, `<object>`, `<embed>`
  und `<meta http-equiv>` (es könnte die Skripte von Respawn abschalten).
- Erlaubt sind Links (`<a href>`) – sie ändern nie etwas – und alles zur Darstellung.
- **htmx-Attribute:** Im Seitenrahmen (`templates/layouts/`) ist kein `hx-…` erlaubt, weil er auch den Admin-Bereich umgibt und
  dort Formulare verändern könnte. In `partials/` und `pages/` sind die zum Laden und Anzeigen erlaubt: `hx-get`, `hx-target`,
  `hx-swap`, `hx-swap-oob`, `hx-trigger`, `hx-select`, `hx-select-oob`, `hx-push-url`, `hx-replace-url`, `hx-indicator` und
  `hx-disabled-elt`. Welche Adresse `hx-get` lädt, prüft Respawn nicht ([was daraus folgt](#was-die-regeln-nicht-verhindern)).
- Respawn prüft jeden Weg durch `{{if}}`, `{{with}}` und `{{range}}` einzeln. Ein Attributname gehört deshalb ganz in einen
  Zweig, und ein Block muss jedes Tag schließen, das er öffnet. Höchstens acht `{{range}}` liegen ineinander.
- Außerhalb von `{{define}} … {{end}}` dürfen nur Kommentare stehen, und Blocknamen enthalten kein `$`.
- Verboten sind außerdem `ping=` an Links (sendet beim Klick ein POST), `<noscript>`, `<xmp>`, `<noembed>`, `<noframes>`,
  `<plaintext>` und `<math>` sowie `<!…` und `<?…`, ausgenommen Kommentare und `<!doctype html>`.
- Formulare kommen nur aus eingebauten Blöcken, die ein Theme aufrufen darf, z. B. `user_menu` (Abmelden)
  oder `event_card` (Anmelden zum Event). Ein eingebauter Block, der ein Formular enthält, lässt sich
  nur ohne dieses Formular ersetzen.
- Werte kommen nur über `{{…}}` in Text oder in Attributwerte **in Anführungszeichen**
  (`href="{{.URL}}"`). Eine Aktion darf keinen Tag- oder Attributnamen schreiben (`<{{…}}`,
  `hx-{{…}}=`), und ein Block darf nicht mitten im Tag aufgerufen werden (`<div {{template …}}>`).
  Bedingte Attribute wie `{{if .IsCurrent}} aria-current="page"{{end}}` sind erlaubt.
- Ein Block, der **in einem Attributwert, in `<style>`, `<title>` oder in einem Kommentar aufgerufen wird**,
  darf diese Stelle nicht verlassen: kein Anführungszeichen, das den Wert beendet (`"` in einem Wert in
  doppelten, `'` in einem in einfachen Anführungszeichen), in einem Wert ohne Anführungszeichen kein Leerzeichen
  und kein `>`, sonst kein `<` und kein `-->`. Dasselbe gilt für alles, was dieser Block selbst aufruft. Das
  gilt für eigene Blöcke des Themes und für eingebaute, die ein Theme ersetzt, wenn ein eingebautes Template
  sie in einem Attribut aufruft – heute nur `seat_map_title`, der Tooltip eines Platzes im Sitzplan. Die Regel
  ist dieselbe wie [beim Mail-Layout](#regeln-für-das-mail-layout).

  ```html
  {{define "theme_class"}}card card--wide{{end}}                     <!-- richtig -->
  {{define "theme_class"}}a" hx-{{"post"}}="/admin/x{{end}}          <!-- falsch -->
  ```

  Dabei steht `<div class="{{template "theme_class"}}">` im Template; der falsche Block würde weitere
  Attribute schreiben. Das Laden scheitert dann mit `the block "theme_class" is used inside an attribute
  value or <style> and must not contain "\""` (Block und Zeichen wechseln je nach Fall).

**Blöcke gehören an ihren Platz:** Layout-Blöcke nach `templates/layouts/`, Fragmente nach
`templates/partials/`, `content` nur in eine Seitendatei. Neue, eigene Blöcke darfst du überall anlegen.

## Eigenes CSS und Schriften

`theme.css` wird auf jeder Seite nach dem CSS von Respawn eingebunden und gewinnt deshalb. Am wirksamsten
überschreibt sie die Design-Tokens aus `web/static/css/tokens.css`:

```css
@font-face {
  font-family: "Titel";
  src: url("assets/fonts/titel.woff2") format("woff2");
}

:root {
  --brand-primary: #0f766e;
  --font-heading: "Titel", system-ui, sans-serif;
}
```

Pfade in `url(…)` sind relativ zu `/theme/theme.css`, `assets/…` zeigt also auf den Ordner `assets/` des
aktiven Themes.
Ausgeliefert werden dort nur CSS, Schriften (`.woff2`, `.woff`) und Bilder (`.png`, `.jpg`, `.webp`,
`.avif`, `.gif`, `.ico`) – kein JavaScript, kein SVG, keine versteckten Dateien. Schriften und Bilder von
fremden Servern laden im LAN ohne Internet nicht und Schriften blockiert die Content-Security-Policy ohnehin;
alles gehört in `assets/`.

**Regeln gehören in die Schichten von Respawn.** `theme.css` kommt ohne Schicht (`@layer`) nach dem
eingebauten CSS, und eine Regel ohne Schicht schlägt jede Regel in einer Schicht – egal, wie spezifisch die
andere ist. Ein einfaches `.btn { background: … }` überdeckt dann auch `.btn--primary` und alle anderen
Varianten. Wer eingebaute Klassen umgestaltet, legt die Regel deshalb in dieselbe Schicht wie die eingebaute:

```css
@layer components {
  .btn {
    text-transform: uppercase;
  }
}
```

Die Reihenfolge der Schichten legt `main.css` fest: `reset`, `tokens`, `base`, `layout`, `components`,
`pages`, `utilities`. Innerhalb einer Schicht gewinnt bei gleicher Spezifität die spätere Regel – also die
des Themes. Reine Token-Werte (`:root { --brand-primary: … }`) brauchen keine Schicht, sie gewinnen ohnehin;
das Beispiel [Signal](#beispiel-theme-signal) legt sie trotzdem in `@layer tokens`, damit alles an einer
Stelle nach demselben Muster steht.

**Hinweise zu den Tokens:**

- Die Hauptfarbe heißt `--brand-primary`, die Nebenfarbe `--brand-secondary` (Violett und Grün). Ein
  Theme-Ordner aus der Zeit davor, der `--brand-red` oder `--brand-blue` setzt, wirkt nicht mehr: einfach
  umbenennen.
- Das Markenviolett ist als Fläche gedacht. Für Text, Links und dünne Linien gibt es eigene Tokens
  (`--color-link`, `--color-accent-2`, `--color-accent-line`), im dunklen Modus heller; wer die Hauptfarbe
  ändert, prüft, ob sie dazu passen.
- Die Zeile einer klickbaren Liste wird beim Darüberfahren und bei Tastaturfokus mit `--color-row-highlight`
  getönt und bekommt links einen Balken in `--color-accent-line` der Breite `--row-highlight-line-width`. Standard
  ist eine Tönung der Zustandslinien-Farbe auf dem Tabellengrund; ein Theme kann beide Tokens setzen (Signal:
  `--color-surface-raised` und 2 px). Der Text der Zeile muss darauf lesbar bleiben.
- Jede zweite Zeile einer Tabelle trägt die Tönung `--color-row-stripe`. Standard ist ein schwacher Schritt der
  Textfarbe auf dem Tabellengrund; sie bleibt schwächer als `--color-row-highlight`, damit die Hervorhebung auf
  beiden Zeilenarten zu sehen ist (Signal: ein gutes halbes Stück von `--color-surface` zu
  `--color-surface-raised`, weil dort schon die Hervorhebung `--color-surface-raised` ist).
- Die Scrollleisten von Tabellen, Anwesenheitsraster, Reitern, Sitzplan und Turnierbaum nutzen
  `--color-scrollbar-thumb` (der Griff) und `--color-scrollbar-track` (die Rinne, standardmäßig
  `--color-surface-raised`). Der Griff ist ein Bedienelement und muss gegen die Rinne und die Flächen mindestens
  3:1 erreichen (Signal: `--color-border-strong`); die Randfarbe `--color-border` ist dafür zu blass.
- Die Farben des eingebauten Aussehens gibt es [hell und dunkel](#hell-und-dunkel). Was eine `theme.css`
  nicht setzt, kommt aus dem gerade geltenden Modus.
- Die Kopfzeile ist ab 960 px keine Leiste, sondern zwei schwebende Kapseln (Hauptmenü und Konto-Menü, Struktur
  `header > .container > nav_toggle, main_nav, user_menu`; erstes Kind von `.user-menu` ist der Knopf
  `.app-reload` aus dem Block `app_reload`). Wer die Blöcke `site_header`, `main_nav` oder `user_menu`
  ersetzt, behält diese Struktur bei, dann greift das Aussehen aus `layout.css` weiter. Ein Theme kann die
  Kapseln auch rein per CSS durch eine durchgehende Leiste ersetzen, wie es
  [Signal](#beispiel-theme-signal) tut.

## Hell und dunkel

Das eingebaute Aussehen hat einen hellen und einen dunklen Modus. Die Seite folgt dem Gerät, und jedes Konto
wählt unter **Mein Konto → Farbschema** zwischen **Hell**, **Dunkel** und **System**
([für Teilnehmer](../teilnehmer/konto.md#farbschema)). Ein Theme kann beide Modi ebenfalls mitbringen. Einen
eigenen Umschalter kann es nicht bauen (keine Formulare, kein JavaScript, [Regeln](#was-ein-theme-darf)).

| Aktives Theme | Auswahl unter „Mein Konto“ | Seite |
|---|---|---|
| das eingebaute oder eines ohne `theme.css` | ja | eingebaute Farben, nach Konto bzw. Gerät |
| `theme.css` mit Selektoren für beide Modi | ja | Farben des Themes, nach Konto bzw. Gerät |
| `theme.css` ohne diese Selektoren | nein | **immer dunkel**: Sie liegt auf dem dunklen eingebauten Aussehen |

**Was Respawn tut:** Hat das Konto Hell oder Dunkel gewählt, steht auf jeder Seite
`<html lang="de" data-color-mode="light">` bzw. `"dark"`. Bei **System**, für Abgemeldete, auf der
Anmeldeseite und der Offline-Seite fehlt das Attribut; dann entscheidet das Gerät. Unter einer `theme.css` ohne
beide Modi steht auf jeder Seite `data-color-mode="dark"`.

**Woran Respawn die Unterstützung erkennt:** `theme.css` braucht Selektoren für **beide** Werte, also
`[data-color-mode="light"]` und `[data-color-mode="dark"]`. Kommentare zählen nicht, und nur `theme.css`
selbst wird gelesen, nicht Stylesheets aus `assets/`. `prefers-color-scheme` allein genügt nicht: Ein
solches Theme folgt dem Gerät, lässt sich aber nicht umschalten. **Admin → Darstellung → Theme-Ordner** zeigt
unter **Hell und dunkel**, ob beides erkannt wurde (nach Änderungen **Neu laden**).

**Die Regel für `theme.css`:** Die hellen Farben stehen auf `:root`, die dunklen zweimal – für die Wahl im
Konto und für das Gerät, solange nicht Hell gewählt ist:

```css
:root {
  color-scheme: light;
  --color-background: #ffffff;
  --color-text: #121417;
}

:root[data-color-mode="dark"] {
  color-scheme: dark;
  --color-background: #0d0f12;
  --color-text: #f2f4f7;
}

@media (prefers-color-scheme: dark) {
  :root:not([data-color-mode="light"]) {
    color-scheme: dark;
    --color-background: #0d0f12;
    --color-text: #f2f4f7;
  }
}
```

Beide dunklen Blöcke müssen gleich bleiben. (Wer vom Dunklen ausgeht, macht es umgekehrt: dunkel auf
`:root`, hell für `[data-color-mode="light"]` und für
`@media (prefers-color-scheme: light) { :root:not([data-color-mode="dark"]) { … } }`.)

**Grenzen:** Die Farbe der Adresszeile am Smartphone (`<meta name="theme-color">`) folgt dem Modus, nimmt aber
immer die Hintergrundfarben des eingebauten Aussehens – ein Theme kann keine eigene nennen. Die installierte App
kennt nur eine Farbe, den dunklen eingebauten Hintergrund.

## Mails

Ein Theme kann das Aussehen **aller HTML-Mails** ändern – Benachrichtigungen, Rundmails, Bestätigung der
Adresse, Passwort vergessen und die Testmail. Dafür gibt es genau eine Datei, `templates/mail/layout.html`. Ohne
sie sehen die Mails aus wie eingebaut, in den Farben von Respawn; `theme.css` wirkt auf Mails nie. Der Textteil
der Mails, die Betreffzeilen und die Texte lassen sich nicht ändern.

Die eingebaute Fassung steht im Repository unter `web/templates/mail/layout.html`. Deine Datei enthält nur die
Blöcke, die du ändern willst; jedes `{{define "name"}}…{{end}}` ersetzt den eingebauten Block gleichen Namens.
Am einfachsten – und am robustesten nach Updates – ist es, nur Farben zu ändern:

```html
{{define "mail_color_accent"}}#0f766e{{end}}
{{define "mail_color_link"}}#0f766e{{end}}
{{define "mail_color_dark_accent"}}#0f766e{{end}}
{{define "mail_color_dark_link"}}#5eead4{{end}}
```

### Blöcke

| Blöcke | Inhalt |
|---|---|
| `mail_color_*` | Farbpalette, hell (siehe unten) |
| `mail_color_dark_*` | dieselben Farben für den dunklen Modus |
| `mail_style_*` | Inline-Styles der wiederkehrenden Elemente (Rahmen, Absätze, Überschrift, Schaltfläche, Links, Zitat, Hinweis, Detailtabellen, Markdown der Rundmails), aus der Palette gebaut |
| `mail_head_style` | `<meta name="color-scheme">` und `<style>`, darin der dunkle Modus |
| `mail_layout` | der Rahmen um den Inhalt, die ganze HTML-Seite |
| `mail_footer_notice` | der Hinweis in der Fußzeile, warum die Mail kommt – **geschützt**, nicht ersetzbar |

Eigene Hilfsblöcke darfst du zusätzlich anlegen. Die Palette:

| Farbe (`mail_color_…` und `mail_color_dark_…`) | Verwendung |
|---|---|
| `background` | Seite hinter der Karte |
| `surface` | die Karte |
| `surface_raised` | Zitate und Hinweiskästen |
| `border` | Trennlinie über der Fußzeile |
| `text` | Text |
| `text_muted` | Nebentext, Fußzeile, Beschriftungen in Detailtabellen |
| `link` | Links |
| `accent` | Schaltfläche und Linie oben an der Karte |
| `accent_contrast` | Schrift auf der Schaltfläche |
| `accent_line` | Randlinie der Zitate |

Respawn prüft nicht, ob die Farben lesbar sind. Achte vor allem auf `text` auf `surface`, `link` auf `surface`
und `surface_raised` sowie `accent_contrast` auf `accent` – in beiden Modi mindestens 4,5:1.

Wer `mail_layout` ersetzt, bekommt nur `.SiteTitle`, `.SiteURL` und `.NotificationsURL` (die beiden Adressen sind
leer ohne öffentliche Adresse unter Admin → Darstellung) sowie `.Content`, den fertigen Inhalt der Mail. Namen,
Links mit Token oder andere Daten der Mail sieht ein Theme nicht. Die Dark-Mode-Regeln hängen an den Klassen
des eingebauten Rahmens (`mail-body`, `mail-card`, `mail-header-link`, `mail-footer`) – übernimm sie.

### Regeln für das Mail-Layout

Mails haben keine Content-Security-Policy und tragen Bestätigungs- und Passwort-Links. Ein Theme darf deshalb
nichts nachladen lassen: Ein Bild von fremden Servern wäre ein Zählpixel und könnte einen solchen Link
weitergeben.

- **Nur diese eine Datei:** Jede andere Datei und jeder Unterordner unter `templates/mail/` ist ein Fehler.
  Höchstgröße 256 KB.
- **Nicht ersetzbar und nicht aufrufbar** sind die Blöcke der Mails selbst: `content`, `subject`,
  `mail_layout_text` und die Hilfsblöcke einzelner Mails (z. B. `circular_reason`). `mail_footer_notice` darf
  man aufrufen, aber nicht ersetzen.
- Ein **Farbblock** (`mail_color_…`) enthält genau eine Farbe in der Form `#1a2b3c` – keine Namen, keine
  Kurzform, keine Aktionen.
- Ein eigenes **`mail_layout`** muss `{{.Content}}` ausgeben und `{{template "mail_footer_notice" .}}` aufrufen,
  beides immer im sichtbaren Text der Seite (nicht in einem Kommentar oder Attribut).
- **Keine Formulare oder Skripte** – dieselbe Liste wie [bei den Seiten](#was-ein-theme-darf).
- **Keine externen Ressourcen:** verboten sind die Elemente `<img>`, `<image>`, `<picture>`, `<source>`,
  `<video>`, `<audio>`, `<track>`, `<svg>`, `<link>`, `<frame>`, `<frameset>` und `<bgsound>`, `http-equiv`, die
  Attribute `src`, `srcset`, `background`, `poster`, `ping` und `…:href`, in CSS `url(`, `src(`, `image(`,
  `image-set(`, `cross-fade(`, `@import` und `@font-face` sowie **jeder Backslash**. HTML-Entities helfen nicht,
  sie werden vorher aufgelöst. Logos, Bilder und Webfonts gibt es in Theme-Mails also nicht.
- Wie bei den Seiten darf kein Tag-Name vor einer Aktion enden (`<{{…`), keine Aktion einen Attributnamen
  schreiben und kein Block mitten im Tag aufgerufen werden. Ein Block, der in einem Attributwert wie
  `style="…"` oder in `<style>` steht, darf diese Stelle nicht verlassen (kein Anführungszeichen bzw. kein `<`).

**Fehler halten keine Mail auf.** Verstößt die Datei gegen eine Regel oder lässt sie sich nicht lesen, gilt das
eingebaute Layout; Admin → Darstellung → Theme-Ordner zeigt unter **E-Mail-Layout** den Grund (Log:
`theme mail layout not loaded, using the built-in one`). Respawn prüft außerdem jede fertige Mail noch einmal.
Scheitert das Layout erst dabei, geht **diese** Mail im eingebauten Layout raus; die Karte zählt die
**E-Mail-Rückfälle** und zeigt den letzten Fehler (Log: `theme mail layout failed, using the built-in one`).

### Dunkler Modus in Mailprogrammen

Ob eine Mail dunkel erscheint, entscheidet das Mailprogramm, nicht die Wahl unter „Mein Konto“:

| Mailprogramm | Darstellung bei dunklem System |
|---|---|
| Apple Mail, Thunderbird, Outlook für Mac | dunkel, mit den Farben `mail_color_dark_*` |
| Outlook.com | färbt selbst um; Respawn gibt ihm dabei die dunklen Farben mit |
| Gmail im Browser | bleibt hell |
| andere (z. B. Apps, die selbst umfärben, oder Programme ohne `<style>`) | helle Farben oder eine eigene Umfärbung, auf die Respawn keinen Einfluss hat |

### Prüfen

1. Theme [auswählen](#theme-auswählen) bzw. nach Änderungen **Neu laden** und unter Theme-Ordner **E-Mail-Layout:
   eigenes Layout aktiv** und die **eigenen E-Mail-Blöcke** kontrollieren.
2. Unter **Admin → E-Mail** auf [**Testmail an mich senden**](../orga/e-mail.md#testmail) klicken.
3. Die Mail im hellen und im dunklen Modus ansehen, danach die E-Mail-Rückfälle prüfen.

Im Entwicklungssystem landen alle Mails in Mailpit (http://localhost:8025).

## Beispiel-Theme Signal

Im Repository liegt unter `deploy/themes/signal/` ein fertiges Theme als Vorlage: ein steriler,
industrieller Look mit **hellem und dunklem Modus**. Es besteht aus `theme.css`, zwei Schriften und einem
[Mail-Layout](#mails), das nur Farben setzt – die Seiten behalten Aufbau und Inhalt, und nach einem Update muss
kein Template verglichen werden.

![Signal im hellen Modus](../bilder/theme-signal-hell.png)

![Signal im dunklen Modus](../bilder/theme-signal-dunkel.png)

**Das Aussehen**

- **Eine Signalfarbe, feste Anteile.** Etwa 85 % Flächen, 10 % Text und Linien, 5 % Orange. Orange steht nur
  für das, was man bedienen kann: die Hauptschaltfläche, den Fokusring, die aktuelle Seite im Menü. Ein
  helles Blau (Glas) kennzeichnet nur zusätzliche Informationen.
- **Hell („Daylight“):** reines Weiß, kühles Hellgrau für Felder und Bänder, Anthrazit für Text und
  1-px-Linien.
- **Dunkel („Night-Ops“):** mattes Carbon, kühles Gunmetal für Karten, ein angehobenes Grau für Felder, kaltes
  Off-White als Schrift. Dieselbe Disziplin wie im hellen Modus, nur die Helligkeit ist umgekehrt: kein
  Leuchten, kein Schein, keine Verläufe.
- **Form:** scharfe Kanten (höchstens 2 px Rundung), keine Schatten und keine Kapseln, stattdessen
  Haarlinien. Die Hauptschaltfläche und Abzeichen haben eine 45°-Abschrägung. Überschriften stehen in
  Versalien, Metadaten, Status und Tabellenköpfe in einer Festbreitenschrift, das Menü trägt eine
  laufende Nummer (01, 02 …). Auf schmalen Desktops (960 bis 1199 px Fensterbreite) lässt Signal die
  Nummern weg, damit Menü und Konto-Menü nebeneinander passen.
- **Bewegung:** Farben springen in 150 ms, ohne Ausblenden. Beim Darüberfahren kehren sich die Farben
  hart um (Menü, Schaltflächen, Reiter). Nur die Kopfzeile und die Überlagerungen (Dropdown „Infos“,
  Meldungen) sind leicht milchig-durchsichtig.

**Mails:** `templates/mail/layout.html` ersetzt nur die Farbblöcke, mit den Werten aus `theme.css` für hell und
dunkel: orange Schaltfläche mit Anthrazit darauf, Links in `#c23a00` bzw. `#ff5c1a`. Wer die Farben in
`theme.css` ändert, ändert sie auch dort.

**Ausprobieren und übernehmen**

1. Im Entwicklungssystem starten: `THEME_DIR=deploy/themes make run` (mit laufender Datenbank, `make db`) und
   unter **Admin → Darstellung → Theme-Ordner** `signal` [auswählen](#theme-auswählen).
2. Auf dem Server den Ordner nach `./theme/signal` neben die `compose.yaml` kopieren, `./theme` wie unter
   [Einbinden](#einbinden) nur lesend einhängen und `signal` auswählen. Respawn zeigt dort, dass `theme.css`
   eingebunden ist.

**Hell und dunkel**

Der Modus folgt der Einstellung des Betriebssystems oder Browsers (`prefers-color-scheme`); ohne Angabe ist
es der helle. Angemeldete wählen unter **Mein Konto → Farbschema** auch selbst; Signal folgt der Regel aus
[Hell und dunkel](#hell-und-dunkel). Zum Ansehen ohne Anmeldung den Modus in den Entwicklerwerkzeugen des
Browsers umstellen (Rendering → „prefers-color-scheme“ nachahmen).

**Anpassen**

- Alle Farben, Rundungen, Schriften und Zeiten stehen als Tokens am Anfang von `theme.css`, die Farben je
  Modus in einem eigenen Block. Die Signalfarbe ist `--brand-primary`; die Farbe von Text auf ihr
  (`--color-accent-contrast`) muss lesbar bleiben – auf diesem Orange ist Anthrazit besser als Weiß.
- Die Regeln darunter nutzen nur diese Tokens. Wer eine Farbe ändert, ändert sie also an einer Stelle.
  Das Beispiel hält dafür die [Schichten von Respawn](#eigenes-css-und-schriften) ein.

**Schriften und Lizenz**

Signal darfst du als Vorlage nehmen und dein Theme unter einer Lizenz deiner Wahl weitergeben
([LICENSE-THEME-EXCEPTION.txt](../../LICENSE-THEME-EXCEPTION.txt)). Nur die Schriften behalten ihre eigene:

Space Grotesk (Überschriften, Text) und JetBrains Mono (Metadaten, Status) liegen als variable Schriften
unter `assets/fonts/` und werden nur über das Theme ausgeliefert, nicht über Respawns eigene Dateien.
Beide stehen unter der SIL Open Font License 1.1, die Lizenztexte liegen neben den Dateien
(`SpaceGrotesk-OFL.txt`, `JetBrainsMono-OFL.txt`).

## Änderungen übernehmen

Respawn liest den Ordner beim Start. Nach Änderungen an den Dateien oder neuen Themes unter
**Admin → Darstellung → Theme-Ordner** auf **Neu laden** klicken – ein Neustart ist nicht nötig. Dort steht
auch, welche Blöcke und Seiten das aktive Theme ersetzt und ob `theme.css` eingebunden ist.

**Fehler im Theme legen die Seite nie lahm:**

- Lässt sich eine Datei nicht lesen (Tippfehler im Template, unbekannte Seite, Verstoß gegen die
  [Regeln](#was-ein-theme-darf)), nutzt Respawn **alle** eingebauten Templates und zeigt den Fehler unter Admin → Darstellung
  (`Templates nicht geladen: …`) und im Log (`theme templates not loaded`).
- Scheitert ein Template erst beim Anzeigen (z. B. ein Feld, das es nicht mehr gibt), kommt diese Antwort
  aus den eingebauten Templates. Admin → Darstellung zählt diese **Rückfälle** und zeigt den letzten Fehler, das
  Log schreibt `theme template failed, using the built-in one`.
- Für das Mail-Layout gilt dasselbe getrennt davon, siehe [Mails](#regeln-für-das-mail-layout).
- **Eingebautes Theme** unter Admin → Darstellung auswählen schaltet sofort auf das eingebaute Aussehen
  zurück, ohne den Server anzufassen.

## Nach einem Update

**Die Event-Seite fragt in einem eigenen Dialog nach (ab 0.8.0):** Ein Theme mit eigener Seite `pages/event_show.html` ruft dafür am Ende einmal `{{template "confirm_dialog"}}` auf, außerhalb der anderen Blöcke. Ohne die Zeile
fragt der Browser mit seinem eigenen Fenster, zum Beispiel beim Wählen eines Platzes. Ein Theme, das nur Blöcke der Seite ersetzt, muss nichts tun. Das Aussehen ändert `theme.css` über `.confirm-dialog`.
Hast du bisher den Dialog der Kasse über `.check-in-confirm` gestaltet, heißt die Klasse jetzt auch dort `.confirm-dialog`.

**Die Fußzeile hat einen Link zum Quellcode bekommen:** Ein Theme mit eigenem `site_footer` oder einem `base` ohne die eingebaute
Fußzeile zeigt ihn nicht, ohne dass Respawn das meldet. Ergänze dort `{{template "source_link" .}}`, klicke auf **Neu laden** und
sieh in der Fußzeile nach. Wann der Link Pflicht ist, steht unter [AGPL](../orga/agpl.md#muss-ich-etwas-tun). Wer eine Kopie von
Signal nutzt, kopiert `theme.css` neu oder übernimmt, wenn eigene Änderungen darin stehen, die beiden Regeln für
`.site-footer a:hover`: Der Link und die Artikel-Links sind dort beim Darüberfahren jetzt gut lesbar.

**Events ohne Eintritt zählen ihre Plätze anders (ab 0.8.0):** Dort belegt jede Anmeldung einen Platz, auch ohne Zahlung. Ein Theme mit eigener `event_card` oder eigener Event-Seite, das `.PaidCount` zeigt, nennt bei
solchen Events eine zu kleine Zahl. Nimm stattdessen `.TakenPlaces`: Es zählt bei Events mit Eintritt die Bezahlten und ohne Eintritt alle Angemeldeten außer der Orga. Ob ein Event frei ist, sagt `.IsFree`, und `.IsFull`
stimmt für beide Arten. `.IsRegistrationFull` heißt: Das freie Event ist voll, niemand kann sich mehr selbst anmelden. Dort zeigt die eingebaute Karte „Ausgebucht – im Moment ist kein Platz frei.“

**Regeltexte gibt es nur noch auf der Turnierseite:** `.Tournament.Version.RulesHTML` funktioniert auf der öffentlichen Turnierseite
(`tournament_show`) wie bisher. In Listen und Fragmenten wie `event_tournaments` und `tournament_participation` fehlen die Regeln jetzt, weil sie
dort jedes Mal mitgeladen wurden, ohne dass die eingebauten Templates sie zeigen. Gibt ein Theme sie dort trotzdem aus, scheitert
sein Template und Respawn zeigt die eingebaute Fassung (ein gezählter Rückfall). Verlinke stattdessen auf die Turnierseite.

**Die Teams auf der Turnierseite enthalten weniger:** Überschreibt ein Theme `tournament_participation`, gibt es je Team nur noch
`.ID`, `.Label`, `.CaptainUserID`, `.Members` (mit `.UserID` und `.Nickname`), `.IsComplete` und `.IsDisqualified`, dazu die Angaben für den
Betrachter. Setzplatz, Losnummer, Gruppe, bezahlte Tokens und `.Name` fehlen; statt `.Name` nimmst du `.Label`. Knöpfe wie „Anmelden“, „Team
verlassen“ und „Abmelden“ darf ein Theme nicht schreiben ([Regeln](#was-ein-theme-darf)): Wer den Block ersetzt, verliert sie. Sollen die
Teilnehmer sich auf der Seite weiter an- und abmelden, ruft das Theme den eingebauten Block auf, statt ihn zu ersetzen, und ändert das Aussehen über `theme.css`.

**Eine eigene Seite „Mein Konto“ braucht einen Block mehr:** Die Knöpfe „Bestätigung senden“ und, bei einer vorgemerkten neuen Adresse, „erneut
senden“ und „verwerfen“ (Block `account_email_form`) sowie „erneut senden“ (Block `account_notifications`) gehören zu eigenen leeren Formularen. Ersetzt ein Theme `pages/account.html`, ruft es dafür einmal
`{{template "account_confirm_email_form"}}` auf, außerhalb der anderen Blöcke, sonst tun die Knöpfe nichts. Die Blöcke mit Formularen selbst
(`account_profile_form`, `account_email_form`, `account_password_form`, `account_notifications` …) ruft es auf, statt sie zu ersetzen: Ein eigener Block
darf kein Formular enthalten ([Regeln](#was-ein-theme-darf)), die Funktion ginge verloren.

**Zwei-Faktor-Anmeldung unter „Mein Konto“ (ab 0.8.0):** Eine eigene Seite `pages/account.html` ruft auch den neuen Block auf: `{{with .Data.SecondFactor}}{{template "account_second_factor" .}}{{end}}`. Sonst findet dort niemand den Weg zum
Einrichten, die Seite `/account/second-factor` gibt es trotzdem. Sie heißt `pages/second_factor.html`, ihr Inhalt ist der Block `second_factor_content`. Rufe ihn auf, statt ihn zu ersetzen: Er enthält Formulare,
und nur in ihm stehen einmal die Ersatzcodes. Verlangt Admin oder Verwaltung einen zweiten Faktor, steht dort auch der Grund und der Weg zurück; ohne den Block weiß niemand, warum er auf dieser Seite gelandet ist. Der QR-Code hat eigene Farben (`--color-qr-code`, `--color-qr-ground`). Lass ihn dunkel auf hell, sonst lesen ihn manche Apps nicht. Die neue Mail
`second_factor_changed` folgt wie alle dem eigenen Mail-Layout.

**Die Prüfung der Templates ist strenger:** htmx-Attribute im Seitenrahmen und solche wie `hx-confirm` oder `hx-vals` überall sind
nicht mehr erlaubt, ebenso `ping=`, `<noscript>` und Text außerhalb von `{{define}}` ([alle Regeln](#was-ein-theme-darf)). Ein Theme, das sie nutzt, wird nicht geladen; Admin → Darstellung nennt
Datei, Block und Grund.

**Mails folgen jetzt dem Theme, wenn es das will:** Ein Theme ohne `templates/mail/` ändert an Mails nichts; die
eingebauten Mails haben neu die Farben des eingebauten Aussehens und einen dunklen Modus. Lag schon vorher etwas
unter `templates/mail/`, meldet Admin → Darstellung jetzt einen Fehler, wenn es nicht den
[Regeln](#regeln-für-das-mail-layout) entspricht. Wer eine ältere Kopie von Signal nutzt, kopiert für orange
Mails den Ordner `templates/mail/` dazu und klickt **Neu laden**. Nach jedem Update bei einem eigenen Mail-Layout
eine Testmail senden und die E-Mail-Rückfälle prüfen; wer `mail_layout`, `mail_head_style` oder Stil-Blöcke
ersetzt, vergleicht zusätzlich `web/templates/mail/layout.html`.

**Der Theme-Ordner enthält jetzt mehrere Themes:** Liegen `theme.css`, `templates/` oder `assets/` direkt im
Theme-Ordner, werden sie nicht mehr verwendet – nach dem Update zeigt Respawn das eingebaute Aussehen, und
Admin → Darstellung weist darauf hin. So ziehst du um:

```sh
mkdir theme/mein-theme
mv theme/theme.css theme/templates theme/assets theme/mein-theme/   # nur die Teile, die es gibt
```

Danach unter **Admin → Darstellung → Theme-Ordner** auf **Neu laden** klicken und `mein-theme`
[auswählen](#theme-auswählen). Den früheren Schalter zum Ein- und Ausschalten ersetzt die Auswahl.

**Blöcke in Attributwerten:** Hat ein Theme einen Block, der in einem Attributwert, in `<style>`, `<title>` oder in
einem Kommentar aufgerufen wird und diese Stelle verlassen kann, nutzt Respawn das Theme nach dem Update gar nicht
mehr; Admin → Darstellung nennt Block und Grund, die Seiten kommen aus den eingebauten Templates. Den Block
ändern ([Regel](#was-ein-theme-darf)) und **Neu laden** klicken.

Die Daten der Seiten (`.Data`) können sich mit einer neuen Version ändern. Nach jedem Update unter
Admin → Darstellung prüfen, ob Rückfälle gezählt werden, und die ersetzten Seiten einmal aufrufen. Das
CHANGELOG nennt geänderte Templates nicht einzeln – wer Seiten oder Fragmente ersetzt, vergleicht deren
eingebaute Fassung mit der vorigen Version, in einem Klon von [GitHub](https://github.com/teejaymir/respawn) z. B. mit
`git diff v0.7.0 v0.8.0 -- web/templates/`. Versionen vor `0.7.0` gibt es dort nicht.

**Das eingebaute Aussehen gibt es jetzt auch hell:** Eine `theme.css` ohne Selektoren für beide Modi bleibt
wie bisher dunkel. Ein Theme-Ordner, der nur Templates ersetzt, folgt dagegen jetzt dem Gerät; Farben, die er
über eigene Stylesheets aus `assets/` setzt, gehören deshalb in eine `theme.css` – oder er bringt beide Modi mit.

**Admin → Theme ist weg:** Farben, Schriften und Maße lassen sich nicht mehr im Browser einstellen; das Update
löscht die dort gespeicherten Werte. Wer sie behalten will, überträgt sie vorher in eine `theme.css`
(Tokens aus `web/static/css/tokens.css`). Das Theme wählt man jetzt unter **Admin → Darstellung**.

**Eigenes `base` ab der Version mit Farbschema:** Ein Layout, das selbst `<html …>` schreibt, lädt Respawn
nicht mehr (`"base" must call {{template "html_start" .}}`). Die Zeile mit `<html>` durch
`{{template "html_start" .}}` ersetzen.

Den Theme-Ordner sichert das [Backup](backup-und-updates.md) nicht mit – er liegt neben `compose.yaml`
und gehört in dein eigenes Backup bzw. in ein Git-Repository.

## Sicherheit

- **Was der Server schützt:** Jede Route prüft ihre Rechte selbst, und Templates bekommen nur Daten, die
  der Betrachter sehen darf (fremde Passwörter, Anschriften, LAN-Cards oder interne Notizen stehen gar
  nicht erst in `.Data`). Die Menüs sind schon gefiltert. Ein Theme kann also **nichts zeigen**, was der
  Nutzer nicht sehen darf. Und was jemand auslöst, gelingt nur, wenn die Person das Recht dazu hat.
- **Was die Regeln zusätzlich schützen:** Ein Theme bestimmt, welche Knöpfe und Formulare eine Seite
  hat – wer sie bedient, handelt mit seinen eigenen Rechten. Deshalb sind Admin-Bereich und Verwaltung
  gesperrt und Theme-Templates enthalten [keine Formulare](#was-ein-theme-darf).
  Auch ein Block, der in einem Attributwert aufgerufen wird, kann ihn nicht mehr beenden und weitere Attribute
  schreiben (etwa `hx-post` mit `hx-trigger="load"`, das ohne Klick mit der Sitzung des Betrachters abgeschickt
  würde); Respawn prüft jeden Aufruf an seiner Stelle, auch eingebaute Blöcke, die ein Theme ersetzt.
- **Was bleibt:** Ein Theme kann jemanden mit Rechten trotzdem etwas auslösen lassen, siehe
  [Was die Regeln nicht verhindern](#was-die-regeln-nicht-verhindern).
- **Mails:** Ein Mail-Layout darf nichts nachladen, sieht keine Daten der Mail (auch keine Links mit Token)
  und kann den Hinweis in der Fußzeile nicht ersetzen ([Regeln](#regeln-für-das-mail-layout)). Den Rahmen und
  die Texte um den Inhalt bestimmt es aber – auch deshalb nur vertrauenswürdige Themes.
- **Kein JavaScript:** `<script>` lehnt schon die Prüfung ab; die Content-Security-Policy lässt ohnehin
  nur die Skripte von Respawn zu und blockiert auch `onclick=`.
- **Nur HTML kommt in die Seite:** Holt ein Theme-Template mit `hx-get` eine andere Datei, etwa aus `assets/`, verwirft der
  Browser die Antwort und zeigt „Unerwartete Antwort des Servers“. So kommt aus Dateien kein ungeprüftes Markup in die Seite.
- **Nur lesend einhängen** (`:ro`) und den Ordner nur Personen mit Zugriff auf den Server geben: Wer
  Templates schreiben kann, bestimmt den Rahmen aller Seiten, auch im Admin-Bereich, und was in den öffentlichen steht: Texte, Links und welche der
  eingebauten Formulare dort erscheinen. Eigene Formulare lassen die [Regeln](#was-ein-theme-darf) nicht zu, den Inhalt der Admin-Seiten auch nicht.
- **Nur geprüfte Themes hineinlegen:** Jeden Unterordner kann einschalten, wer „Darstellung verwalten“ darf.
  Die festen Regeln oben gelten für jedes Theme.
- Der Ordner wird mit `os.Root` geöffnet: Weder `..` noch Symlinks führen aus ihm heraus. Als Theme zählt nur
  ein direkter Unterordner mit gültigem Namen; die Auswahl im Browser nimmt nur gefundene Namen an.

### Was die Regeln nicht verhindern

Themes spielt nur ein, wer Zugriff auf den Server hat. Deshalb ist das bewusst so belassen, und deshalb kommt es auf die Quelle an.

**Bekannt** sind diese Wege. Es kann weitere geben:

| Was die Person tut | Was das Theme dafür enthält | Rückfrage |
|---|---|---|
| etwas mit der Maus ziehen, auch im Admin-Bereich | eine Liste, deren `data-sort-url` auf eine fremde Aktion zeigt | keine |
| ein Bild einfügen oder hineinziehen, auf jeder Seite mit einem mehrzeiligen Textfeld, auch im Admin-Bereich | `data-upload-url` mit so einer Adresse am Rahmen der Seite | keine |
| auf einen Knopf klicken | auf einer öffentlichen Seite ein `hx-get`, das einen echten Knopf aus Admin-Bereich oder Verwaltung nachlädt | nur, wenn der Knopf selbst eine hat |

- **Was sich so auslösen lässt:** beim Ziehen und Einfügen alles, was außer der Adresse keine weiteren Angaben braucht, beim Klick auch ganze Formulare mit ihren schon ausgefüllten Feldern.
  Immer nur, was die Person darf. Zum Beispiel eine Zahlung erstatten, ein Konto auf allen Geräten abmelden oder übernehmen und jemanden einchecken.
- **`theme.css` kann nachhelfen:** Es kann Knöpfe umbeschriften, verschieben und unsichtbar über andere legen, auch im Admin-Bereich.
- **Eingebaute Formulare** kann ein Theme an einer anderen Stelle aufrufen, als man sie erwartet.

**Bevor du ein fremdes Theme einspielst,** lies alle Dateien. Achte besonders auf `data-sort-url`, `data-upload-url`, `data-save-url` und auf `hx-get` mit einer Adresse unter
`/admin` oder `/management`. (`data-save-url` gehört zum Sitzplan-Editor. Dass es sich ebenso missbrauchen lässt, ist wahrscheinlich, aber nicht
ausprobiert.) Eine Suche nach diesen Wörtern genügt nicht, denn ein Name lässt sich mit `{{if}}` zerteilen. Was du nicht verstehst, spielst du nicht ein.

**Du hast den Verdacht, dass ein Theme so etwas tut:**

1. Verschiebe auf dem Server **nur den Unterordner dieses Themes** an einen Ort außerhalb des Theme-Ordners und starte die App neu (`podman compose restart app`). Den
   Theme-Ordner selbst lässt du stehen, ohne ihn startet die App nicht. Respawn läuft dann mit dem eingebauten Aussehen, im Log steht `chosen theme not found`. Schalte nicht vorher im
   Browser um: Auch diese Seite steckt im Rahmen des Themes.
2. Bitte alle, die Respawn offen haben, die Seite neu zu laden. Offene Seiten enthalten das Theme noch.
3. Wähle unter Admin → Darstellung **Eingebautes Theme (kein Ordner)** und klicke auf **Übernehmen**, auch wenn es dort schon ausgewählt ist. Sonst gilt das Theme wieder, sobald sein Ordner
   zurück ist.
4. Sieh im [Log der App](fehlersuche.md#logs-lesen) nach Zeilen `request` mit `method=POST` oder `method=DELETE`, die niemand erklären kann. Sie nennen Zeit, Aktion (`path`)
   und Netzadresse (`client`), aber nicht das Konto. Manche Aktionen haben zusätzlich eine eigene Zeile, in der `by` das Konto nennt, zum Beispiel `event payment refunded`,
   `account logged out everywhere` und `user impersonated`. Der Neustart löscht das Log nicht. Nach `podman compose down` oder `up -d --force-recreate` steht das alte
   höchstens noch [im Journal](fehlersuche.md#zeilen-vor-dem-letzten-update).
5. Prüfe, was davon noch zu ändern ist, zuerst die Zahlungen: Die [Zahlungsliste](../orga/paypal.md#zahlungen-ansehen) des Events nennt jede Erstattung. Zurücknehmen lässt sie sich
   nicht. Wer **bezahlt** war, steht danach wieder auf **angemeldet**, hat keinen Platz mehr und ist aus Turnieren in der Anmeldephase entfernt. Sag der Person Bescheid: Sie muss
   neu bezahlen und danach Platz und Turniere neu wählen.

---

[Zurück zur Übersicht](../README.md)
