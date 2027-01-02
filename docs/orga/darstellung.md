# Darstellung

Unter **Admin → Darstellung** legst du Seitentitel, öffentliche Adresse, Favicon und Banner fest – also
das, was auf jeder Seite zu sehen ist – und wählst das Theme aus dem [Theme-Ordner](#theme-ordner). Nötig ist das Recht
**Darstellung verwalten**; nach der Einrichtung haben es nur Administratoren. Die
[öffentliche Adresse](#öffentliche-adresse) ändern auch mit diesem Recht nur Administratoren. Dasselbe Recht öffnet die Seite
[AGPL](agpl.md) mit dem Link zum Quellcode in der Fußzeile.

![Admin → Darstellung](../bilder/admin-darstellung.png)

## Seitentitel

Der Titel erscheint im Browser-Tab, in der Fußzeile und im Banner-Platzhalter (der Teil vor dem ersten
Bindestrich weiß, der Rest grün). Standard ist „Respawn“.

1. Trage im Abschnitt **Seitentitel** den **Titel** ein.
2. Klicke auf **Speichern**.

## Öffentliche Adresse

Die Adresse, unter der Teilnehmer Respawn im Browser öffnen, z. B. `https://lan.example.org` (mit Port
oder Pfad, falls nötig: `http://192.168.1.10:8080/respawn`). Respawn braucht sie für Links in E-Mails und
Discord-Nachrichten, als Weiterleitungsadresse für „Mit Discord verknüpfen“ (siehe [Discord](discord.md))
und als Namen gegenüber dem Mailserver.

**Ändern dürfen sie nur Administratoren.** Auch die Links aus „Passwort vergessen“ beginnen mit ihr: Wer sie auf
einen anderen Server zeigen lässt, könnte fremde Konten übernehmen. Für alle anderen ist das Feld gesperrt. Jede
Änderung steht mit dem Konto, das sie gemacht hat, im Log des Servers.

1. Trage im Abschnitt **Öffentliche Adresse** die **Adresse** ein – mit `http://` oder `https://`, ohne
   Parameter (`?…`), Anker (`#…`) und Anmeldedaten. Ein Schrägstrich am Ende wird entfernt.
2. Klicke auf **Speichern**. Ein leeres Feld löscht die Adresse; Links fehlen dann, und Discord lässt sich
   nicht einschalten.

Ohne Adresse gehen auch keine Bestätigungsmails hinaus („Die öffentliche Adresse fehlt“). [Müssen E-Mail-Adressen bestätigt
werden](e-mail.md#bestätigte-e-mail-adressen), lehnt Respawn dann neue Registrierungen und Adressänderungen ab. Und
Benachrichtigungs-Mails warten, bis sie gesetzt ist. Respawn nimmt die Adresse bewusst nur von hier und
nie aus der Anfrage des Browsers – so lassen sich Links in Mails nicht auf fremde Server umbiegen. Die
Adresse gilt für [E-Mail](e-mail.md) und [Discord](discord.md) gemeinsam; Discord zeigt sie in Schritt 4
nur an.

## Favicon

Das Favicon ist das kleine Symbol im Browser-Tab und auf dem Handy-Startbildschirm; es ist auch das Icon der
[installierten App](../teilnehmer/app-installieren.md).

1. Ziehe ein Bild auf das Feld **Favicon hierher ziehen** oder klicke darauf. Am besten eignet sich
   ein quadratisches Bild mit mindestens 512 × 512 px.
2. Das Bild wird mittig quadratisch zugeschnitten und als 512 × 512 px großes PNG gespeichert und
   sofort verwendet.

- Alle hochgeladenen Favicons bekommen den Tag „favicon“ und stehen unter **Bisherige Favicons**.
  Mit **Verwenden** wechselst du zu einem älteren zurück; das aktuelle ist als **Aktiv** markiert.
- Ein Favicon, das kleiner als 512 × 512 px ist (alle, die vor dieser Größe hochgeladen wurden), zeigt einen Hinweis:
  Für die installierte App wird es hochgerechnet und wirkt unscharf. Lade es dann noch einmal in der größeren
  Fassung hoch.
- **Standard verwenden** kehrt zum eingebauten Favicon zurück. Das Bild bleibt in der Mediathek.

## Datum und Zahlen

Im Abschnitt **Datum und Zahlen** legst du fest, wie Daten, Uhrzeiten und Dezimalzahlen angezeigt werden:

- **Datum:** `13.11.2026` (Standard) oder `2026-11-13`.
- **Uhrzeit:** `18:00 Uhr` (24 Stunden, Standard) oder `6:00 PM` (12 Stunden).
- **Dezimaltrennzeichen:** Komma (`1,5`, Standard) oder Punkt (`1.5`).

Die Einstellung gilt sofort für die ganze Seite. Beim Eingeben in Formularen werden Komma und Punkt
gleichermaßen akzeptiert. Mit **Speichern** übernimmst du die Auswahl.

## Banner

Das Banner steht über jeder Seite und füllt die Inhaltsbreite. Höher als 220 px wird es nicht – ein
höheres Bild wird vollständig mit schwarzem Rand gezeigt. Gut geeignet sind breite Bilder, z. B.
1920 × 300 px oder 1100 × 250 px. Ohne Bild erscheint ein Platzhalter mit dem Seitentitel.

**Neues Banner setzen**

1. Ziehe im Abschnitt **Banner** unter **Neues Banner** ein Bild auf das Feld – es landet auch in der
   Mediathek. Erlaubt: JPEG, PNG, GIF, WebP bis 50 MB, EXIF-Daten werden entfernt.
2. Oder wähle ein Bild **Aus der Mediathek** und klicke **Als Banner verwenden**.
3. Trage einen **Alternativtext** ein, z. B. „Respawn-Logo vor der Halle“. Er wird vorgelesen bzw.
   angezeigt, wenn das Bild nicht lädt, und beim Verlassen des Feldes gespeichert.

**Banner entfernen** zeigt wieder den Platzhalter; das Bild bleibt in der Mediathek.

## Theme-Ordner

Farben, Schriften, Maße, eigenes Layout oder eine eigene Startseite ändert man nicht im Browser, sondern über
**Themes** in einem **Theme-Ordner**, den die Person einbindet, die den Server betreibt
([Theme-Ordner](../betrieb/theme.md)). Welches Theme gilt, wählst du hier.

> [!CAUTION]
> **Ein Theme-Ordner bestimmt, was auf den Seiten steht – nur aus vertrauenswürdiger Quelle einbinden.**
> Wer eine Seite bedient, handelt mit seinen eigenen Rechten. Respawn sperrt deshalb Admin-Bereich und
> Verwaltung für eigene Templates und lädt kein Theme mit Formularen
> ([Regeln](../betrieb/theme.md#was-ein-theme-darf)). Ganz verhindert das nicht, dass ein bösartiges Theme dich etwas auslösen lässt,
> auch hier im Admin-Bereich ([bekannte Wege](../betrieb/theme.md#was-die-regeln-nicht-verhindern)).
>
> Sieht ein Knopf ungewohnt aus oder liegt etwas auf der Seite, das nicht dorthin gehört: nichts anklicken, nichts ziehen, nichts
> einfügen. Bitte die Person, die den Server betreibt, das Theme dort zu entfernen. **Eingebautes Theme** hier auszuwählen ist
> bei einem Verdacht der falsche Weg, denn auch diese Seite steckt im Rahmen des Themes.

So wechselst du das Theme:

1. Wähle im Abschnitt **Theme-Ordner** unter **Theme wählen** ein Theme oder **Eingebautes Theme (kein
   Ordner)**.
2. Klicke auf **Übernehmen**. Die Wahl gilt sofort für alle.

Die Wahl gilt auch für E-Mails, wenn das Theme ein [Mail-Layout](../betrieb/theme.md#mails) mitbringt.

Darüber siehst du das **aktive Theme**, die **gefundenen Themes**, welche Blöcke und Seiten das aktive
ersetzt, ob `theme.css` eingebunden ist und wie es um **Hell und dunkel** steht
([mehr dazu](../betrieb/theme.md#hell-und-dunkel)):

- **wie eingebaut** – es gibt keine `theme.css`: Die Seite folgt dem Gerät, Nutzer wählen unter „Mein Konto“.
- **erkannt** – die `theme.css` bringt beide Modi mit, die Wahl bleibt.
- **nicht erkannt** – die `theme.css` kennt keine Modi: Die Seiten bleiben dunkel, die Wahl entfällt.

Außerdem:

- **Neu laden** sucht neue Themes im Ordner und liest das aktive nach Änderungen neu ein.
- **Eingebautes Theme** zeigt wieder das Aussehen von Respawn – der Ausweg, wenn ein Theme nicht mehr passt (bei Verdacht auf ein
  bösartiges Theme siehe oben).
- **Nicht gefunden** heißt: Der Ordner des aktiven Themes fehlt (gelöscht oder umbenannt). Die Seite zeigt
  das eingebaute Aussehen, bis er wieder da ist (**Neu laden**) oder du ein anderes wählst.
- **Rückfälle** zählt Seiten, bei denen ein Template des Themes scheiterte und Respawn die eingebaute
  Fassung zeigte; der letzte Fehler steht darunter. Das passiert vor allem nach einem Update.
- **E-Mail-Layout** zeigt **eingebaut**, **eigenes Layout aktiv** oder **Fehler** mit dem Grund; darunter stehen
  die **eigenen E-Mail-Blöcke**. Zum Ansehen eine [Testmail](e-mail.md#testmail) senden.
- **E-Mail-Rückfälle** zählt Mails, die wegen eines Fehlers im Mail-Layout des Themes im eingebauten Layout
  rausgingen.

---

[Zurück zur Übersicht](../README.md)
