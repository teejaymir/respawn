# Sponsoren

Unter **Verwaltung → Sponsoren** pflegt die Orga ihre Sponsoren mit Logo, Info-Text, Kontaktdaten und
internen Notizen (Recht `sponsors.manage`). **Aktive** Sponsoren erscheinen außerdem öffentlich in der
[Sponsoren-Leiste](#die-sponsoren-leiste) neben dem Inhalt der Seiten.

## Inhalt

- [Die Liste](#die-liste)
- [Sponsor anlegen oder bearbeiten](#sponsor-anlegen-oder-bearbeiten)
- [Logo setzen](#logo-setzen)
- [Sponsoring-Stufen](#sponsoring-stufen)
- [Sponsor löschen](#sponsor-löschen)
- [Die Sponsoren-Leiste](#die-sponsoren-leiste)

## Die Liste

![Liste der Sponsoren mit Filter und Suche](../bilder/admin-sponsoren.png)

- **Filter:** Aktiv, Inaktiv oder Alle.
- **Suche** nach Name, Kontaktperson oder Ort.
- Sortiert nach Stufe (Sponsoren ohne Stufe zuletzt), dann nach Name.

Ein Klick auf einen Sponsor öffnet seine Seite mit allen Angaben; Website, E-Mail und Telefon sind
dort anklickbar.

![Seite eines Sponsors mit Logo, Info-Text, Kontakt und internen Notizen](../bilder/admin-sponsor.png)

## Sponsor anlegen oder bearbeiten

1. Klicke auf **Sponsor anlegen** – oder auf der Seite eines Sponsors auf **Bearbeiten**.
2. Fülle die Felder aus. Nur der Name ist Pflicht:

| Bereich | Felder |
|---|---|
| **Allgemein** | **Name** (eindeutig), **Stufe**, **Aktiv** (ehemalige Sponsoren auf inaktiv setzen), **Website** (`https://…`), **Info-Text** im Markdown-Editor, auch mit Bildern aus der Mediathek |
| **Kontakt** | **Kontaktperson**, **Straße und Hausnummer**, **PLZ**, **Ort**, **E-Mail**, **Telefon** |
| **Intern** | **Interne Notizen** – nur im Admin sichtbar, Klartext |

3. Klicke auf **Speichern** bzw. **Anlegen**. Verlässt du die Seite vorher, fragt der Browser nach
   ([mehr dazu](news.md#der-editor)).

Hat jemand den Sponsor inzwischen in einem anderen Fenster gespeichert, meldet Respawn das und überschreibt nichts. Lade die Seite dann
neu und trage deine Änderung noch einmal ein. Ein neues Logo zählt dabei nicht.

**Aktiv / inaktiv:** Ehemalige Sponsoren löschst du besser nicht, sondern setzt sie auf *inaktiv*.
So bleiben Kontaktdaten und Notizen erhalten, und der Filter blendet sie aus.

## Logo setzen

Das Logo setzt du auf der **Seite des Sponsors** (ein neuer Sponsor muss dafür erst gespeichert
sein):

1. Ziehe ein Bild auf **Logo hierher ziehen oder klicken** (JPEG, PNG, GIF oder WebP) – oder
2. klicke auf **Aus der Mediathek wählen**, suche das Bild und klicke auf **Verwenden**.

**Logo entfernen** nimmt das Logo wieder ab; das Bild bleibt in der Mediathek. Logos bekommen dort
den Tag „sponsors“, und Logo sowie Bilder im Info-Text erscheinen als Verwendung „Sponsor: …“.

## Sponsoring-Stufen

Stufen wie „Hauptsponsor“ oder „Partner“ verwaltest du über **Stufen verwalten** in der Liste
(Seite **Sponsoring-Stufen**).

1. Gib **Name** und **Reihenfolge** ein – kleinere Zahl = weiter oben.
2. Klicke auf **Stufe anlegen**.

Die Tabelle zeigt je Stufe die Zahl der Sponsoren. Wird eine Stufe gelöscht, bleiben ihre Sponsoren
erhalten, nur ohne Stufe.

## Sponsor löschen

**Sponsor löschen** auf der Seite des Sponsors entfernt ihn endgültig – samt Kontaktdaten und
Notizen. Ehemalige Sponsoren besser auf „inaktiv“ setzen.

## Die Sponsoren-Leiste

![Startseite mit der Sponsoren-Leiste rechts neben dem Inhalt](../bilder/sponsoren-seitenleiste.png)

Alle **aktiven** Sponsoren stehen in einer Leiste rechts neben dem Inhalt der öffentlichen Seiten:
Startseite, News, Events, Turniere, Galerie, Team, Infos, Support und Mein Konto. Auf dem Smartphone und
in schmalen Fenstern (unter 1100 px) steht sie unter dem Inhalt.

- **Reihenfolge:** nach Stufe (Sponsoren ohne Stufe zuletzt), dann nach Name – wie in der Liste. Die
  Stufen selbst erscheinen nicht als Überschriften.
- **Logo oder Name:** Mit Logo zeigt die Leiste das Logo auf einer hellen Kachel, damit auch dunkle Logos
  zu sehen sind; ohne Logo steht der Name da.
- **Link:** Hat der Sponsor eine Website, öffnet ein Klick darauf sie in einem neuen Tab.
- **Nur das Nötige:** Besucher sehen Name, Logo und Website. Kontaktdaten, Info-Text und interne Notizen
  bleiben im Admin.
- **Wo sie fehlt:** in Verwaltung und Admin, auf den Seiten zum Anmelden, Registrieren und
  Passwort-Zurücksetzen und auf Fehlerseiten. Gibt es keinen aktiven Sponsor, entfällt die Leiste und der
  Inhalt nutzt die volle Breite.
- **Sofort sichtbar:** Jede Änderung – Sponsor, Logo, Stufe, aktiv/inaktiv, Löschen – ist beim nächsten
  Laden einer Seite zu sehen.
- Gezeigt werden höchstens 100 Sponsoren.

Über den Sponsoren kann die Karte des Discord-Servers stehen, siehe
[Discord-Banner](discord.md#discord-banner). Sie erscheint auf denselben Seiten; ohne aktiven Sponsor steht
sie allein in der Seitenleiste.

Breite der Leiste (`--sidebar-width`) und Farbe der Logo-Kachel (`--color-logo-backdrop`) ändert ein
[Theme-Ordner](../betrieb/theme.md); er kann den Block `site_sidebar` auch ganz anders gestalten.

---

[Zurück zur Übersicht](../README.md)
