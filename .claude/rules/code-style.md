---
paths:
  - "**/*.go"
  - "**/*.sql"
  - "web/**"
  - "scripts/**"
---

# Kommentare, Namen, Sprache

Gilt für Go, SQL, Templates, CSS, JavaScript und Skripte.

## Kommentare

Der Code soll beim Lesen erklären, **was wo passiert** – der User liest ihn, um das Projekt zu verstehen.

- **Jedes Paket** hat einen Paketkommentar: wofür es da ist und wie es mit anderen zusammenhängt.
- **Jede Funktion, Methode und jeder Typ** bekommt einen Kommentar darüber – auch unexportierte und
  HTTP-Handler. Bei Handlern: welche Route, welches Recht, was passiert bei Erfolg/Fehler (HTMX vs. ohne).
- Kommentare sind **englisch** – in Go (auch Unit-Tests), SQL, Templates, CSS und JavaScript.
- **Längere Funktionen** in Abschnitte gliedern (`// 1. Validate input`, `// 2. Save` …).
- **Nicht offensichtliche Stellen** begründen: *warum* so und nicht anders (Sicherheit, HTMX-Eigenheiten,
  Performance, Randfälle). Das Warum ist wichtiger als das Was.
- **Dateien** mit mehreren Bereichen durch Trennkommentare gliedern (`// ---------- Upload ----------`).
- **SQL-Migrationen, Templates und CSS** ebenso: kurzer Kopfkommentar, Abschnitte, Begründung bei Tricks.
- Keine Kommentare, die nur den Code nacherzählen (`i++ // increment i`).

## Namen

Code soll für einen Menschen leicht verständlich sein. **Jeder Name macht sofort klar, wofür er steht** –
ohne dass man die Definition oder einen Kommentar nachlesen muss.

- **Zweck statt Typ:** `publishedArticles`, `teamMembers`, `uploadedFile` statt `list`, `items`, `data`, `res`.
- **Keine Abkürzungen**, außer allgemein üblichen (`ID`, `URL`, `HTML`, `HTTP`, `SQL`), Namen von
  HTML-Elementen (`nav`, `h2`, `ul`, `.btn` für Buttons), dem Suchparameter `q` und den
  Go-Konventionen `ctx`, `err`, `tx`, `db` (Connection-Pool), `mux` (Router), `w`/`r` in
  HTTP-Handlern und kurzen Methodenempfängern (`h` für Handler, `s` für Store – im ganzen Projekt
  einheitlich).
- **Einbuchstabige Variablen** nur als Schleifenzähler in kurzen Schleifen (`i`, `j`).
  Also `member`, `article`, `album` statt `m`, `a`, `al`; `input` statt `in`.
- **Funktionen und Methoden** beginnen mit einem Verb und nennen ihr Objekt: `loadMember`,
  `reportImagesInTx`, `renderEditor`. Was nur prüft, liefert `bool` und heißt `isX`, `hasX`, `canX`.
- **Bool-Werte** lesen sich als Aussage: `isPublished`, `hasPhoto`, `canDelete` (nicht `flag`, `ok2`) –
  auch als Datenbankspalte (`is_published`) und Formularfeld (`name="is_pinned"`).
- **Mengen und Einheiten** gehören in den Namen: `maxUploadBytes`, `sessionLifetime`, `pickerPerPage`.
- **Gleiches heißt überall gleich:** Wird etwas einmal `member` genannt, nicht anderswo `person` oder `user`
  für dasselbe Ding. Gilt auch für Routen, Formularfelder, Template-Namen, CSS-Klassen und
  Datenbankspalten (Feld `AltText` ↔ Formularfeld `alt_text` ↔ Route `…/alt-text`).
- **Bereich und Objekt:** Routen, Templates und CSS tragen den Namen des Bereichs (`news`, `gallery`),
  Typen und Variablen den des einzelnen Objekts (`news.Post`, `gallery.Album`, `team.Member`).
- **Sprache – fest getrennt:**
  - **Englisch:** alle Bezeichner im Code – Variablen, Funktionen, Methoden, Typen, Felder,
    Konstanten, Pakete, Template-Namen, CSS-Klassen, Datenbanktabellen und -spalten – und alle
    Adressen (Routen), öffentlich wie im Admin (`/articles/…`, `/gallery`, `/info`).
  - **Englisch außerdem:** alle Kommentare (auch in SQL, Templates, CSS und JavaScript), Log-Meldungen,
    interne Fehler (`errors.New("team member not found")`), Meldungen in Unit-Tests, Commits,
    Titel und Beschreibung von Pull Requests und der CHANGELOG. Die Datenbank speichert keine
    fertigen Oberflächentexte, sondern Aktion und Parameter – den Text baut das Template.
  - **Deutsch:** nur die Oberfläche (Seiten, Meldungen an Nutzer, Seitentitel, Namen der Rechte,
    Wochentage …), und zwar **nur in `web/templates/`** – Go, JavaScript und CSS enthalten keinen
    deutschen Text. Go holt Texte über `messages.Text("bereich.schluessel")` aus
    `web/templates/messages/*.tmpl`, JavaScript aus JSON-Blöcken im Template (`#client-messages`).
    `scripts/check-language` (Teil von `make lint`) meldet deutschen Text außerhalb von `web/templates/`.
  - **Deutsch bleiben dürfen:** Testdaten (`internal/sampledata`, nur Inhalte – Kommentare englisch),
    Integrationstests (`test/e2e`, auch Kommentare), die Startinhalte der Migrationen (Rollen,
    Willkommens-News, Artikel – danach bearbeitbare Inhalte), das Wiki unter `docs/`, README.md, CLAUDE.md und
    `.claude/`.
  - Ausnahme: Inhalte, die Nutzer selbst festlegen (z. B. die Kurzadresse eines Artikels wie
    `impressum`), bleiben wie eingegeben.
- **Lieber länger und eindeutig als kurz und rätselhaft.** Braucht ein Name einen Kommentar, um ihn zu
  verstehen, ist er zu ungenau – dann umbenennen statt erklären.
- **Namen in Doku und Regeln gibt es im Code:** `make lint` prüft jeden Funktions- und Typnamen in `docs/` und
  `.claude/rules/`. Beispielnamen stehen mit Grund in `scripts/check-docs-names/exceptions.txt`.
