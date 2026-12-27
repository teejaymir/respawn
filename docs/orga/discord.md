# Discord

Unter **Admin → Discord** richtest du den Discord-Bot ein, ordnest Respawn-Rollen Discord-Rollen zu und
siehst, welche Turnier-, Ticket- und News-Nachrichten verschickt wurden. Was du vorher im Discord Developer Portal anlegst und
wie die Anbindung im Betrieb arbeitet, steht unter [Discord (Betrieb)](../betrieb/discord.md). Was
Teilnehmer sehen, steht unter [Discord verknüpfen](../teilnehmer/konto.md#discord-verknüpfen).

## Inhalt

- [Recht](#recht)
- [Prüfliste](#prüfliste)
- [Die Schritte](#die-schritte)
- [Rollen zuordnen](#rollen-zuordnen)
- [Respawn ist führend](#respawn-ist-führend)
- [Nickname](#nickname)
- [Discord-Banner](#discord-banner)
- [Abgleich](#abgleich)
- [Nachrichten](#nachrichten)
- [Verknüpfungen in der Nutzerverwaltung](#verknüpfungen-in-der-nutzerverwaltung)

## Recht

Die ganze Seite braucht das Recht **Discord-Anbindung verwalten** (`discord.manage`). Es ist keiner Rolle
zugewiesen – Administratoren haben es automatisch. Wer Rollen zuordnet, bestimmt Rechte in Discord; gib das
Recht deshalb nur Personen, denen du auch den Discord-Server anvertraust.

**Bot-Token, Server, Client Secret und Kanäle (Schritte 1, 3, 4 und 5) ändern nur Administratoren:** Auf einem
anderen Server oder in einem anderen Kanal könnte jemand Betreff und Autor der Support-Tickets mitlesen. Wer nur das
Recht hat, sieht diese Schritte gesperrt. Alles Übrige geht weiter: Prüfliste, Intent einschalten, Rollen zuordnen,
ein- und ausschalten, Discord-Banner und Abgleich. Jede Änderung auf dieser Seite und jeder von Hand gestartete
Abgleich steht mit dem Konto, von dem sie kommen, im Log des Servers.

## Prüfliste

![Admin → Discord mit Prüfliste](../bilder/admin-discord.png)

Oben auf der Seite fragt Respawn bei Discord nach, ob alles passt. Jeder Punkt steht auf ✓ (in Ordnung),
✗ (Problem, mit Hinweis, was zu tun ist), **?** (Discord antwortet gerade nicht) oder – (kommt erst nach einem
früheren Schritt dran):

- Bot-Token gültig (mit dem Namen des Bots)
- Server Members Intent an – sonst steht hier der Knopf **Einschalten**
- Bot auf dem gewählten Server
- Rechte des Bots vollständig (fehlende Rechte einzeln)
- Bot-Rolle über den zugeordneten Rollen (welche Rollen der Bot nicht vergeben kann)
- Client Secret gültig
- Weiterleitungsadresse im Developer Portal eingetragen
- Ankündigungskanal beschreibbar
- Ticket-Kanal beschreibbar (nur, wenn in Schritt 5 ein Kanal für Tickets gewählt ist)
- News-Kanal beschreibbar (nur, wenn in Schritt 5 ein Kanal für News gewählt ist)
- Einladung im Banner-Kanal möglich (nur bei eingeschaltetem [Discord-Banner](#discord-banner) mit gewähltem
  Kanal) – ✗, wenn der Bot dort **Kanal ansehen** oder **Einladung erstellen** nicht hat oder den Kanal
  nicht mehr gibt
- Erwähnte Rolle wird benachrichtigt (nur mit gewählter Rolle) – ✗, wenn es die Rolle nicht mehr gibt; eine
  **Warnung**, wenn die Rolle in Discord nicht erwähnbar ist und der Bot nicht das Recht **Alle Rollen
  erwähnen** hat: Die Posts erscheinen dann, aber niemand wird benachrichtigt. Abhilfe: in Discord bei der
  Rolle „Allen erlauben, diese Rolle zu @erwähnen“ einschalten oder dem Bot das Recht geben.
- Bot online (Gateway verbunden) – mit „Verbunden seit …“ oder dem Grund der Trennung

Die Prüfliste wird bei jedem Aufruf der Seite neu geladen. Nach einer Änderung in Discord einfach die Seite
neu laden.

## Die Schritte

Jeder Schritt ist eine eigene Karte mit eigenem **Speichern**; ein Schritt wird erst nutzbar, wenn die
Schritte davor erledigt sind („Erst nach Schritt 1 möglich.“).

1. **Bot-Token** – das Token aus dem Developer Portal einfügen, **Prüfen und speichern**. Respawn fragt bei
   Discord nach und übernimmt Bot-Namen und Application ID. Danach steht dort nur „gesetzt – Bot: …“; das
   Feld bleibt leer und wird nur ausgefüllt, um das Token zu ersetzen. Gehört ein neues Token zu einer
   **anderen Anwendung**, setzt Respawn Client Secret, Server, Kanäle, erwähnte Rolle, Rollen-Zuordnung und die
   Einladung des [Discord-Banners](#discord-banner) samt ihrem Kanal zurück – sie gehörten zur alten Anwendung.
2. **Server Members Intent** – wird über die Prüfliste eingeschaltet (Knopf **Einschalten**).
3. **Bot einladen und Server wählen** – **Bot einladen** öffnet Discord in einem neuen Tab. Dort den Server
   wählen und bestätigen, dann diese Seite neu laden und unter **Server** den Server aus der Liste wählen.
   Wählst du später einen **anderen Server**, setzt Respawn die Kanäle und die erwähnte Rolle (Schritt 5),
   die Rollen-Zuordnung (Schritt 6) und die Einladung des [Discord-Banners](#discord-banner) samt ihrem Kanal
   zurück, weil sie zum alten Server gehören. Auf dem alten Server behalten die Mitglieder die Rollen, die Respawn
   ihnen gegeben hat – dort räumst du bei Bedarf in Discord selbst auf.
4. **Anmeldung mit Discord** – zeigt die **Adresse von Respawn** an; sie wird unter
   [Darstellung](darstellung.md#öffentliche-adresse) gepflegt, ebenfalls nur von Administratoren. Darunter die **Weiterleitungsadresse** mit
   **Kopieren**-Knopf zum Eintragen im Developer Portal und das **Client Secret**. Ein leeres Secret-Feld
   behält das gespeicherte.

   ![Schritt 4 mit der Adresse aus der Darstellung](../bilder/admin-discord-schritt-4.png)

5. **Ankündigungen und Tickets** (auch für News) – **Kanal für den Turnierstart** (Text- oder Ankündigungskanal, in dem der
   Bot schreiben darf, oder „keine Ankündigung“) und drei Schalter:
   - **Server-Nickname = Respawn-Nickname** (siehe [Nickname](#nickname)),
   - **Direktnachricht an die Teams, wenn ihr Turnier beginnt**,
   - **Direktnachricht, wenn das nächste Spiel ansteht**.

   Darunter der Abschnitt **Support-Tickets** (siehe [Support](support.md#nachrichten-auf-discord)):
   - **Kanal für Tickets** – hier postet der Bot neue Tickets und Antworten der Teilnehmer, oder „keine Posts
     zu Tickets“. Der Post nennt Nummer, Betreff, Kategorie, Event und Autor, nie den Text – am besten ein
     Kanal nur für das Support-Team.
   - **Erwähnte Rolle** – diese Discord-Rolle wird in jedem Ticket-Post erwähnt (sonst niemand, auch nicht
     @everyone), oder „keine Erwähnung“.
   - **Neue Tickets im Kanal**, **Antworten der User im Kanal** und **Direktnachrichten zu Tickets** (an den
     Zuständigen bei Zuweisung und Antwort, an den Autor bei einer Antwort des Teams).

   ![Schritt 5: Ankündigungen, Tickets und News](../bilder/admin-discord-tickets.png)

   Darunter der Abschnitt **News** (siehe [News](news.md#bei-veröffentlichung-benachrichtigen)) mit diesen Einstellungen:
   - **Kanal für News** – hier postet der Bot jede neu veröffentlichte News, oder „keine Posts zu News“. Der
     Post zeigt Titel, einen Auszug (bis 300 Zeichen) und den Link zur News. Der Link braucht die **öffentliche
     Adresse** unter [Admin → Darstellung](darstellung.md); ohne sie wartet der Post.
   - **Erwähnte Rolle** – diese Discord-Rolle wird in jedem News-Post erwähnt (sonst niemand), oder „keine
     Erwähnung“.
   - **Neue News im Kanal** – Schalter, voreingestellt an. Pro Mitglied lässt sich der Kanalpost nicht
     abschalten. Schaltest du ihn von aus auf an, werden alte News nicht nachgeholt; es zählt, was ab dann
     erscheint. Ob eine einzelne News angekündigt wird, entscheidet der Schalter im News-Editor.
6. **Rollen** – siehe [Rollen zuordnen](#rollen-zuordnen).
7. **Aktivieren** – **Einschalten** bzw. **Ausschalten**. Solange noch etwas fehlt, steht dort, was („Zum
   Einschalten fehlt noch: …“).

Ausgeschaltet passiert in Discord gar nichts mehr: Rollen und Nicknames bleiben, wie sie sind, der Bot geht
offline, es werden keine Nachrichten verschickt, und unter *Mein Konto* verschwindet der Abschnitt
„Discord“. Die Einrichtung bleibt gespeichert.

## Rollen zuordnen

![Schritt 6: Rollen](../bilder/admin-discord-rollen.png)

Für jede Respawn-Rolle wählst du eine **Discord-Rolle** oder **nicht übertragen** und klickst
**Speichern**. Angeboten werden alle Rollen des Servers außer @everyone und Rollen von Integrationen (z. B.
die Rolle des Bots selbst). Mehrere Respawn-Rollen dürfen auf dieselbe Discord-Rolle zeigen.

- **In Discord anlegen** (bei Rollen ohne Zuordnung): legt in Discord eine Rolle mit dem Namen der
  Respawn-Rolle an und ordnet sie gleich zu. Die neue Rolle steht ganz unten und hat keine Rechte – Farbe
  und Rechte stellst du in Discord ein.
- Hinweis **„Steht über der Bot-Rolle – der Bot kann sie nicht vergeben.“**: In Discord unter
  **Servereinstellungen → Rollen** die Rolle des Bots darüber ziehen.
- Hinweis **„Rolle mit Verwaltungsrechten …“** (rot): Die Discord-Rolle ist Administrator oder darf mindestens
  eins davon: Server, Rollen, Kanäle, Nachrichten, Threads, Webhooks, Emojis oder Nicknames verwalten, Mitglieder
  kicken, bannen oder in den Timeout setzen. Nicht dazu zählen „@everyone erwähnen“ und die Rechte in
  Sprachkanälen (stummschalten, verschieben). Wer in Respawn diese Respawn-Rolle vergeben darf, vergibt
  damit auch diese Rechte in Discord. Deshalb dürfen solche Discord-Rollen nur **Administratoren** neu
  zuordnen. Wer Admin → Discord nur über das Recht `discord.manage` erreicht, sieht sie in der Auswahl
  ausgegraut mit „(nur Administratoren)“; eine bestehende Zuordnung bleibt beim Speichern erhalten und darf
  auch entfernt werden.
- Hinweis **„Die gespeicherte Discord-Rolle gibt es nicht mehr“**: Die Rolle wurde in Discord gelöscht –
  bitte neu wählen.

Wird eine Zuordnung geändert oder entfernt oder eine Respawn-Rolle gelöscht, nimmt Respawn die bisherige
Discord-Rolle **allen** weg, die sie haben – sie gehörte ja Respawn.

## Respawn ist führend

Für **zugeordnete** Discord-Rollen entscheidet nur Respawn, wer sie hat:

- Wer sein Konto verknüpft hat, aktiv ist und die Respawn-Rolle hat, bekommt die Discord-Rolle.
- Alle anderen auf dem Server verlieren sie – auch wer sie in Discord von Hand bekommen hat und auch
  Mitglieder, die gar nicht mit Respawn verknüpft sind. Ein **gesperrtes** Konto verliert alle zugeordneten
  Rollen.
- Wer in Discord eine zugeordnete Rolle vergibt oder entfernt, sieht sie sofort wieder verschwinden bzw.
  zurückkommen.

**Nicht zugeordnete** Rollen fasst der Bot nie an. Rollen, die ihr nur in Discord pflegen wollt (z. B.
„Streamer“), ordnet ihr einfach keiner Respawn-Rolle zu.

Rollen vergibst du also weiter unter **Admin → Nutzer**; Discord folgt (siehe
[Nutzer und Rollen](nutzer-und-rollen.md#rollen-in-discord)).

## Nickname

Mit **Server-Nickname = Respawn-Nickname** heißen verknüpfte Mitglieder auf dem Server so wie in Respawn.
Discord erlaubt 32 Zeichen, längere Nicknames werden gekürzt. Ändert jemand seinen Nickname in Respawn,
ändert er sich auch in Discord; einen anderen Server-Nickname setzt Respawn zurück. Beim Lösen der
Verknüpfung und beim Sperren wird der Server-Nickname entfernt. Mitglieder ohne Verknüpfung und den
Eigentümer des Servers lässt der Bot in Ruhe.

**Bekannte Grenze:** Beim Lösen oder Umverknüpfen entfernt Respawn den Server-Nickname des bisherigen
Discord-Kontos genau einmal. Klappt das nicht (Discord gerade nicht erreichbar oder die Anbindung aus),
bleibt der Respawn-Nickname an diesem Konto stehen – der Abgleich holt nur die Rollen nach, weil Respawn das
alte Konto danach nicht mehr kennt. Den Nickname dann in Discord von Hand zurücksetzen.

## Discord-Banner

Unter Schritt 7 steht die Karte **Discord-Banner**. Eingeschaltet erscheint in der Seitenleiste der
öffentlichen Seiten, **über den Sponsoren**, eine Karte mit dem Discord-Server: oben das Discord-Logo oder das
Banner des Servers, darunter Name, Icon, Mitgliederzahl, wie viele gerade online sind, und ein Knopf – alles
mittig ausgerichtet. Die Karte sieht aus wie Discord selbst – dunkelgrauer Grund und ein blauer Knopf. Auf
Admin- und Verwaltungsseiten und auf den Anmelde- und Fehlerseiten erscheint die Karte nicht, genau wie die
Sponsoren.

![Die Karte in der Seitenleiste, über den Sponsoren](../bilder/discord-banner.png)

Alles holt der Bot von Discord – du trägst nur drei Dinge ein:

- **Discord-Banner in der Seitenleiste zeigen** – der Schalter. Die Karte erscheint nur, solange auch die
  Anbindung (Schritt 7) eingeschaltet ist.
- **Oben auf der Karte** – was ganz oben steht, eine von drei Möglichkeiten:
  - **Weißes Logo** (Standard): das Discord-Logo in Weiß, mittig auf dem Grau der Karte
  - **Blaues Logo**: das Discord-Logo in Blau, mittig auf dem Grau der Karte
  - **Server-Banner**: das Banner-Bild deines Servers statt eines Logos

  Ein Server hat erst ab **Boost-Stufe 2** ein Banner. Hat deiner keins, zeigt die Karte auch bei „Server-Banner“
  das weiße Logo, damit oben nie eine leere Fläche steht; die Karte sagt dir das unter Status. Die Wahl gilt
  sofort nach dem Speichern.
- **Kanal für die Einladung** – in diesem Kanal legt der Bot eine **dauerhafte Einladung** an (sie läuft nie
  ab) und merkt sie sich, sodass nicht bei jedem Lauf eine neue entsteht. Der Bot braucht dort **Kanal
  ansehen** und **Einladung erstellen**; die Prüfliste sagt, wenn ein Recht fehlt. Hat der Server eine eigene
  Einladungs-Adresse (Vanity-URL, `discord.gg/name`), nimmt Respawn die und legt keine Einladung an. Wird die
  Einladung in Discord gelöscht, legt der Bot beim nächsten Lauf eine neue an. Ohne Kanal und ohne
  Vanity-URL zeigt die Karte Gästen keinen Knopf (die Karte sagt dir das unter Status). Nach dem Wechsel auf
  einen anderen Server wählst du den Kanal neu. Der Bot legt nur in Kanälen des gewählten Servers Einladungen an.

Der **Knopf** hängt vom Besucher ab:

| Besucher | Knopf |
|---|---|
| nicht angemeldet | **Discord beitreten** – öffnet die Einladung in einem neuen Tab |
| angemeldet, noch nicht mit Discord verknüpft | **Mit Discord verknüpfen** – wie unter [Mein Konto](../teilnehmer/konto.md#discord-verknüpfen): Das Konto kommt von selbst auf den Server und bekommt seine Rollen |
| verknüpft und auf dem Server | **Server öffnen** – öffnet den Server in Discord |
| verknüpft, aber nicht (mehr) auf dem Server | **Erneut verknüpfen** – holt das Konto wieder auf den Server |
| Administrator, der ein Konto übernommen hat | wie ein Gast: **Discord beitreten** (Verknüpfen ist während einer Übernahme gesperrt) |

![Karte Discord-Banner unter Admin → Discord](../bilder/admin-discord-banner.png)

Unter dem Formular stehen der **Status** (wird angezeigt / ausgeschaltet / wartet auf die Anbindung), Server,
Mitglieder, Einladung und der **Stand** der letzten Aktualisierung sowie eine **Vorschau für Gäste**.
Respawn lädt die Karte alle 10 Minuten neu und sofort nach jedem Speichern unter Admin → Discord; die
Zahlen sind deshalb ungefähr (Discord liefert sie selbst nur ungefähr). Ist Discord gerade nicht erreichbar,
bleibt der letzte Stand sichtbar und der Status sagt es. Sieht der Bot den Server nicht mehr, verschwindet
die Karte.

Icon und Banner lädt Respawn einmal von Discord und liefert sie dann selbst aus: Besucher verbinden sich
nicht mit Discord, und beim Wechsel des Icons in Discord zieht Respawn das neue nach. Auch die Discord-Logos
liegen bei Respawn. Deshalb ist die Karte kein eingebettetes Discord-Widget (iframe): Ein Widget lädt bei jedem Aufruf
Inhalte von discord.com, und Discord sähe die IP-Adresse jedes Besuchers.

## Abgleich

Bei eingeschalteter Anbindung steht unter Schritt 7 die Karte **Abgleich**. Respawn gleicht nach jeder
Änderung ab und zusätzlich alle 10 Minuten für alle Mitglieder des Servers. **Jetzt abgleichen** startet
den vollen Lauf sofort. Danach stehen dort **Mitglieder geprüft**, **Rollen vergeben**, **Rollen entfernt**,
**Nicknames geändert** und eventuelle **Probleme** (z. B. eine Rolle, die der Bot nicht vergeben darf). Steht dort zu einem Mitglied, dass es
„nicht vollständig abgeglichen“ werden konnte, hat Discord einen Fehler gemeldet. Alle anderen sind abgeglichen, und der nächste Lauf versucht es bei diesem wieder.
Bleibt es über mehrere Läufe dabei, steht der Grund im Log des Servers.

## Nachrichten

![Discord-Nachrichten](../bilder/admin-discord-nachrichten.png)

Die Karte **Nachrichten** führt zu **Gesendete und wartende Nachrichten** (Admin → Discord →
Nachrichten). Oben stehen die Zähler **Wartend**, **Gesendet (24 Std.)** und **Verworfen (24 Std.)**,
darunter die letzten 50 Nachrichten mit **Zeit**, **Art** (Turnierstart, Nächstes Spiel, Turnierstart im
Kanal, Team aufgelöst, Aus Team entfernt, Neuer Kapitän, Neues Ticket im Kanal, Antwort des Users im Kanal, Neue News im Kanal, Ticket zugewiesen, Antwort des Users,
Antwort des Teams), **Empfänger** (bei Posts „Kanal“), **Betrifft** (Turnier, bei Änderungen am Team auch das Team, „Ticket #42 „Betreff““ oder die News) und **Stand**. Turnier, Betreff
oder Titel stehen nur da, wenn du die Seite dahinter öffnen darfst (z. B. Tickets mit `support.manage`, dazu immer Zugang zur
Verwaltung). Sonst steht dort nur „Turnier“, „Ticket“ oder „News“. Der Stand:

- **gesendet** – mit Uhrzeit des Versands,
- **wartet** – mit Zahl der Versuche und dem nächsten Versuch (z. B. weil Discord gerade nicht erreichbar
  war),
- **verworfen** – mit Grund:

| Grund | Bedeutung |
|---|---|
| zu alt | nicht innerhalb von 2 Stunden (Turnierstart, nächstes Spiel) bzw. 24 Stunden (Änderungen am Team, Tickets, News) versendet, z. B. lange kein Internet |
| überholt | das Spiel ist inzwischen gespielt, anders gepaart, das Team disqualifiziert oder das Turnier vorbei; bei Tickets: anders zugewiesen, Beitrag gelöscht oder nicht mehr im Support-Team; bei News: zurück auf Entwurf, gelöscht oder der Schalter im Editor ausgeschaltet |
| Konto nicht mehr verknüpft oder gesperrt | der Empfänger hat die Verknüpfung gelöst oder ist gesperrt |
| Turnier- bzw. Support-Benachrichtigungen über Discord ausgeschaltet | der Empfänger hat sie unter *Mein Konto* → Benachrichtigungen abgeschaltet |
| nicht auf dem Discord-Server | Discord stellt Bot-Nachrichten nur Mitgliedern des Servers zu |
| Direktnachrichten blockiert | der Empfänger erlaubt keine Direktnachrichten von Servermitgliedern; *Mein Konto* zeigt ihm einen Hinweis |
| Ankündigungs-, Ticket- bzw. News-Kanal fehlt | kein Kanal gewählt oder in Discord gelöscht |
| Nachrichtenart ausgeschaltet | die Art wurde in Schritt 5 abgeschaltet, bevor die Nachricht raus war |
| von Discord abgelehnt | Discord hat die Nachricht aus einem anderen Grund abgelehnt (Einzelheiten im Log) |

Die Arten **Team aufgelöst**, **Aus Team entfernt** und **Neuer Kapitän** (ein Kapitän löst sein Team auf,
entfernt ein Mitglied oder übergibt das Amt) haben in Schritt 5 keinen eigenen Schalter: Entscheidend ist
allein die Einstellung **Turniere / Discord** im Konto des Empfängers (siehe
[Benachrichtigungen](../teilnehmer/konto.md#benachrichtigungen)). Die Nachricht wird erst beim Versand aus dem
aktuellen Stand gebaut und als „überholt“ verworfen, wenn sie nicht mehr stimmt. **Aus Team entfernt** kommt auch dann noch an, wenn
das Team inzwischen aufgelöst ist. Ändert sich im selben Turnier
kurz darauf wieder etwas für dieselbe Person, ersetzt die neue Nachricht die wartende. Entfernt die Orga ein
Mitglied, entsteht noch keine Nachricht.

Welche Ereignisse Nachrichten auslösen, steht unter [Turniere verwalten](turniere.md#nachrichten-auf-discord),
[Support](support.md#nachrichten-auf-discord) und [News](news.md#bei-veröffentlichung-benachrichtigen).
Turnierstart, nächstes Spiel und geplante News gehen spätestens nach etwa einer Minute raus; Tickets, Änderungen am Team und
sofort veröffentlichte News gleich. Nach 7 Tagen verschwinden gesendete und
verworfene Einträge aus der Liste.

## Verknüpfungen in der Nutzerverwaltung

Auf der Seite eines Kontos unter **Admin → Nutzer** steht bei verknüpften Konten die Karte **Discord** mit
dem Discord-Konto, ob es auf dem Server ist, und seit wann es verknüpft ist. Mit `discord.manage` löst
**Verknüpfung lösen** die Verknüpfung (siehe [Nutzer und Rollen](nutzer-und-rollen.md#rollen-in-discord)).

---

[Zurück zur Übersicht](../README.md)
