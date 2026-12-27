# Neues Feature

Checkliste für einen neuen Bereich. Verbindlich sind die Regeln unter `.claude/rules/`:
[Planen](../../.claude/rules/planning.md), [Architektur](../../.claude/rules/architecture.md),
[gemeinsame Bausteine](../../.claude/rules/building-blocks.md), [Datenbank](../../.claude/rules/database.md),
[Sicherheit](../../.claude/rules/security.md), [Oberfläche](../../.claude/rules/web-ui.md) und
[Tests](../../.claude/rules/tests.md).

## Vorbereitung

- Erst planen: Was gibt es schon ([Funktionsumfang](funktionsumfang.md)), welche Bausteine passen, wer darf was, was
  passiert bei zwei gleichzeitigen Anfragen? Die Abschnitte eines Plans stehen in
  [planning.md](../../.claude/rules/planning.md).
- Eigenen Branch `feature/<name>` vom aktuellen `develop` anlegen
  ([Feature entwickeln](branching.md#feature-entwickeln)).

## Checkliste

1. **Migration** `internal/database/migrations/000N_<name>.sql` anlegen – fortlaufend nummeriert,
   bestehende Migrationen nie ändern ([Datenbank](datenbank.md#migrationen)). Benachrichtigungen sind ein
   eigener Bereich mit eigener Migration (`0017_notifications.sql`); Erweiterungen kommen wie überall als
   neue Migration. Neue Benachrichtigungen erkennt der Kern in
   `internal/notifications` (Hook des Features, verdrahtet in `internal/app/services.go`).
2. **Paket** `internal/<feature>/` mit Store, Service und Handler anlegen, mit Paketkommentar
   ([Aufbau eines Bereichs](architektur.md#aufbau-eines-bereichs)).
3. **Rechte** im Paket definieren:
   `var PermX = auth.Define("feature.aktion", messages.Text("feature.permission_group"), …)` – Gruppe,
   Label und Beschreibung sind Meldungen (Vorlage `internal/news/news.go`). Sie erscheinen
   automatisch unter Admin → Rollen & Rechte. Per Migration der Orga zuweisen, wo sinnvoll.
4. **Routen schützen:** Admin-Routen mit `guard.RequireAdmin(fn, perms...)`, Routen der Verwaltung
   (`/management/…`) mit `guard.RequireManagement(fn, perms...)`, sonst
   `guard.Require(fn, perms...)`, „eines von mehreren“ mit `guard.RequireAny`
   ([Architektur](architektur.md#rechte-und-rollen)).
5. **Registrieren:** Service in `server.Services` (`internal/server/services.go`) aufnehmen und in `internal/app/services.go` bauen, Handler
   und Routen in `internal/server/areas.go` in der Methode des passenden Themas.
6. **Templates** unter `web/templates/pages|partials`; Menüpunkte (Hauptmenü, Admin, Verwaltung) in
   `internal/server/menus.go` mit den Rechten der Route, Text in `web/templates/messages/menu.tmpl`;
   Fußleiste in `web/templates/layouts/base.html`. Templates bekommen nur Daten, die der Betrachter
   sehen darf ([Sicherheit](sicherheit.md#templates-bekommen-nur-was-der-betrachter-sehen-darf)).
   Seiten und Fragmente der Orga gehören in `pages/admin_*`/`pages/management_*` bzw.
   `partials/<bereich>_admin.html` – nur dort sind sie für Theme-Ordner gesperrt.
   Texte, die der Go-Code braucht (Feldfehler, Toasts, Seitentitel …), als Meldungen in
   `web/templates/messages/<feature>.tmpl` ([Architektur](architektur.md#gemeinsame-bausteine)).
7. **Styles** in `web/static/css/pages/<feature>.css`, in `main.css` importieren ([Design](design.md)).
8. **Bilder** in der Transaktion des Datensatzes an die Mediathek melden: `media.SyncUsagesInTx(…)` bzw. bei höchstens einem Bild
   `media.SyncSingleUsageInTx(…)` ([Medien](medien.md#verwendungsnachweis)).
9. **Integrationstests** in `test/e2e/<bereich>_test.go` ergänzen und in `regression_test.go` eintragen
   ([Tests](tests.md#integrationstests-ergänzen)).
10. **Wiki mitpflegen:** passende Seite unter `docs/` aktualisieren oder anlegen – Bedienung in
    `docs/orga` bzw. `docs/teilnehmer`, Betrieb in `docs/betrieb`, Entwicklung in `docs/entwicklung`
    (neue Routen in [Endpunkte](endpunkte.md)). Bei sichtbaren Änderungen die Screenshots mit
    `scripts/docs-screenshots.sh` neu erzeugen ([Dokumentation](dokumentation.md)). Die Funktion in den
    [Funktionsumfang](funktionsumfang.md) eintragen.
11. **Abhängigkeiten** (neue Module, Bibliotheken, Images, Werkzeuge) im README-Abschnitt
    „Abhängigkeiten“ eintragen und `make licenses` ausführen. Ihre Lizenz muss zur AGPL-3.0 passen.

## Vor dem Merge

```sh
gofmt -l .
go vet ./...
go vet -tags e2e ./...
go test ./...
make lint
make vulncheck   # braucht Internet
make e2e
```

Erst wenn alles grün ist, den Branch pushen und einen Pull Request nach `develop` öffnen. Der Titel ist
ein Conventional Commit (`feat: …`), die Beschreibung nennt das Ergebnis der Prüfungen. Nach dem Review
wird per Squash-Merge übernommen ([Feature entwickeln](branching.md#feature-entwickeln)).

[Zurück zur Übersicht](../README.md)
