# Verwaltung und Admin-Bereich

Die Orga arbeitet in zwei Bereichen, die im Hauptmenü nebeneinander stehen:

- **Verwaltung** – die laufende Arbeit der Orga: News, Rundmails, Check-in am Einlass, Events mit Teilnehmern, Zahlungen,
  Teamplanung und Turnieren, Turniervorlagen, Locations mit Sitzplänen, Support-Tickets und Sponsoren.
- **Admin** – Inhalte der Website, Konten und Systemeinstellungen.

Diese Seite erklärt den Aufbau und wer was sieht, und führt zu den Handbuch-Seiten der einzelnen
Bereiche.

![Admin-Bereich mit Menü und Übersicht](../bilder/admin-uebersicht.png)

## Hineinkommen

1. Melde dich an.
2. Klicke im Hauptmenü auf **Verwaltung** oder **Admin**.

Den Menüpunkt **Verwaltung** siehst du nur mit dem Recht „Verwaltung öffnen“ und mindestens einem
Recht des Bereichs (z. B. „Events verwalten“); ein Klick öffnet die erste Seite, die du öffnen darfst.
Den Menüpunkt **Admin** siehst du nur mit dem Recht „Admin-Bereich öffnen“. Teilnehmer haben beide nicht.

Kommt statt des Bereichs die Seite **Zwei-Faktor-Anmeldung**, verlangt er [einen zweiten Faktor](zwei-faktor-pflicht.md#jemand-kommt-nicht-in-den-bereich).

Alte Lesezeichen und Links (z. B. auf `/admin/news` oder `/admin/events`) führen automatisch zur neuen
Adresse.

## Das Rechte-Prinzip

Beide Bereiche zeigen jedem nur das, was er darf:

- **Verwaltung öffnen** und **Admin-Bereich öffnen** sind die Eintrittskarten. Allein mit „Admin-Bereich
  öffnen“ siehst du nur die **Übersicht**.
- Jeder weitere Menüpunkt erscheint nur mit dem passenden Recht – z. B. **News** mit einem der
  News-Rechte, **Events** mit „Events verwalten“, **Darstellung** mit „Darstellung verwalten“.
- Rechte bekommt man über **Rollen**. Ein Nutzer kann mehrere Rollen haben; er hat dann alle
  Rechte dieser Rollen zusammen.
- Die Rolle **Administrator** hat immer alle Rechte, auch für Bereiche, die später dazukommen.

Welche Rolle was darf, legst du unter **Rollen & Rechte** fest – siehe
[Nutzer und Rollen](nutzer-und-rollen.md).

## Die Übersicht

Die Startseite des Admin-Bereichs zeigt **Karten** mit dem Zustand der Anlage. Die Zahl der Nutzer und Rollen und
**Rollen im Überblick** stehen über der Liste unter **Nutzer** – siehe [Nutzer und Rollen](nutzer-und-rollen.md#nutzerliste).

Die Karten laden sich alle 30 Sekunden von selbst neu; unter ihnen steht, wann sie zuletzt geladen wurden. Welche
Karten du siehst, hängt von deinen Rechten ab – jede Karte gehört zu einer Seite und erscheint nur, wenn du diese
Seite öffnen darfst. Ein Klick auf den Titel öffnet die Seite dazu.

| Karte | Zeigt | Recht |
|---|---|---|
| Sicherheit | aktive Sperren, Sperren, abgewiesene Bots und CSP-Verstöße der letzten 24 Stunden; gelb, solange eine Sperre besteht. Administratoren sehen dort auch [bekannte Zugangsdaten](sicherheit.md#bekannte-zugangsdaten): rot bei Testkonten oder dem Client-Secret von Keycloak, gelb beim Passwort der Datenbank. Gelb auch, wenn fast alle unter einer [gemeinsamen Adresse](sicherheit.md#gemeinsame-adresse) ankommen, außer bei einer öffentlichen. Rot mit „vertraute Adresse prüfen“, wenn sich mehrere Konten unter Adressen angemeldet haben, die unter `APP_TRUSTED_PROXIES` stehen | `security.manage` |
| Gerade aktiv | angemeldete Konten und Gäste der letzten 5 Minuten – nur Zahlen, keine Namen | – |
| Discord | Bot verbunden oder nicht, letzter Abgleich, wartende und verworfene Nachrichten | `discord.manage` |
| Web-Push | Geräte, wartende und verworfene Nachrichten, Zeitpunkt des letzten Fehlers | `push.manage` |
| E-Mail | wartende und verworfene Nachrichten, Zeitpunkt des letzten Fehlers | `mail.manage` |
| PayPal | Modus (Live oder Sandbox), Zeitpunkt des letzten Fehlers | `paypal.manage` |
| Keycloak | Konten-Steuerung, letzter Abgleich; gelb, wenn er Probleme gemeldet hat, rot, wenn er abgebrochen wurde | `keycloak.manage` |
| Nutzer | neue Konten der letzten 7 Tage, unbestätigte Adressen, gesperrte Konten | `users.view` |
| System | Version, Start, aktives Theme; eine Warnung bei nicht lesbaren Zugangsdaten oder einem fehlenden Theme | – |

Die Marke neben dem Titel sagt, wie es steht: grün = in Ordnung, gelb = schau bitte hin (z. B. verbindet sich der
Bot noch), rot = etwas ist ausgefallen, grau = ausgeschaltet. Bei einem Fehler zeigt die Karte nur **wann** er
auftrat; was genau schiefging, steht auf der Seite der Anbindung.

**Gerade aktiv ist eine Näherung.** Gäste sind nicht angemeldet; sie werden an Adresse und Browser
erkannt. Zwei Besucher hinter derselben Adresse mit demselben Browser zählen einmal, und wer unterwegs die Adresse
wechselt, kann doppelt zählen. Gemerkt wird nur ein Kürzel, das sich nicht zurückrechnen lässt, und nur im Speicher
dieses Servers: Nach einem Neustart beginnt die Zählung bei null. Laufen mehrere Instanzen, zeigt jede nur ihre
eigenen Zahlen. Das gilt ebenso für die aktiven Sperren der Karte „Sicherheit“.

## Alle Bereiche

Das Menü links (auf dem Smartphone oben) enthält diese Punkte, in dieser Reihenfolge.

### Verwaltung

| Menüpunkt | Recht | Handbuch |
|---|---|---|
| News | News verfassen, bearbeiten oder löschen | [News](news.md) |
| Rundmails | Rundmails schreiben oder senden | [Rundmails](rundmails.md) |
| Events | Events verwalten | [Events](events.md), [Teamplanung](teamplanung.md) |
| Check-in | Check-in-Kasse bedienen | [Check-in](check-in.md) |
| Turniere | Turniere verwalten | [Turniere](turniere.md), [Turniermodi](turniermodi.md), [Turnierablauf](turnierablauf.md) |
| Locations | Locations verwalten | [Locations und Sitzpläne](locations.md) |
| Support | Tickets bearbeiten | [Support](support.md) |
| Sponsoren | Sponsoren verwalten | [Sponsoren](sponsoren.md) |

Alle Punkte brauchen zusätzlich „Verwaltung öffnen“.

### Admin

Das Admin-Menü ist in drei Gruppen geteilt. Die Überschriften sind keine Links; eine Gruppe ohne
sichtbaren Punkt fällt weg.

| Gruppe | Menüpunkt | Recht | Handbuch |
|---|---|---|---|
| Inhalte | Übersicht | Admin-Bereich öffnen | diese Seite |
| Inhalte | Artikel | Artikel bearbeiten | [Artikel](artikel.md) |
| Inhalte | Galerie | Galerie verwalten | [Galerie](galerie.md) |
| Inhalte | Medien | Mediathek ansehen | [Mediathek](mediathek.md) |
| Inhalte | Team | Team verwalten | [Team](team.md) |
| Konten | Nutzer | Nutzer ansehen | [Nutzer und Rollen](nutzer-und-rollen.md) |
| Konten | Rollen & Rechte | Rollen & Rechte verwalten | [Nutzer und Rollen](nutzer-und-rollen.md#rollen-und-rechte) |
| System | Darstellung | Darstellung verwalten | [Darstellung](darstellung.md) |
| System | E-Mail | Mailserver verwalten | [E-Mail](e-mail.md) |
| System | Web-Push | Web-Push verwalten | [Web-Push](push.md) |
| System | PayPal | PayPal verwalten | [PayPal](paypal.md) |
| System | Discord | Discord verwalten | [Discord](discord.md) |
| System | Keycloak | Keycloak verwalten | [Keycloak](../betrieb/keycloak.md) |
| System | Sicherheit | Sicherheit verwalten | [Sicherheit](sicherheit.md) |
| System | Zwei-Faktor-Anmeldung | Sicherheit verwalten, die Seite öffnen nur Administratoren | [Zweiten Faktor verlangen](zwei-faktor-pflicht.md) |
| System | AGPL | Darstellung verwalten | [AGPL](agpl.md) |

Die Einstellungen der Gruppe System liegen unter `/admin/settings/…`, die Seite Sicherheit unter `/admin/security`.

Die Orga hat nach der Einrichtung fast alle diese Rechte, auch „Verwaltung öffnen“ (beim Update
bekam jede Rolle mit Admin-Zugang und einem Recht der Verwaltung oder einem News-Recht es automatisch). Artikel, Darstellung (samt AGPL),
das Verwalten von Nutzern und Rollen sowie Keycloak, Discord, E-Mail, Web-Push, PayPal (samt dem Erstatten von
Zahlungen) und Sicherheit bleiben zunächst den Administratoren vorbehalten – das lässt sich unter
**Rollen & Rechte** ändern.

## Rückmeldungen

- Nach dem Speichern erscheint unten rechts eine kurze Meldung („Toast“).
- Fehler in Formularen stehen rot direkt am Feld.
- Vor dem Löschen fragt die Seite immer nach.

---

[Zurück zur Übersicht](../README.md)
