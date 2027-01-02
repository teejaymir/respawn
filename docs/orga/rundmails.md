# Rundmails

Mit Rundmails schreibt die Orga vielen auf einmal: etwa allen Bezahlten eines Events, dem Team oder einer
eigenen Gruppe. Jede Person bekommt eine eigene Mail, die nur an ihre Adresse geht – niemand sieht die Adressen
der anderen. Verwaltet werden sie unter **Verwaltung → Rundmails**.

![Verwaltung → Rundmails](../bilder/admin-rundmails.png)

## Inhalt

- [Voraussetzungen und Rechte](#voraussetzungen-und-rechte)
- [Die Liste](#die-liste)
- [Rundmail schreiben](#rundmail-schreiben)
- [Empfänger](#empfänger)
- [Gruppen](#gruppen)
- [Testmail](#testmail)
- [Senden](#senden)
- [Für später planen](#für-später-planen)
- [Rundmail aus einer News](#rundmail-aus-einer-news)
- [Bericht](#bericht)
- [Grenzen](#grenzen)

## Voraussetzungen und Rechte

Zum Verschicken braucht Respawn einen aktiven [Mailserver](e-mail.md#mailserver-einrichten) und die
[öffentliche Adresse](darstellung.md#öffentliche-adresse) – dorthin zeigen die Links und Bilder in der Mail.

| Recht | Erlaubt |
|---|---|
| **Rundmails schreiben** (`circulars.manage`) | schreiben, bearbeiten, löschen, Empfänger wählen, Gruppen pflegen (dabei findet man Konten nach Name und E-Mail-Adresse), Testmail an sich selbst |
| **Rundmails senden** (`circulars.send`) | senden, planen, Planung aufheben |

Dazu braucht man jeweils **Verwaltung öffnen**. Die Orga hat beide Rechte. Bilder in der Mail lädt nur hoch, wer
zusätzlich **Bilder hochladen** darf.

## Die Liste

Die Liste zeigt **Betreff**, **Status** (**Entwurf**, **Geplant** oder **Gesendet**), **Zeitpunkt** und wer die
Mail verfasst hat. Über das Suchfeld findest du Rundmails nach Betreff, das Auswahlfeld filtert nach dem Status.
Ein Klick auf die Zeile oder auf **Öffnen** am Zeilenende öffnet die Rundmail (mit Strg bzw. Cmd in einem neuen Tab).
Oben führen **Gruppen** und **Rundmail schreiben** weiter. Löschen lassen sich nur Entwürfe.

## Rundmail schreiben

1. Klicke unter **Verwaltung → Rundmails** auf **Rundmail schreiben**.
2. Gib den **Betreff** ein (eine Zeile, höchstens 200 Zeichen).
3. Schreibe den **Text** in Markdown – der [Editor](news.md#der-editor) ist derselbe wie bei den News.
4. Klicke auf **Anlegen**. Danach heißt der Knopf **Speichern**. Verlässt du die Seite mit ungespeicherten Änderungen, fragt der
   Browser nach ([mehr dazu](news.md#der-editor)).

![Editor einer Rundmail mit Empfängern](../bilder/admin-rundmail-editor.png)

Die Mail kommt als HTML und zusätzlich als gut lesbarer Text an. Verweise auf die eigene Seite wie
`/events/3` werden in der Mail zu vollständigen Adressen. Bilder lädt die Mail von der Website; manche
Mailprogramme zeigen sie erst auf Nachfrage. Bilder von anderen Websites kommen in der Mail als Link an, damit
dort niemand sieht, wer sie öffnet; die Vorschau und die Seiten der Rundmail zeigen sie weiter als Bild. HTML im Text wird nicht ausgeführt.

Hat jemand den Text inzwischen gespeichert (oder du selbst in einem anderen Tab), meldet Respawn das und überschreibt nichts.
Sichere dann deine Änderungen und lade die Seite neu. Dasselbe gilt für den Namen einer [Gruppe](#gruppen). Neue oder entfernte
Empfänger stören den offenen Editor nicht.

## Empfänger

Nach dem Anlegen steht unter dem Editor die Karte **Empfänger**. Füge dort eine oder mehrere Quellen hinzu:

| Quelle | Wer dazugehört |
|---|---|
| **Teilnehmer eines Events** | Angemeldete mit den angehakten Status (angemeldet, bezahlt, Orga) |
| **Eigene Gruppe** | die Mitglieder der [Gruppe](#gruppen) |
| **Alle mit einer Rolle** | alle Konten mit dieser Rolle |
| **Team** | alle mit einer Rolle, die zum [Team](team.md) gehört |

Bei einem [Event ohne Eintritt](events.md#mit-oder-ohne-eintritt) haben die Teilnehmer den Status *angemeldet*. Hake ihn dort an, mit *bezahlt*
allein erreichst du fast niemanden.

Die Tabelle zeigt je Quelle, wie viele **Konten** sie umfasst, und **davon gezählt**, wie viele davon dieser
Quelle zugerechnet werden: Wer in mehreren vorkommt, zählt nur einmal und bekommt nur eine Mail.

**Wer die Mail wirklich bekommt, entscheidet sich erst beim Versand.** Wer bis dahin bezahlt oder in die Gruppe
kommt, ist dabei.

Unten in der Mail steht, warum man sie bekommt, zum Beispiel „Du bekommst diese Mail, weil du in der Gruppe
„Aufbau-Team“ bist.“ Gehört jemand zu mehreren Quellen, nennt die Mail eine davon (Event vor Gruppe vor Team
vor Rolle). **Der Name einer Gruppe kann also in der Mail stehen** – wähle ihn entsprechend.

## Gruppen

Eigene Gruppen legst du unter **Verwaltung → Rundmails → Gruppen** an:

1. Gib unter **Neue Gruppe** den Namen ein und klicke auf **Gruppe anlegen**.
2. Öffne die Gruppe mit einem Klick auf ihre Zeile oder auf **Öffnen**, suche unter **Mitglied hinzufügen** nach Nickname, Vorname, Nachname, vollem Namen
   („Vorname Nachname“) oder E-Mail-Adresse – ein Teil genügt – und klicke beim Treffer auf **Hinzufügen**. Jeder Treffer zeigt
   Nickname, Name und E-Mail-Adresse, damit du zwei Personen mit gleichem Vornamen auseinanderhältst.

![Eine Empfängergruppe mit Mitgliedern](../bilder/admin-rundmail-gruppe.png)

Die Mitgliederliste zeigt unter dem Nickname den Namen. Gesperrte Konten sind markiert; sie bekommen keine Mail und
erscheinen nicht in der Suche. Löschst du eine Gruppe, bleiben die Konten bestehen,
Entwürfe mit dieser Quelle erreichen die Gruppe aber nicht mehr.

## Testmail

Die Karte **Testmail** schickt den **gespeicherten** Stand mit **Testmail an mich senden** an deine eigene,
bestätigte Adresse – sonst an niemanden. Der Betreff beginnt dann mit `[Test]`. Das geht bei Entwürfen und bei
geplanten Rundmails.

## Senden

1. Speichere den Entwurf und klicke in der Karte **Versand** auf **Senden …**.
2. Die Seite **Rundmail senden** zeigt die Mail, die Quellen und unter **Beim Versand**, wie viele Konten
   gemeint sind, wie viele erreichbar sind und warum die übrigen nichts bekommen.
3. Lass den Zeitpunkt auf **Jetzt senden** und klicke auf **Jetzt an … Konten senden**.

![Bestätigungsseite vor dem Versand](../bilder/admin-rundmail-senden.png)

- Vorher passiert nichts. Jede Rundmail geht **nur einmal** raus; eine gesendete lässt sich weder ändern noch
  löschen noch zurückholen.
- Hat jemand den Entwurf inzwischen geändert, wird nicht gesendet – prüfe ihn dann noch einmal.
- **Jetzt senden** geht nur, wenn der Mailserver aktiv ist, die öffentliche Adresse eingetragen ist und
  mindestens eine Person erreichbar ist.
- Die Mails gehen nach und nach raus, etwa 50 pro Minute. Persönliche Benachrichtigungen wie „nächstes Spiel“
  werden dabei vorgezogen.
- Während einer [Nutzer-Übernahme](nutzer-und-rollen.md#nutzer-übernehmen) lässt sich nichts senden, planen
  oder testen.

## Für später planen

1. Wähle auf der Seite **Rundmail senden** den Zeitpunkt **Später senden**.
2. Gib unter **Senden am** Datum und Uhrzeit ein – in der Zukunft und höchstens ein Jahr entfernt.
3. Klicke auf **Versand planen**.

- Eine geplante Rundmail ist **gesperrt**. Mit **Planung aufheben** (Recht **Rundmails senden**) wird wieder
  ein Entwurf daraus.
- Planen braucht mindestens eine Empfängerquelle. Es geht auch, wenn gerade niemand erreichbar oder der
  Mailserver ausgeschaltet ist.
- Ist zum Zeitpunkt der Mailserver aus oder fehlt die öffentliche Adresse, **wartet** die Mail und geht raus,
  sobald beides passt. Liste und Seite zeigen sie so lange als **überfällig** mit dem Grund.
- Darf die Person, die geplant hat, beim Versand keine Rundmails mehr senden, ist ihr Konto gesperrt oder gelöscht,
  **wartet** die Mail ebenfalls. Liste und Seite sagen das sofort. Mit **Planung aufheben** und neu planen geht es weiter.
- Hat sie beim Versand mehr als 10.000 Empfänger, **wartet** sie ebenfalls. Hebe die Planung auf und ändere die Empfänger.
- Erreicht sie beim Versand niemanden, gilt sie trotzdem als gesendet; der [Bericht](#bericht) nennt die Gründe.

## Rundmail aus einer News

Bei veröffentlichten und geplanten News steht unter dem [News-Editor](news.md) die Karte **Rundmail**. **Als
Rundmail senden …** legt einen Entwurf an: Aus dem Titel wird der Betreff, der Text wird kopiert. Spätere
Änderungen an der News ändern die Mail nicht. Danach wählst du die Empfänger und sendest wie gewohnt. Solange
die News öffentlich ist, steht in der Mail **Im Browser lesen**. Dafür braucht man **Rundmails schreiben** und
**News bearbeiten**.

Stammt der Entwurf aus einer **geplanten** News, ist beim Senden **Mit der News** vorausgewählt; ein Klick auf
**Mit der News planen** genügt. Die Mail folgt dann dem Zeitpunkt der News:

- Verschiebst du die News, wandert die Mail mit.
- Den Titel einer News, die noch nicht öffentlich ist, zeigen die Seiten der Rundmail nur, wenn du News schreiben oder
  bearbeiten darfst; sonst steht dort **Geplante News** oder **News-Entwurf**. Betreff und Text der Rundmail sind eine
  Kopie und bleiben sichtbar.
- Wird die News wieder zum Entwurf oder gelöscht, **wartet** die Mail. Liste und Seite sagen das. Wird die News
  neu geplant oder veröffentlicht, geht es weiter; ist sie gelöscht, hebe die Planung auf.

## Bericht

Die Seite einer gesendeten Rundmail zeigt unter **Bericht**, wie viele **Empfänger** sie hatte, wie viele Mails
**verschickt** sind oder noch **warten** und wie viele **nicht erreicht** wurden – mit den Gründen und den
Nicknames dazu.

![Bericht einer gesendeten Rundmail](../bilder/admin-rundmail-bericht.png)

| Grund | Bedeutung |
|---|---|
| Konto gesperrt oder gelöscht | |
| E-Mail-Adresse nicht bestätigt | Rundmails gehen nur an bestätigte Adressen |
| Rundmails abbestellt | unter *Mein Konto* → [Benachrichtigungen](../teilnehmer/konto.md#benachrichtigungen) ausgeschaltet |
| vom Mailserver abgelehnt oder Adresse ungültig | der Server hat Empfänger oder Mail endgültig abgelehnt |
| zu alt | nicht innerhalb von 48 Stunden verschickt, etwa weil der Mailserver so lange nicht erreichbar war |

Das Thema **Rundmails** ist ab Werk an und lässt sich von jedem abschalten – auch für wichtige Ankündigungen
gibt es keine Ausnahme. Was alle erreichen muss, gehört deshalb zusätzlich in die [News](news.md). Die
einzelnen Mails stehen außerdem unter **Admin → E-Mail → [Nachrichten](e-mail.md#nachrichten)**.

## Grenzen

| Was | Höchstens |
|---|---|
| Betreff / Text | 200 / 100.000 Zeichen |
| Empfängerquellen je Rundmail | 20 |
| Empfänger je Rundmail | 10.000 |
| Gruppen / Mitglieder je Gruppe | 100 / 1.000 |

---

[Zurück zur Übersicht](../README.md)
