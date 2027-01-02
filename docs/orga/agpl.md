# AGPL und Link zum Quellcode

Respawn ist freie Software unter der **GNU Affero General Public License, Version 3 oder später** (AGPL). In der Fußzeile
steht nach dem Seitentitel deshalb ein Link zum Quellcode: `© 2026 Teeja · Respawn · GitHub`. Unter
**Admin → AGPL** stellst du ein, wie er heißt und wohin er führt.

![Admin → AGPL](../bilder/admin-agpl.png)

## Inhalt

- [Muss ich etwas tun?](#muss-ich-etwas-tun)
- [Recht](#recht)
- [Link ändern](#link-ändern)
- [Wo der Link steht](#wo-der-link-steht)

## Muss ich etwas tun?

| So betreibst du Respawn | Was zu tun ist |
|---|---|
| **Unverändert** | Nichts. Der Link führt zum Quellcode von Respawn: `https://github.com/teejaymir/respawn` |
| **Geändert** (eigener Code, geänderte eingebaute Templates oder Übersetzungen) | Den Quellcode **deiner** Fassung veröffentlichen und seine Adresse [eintragen](#link-ändern). Das verlangt § 13 der AGPL, sobald andere deine Seite über das Netz benutzen, auch auf einer kleinen Lanparty |
| **Mit eigenem Theme** | Das Theme musst du nicht veröffentlichen, es darf unter einer Lizenz deiner Wahl stehen. Ersetzt es die Fußzeile, sollte es den [Link selbst zeigen](#wo-der-link-steht); hast du Respawn geändert, muss es das |

Die genauen Bedingungen stehen in [LICENSE](../../LICENSE) und in der Zusatzerlaubnis für Themes,
[LICENSE-THEME-EXCEPTION.txt](../../LICENSE-THEME-EXCEPTION.txt). Diese Seite ist keine Rechtsberatung.

## Recht

Die Seite sieht, wer das Recht **Darstellung verwalten** (`site.manage`) hat; nach der Einrichtung sind das nur Administratoren.
**Ändern dürfen den Link immer nur Administratoren:** Er steht auf jeder Seite, und ein falscher könnte alle auf eine
nachgemachte Anmeldung führen. Für alle anderen ist das Formular gesperrt. Jede Änderung steht mit dem Konto, das sie gemacht hat, im Log des Servers.

## Link ändern

1. Lade den Quellcode deiner Fassung an einen Ort, den **jeder ohne Anmeldung** öffnen kann, zum Beispiel in ein
   öffentliches Git-Repository. Es muss genau der Stand sein, der auf deinem Server läuft.
   - **Keine Zugangsdaten und keine Daten deiner Gäste:** Die Datei `.env`, Backups, Datenbank und Bilder gehören nicht dazu.
     Sieh nach, bevor du einen ganzen Ordner oder ein Archiv hochlädst.
   - Lass `LICENSE` und die übrigen Lizenzdateien darin und schreib dazu, dass und seit wann du Respawn geändert hast (§ 5).
2. Öffne **Admin → AGPL** und trage bei **Adresse des Quellcodes** die Adresse ein, mit `http://` oder `https://`, höchstens
   500 Zeichen. Anmeldedaten in der Adresse (`https://name:token@…`) lehnt Respawn ab, weil sie jeder lesen könnte.
3. Bei **Name des Links** kannst du einen eigenen Text angeben, höchstens 60 Zeichen. Bleibt das Feld leer, heißt der Link bei einer
   eigenen Adresse „Quellcode“. „GitHub“ heißt er von selbst nur, solange er zum Quellcode von Respawn führt.
4. Klicke auf **Speichern**. Die Fußzeile zeigt den neuen Link sofort. Erscheint stattdessen unten rechts
   „Fehler 403“, hat eine Firewall vor Respawn die Adresse abgelehnt, siehe [BunkerWeb](../betrieb/bunkerweb.md#fehlersuche).
5. Öffne den Link in einem privaten Fenster. Kommt dort eine Anmeldung oder „nicht gefunden“, erreichen ihn auch deine Gäste
   nicht: Stell das Repository auf öffentlich oder berichtige die Adresse, dann prüfe noch einmal.

Nach jedem Update deiner Fassung gehört auch der veröffentlichte Quellcode auf den neuen Stand.

**Zurück zum Standard:** Sobald bei dir wieder das unveränderte Respawn läuft, beide Felder leeren und speichern. Der Link heißt dann
wieder „GitHub“ und führt zum Quellcode von Respawn. Leerst du nur die Adresse, bleibt ein eigener Name stehen. Ganz abschalten lässt
sich der Link nicht.

## Wo der Link steht

In der Fußzeile jeder Seite, vor den Artikeln wie Impressum und AGB, für Gäste wie für Angemeldete. Er öffnet sich in einem neuen
Tab. Nur die [Check-in-Kasse](check-in.md) hat keine Fußzeile und damit auch keinen Link.

Bringt ein Theme eine **eigene Fußzeile** (`site_footer`) oder ein **eigenes Grundgerüst** (`base`) ohne die eingebaute Fußzeile
mit, erscheint der Link erst, wenn das Theme den Block `source_link` aufruft. Respawn meldet das nicht, sieh also selbst nach. Wie
es geht, steht unter [Templates überschreiben](../betrieb/theme.md#templates-überschreiben).

---

[Zurück zur Übersicht](../README.md)
