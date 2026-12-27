# Support

Unter **Verwaltung → Support** bearbeitet das Support-Team die Tickets der Teilnehmer: zuweisen, antworten,
interne Notizen schreiben, Status setzen. Wie Teilnehmer Tickets schreiben, steht unter
[Support (Teilnehmer)](../teilnehmer/support.md).

## Inhalt

- [Recht](#recht)
- [Ticketliste](#ticketliste)
- [Ein Ticket bearbeiten](#ein-ticket-bearbeiten)
- [Zuweisen](#zuweisen)
- [Antworten und interne Notizen](#antworten-und-interne-notizen)
- [Status](#status)
- [Verlauf](#verlauf)
- [Kategorien](#kategorien)
- [Nachrichten auf Discord](#nachrichten-auf-discord)
- [Nachrichten per E-Mail](#nachrichten-per-e-mail)

## Recht

Alles auf diesen Seiten braucht Zugang zur Verwaltung und das Recht **Tickets bearbeiten**
(`support.manage`, Gruppe „Support“): alle Tickets sehen, beantworten, interne Notizen schreiben, zuweisen,
den Status setzen und Kategorien pflegen. Die Rolle **Orga** hat es von Anfang an. Siehe
[Nutzer und Rollen](nutzer-und-rollen.md).

## Ticketliste

![Verwaltung → Support, Reiter „Mir zugewiesen“](../bilder/admin-support.png)

Die Liste hat vier Reiter, jeder mit der Zahl seiner Tickets:

| Reiter | Inhalt |
|---|---|
| **Mir zugewiesen** | nicht erledigte Tickets, für die du zuständig bist (Standard) |
| **Nicht zugewiesen** | nicht erledigte Tickets ohne Zuständigen oder mit einem, der keine Tickets mehr bearbeiten darf |
| **Alle offenen** | alle nicht erledigten Tickets, mit Spalte **Zuständig** |
| **Erledigt** | abgeschlossene Tickets, mit Spalte **Zuständig** |

Die Spalten: **Nr.**, **Betreff**, **Von** (Nickname des Autors), **Kategorie / Event**, **Status** und
**Letzte Aktivität**; das zuletzt bewegte Ticket steht oben. **Neu** hinter dem Betreff heißt, dass seit
deinem letzten Öffnen jemand anderes etwas geschrieben hat (Antwort oder interne Notiz).

Über der Liste filterst du – die Liste und die Zahlen an den Reitern folgen sofort:

- **Suche** im Betreff und im Nickname des Autors; `#42` oder `42` findet außerdem Ticket 42.
- **Alle Kategorien**, **Alle Events**, **Alle Zuständigen** (auch „Nicht zugewiesen“).

## Ein Ticket bearbeiten

![Ein Ticket aus Sicht der Orga mit interner Notiz](../bilder/admin-support-ticket.png)

Oben stehen Betreff, Autor, Datum und Status. Links der Verlauf mit allen Beiträgen, internen Notizen und
Änderungen, darunter die Formulare **Antwort an den Nutzer** und **Interne Notiz**. Rechts die Karten
**Zuständig**, **Status** und **Einordnung**.

Unter **Einordnung** änderst du **Kategorie** (auch „– ohne Kategorie –“) und **Event** („– kein Event –“)
und klickst **Speichern**.

## Zuweisen

- **Mir zuweisen** – übernimmt das Ticket (fehlt, wenn du schon zuständig bist).
- **Zuweisen an** – ein Orga-Mitglied wählen und **Zuweisung speichern**; „– niemand –“ entfernt die
  Zuweisung.

Zugewiesen werden kann nur, wer **aktiv** ist, **Zugang zur Verwaltung** hat und das Recht **Tickets
bearbeiten** besitzt (über eine Rolle oder als Administrator). Der Server prüft das auch selbst („Diesem
Konto kann kein Ticket zugewiesen werden …“). Zuweisen ändert den Status nicht. Der Teilnehmer sieht den
Zuständigen unter **Bearbeitet von**.

Verliert jemand das Recht oder den Zugang oder wird das Konto gesperrt, bleibt der Name am Ticket stehen, aber
Nachrichten über das Ticket bekommt die Person nicht mehr. Ihre nicht erledigten Tickets stehen dann unter **Nicht
zugewiesen**, und die Ticketseite bittet darum, das Ticket neu zuzuweisen. Bekommt die Person das Recht zurück, ist
sie wieder zuständig; Nachrichten aus der Zwischenzeit kommen nicht nach.

## Antworten und interne Notizen

- **Antwort an den Nutzer** – der Teilnehmer sieht sie mit deinem Nickname; das Ticket steht danach auf
  **Wartet auf Antwort**. **Antwort senden** klicken.
- **Interne Notiz** – nur für das Support-Team, deutlich als **Interne Notiz** markiert. Der Teilnehmer sieht
  sie **nie**, und sie geht auch **nie** nach Discord. **Notiz speichern** klicken.

Beides ist reiner Text mit Zeilenumbrüchen, höchstens 5000 Zeichen.

## Status

| Status | wird gesetzt … |
|---|---|
| **Offen** | bei einem neuen Ticket und bei jeder Antwort des Teilnehmers – auch ein erledigtes Ticket öffnet sich dadurch wieder |
| **Wartet auf Antwort** | bei einer Antwort an den Nutzer |
| **Erledigt** | wenn der Teilnehmer sein Ticket schließt |

Die Grenzen je Teilnehmer (10 offene Tickets, 3 neue Tickets pro Stunde, 10 pro Tag, 20 Antworten pro
Stunde; geschlossene Tickets zählen mit) gelten nur für den Teilnehmer selbst. Antworten
und interne Notizen der Orga sind nie begrenzt. Antwortest du auf ein
erledigtes Ticket, steht es danach auf **Wartet auf Antwort** – auch wenn der Teilnehmer schon 10 offene
Tickets hat.

In der Karte **Status** setzt du jeden Status von Hand (**Status speichern**), z. B. **Erledigt**, wenn sich
die Sache vor Ort geklärt hat.

## Verlauf

Zuweisungen, Status-, Kategorie- und Event-Wechsel erscheinen im Verlauf des Tickets mit Zeit und Namen,
z. B. „orga01 hat das Ticket orga02 zugewiesen.“ oder „… hat das Ticket übernommen.“. Diese Zeilen sieht
nur das Support-Team. Beiträge gelöschter Konten bleiben erhalten und zeigen „Gelöschtes Konto“.

## Kategorien

![Support-Kategorien](../bilder/admin-support-kategorien.png)

Über **Kategorien** (oben rechts in der Ticketliste) pflegst du die Kategorien, die Teilnehmer beim Schreiben
wählen. Am Anfang gibt es „Technik & Netzwerk“, „Anmeldung & Bezahlung“, „Turniere“ und „Sonstiges“.

- **Kategorie anlegen:** **Name** (höchstens 60 Zeichen, eindeutig), **Beschreibung** (optional, höchstens
  300 Zeichen), Haken **Aktiv**, dann **Anlegen**. Die neue Kategorie steht ganz unten; es sind höchstens 100
  Kategorien möglich.
- **Reihenfolge:** Ziehe eine Zeile am Griff **⠿** an ihre Stelle oder schiebe sie mit **↑** und **↓** um eine Stelle.
  Beides gilt sofort und ist auch die Reihenfolge, in der Teilnehmer die Kategorien beim Schreiben eines Tickets
  sehen – aktive wie inaktive Kategorien stehen in derselben Reihe. Die Pfeile funktionieren auch ohne JavaScript
  und per Tastatur.
- **Ändern:** in der Zeile Werte anpassen und **Speichern**. Nur **aktive** Kategorien werden beim Schreiben
  angeboten; inaktive bleiben an alten Tickets stehen.
- **Löschen:** die Tickets bleiben, nur ohne Kategorie. Die Spalte **Tickets** zeigt, wie viele es betrifft.

Gibt es keine aktive Kategorie, fragt das Formular gar nicht danach.

## Nachrichten auf Discord

Ist [Discord](discord.md) angebunden, meldet der Bot Tickets dem Team – eingestellt unter Admin → Discord,
Schritt 5 (**Support-Tickets**):

- **Post im Ticket-Kanal** bei einem **neuen Ticket** und bei einer **Antwort des Teilnehmers**, auf Wunsch
  mit Erwähnung einer Discord-Rolle (z. B. „@LAN Orga“). Der Post nennt Nummer, Betreff, Kategorie, Event,
  Autor und den Link zum Ticket – **nie den Text**. Den Namen des Events nennt er auch bei einem
  [eingeschränkten Event](events.md#sichtbarkeit-nur-für-bestimmte-rollen), deshalb sollte nur das Support-Team
  den Kanal lesen können.
- **Direktnachricht an dich**, wenn dir jemand ein Ticket **zuweist** (nicht, wenn du es dir selbst
  zuweist), und wenn der Teilnehmer auf ein Ticket **antwortet**, für das du zuständig bist – mit Auszug
  und Link.
- Der **Teilnehmer** bekommt eine Direktnachricht bei jeder **Antwort an den Nutzer**, nie bei internen
  Notizen.

Niemand bekommt eine Direktnachricht über seine eigene Aktion. Direktnachrichten gibt es nur für verknüpfte
Konten, deren Einstellung **Support / Discord** unter *Mein Konto* eingeschaltet ist
([Benachrichtigungen](../teilnehmer/konto.md#benachrichtigungen)).

## Nachrichten per E-Mail

Ist der [Mailserver](e-mail.md) eingerichtet, gehen dieselben persönlichen Nachrichten auch per Mail
(Zuweisung, Antwort des Users an dich, Antwort an den User) – Posts in einen Kanal gibt es per Mail nicht.
Dazu kommt:

- **Neue Tickets (Support-Team):** eine Mail über jedes neue Ticket an alle aktiven Konten mit Zugang zur
  Verwaltung und dem Recht `support.manage` – außer an den Autor selbst. Ab Werk **aus**; jedes
  Teammitglied schaltet es unter *Mein Konto* → [Benachrichtigungen](../teilnehmer/konto.md#benachrichtigungen)
  selbst ein.
- Mails gehen nur an bestätigte Adressen; Auszüge haben höchstens 300 Zeichen, interne Notizen gehen nie
  hinaus.
- Was verschickt wurde, steht unter Admin → E-Mail → [Nachrichten](e-mail.md#nachrichten).

## Nachrichten per Push

Ist [Web-Push](push.md) eingeschaltet, kommen dieselben Nachrichten (Zuweisung, Antworten, neue Tickets für das
Support-Team) auch auf die freigeschalteten Geräte, ab Werk **an**. Sie nennen nur Nummer und Betreff, nie den Text.

---

[Zurück zur Übersicht](../README.md)
