# Discord

Respawn kann optional einen **Discord-Bot** betreiben. Er holt verknüpfte Teilnehmer auf euren
Discord-Server, gibt ihnen dort die Rollen, die zu ihren Respawn-Rollen passen, und schreibt ihnen, wenn ihr
Turnier beginnt oder ihr nächstes Spiel ansteht. Diese Seite zeigt, was du im Discord Developer Portal
vorbereitest und wie die Anbindung im Betrieb arbeitet. Die Bedienung von Admin → Discord im Detail steht
unter [Discord (Orga)](../orga/discord.md).

## Inhalt

- [Was die Anbindung macht](#was-die-anbindung-macht)
- [Voraussetzungen](#voraussetzungen)
- [Im Developer Portal](#im-developer-portal)
- [Einrichtung in Respawn](#einrichtung-in-respawn)
- [Rechte des Bots](#rechte-des-bots)
- [Server Members Intent](#server-members-intent)
- [Im Betrieb](#im-betrieb)
- [Ohne Internet](#ohne-internet)
- [Fehlersuche](#fehlersuche)

## Was die Anbindung macht

- **Verknüpfen:** Teilnehmer verbinden unter *Mein Konto* ihr Konto mit Discord (Anmeldung bei Discord
  per OAuth2). Respawn holt sie dabei automatisch auf den Discord-Server.
- **Rollen und Nicknames:** Für jede Respawn-Rolle lässt sich eine Discord-Rolle festlegen. Respawn ist
  **führend**: Wer die Respawn-Rolle hat, bekommt die Discord-Rolle; wer sie nicht hat, verliert sie – auch
  wenn sie jemand in Discord von Hand vergeben hat. Rollen, die keiner Respawn-Rolle zugeordnet sind, fasst
  der Bot nie an. Auf Wunsch wird der Server-Nickname gleich dem Respawn-Nickname.
- **Turnier-Nachrichten:** Direktnachrichten an die Teams, wenn ihr Turnier beginnt, wenn ihr nächstes
  Spiel ansteht und wenn der Kapitän das Team auflöst, jemanden entfernt oder sein Amt übergibt, und eine
  Ankündigung des Turnierstarts in einem Kanal.
- **Ticket-Nachrichten:** Posts zu neuen Tickets und Antworten der Teilnehmer in einem Ticket-Kanal (auf
  Wunsch mit Erwähnung einer Rolle), Direktnachrichten an Zuständige und Ticket-Autoren
  ([Support](../orga/support.md#nachrichten-auf-discord)). Ob jemand Direktnachrichten bekommt, stellt er unter
  *Mein Konto* → **Benachrichtigungen** selbst ein.
- **News-Posts:** Jede neu veröffentlichte News wird in einem News-Kanal angekündigt (auf Wunsch mit
  Erwähnung einer Rolle; [News](../orga/news.md#bei-veröffentlichung-benachrichtigen)).
- **Online:** Der Bot hält eine Dauerverbindung zu Discord (Gateway). Tritt jemand dem Server bei oder
  ändert jemand in Discord eine zugeordnete Rolle, korrigiert Respawn das sofort.
- **Bot-Token und Client Secret** werden verschlüsselt in der Datenbank abgelegt (AES-256-GCM, Schlüssel
  `APP_SECRET_KEY`) und nie wieder im Browser angezeigt. Wird der Schlüssel geändert, lassen sie sich nicht mehr
  lesen; Admin → Discord weist darauf hin – dann Bot-Token (Schritt 1) und Client Secret (Schritt 4) neu
  eintragen.

Es gibt **keine Umgebungsvariablen** für Discord – alles wird unter **Admin → Discord** eingerichtet.

## Voraussetzungen

- **Internet** auf dem Respawn-Server, auch während der Lanparty (siehe [Ohne Internet](#ohne-internet)).
- Der Schlüssel `APP_SECRET_KEY` in der `.env` (siehe [Konfiguration](konfiguration.md)). Ohne ihn lassen
  sich Bot-Token und Client Secret nicht speichern; Admin → Discord zeigt dann einen Hinweis.
- Ein Discord-Server, auf dem du Rollen verwalten darfst.
- **Ein Bot je Respawn-Instanz.** Test- oder Entwicklungssysteme brauchen einen eigenen Bot (und am besten
  einen eigenen Test-Server). Zwei Instanzen mit demselben Bot würden sich gegenseitig die Rollen
  korrigieren.

## Im Developer Portal

Nur das, was Discord nicht über seine Schnittstelle anbietet, passiert im
[Discord Developer Portal](https://discord.com/developers/applications). Respawn zeigt dir in jedem Schritt,
was es braucht:

1. **New Application** anlegen, Name z. B. „Respawn LAN“.
2. Unter **Bot** auf **Reset Token** klicken und das **Token** kopieren – es kommt in Schritt 1 unter
   Admin → Discord.
3. Unter **OAuth2** das **Client Secret** kopieren (ggf. **Reset Secret**) – es kommt in Schritt 4.
4. Unter **OAuth2 → Redirects** die **Weiterleitungsadresse** eintragen, die Respawn in Schritt 4 zum
   Kopieren anzeigt (`https://<deine-adresse>/account/discord/callback`), und speichern.

Application ID, Bot-Name, die Liste deiner Server und Kanäle holt Respawn selbst. Den Server Members Intent
schaltet Respawn über einen Knopf ein (siehe unten).

## Einrichtung in Respawn

![Admin → Discord mit Prüfliste](../bilder/admin-discord.png)

Unter **Admin → Discord** (Recht `discord.manage`; Bot, Server, Login und Optionen ändern nur Administratoren) geht die Einrichtung in sieben
Schritten; oben prüft eine **Prüfliste** alles, was sich bei Discord prüfen lässt.

1. **Bot-Token** einfügen, **Prüfen und speichern**.
2. **Server Members Intent** – in der Prüfliste **Einschalten** klicken, falls er aus ist.
3. **Bot einladen** (öffnet Discord mit genau den nötigen Rechten), Server wählen, diese Seite neu laden
   und den **Server** aus der Liste wählen.
4. **Anmeldung mit Discord:** die **Adresse von Respawn** prüfen – sie steht unter **Admin → Darstellung**
   (so, wie Teilnehmer Respawn im Browser öffnen) –, die **Weiterleitungsadresse** ins Developer Portal kopieren, **Client Secret**
   einfügen, **Prüfen und speichern**.
5. **Ankündigungen und Tickets:** Kanal für den Turnierstart, Kanäle für Tickets und News, die dort erwähnten
   Rollen und die Schalter für Nickname und Nachrichten.
6. **Rollen:** Respawn-Rollen den Discord-Rollen zuordnen.
7. **Aktivieren:** **Einschalten**. Erst jetzt verbindet sich der Bot, gleicht Rollen ab und verschickt
   Nachrichten.

Danach in Discord unter **Servereinstellungen → Rollen** die Rolle des Bots **über alle Rollen ziehen**, die
Respawn vergeben soll (siehe nächster Abschnitt). Einzelheiten zu jedem Schritt stehen unter
[Discord (Orga)](../orga/discord.md).

## Rechte des Bots

Der Einladungslink fragt genau diese Rechte an:

| Recht | Wofür |
|---|---|
| Rollen verwalten | zugeordnete Rollen vergeben und entfernen |
| Spitznamen verwalten | Server-Nickname = Respawn-Nickname |
| Einladung erstellen | verknüpfte Konten auf den Server holen; die dauerhafte Einladung des [Discord-Banners](../orga/discord.md#discord-banner) |
| Kanäle ansehen | Ankündigungs-, Ticket- und News-Kanal finden |
| Nachrichten senden | Ankündigung des Turnierstarts, Ticket- und News-Posts |
| Links einbetten | Link zum Turnierbaum, Ticket bzw. zur News im Post |

Im **Ankündigungskanal**, im **Ticket-Kanal** und im **News-Kanal** braucht der Bot **Kanäle ansehen**, **Nachrichten senden**
und **Links einbetten** – auch wenn der Kanal nur für das Support-Team sichtbar ist (Kanalberechtigungen für
die Rolle des Bots setzen). Die Prüfliste meldet fehlende Rechte je Kanal („Ticket-Kanal beschreibbar“, „News-Kanal beschreibbar“).

Im **Kanal für die Einladung** des Discord-Banners braucht der Bot **Kanäle ansehen** und **Einladung
erstellen** (Prüfliste: „Einladung im Banner-Kanal möglich“). Hat der Server eine Vanity-URL, braucht Respawn
den Kanal nicht.

**Erwähnte Rolle:** Damit Discord die in Ticket- und News-Posts erwähnte Rolle wirklich benachrichtigt, muss die Rolle
erwähnbar sein („Allen erlauben, diese Rolle zu @erwähnen“) oder der Bot das Recht **Alle Rollen erwähnen**
haben. Der Einladungslink fragt dieses Recht nicht an; sonst zeigt die Prüfliste eine Warnung. Respawn
erwähnt nur genau diese Rolle, nie @everyone.

**Rangfolge der Rollen:** Discord lässt einen Bot nur Rollen vergeben, die **unter seiner eigenen
höchsten Rolle** stehen, und nur Mitglieder umbenennen, deren höchste Rolle unter seiner steht. Steht eine
zugeordnete Rolle darüber, meldet das die Prüfliste („Bot-Rolle über den zugeordneten Rollen“) und die
Zuordnung zeigt einen Hinweis. Den Server-Eigentümer kann kein Bot umbenennen.

## Server Members Intent

Damit der Bot die Mitglieder des Servers sieht und über Beitritte und Rollenänderungen informiert wird,
braucht er den **Server Members Intent**. Ist er aus, zeigt die Prüfliste den Knopf **Einschalten** –
Respawn schaltet ihn dann über die Schnittstelle von Discord ein, ohne Umweg über das Developer Portal.
Bots auf 100 oder mehr Servern brauchen dafür eine Verifizierung bei Discord; dann bleibt nur der Schalter
im Developer Portal unter **Bot**.

## Im Betrieb

- **Gateway:** Solange die Anbindung eingeschaltet ist, hält Respawn den Bot online. Bricht die
  Verbindung ab, verbindet es sich selbst neu (mit wachsender Pause bis zu einer Minute). Den Stand zeigt
  die Prüfliste unter „Bot online (Gateway verbunden)“. Zwei Fehler beendet Discord endgültig:
  **4004** (Bot-Token ungültig – neues Token in Schritt 1) und **4014** (Server Members Intent nicht
  freigeschaltet – in der Prüfliste **Einschalten**, danach verbindet sich der Bot von selbst). Nach jedem Speichern unter
  Admin → Discord versucht es Respawn erneut.
- **Rollen und Nicknames:** Abgleich sofort nach jeder Änderung in Respawn (Rollen, Sperre, Nickname,
  Verknüpfung) und zusätzlich **alle 10 Minuten** für alle Mitglieder des Servers (erster Lauf eine Minute
  nach dem Start), außerdem nach dem Verbinden des Bots, nach dem Speichern der Einstellungen oder der
  Zuordnung und über **Jetzt abgleichen**. Der volle Lauf holt nach, was Einzelabgleiche verpasst haben.
  Läuft gerade ein voller Lauf, wartet das Speichern einer Änderung (Rollen, Sperre, Nickname, Verknüpfung)
  nicht auf ihn: Die Änderung wird vorgemerkt und am Ende des Laufs übertragen.
  Meldet Discord zu einem einzelnen Mitglied einen Fehler, gleicht Respawn die anderen trotzdem ab und nennt das eine bei den Problemen. Nur
  wenn Discord gar nicht antwortet, Respawn bremst oder das Bot-Token nicht mehr annimmt, endet der Lauf.
- **Turnierstart und nächstes Spiel:** Respawn schaut **jede Minute** nach, welche Turniere begonnen haben und welche
  Spiele anstehen, und versendet die Warteschlange (höchstens 50 Nachrichten je Kanal und Durchlauf).
  Scheitert der Versand an Discord oder am Netz, folgen weitere Versuche nach 1, 2, 5 und dann alle
  10 Minuten. Was nach **2 Stunden** nicht versendet ist, wird verworfen – eine Nachricht zu einem längst
  gespielten Spiel hilft niemandem. Gesendete und verworfene Einträge löscht Respawn nach **7 Tagen**.
- **Tickets, News und Änderungen am Team:** Der Versand startet **sofort**, ohne auf die nächste Minute zu warten
  (eine geplante News findet der Lauf jede Minute). Wiederholungen wie oben; was nach **24 Stunden** nicht versendet
  ist, wird verworfen.
- Beim Einschalten der Anbindung oder einer Nachrichtenart gilt alles, was gerade läuft, als schon
  angekündigt – mitten im Event gibt es keine Flut alter Nachrichten.
- **Log:** Probleme mit Discord stehen als Warnung im Log (`discord …`), Token und Secrets nie.

## Ohne Internet

Respawn selbst läuft ohne Internet weiter. Fällt die Verbindung zu Discord aus:

- Der Bot geht offline; Respawn verbindet sich neu, sobald das Netz wieder da ist.
- Rollen und Nicknames ändern sich in Discord erst wieder, wenn Discord erreichbar ist – der Lauf alle
  10 Minuten holt dann alles nach.
- Nachrichten bleiben in der Warteschlange und werden nachgeschickt; Turnierstart und nächstes Spiel verfallen nach
  2 Stunden, alle übrigen nach 24 Stunden.
- **Mit Discord verknüpfen** klappt nicht (Teilnehmer sehen „Discord ist gerade nicht erreichbar“).
- Das [Discord-Banner](../orga/discord.md#discord-banner) in der Seitenleiste bleibt mit dem letzten Stand
  stehen, Zahlen und Icon aktualisieren sich erst wieder, wenn Discord erreichbar ist. Icon und Banner lädt
  der **Server** von Discords CDN (`cdn.discordapp.com`) und liefert sie selbst aus – die Besucher im LAN
  brauchen dafür kein Internet. Ohne Internet seit dem Start gibt es noch keine Karte.

Siehe auch [LAN-Betrieb](lan-betrieb.md).

## Fehlersuche

Erster Blick immer auf die **Prüfliste** unter Admin → Discord: Jeder Punkt ist ✓, ✗ mit Hinweis oder
„nicht prüfbar“, wenn Discord gerade nicht antwortet.

| Punkt in der Prüfliste | Wenn ✗ |
|---|---|
| Bot-Token gültig | Token im Developer Portal neu erzeugen, in Schritt 1 speichern |
| Server Members Intent an | **Einschalten** klicken |
| Bot auf dem gewählten Server | Bot über Schritt 3 neu einladen |
| Rechte des Bots vollständig | fehlende Rechte stehen dabei; neu einladen oder der Bot-Rolle geben |
| Bot-Rolle über den zugeordneten Rollen | Bot-Rolle in Discord über die genannten Rollen ziehen |
| Client Secret gültig | Secret im Developer Portal neu erzeugen, in Schritt 4 speichern |
| Weiterleitungsadresse eingetragen | Adresse aus Schritt 4 unter **OAuth2 → Redirects** eintragen; liefert Discord die Liste nicht, steht hier „nicht prüfbar“ |
| Ankündigungskanal beschreibbar | Kanalrechte des Bots anpassen oder anderen Kanal wählen |
| Bot online (Gateway verbunden) | Code 4004/4014 siehe [Im Betrieb](#im-betrieb) |

Weitere Hinweise:

- **Rollen kommen nicht an:** Unter Admin → Discord → **Abgleich** stehen nach einem Lauf die Zähler und
  Probleme (z. B. Rolle über der Bot-Rolle). „… konnte nicht vollständig abgeglichen werden“ heißt, dass Discord selbst einen Fehler gemeldet hat: Der
  nächste Lauf versucht es wieder, Status und Fehlercode stehen im Log.
- **Eine Rolle bleibt nach dem Ändern der Zuordnung an Mitgliedern hängen:** Eine Discord-Rolle ohne Zuordnung nimmt Respawn einmal allen weg, danach fasst
  es sie nicht mehr an. Scheitert das bei einem Mitglied, steht `discord sync: removing an unmapped role failed` im Log, mit den Nummern von Mitglied und Rolle. Bricht es
  ganz ab, steht dort `discord sync: stopped removing unmapped roles, some members may still have them` mit den Nummern der Rollen. Nimm die Rolle dann in
  Discord von Hand weg, oder ordne sie in Respawn noch einmal zu, speichere, entferne die Zuordnung und speichere wieder.
- **Nachrichten kommen nicht an:** Admin → Discord → **Gesendete und wartende Nachrichten** zeigt den Grund
  je Nachricht (siehe [Nachrichten](../orga/discord.md#nachrichten)).
- **Neues Token:** Ein neues Token derselben Anwendung ändert sonst nichts. Gehört es zu einer **anderen
  Anwendung**, setzt Respawn Client Secret, Server, Kanäle, erwähnte Rolle, Rollen-Zuordnung und die Einladung
  des Banners zurück (siehe [Die Schritte](../orga/discord.md#die-schritte)).

---

[Zurück zur Übersicht](../README.md)
