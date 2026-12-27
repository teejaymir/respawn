# Turnierablauf

Während eines Turniers läuft nicht immer alles glatt: Ein Ergebnis war falsch, ein Team erscheint nicht,
ein Spieler fällt aus oder der Zeitplan verrutscht. Diese Seite beschreibt alle Eingriffe der Orga.
Vorbereitung und Start stehen unter [Turniere verwalten](turniere.md), die Regeln unter
[Turniermodi](turniermodi.md).

Alle Eingriffe brauchen das Recht `tournaments.manage`. Fast überall gibt es ein Feld **Begründung**
(„optional, fürs Protokoll“) – sie erscheint im [Protokoll](#protokoll).

## Inhalt

- [Spielseite](#spielseite)
  - [Ergebnis eintragen und korrigieren](#ergebnis-eintragen-und-korrigieren)
  - [Kampflos werten](#kampflos-werten)
  - [Ergebnis zurücksetzen](#ergebnis-zurücksetzen)
  - [Hinweis je Spiel](#hinweis-je-spiel)
- [Teamseite](#teamseite)
- [Karte Turnierablauf](#karte-turnierablauf)
  - [Zeitplan verschieben](#zeitplan-verschieben)
  - [Paarungen tauschen](#paarungen-tauschen)
  - [Endzeit verschieben (Highscore)](#endzeit-verschieben-highscore)
- [Highscore-Einreichungen](#highscore-einreichungen)
- [Gefahrenzone](#gefahrenzone)
- [Protokoll](#protokoll)

## Spielseite

Im Baum, in der Gruppen- oder Rundenliste steht unter jedem Spiel **Verwalten**. Die Spielseite zeigt
oben Runde, Rundenbeginn, Teams, Status, Ergebnis, Meldung und Hinweis, darunter die Karte
**Spiel verwalten**.

![Spielseite](../bilder/admin-turnier-spiel.png)

### Ergebnis eintragen und korrigieren

1. Unter **Ergebnis eintragen** die Punkte beider Teams eingeben.
2. Optional eine Begründung angeben.
3. **Eintragen** klicken. Das Ergebnis gilt sofort als bestätigt, der Sieger rückt vor.

Ist das Spiel schon entschieden, heißen Karte und Knopf **Ergebnis korrigieren** / **Korrigieren**.
Korrigieren geht **jederzeit**, auch nach dem Turnierende.

**Rückfrage bei Folgespielen:** Ändert sich durch die Korrektur der Sieger, müssen Spiele zurückgesetzt
werden, in die das alte Team schon vorgerückt war. Die Seite fragt dann nach
(**Folgespiele zurücksetzen?** – „Der Sieger ändert sich. Dadurch werden zurückgesetzt: …“) und nennt die
betroffenen Spiele. „Ihre Ergebnisse und Meldungen gehen verloren; die Spiele sind danach wieder offen.“
Mit **Trotzdem speichern** übernimmst du die Korrektur, mit **Abbrechen** nicht. Zurückgesetzt wird nur, was die Rückfrage
nennt: Wurde inzwischen ein weiteres Folgespiel gemeldet oder entschieden, fragt die Seite mit der neuen Liste noch einmal.

**Geänderte Paarung:** Hat jemand ein anderes Spiel korrigiert oder Paarungen getauscht, während deine Spielseite offen war, können
dort jetzt andere Teams stehen. Eintragen, Kampflos werten und Zurücksetzen speichern dann nichts und nennen den Grund. Lade die
Seite neu und prüfe noch einmal.

Korrigierst du ein **Halbfinale** und ändert sich dadurch der Sieger, kann auch das **Spiel um Platz 3**
betroffen sein: Der Verlierer des Halbfinales spielt dort. Die Rückfrage nennt auch dieses Spiel, wenn es
schon ein Ergebnis hat.

In Gruppen- und Schweizer Spielen ändert eine Korrektur nur die Tabelle; bereits ausgeloste Paarungen
bleiben. Das Turnier springt automatisch zwischen „läuft“ und „beendet“, wenn sich das Finale ändert.

### Kampflos werten

Erscheint ein Team nicht, wählst du unter **Kampflos werten** den **Sieger (ohne Punkte, z. B. bei
Nichterscheinen des Gegners)** und klickst **Kampflos werten**. Das Spiel zählt als Sieg ohne
Spielergebnis.

### Ergebnis zurücksetzen

**Zurücksetzen** löscht Punkte, Sieger und Meldung – das Spiel ist danach wieder offen. Hängen
Folgespiele daran (z. B. das Spiel um Platz 3 an einem Halbfinale), fragt die Seite wie oben nach.

### Hinweis je Spiel

Unter **Hinweis** trägst du z. B. „Server 10.0.0.5, Tisch 3“ ein und klickst **Hinweis speichern**. Den
Hinweis sehen alle unter dem Spiel. Leeres Feld = Hinweis löschen.

## Teamseite

In der Teilnehmerliste der Turnier-Admin-Seite führt der Teamname (bzw. **Team verwalten**) zur Teamseite.

![Teamseite](../bilder/admin-turnier-team.png)

- **Mitglied hinzufügen** (Teamgröße > 1, solange das Team nicht vollständig ist) – unter
  **Nickname suchen** tippen und beim Treffer **Hinzufügen** klicken; ohne Team-Passwort. Zur Auswahl
  stehen dieselben Personen wie beim Tauschen, die neue Person zahlt die Kosten. Das geht auch nach dem
  Start, etwa wenn ein Team durch ein gelöschtes Konto ein Mitglied verloren hat.
- **Umbenennen** – neuen **Teamname** eingeben, **Namen speichern** (nur Teamgröße > 1).
- **Kapitän** wechseln – unter „Meldet Ergebnisse für das Team“ ein Mitglied wählen, **Kapitän speichern**.
- **Mitglied tauschen** – bei einem Mitglied unter **Tauschen gegen …** einen Ersatz wählen und
  **Tauschen**. Zur Auswahl stehen berechtigte Teilnehmer des Events (nicht gesperrt), die noch nicht im
  Turnier sind und genug freie Tokens haben. Der Ersatz zahlt die Kosten, der Alte bekommt seine Tokens zurück. Gibt es
  niemanden, steht dort „Niemand kann einspringen“.
- **Disqualifizieren** (ab dem Start): „Das Team bleibt markiert im Baum; sein aktuelles Spiel geht
  kampflos an den Gegner.“ Steht der Gegner noch nicht fest, geschieht das automatisch, sobald er ankommt.
  Ein disqualifiziertes Team kann nicht gewinnen – außer kampflos gegen ein ebenfalls disqualifiziertes Team
  (sonst bliebe ein solches Spiel nach dem Zurücksetzen für immer offen). Mit dem Häkchen **Tokens erstatten** bekommen die
  Mitglieder ihre Tokens zurück.
- **Disqualifikation aufheben** entfernt nur die Markierung; schon kampflos gewertete Spiele bleiben –
  bei Bedarf auf der Spielseite zurücksetzen.

Bei Highscore-Turnieren zeigt die Teamseite außerdem die **Einreichungen des Teams**.

## Karte Turnierablauf

Auf der Admin-Seite eines ausgelosten oder laufenden Turniers steht die Karte **Turnierablauf**. Im Status *ausgelost* (siehe [Auslosen](turniere.md#auslosen)) gehen nur **Zeitplan verschieben** und **Paarungen tauschen**; Ergebnisse, Disqualifizieren, Absagen und die nächste Schweizer Runde bzw. K.-o.-Phase gehen erst nach dem Start. Ein Hinweis zu einem Spiel ist schon im ausgelosten Turnier möglich. Die Karte **Zeitplan** (Rundenzeit, Umbauzeit, Pausen) steht dagegen unter [Zeitplan](turniere.md#zeitplan); im Status *ausgelost* lassen sich dort auch [einzelne Rundenzeiten](turniere.md#im-status-ausgelost) setzen.

![Karte Turnierablauf](../bilder/admin-turnierablauf.png)

### Zeitplan verschieben

1. Unter **Zeitplan verschieben** die Runde wählen (**Ab Runde**).
2. **Minuten** eingeben (bis ±600; negativ = früher).
3. **Verschieben** klicken.

Alle Runden ab der gewählten verschieben sich. Ab der ersten Runde verschiebt sich das ganze Turnier
samt Startzeit. Alles muss im Zeitraum des Events bleiben. Nach vorn geht es nur so weit, dass die
gewählte Runde noch nach der Runde davor beginnt – die Reihenfolge der Runden bleibt also erhalten.

Die Auswahl **Ab Runde** nennt die Zeitfenster beim Namen. Steht das **Spiel um Platz 3** gleichzeitig mit
dem Finale, heißt das letzte Zeitfenster **„Finale · Spiel um Platz 3“**. Steht es vor dem Finale, gibt es
die Fenster **„Spiel um Platz 3“** und danach **„Finale“**.

### Paarungen tauschen

Unter **Paarungen tauschen** wählst du ein **Team** und **tauschen mit** ein anderes und klickst
**Tauschen**. Die beiden Teams wechseln ihre Plätze; Meldungen der betroffenen Spiele werden verworfen.

Das geht nur im ausgelosten oder laufenden Turnier zwischen **noch nicht gespielten Spielen der ersten Runde** (auch mit
Freilosen) – sonst bleibt die Karte leer mit einem Hinweis.

Sollen die stärksten Teams gar nicht erst früh aufeinandertreffen, setzt du sie vor dem Start auf die
[Setzliste](turniere.md#setzliste) – dann bleibt Tauschen für Korrekturen.

Ist [Discord](discord.md) angebunden, bekommen die Teams der getauschten Spiele die neue Paarung als
Direktnachricht, sobald das Zeitfenster begonnen hat (siehe
[Nachrichten auf Discord](turniere.md#nachrichten-auf-discord)).

### Endzeit verschieben (Highscore)

Bei Highscore-Turnieren gibt es statt Zeitplan und Paarungen **Endzeit verschieben**: Minuten eingeben
(negativ = früher), **Verschieben**. Ein beendetes Turnier läuft wieder, wenn das neue Ende in der
Zukunft liegt.

## Highscore-Einreichungen

Bei Highscore-Turnieren zeigt die Admin-Seite die **Einreichungen** und die Bestenliste.

![Highscore verwalten](../bilder/admin-highscore.png)

Ein Team kann höchstens 3 Einträge gleichzeitig offen haben (Status „eingereicht“); danach muss die Orga
erst bestätigen oder ablehnen. **Wert eintragen** durch die Orga ist nicht begrenzt.

- **Bestätigen** – der Wert zählt für die Bestenliste.
- **Ablehnen** – der Wert zählt nicht; optional mit Begründung.
- **Zurücknehmen** – ein schon bestätigter Wert zählt wieder nicht.
- **Wert eintragen** – **Team**, **Wert** und optional **Hinweis** wählen und eintragen; der Wert gilt
  sofort als bestätigt. Das geht auch nach dem Ende, z. B. für Nachträge.

Gewertet wird der beste bestätigte Wert je Team, bei Gleichstand der früher eingereichte.

## Gefahrenzone

Unten auf der Admin-Seite des Turniers stehen die Eingriffe, die sich nicht rückgängig machen lassen.
Jeder fragt vorher nach.

- **Auslosung zurücknehmen** (nur im Status *ausgelost*, mit Begründung): „Die Auslosung zurücknehmen verwirft
  den Baum – das Turnier ist wieder in der Anmeldephase. Unvollständige Teams, die beim Auslosen entfernt
  wurden, bleiben entfernt; die Setzliste bleibt. Wer nicht mehr teilnehmen darf, wird entfernt (Kapitän: das
  ganze Team).“ Zum Zurücksetzen und Abbrechen kommt es erst nach dem Start.
- **Zurücksetzen** verwirft den Baum mit allen Ergebnissen (bei Highscore alle Einreichungen). Das
  Turnier ist wieder in der Anmeldephase; Teams, Tokens und Markierungen bleiben. Wer inzwischen nicht mehr
  teilnehmen darf (abgemeldet, Status geändert), wird entfernt und bekommt die Tokens zurück; ist es der Kapitän,
  löst sich das Team auf. Das Protokoll nennt jede Person mit dem Grund „nicht mehr teilnahmeberechtigt“.
- **Abbrechen** friert das Turnier ein: Status „abgebrochen“, der Baum bleibt sichtbar, aber Ergebnisse,
  Teams und Hinweise lassen sich nicht mehr ändern. Mit dem Häkchen **Tokens erstatten** bekommen alle
  ihre Tokens zurück.
- **Löschen** geht in der Anmeldephase, im Status *ausgelost* (alle Tokens werden erstattet) und bei abgebrochenen Turnieren. Es entfernt das Turnier mit Baum,
  Teams und Protokoll; noch nicht erstattete Tokens werden erstattet.

## Protokoll

Jede Handlung der Orga steht im **Protokoll** auf der Turnierseite: **Zeitpunkt**, **Wer**, **Was**
(ein fertiger Satz mit den Teamnamen von damals) und die Begründung. Spiel- und Teamseite zeigen nur
ihren Ausschnitt. Von den Teams steht dort nur, wenn ein Kapitän sein Amt übergibt oder eine Meldung ändert; der
Eintrag nennt dann das neue und das vorige Ergebnis. Automatische Ereignisse wie das Ende eines Highscore-Turniers stehen dort als
„automatisch“. Austragungen durch Status-Änderungen im Event stehen nicht im Protokoll.

Neben den Eingriffen am Spiel stehen dort auch die Schritte des Turniers: **Zeitplan geändert** (Rundenzeit
und Umbauzeit), **Rundenzeiten einzeln gesetzt** (siehe [Zeitplan](turniere.md#im-status-ausgelost)), **Pause hinzugefügt** bzw. **entfernt**, **Turnier ausgelost**, **Auslosung zurückgenommen**
und **Turnier gestartet** (aus dem ausgelosten Turnier ohne Setzliste; die Setzliste steht beim Auslosen).
Ist bei einem ausgelosten Turnier die Startzeit vorbei, zeigt die Admin-Seite oben: „Die Startzeit ist vorbei –
das Turnier ist noch nicht gestartet.“

Protokoll und Einreichungen zeigen höchstens die neuesten **1000** Einträge; gibt es mehr, steht darunter
ein Hinweis. Bei den Einreichungen eines Highscore-Turniers kommen die offenen immer zuerst. Die
Bestenliste rechnet trotzdem mit allen bestätigten Werten.

![Protokoll](../bilder/admin-turnier-protokoll.png)

---

[Zurück zur Übersicht](../README.md)
