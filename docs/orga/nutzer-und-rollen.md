# Nutzer und Rollen

Unter **Admin → Nutzer** verwaltest du die Konten, unter **Admin → Rollen & Rechte** legst du fest,
wer was darf. Außerdem kannst du mit dem passenden Recht die Website als ein anderer Nutzer sehen.

## Inhalt

- [Nutzerliste](#nutzerliste)
- [Nutzer anlegen und bearbeiten](#nutzer-anlegen-und-bearbeiten)
- [LAN-Card](#lan-card)
- [Interne Notiz](#interne-notiz)
- [Zwei-Faktor-Anmeldung](#zwei-faktor-anmeldung)
- [Zugang und Keycloak](#zugang-und-keycloak)
- [Sperren, abmelden, löschen](#sperren-abmelden-löschen)
- [Rollen und Rechte](#rollen-und-rechte)
- [Rollen in anderen Apps (Keycloak)](#rollen-in-anderen-apps-keycloak)
- [Rollen in Discord](#rollen-in-discord)
- [Alle Rechte](#alle-rechte)
- [Schutzregeln](#schutzregeln)
- [Nutzer übernehmen](#nutzer-übernehmen)

## Nutzerliste

![Nutzerliste im Admin-Bereich](../bilder/admin-nutzer.png)

Über der Suche stehen drei Felder in einer Zeile (auf dem Smartphone steht das dritte darunter):

- **Nutzer:** die Zahl aller Konten, egal wie die Liste gerade gefiltert ist.
- **Rollen:** die Zahl der Rollen. Mit dem Recht „Rollen & Rechte verwalten“ führt ein Klick auf die Kachel
  zu **Rollen & Rechte**.
- **Rollen im Überblick:** jede Rolle mit der Zahl ihrer Nutzer. Ein Klick auf „… Nutzer“ filtert die Liste
  auf diese Rolle.

Die Liste zeigt je Konto Nickname und Name, E-Mail, Rollen, Status (**Aktiv** oder **Gesperrt**) und
den letzten Login.

- **Suchen:** Das Suchfeld findet Konten über Nickname, Name, Clan, E-Mail oder LAN-Card.
  Die Liste aktualisiert sich beim Tippen.
- **Filtern:** Im Auswahlfeld **Alle Rollen** eine Rolle wählen.
- Ein Klick auf den Nickname öffnet das Konto.

Zum Ansehen reicht das Recht „Nutzer ansehen“ (hat die Orga). Ändern darf nur, wer „Nutzer
verwalten“ hat.

## Nutzer anlegen und bearbeiten

1. Klicke auf **Nutzer anlegen** (oder öffne ein bestehendes Konto).
2. Fülle die Abschnitte aus:
   - **Zugang:** E-Mail und Passwort. Bei bestehenden Konten heißt das Feld **Neues Passwort** und
     ist optional – leer lassen, um es nicht zu ändern. Ein neues Passwort meldet den Nutzer auf allen
     Geräten ab. **Konto aktiv** entfernen sperrt das Konto.
   - **Persönliche Angaben:** Nickname, Vorname, Nachname, Anschrift, Geburtsdatum, Clan – dieselben
     Felder wie bei der Registrierung. Öffentlich sichtbar ist nur der Nickname.
   - **Check-in:** die LAN-Card (siehe unten).
   - **Rollen:** Häkchen bei den Rollen, die das Konto haben soll (Recht „Rollen vergeben“).
3. Klicke auf **Nutzer anlegen** bzw. **Speichern**.

Hat inzwischen jemand anderes dasselbe Konto gespeichert (oder du selbst in einem anderen Tab), wird nichts gespeichert:
Es erscheint **Der Eintrag wurde inzwischen geändert …**, deine Eingaben bleiben stehen. Lade die Seite neu und trage
deine Änderung noch einmal ein. Bei Rollen ist es genauso.

Bei bestehenden Konten steht oben, ob die **E-Mail-Adresse** bestätigt ist (**bestätigt am …** oder
**nicht bestätigt**, bei Konten aus einer Registrierung mit Bestätigungspflicht mit dem Zusatz
„Anmelden erst nach der Bestätigung“). Kommt die Bestätigungsmail nicht an, klickst du auf
**Als bestätigt markieren** (Recht „Nutzer verwalten“) und bestätigst die Rückfrage. Das Konto kann sich
danach anmelden und bekommt E-Mail-Benachrichtigungen. Bestätigt wird nur die Adresse, die auf der Seite stand: Hat das Konto
inzwischen eine andere, erscheint **Der Eintrag wurde inzwischen geändert …**, und du lädst die Seite neu. Wird der Mailserver ausgeschaltet oder die
Bestätigung unter Admin → E-Mail abgeschaltet, während Konten darauf warten, bleiben diese gesperrt, bis jemand sie so markiert. Von der Orga angelegte Konten
müssen ihre Adresse nicht bestätigen, um sich anzumelden.

Trägst du hier eine andere Adresse ein, gilt sie sofort, aber als unbestätigt, auch mit dem Haken **E-Mail-Adressen müssen bestätigt werden** unter
[Admin → E-Mail](e-mail.md#bestätigte-e-mail-adressen). Er betrifft nur Registrierungen und was jemand selbst unter *Mein Konto* ändert. Eine Adresse, die dort erst
vorgemerkt ist, zeigt die Nutzerverwaltung nicht.

### Jemand kann die neue Adresse nicht bestätigen

Jemand hat unter *Mein Konto* eine neue Adresse eingetragen, aber die Mail dorthin kommt nicht an.

1. Sieh unter Admin → Nutzer nach, welche Adresse das Konto gerade hat. Ist es schon die neue und steht **bestätigt am …** dabei, hat es inzwischen
   geklappt, und du bist fertig. Ist es die neue, aber **nicht bestätigt**, fehlt nur noch das (die Orga hat sie eingetragen, der Haken
   **E-Mail-Adressen müssen bestätigt werden** war aus, oder sie kam bei einem Team-Mitglied mit dem Login aus Keycloak): weiter mit Schritt 4, danach nur
   Schritt 6.
2. Ist es noch die alte, frag die Person, was unter *Mein Konto* → **E-Mail ändern** bei **Vorgemerkt** steht. Ist die Adresse vertippt oder steht dort
   nichts mehr (nach 48 Stunden oder einem neuen Passwort), trägt sie die richtige noch einmal ein.
3. Sieh unter Admin → E-Mail nach, ob der **Letzte Fehler** etwas zeigt, und schick dir eine **Testmail**. Fehlt dir der Menüpunkt, bitte einen
   Administrator darum: Dafür braucht es das Recht „Mailserver verwalten“. Geht gar keine Mail hinaus, wird zuerst das behoben
   ([Fehlersuche](../betrieb/e-mail.md#fehlersuche)). Danach klickt die Person auf **erneut senden** und bestätigt selbst.
4. Hilft das alles nicht, prüfe, dass die Person wirklich die Besitzerin des Kontos ist und dass ihr das Postfach gehört, zum Beispiel vor Ort oder mit einer Mail von dort. Wer die
   Adresse eines Kontos ändert, kann sein Passwort zurücksetzen.
5. Trag die Adresse unter Admin → Nutzer beim Konto ein und klicke auf **Speichern**. Sie gilt sofort, die vorgemerkte ist damit erledigt.
6. Klicke auf **Als bestätigt markieren**. Erst danach gehen Benachrichtigungen dorthin, und bei Team-Mitgliedern gilt sie auch in Keycloak als bestätigt.

Danach meldet sich die Person mit der neuen Adresse und dem bisherigen Passwort an. An die alte Adresse geht dabei keine Mail, weil die Orga gehandelt
hat. Steht beim Speichern „wird bereits verwendet“, gehört die Adresse zu einem anderen Konto. Es bleibt dann bei der bisherigen, bis geklärt ist, wem das
andere gehört. Findest du bei einem Team-Mitglied unter Admin → Nutzer kein anderes, hat die Adresse ein Nutzer in Keycloak:
[Die Adresse gibt es nur in Keycloak](../betrieb/keycloak.md#die-adresse-gibt-es-nur-in-keycloak).

Nimmt Respawn eine Adresse nicht an, obwohl sie richtig aussieht („Das Zeichen … geht in E-Mail-Adressen nicht“), steht darin ein Zeichen, das nur aussieht wie
ein normaler Buchstabe, meist aus einem Text kopiert. Tipp die Adresse von Hand ein. Umlaute, `ß` und Großbuchstaben gehen.

Siehst du den Hinweis „Du kannst dieses Konto nur ansehen – es hat Rechte, die du selbst nicht
besitzt“, sind die Felder gesperrt (siehe [Schutzregeln](#schutzregeln)).

## LAN-Card

Die LAN-Card ist die RFID-Karte für den Check-in. Ihre Nummer trägst du im Abschnitt
**Check-in** ins Feld **LAN-Card** ein. Am Einlass geht das auch an der
[Check-in-Kasse](check-in.md#angaben-korrigieren), ohne die Nutzerverwaltung.

- Sie ist optional, aber eindeutig: Zwei Konten können nicht dieselbe Karte haben.
- Gespeichert wird in Großbuchstaben (`04a1b2c3` und `04A1B2C3` sind gleich).
- Der Nutzer selbst sieht seine Kartennummer nicht – nur die Nutzerverwaltung und die Check-in-Kasse.
- Die Suche in der Nutzerliste findet Konten auch über die Kartennummer.

## Interne Notiz

Zu jedem Konto kann die Orga eine **interne Notiz** hinterlegen, zum Beispiel „Allergie“, „zahlt bar“ oder
„nicht einlassen“. Sie steht in einer eigenen Karte oben auf der Seite des Kontos und hat einen eigenen Knopf
**Notiz speichern** – das Formular darunter lässt sie unberührt.

![Karte „Interne Notiz“ auf der Seite eines Kontos](../bilder/admin-nutzer-notiz.png)

- Klartext mit Zeilenumbrüchen, höchstens 2000 Zeichen. Ein leeres Feld löscht die Notiz.
- **Ändern** kann sie, wer das Konto bearbeiten darf (Recht „Nutzer verwalten“, kein Konto mit mehr Rechten,
  nicht während einer Übernahme). **Lesen** kann sie, wer das Recht „Nutzer ansehen“ hat.
- An der [Check-in-Kasse](check-in.md#interne-notiz) steht sie in der geöffneten Person und lässt sich dort
  ändern.
- Der Nutzer selbst sieht sie nie: nicht unter „Mein Konto“, nicht in Mails und auf keiner öffentlichen Seite.
  Sie wird weder an Keycloak noch an Discord übertragen, und die Suche findet sie nicht.
- Konten mit Notiz tragen in der Nutzerliste die Marke **Notiz**.
- Mit dem Konto wird auch die Notiz gelöscht.

## Zwei-Faktor-Anmeldung

Wer den Admin-Bereich oder die Verwaltung öffnen darf, kann das eigene Konto mit einem [Code aus einer App](../teilnehmer/konto.md#zwei-faktor-anmeldung) schützen. Einrichten kann ihn nur die
Person selbst. Auf der Seite des Kontos zeigt die Karte **Zwei-Faktor-Anmeldung**, ob und seit wann einer eingerichtet ist und wie viele Ersatzcodes übrig sind. Die Karte sieht nur, wer den Code auch entfernen darf. Die Codes selbst sieht niemand.
Gemeint ist immer der Code von Respawn. Einen [Code in Keycloak](../betrieb/keycloak.md#zweiter-faktor-in-keycloak) kennt nur Keycloak.
Bis Version `0.7.1` gibt es die Karte und eigene Codes nicht.

Wer einen Code eingerichtet hat, braucht ihn bei jeder Anmeldung, auf einer eigenen Seite nach dem Passwort. **Kommt jemand nicht hinein,** weil ein Code abgelehnt wird, hilft zuerst die Liste [Ein Code wird abgelehnt](../teilnehmer/konto.md#ein-code-wird-abgelehnt). Du siehst außerdem nach:

- Steht unter [Admin → Sicherheit](sicherheit.md#eine-sperre-aufheben) eine Sperre „Codes der Zwei-Faktor-Anmeldung“ mit dem Namen der Person? Dann gelten auch richtige Codes als falsch. Frag nach, bevor du sie aufhebst.
- Geht es mehreren so, geht wahrscheinlich die [Uhr des Servers](../betrieb/fehlersuche.md#codes-aus-der-app-werden-abgelehnt) falsch.
- Beim Zugang **Keycloak** kann ein [zweiter Code](../betrieb/keycloak.md#codes-auf-beiden-seiten) im Weg sein.

Ein neues Passwort ersetzt den Code nicht. Wenn du ein Konto [übernimmst](#nutzer-übernehmen), brauchst du seinen Code nicht.

**Zur Pflicht machen** können ihn Administratoren für den Admin-Bereich und die Verwaltung: [Zweiten Faktor verlangen](zwei-faktor-pflicht.md). Dort steht auch, wie viele noch keinen haben und [wie du herausfindest, wer](zwei-faktor-pflicht.md#wer-hat-noch-keinen-code).

### Jemand hat Handy und Ersatzcodes verloren

Du brauchst das Recht „Nutzer verwalten“. Solange die Person noch einen Ersatzcode hat, macht sie das besser [selbst](../teilnehmer/konto.md#neues-handy-handy-verloren-entfernen).

1. **Prüf, dass wirklich die Besitzerin oder der Besitzer des Kontos fragt,** vor Ort oder mit einem Anruf unter einer Nummer, die du schon kennst. Eine Mail oder Nachricht genügt nicht: Nach dem Entfernen reicht
   das Passwort, und wer es kennt, will vielleicht genau das erreichen.
2. Öffne das Konto unter **Admin → Nutzer**. Steht in der Karte **nicht eingerichtet**, hat Respawn keinen Code zu entfernen. Bei Zugang **Keycloak** liegt er vielleicht
   [dort](../betrieb/keycloak.md#zweiter-faktor-in-keycloak).
3. Ist das Handy gestohlen, **hat die Person den Code gar nicht selbst eingerichtet,** hat schon jemand anderes für sie gefragt oder ist unklar, wer das Passwort kennt, gib dem Konto **zuerst** ein [neues Passwort](#nutzer-anlegen-und-bearbeiten). Andersherum genügte dazwischen das alte.
4. Klicke in der Karte auf **Entfernen** und bestätige die Rückfrage. Die Person ist sofort überall abgemeldet, ihre Ersatzcodes gelten nicht mehr. Ist der Mailversand eingerichtet, bekommt sie eine Mail.
5. Die Person meldet sich mit ihrem Passwort an und [richtet den Code neu ein](../teilnehmer/konto.md#einrichten), am besten gleich neben dir. Bis dahin schützt nur das Passwort das Konto, und in Bereiche, die
   [einen zweiten Faktor verlangen](zwei-faktor-pflicht.md), kommt sie noch nicht.

Kommt sie danach nicht hinein, liegt es nicht am Code:

| Die Seite des Kontos zeigt | Was fehlt |
|---|---|
| **Gesperrt** | Das Entfernen hebt keine Sperre auf. **Konto aktiv** setzen, wenn sie wieder hineindarf |
| „Anmelden erst nach der Bestätigung“ | die [Bestätigung der Adresse](#nutzer-anlegen-und-bearbeiten) |
| Zugang **Kein Passwort** | ein neues Passwort |
| Zugang **Keycloak** | Es gilt das Passwort aus Keycloak. Ist auch dort ein Code eingerichtet, braucht sie ihn weiter |

**Die Karte fehlt?** Dann hast du das Recht nicht, das Konto hat mehr Rechte als du (das macht dann ein Administrator), oder es ist dein eigenes: Deinen Code entfernst du nur unter *Mein Konto*, mit Passwort und
Code. Kommst du selbst nicht mehr hinein und gibt es keinen anderen Administrator, geht es [auf dem Server](../betrieb/fehlersuche.md#der-einzige-administrator-kommt-nicht-hinein). Während einer Übernahme fehlt sie ebenfalls. Heißt es „kein Code eingerichtet“, war jemand schneller, lade die Seite neu.

Wer entfernt hat, steht im Log der App (`one-time code removed` mit `by`). Entfernt die Person ihn selbst, fehlt `by`.

## Zugang und Keycloak

Ist [Keycloak](../betrieb/keycloak.md) angebunden, bekommen nur **Team-Mitglieder** (Konten mit einer Rolle
mit der Eigenschaft **Team**) ein Keycloak-Konto. Teilnehmer, Administratoren ohne Team-Rolle und der erste
Administrator bleiben lokal ([Wer ein Keycloak-Konto bekommt](../betrieb/keycloak.md#wer-ein-keycloak-konto-bekommt)).

Die Nutzerliste hat eine Spalte **Zugang**. Sie zeigt, wo das Passwort eines Kontos geprüft wird:

| Badge | Bedeutung |
|---|---|
| Lokal | Das Passwort liegt nur in Respawn. |
| Keycloak | Das Konto ist mit Keycloak verknüpft, das Passwort gilt dort. |
| Keycloak + Kopie | Wie Keycloak, zusätzlich liegt eine lokale Kopie des Passworts als Reserve. |
| Kein Passwort | Nicht verknüpft und ohne lokales Passwort, z. B. nach dem Austritt aus dem Team ohne Kopie. Die Person braucht „Passwort vergessen?“, oder du setzt hier ein Passwort. |
| Profil unvollständig | Angaben wie Anschrift oder Geburtsdatum fehlen noch (typisch bei Konten, die zum ersten Mal über Keycloak kamen). |

- **Filter:** Neben der Rollen-Auswahl filterst du nach Zugang (alle, Lokal, Keycloak, Ohne Passwort,
  Profil unvollständig). **Ohne Passwort** zeigt alle Konten ohne lokales Passwort, auch verknüpfte.
- **Team-Rolle geben:** Das Konto wird in Keycloak angelegt oder – wenn die Adresse dort und hier bestätigt
  ist – verknüpft. Steht die Adresse auf „nicht bestätigt“, gilt sie auch im neuen Keycloak-Konto als unbestätigt: Bei Respawn meldet sich die Person an,
  andere Apps können sie abweisen, bis sie ihre Adresse bestätigt oder du auf **Als bestätigt markieren** klickst. Lass das vor einem Austritt aus dem Team erledigen, sonst
  braucht die [Rückkehr](../betrieb/keycloak.md#wer-ein-keycloak-konto-bekommt) einen Handgriff in Keycloak. Das Passwort wandert beim nächsten Login, wenn es in Keycloak noch keins gibt. Sonst gilt das aus
  Keycloak.
- **Jemand kehrt ins Team zurück und braucht ein neues Passwort:** Lass zuerst in Keycloak nachsehen, ob beim Nutzer **Email verified** an ist, auch wenn die
  Adresse hier bestätigt ist. Ist es aus, prüfe, dass die Adresse der Person gehört, und lass es einschalten. Steht die Adresse hier auf „nicht bestätigt“, klicke danach
  auf **Als bestätigt markieren**. Speichere dann Team-Rolle und neues Passwort zusammen. Lässt du einen Schritt aus oder drehst die Reihenfolge um, gilt
  nach dem Verknüpfen das alte Passwort aus Keycloak; dann setzt du es einfach noch einmal. Ob das Konto verknüpft ist, zeigt die Spalte **Zugang**.
- **Letzte Team-Rolle entziehen:** Das Keycloak-Konto wird sofort deaktiviert und die Verknüpfung gelöst.
  Ohne lokale Passwort-Kopie steht beim Konto dann **Kein Passwort**.
- **Passwort setzen:** Bei verknüpften Konten setzt das Feld „Neues Passwort“ das Passwort in Keycloak (und
  die lokale Kopie, falls Kopien aktiv sind). Lehnt Keycloak es ab, erscheint
  eine Meldung und nichts wird gespeichert, auch keine zugleich geänderte Adresse. Antwortet Keycloak nicht, speichert
  Respawn nichts; ob Keycloak die Änderung noch bekommen hat, ist dann offen – speichere sie später noch einmal. Lehnt Keycloak das Passwort dann ab,
  kann es schon angekommen sein; nimm ein anderes. Der Nutzer wird überall abgemeldet. Genauso
  läuft es bei einem Team-Mitglied mit bestätigter Adresse, das noch nicht verknüpft ist, wenn es in Keycloak schon ein Konto mit
  Passwort hat; antwortet Keycloak nicht, lehnt Respawn das neue Passwort bei jedem dieser Mitglieder ab. Bei allen anderen
  Konten bleibt das Passwort in Respawn.
- **E-Mail ändern** (hier in der Nutzerverwaltung) wirkt bei verknüpften Konten auch in Keycloak. Die neue Adresse gilt dort und in Respawn als
  unbestätigt, bis der Nutzer sie bestätigt oder du auf **Als bestätigt markieren** klickst. Änderst du nur Groß- und Kleinschreibung, bleibt sie bestätigt. Heißt es, Keycloak nehme diese Angaben
  nicht an, ist nichts gespeichert, und in Keycloak steht meist ein ungültiger Name
  ([was dann zu tun ist](../betrieb/keycloak.md#ein-name-den-keycloak-nicht-annimmt)).
- **Nutzer anlegen:** Nur wenn du eine Team-Rolle vergibst und das Konto aktiv ist, wird es auch in Keycloak
  angelegt und verknüpft. Die Adresse gilt danach auf beiden Seiten als unbestätigt. Weißt du, dass sie stimmt, klicke auf **Als bestätigt markieren**. Steht beim Anlegen „wird bereits
  verwendet“, obwohl niemand in Respawn die Adresse hat, siehe [Die Adresse gibt es nur in Keycloak](../betrieb/keycloak.md#die-adresse-gibt-es-nur-in-keycloak). Ein gesperrt angelegtes Team-Konto kommt erst beim Entsperren dazu. Nimmt Keycloak
  den Namen nicht an, zum Beispiel wegen einer Klammer oder eines `&`, steht die Meldung am Namen, und es wird nichts angelegt
  (siehe [Ein Name, den Keycloak nicht annimmt](../betrieb/keycloak.md#ein-name-den-keycloak-nicht-annimmt)).
- **Alle auf einmal:** Unter Admin → Keycloak überträgst du alle noch nicht verknüpften Team-Mitglieder nach
  Keycloak oder übernimmst Team-Konten aus Keycloak (siehe
  [Keycloak](../betrieb/keycloak.md#nutzer-nach-keycloak-übertragen)).
- **Bestätigungspflicht und Keycloak:** Müssen E-Mail-Adressen bestätigt werden (Admin → E-Mail) und
  gehört eine Standardrolle zum Team, legt Respawn das Keycloak-Konto bei der Registrierung **deaktiviert** und mit „E-Mail nicht
  bestätigt“ an und schaltet es erst nach der Bestätigung frei. Schlägt das Freischalten fehl, holt es der
  10-Minuten-Abgleich nur nach, wenn „Respawn steuert Gruppen und Konten in Keycloak“ eingeschaltet ist –
  sonst das Konto in Keycloak selbst aktivieren und dort **Email verified** setzen. Ist das Konto dort schon aktiv und fehlt nur die bestätigte
  Adresse, weil Keycloak in dem Moment nicht erreichbar war, holt es auch ohne Steuerung der nächste Login der Person bei Respawn nach. Keycloak-Konten mit bestätigter
  Adresse gelten in Respawn als bestätigt.
- **Löschen:** Bei einem verknüpften Konto wird das Keycloak-Konto deaktiviert, aber nicht gelöscht; ist
  Keycloak nicht erreichbar oder die Anbindung nicht vollständig eingerichtet oder lehnt Keycloak das Sperren ab, lässt sich das Konto nicht
  löschen ([Gründe und Abhilfe](../betrieb/keycloak.md#keycloak-nicht-erreichbar)).
  Bei unverknüpften Konten rührt Respawn Keycloak nicht an: Gibt es dort einen aktiven Nutzer mit der Adresse und
  dürfen unbekannte Keycloak-Nutzer sich anmelden, bekommt er beim nächsten Login ein neues Respawn-Konto.
- **Sperren:** Ein nicht verknüpftes Konto sperrst du hier in Respawn – eine Sperre in Keycloak wirkt
  darauf nicht.
- **Profil unvollständig:** Rollen und Status eines solchen Kontos kannst du ändern, ohne Angaben zu
  erfinden. Sobald du eine persönliche Angabe änderst, müssen alle Pflichtangaben ausgefüllt sein. Der
  Nutzer wird nach der Anmeldung nach den fehlenden Angaben gefragt.

## Sperren, abmelden, löschen

- **Sperren:** Im Konto **Konto aktiv** abwählen und speichern. Gesperrte Nutzer können sich nicht mehr
  anmelden und erscheinen in der Liste als **Gesperrt**.
- **Überall abmelden:** Im Abschnitt **Sitzungen & Löschen** beendet der Knopf alle Anmeldungen des
  Nutzers auf allen Geräten.
- **Löschen:** **Nutzer löschen** entfernt das Konto endgültig. Verfasste News bleiben erhalten.

Das eigene Konto kannst du weder sperren noch löschen.

**Unbestätigte Konten:** Konten, die ihre E-Mail-Adresse nach der Registrierung nie bestätigen, werden
nach 7 Tagen automatisch gelöscht. Ausgenommen sind der erste Administrator, zu einem Event angemeldete
Konten und Konten mit einer Rolle außer den Standardrollen (auch Team-Rollen).

## Rollen und Rechte

![Rollen & Rechte](../bilder/admin-rollen-und-rechte.png)

Eine Rolle bündelt Rechte. Die Liste unter **Rollen & Rechte** zeigt jede Rolle mit Beschreibung,
Zahl der Rechte und Nutzer sowie Kennzeichen:

- **Standard** – neue Nutzer bekommen die Rolle bei der Registrierung automatisch.
- **Team** – Nutzer mit dieser Rolle gehören zum Team (siehe [Team](team.md)) und bekommen bei angebundenem
  Keycloak ein Keycloak-Konto.
- **System** – fest eingebaute Rolle, kann nicht gelöscht werden.

### Rolle anlegen oder bearbeiten

1. Klicke auf **Rolle anlegen** oder auf eine bestehende Rolle.
2. Gib **Name**, **Farbe** und optional eine **Beschreibung** an. Die Farbe erscheint an den
   Rollen-Abzeichen. Ein „/“ ist im Namen nicht erlaubt. Diese Namen vergibt nur ein Administrator, weil andere
   Apps ihnen über die Keycloak-Gruppe volle Rechte geben können: `admin`, `admins`, `administrator`,
   `administrators`, `root`, `superuser`, `superadmin`, `sudo` und `wheel`, egal ob groß oder klein geschrieben.
   Eine Rolle, die schon so heißt, behält ihren Namen und lässt sich weiter speichern.
3. Setze bei Bedarf:
   - **Neue Nutzer erhalten diese Rolle bei der Registrierung automatisch**
   - **Nutzer mit dieser Rolle gehören zum Team (Teamseite, Admin → Team) und bekommen bei eingeschaltetem
     Keycloak ein Keycloak-Konto** – diesen Haken ändern nur Administratoren, bei einer Team-Rolle auch den
     darüber (siehe [Schutzregeln](#schutzregeln))
4. Wähle im Abschnitt **Rechte** die gewünschten Rechte. Sie sind nach Bereichen gruppiert.
   Ausgegraute Rechte besitzt du selbst nicht und kannst sie daher weder vergeben noch entziehen.
5. Klicke auf **Rolle anlegen** bzw. **Speichern**.

Eine Rolle löschst du auf ihrer Seite mit **Rolle löschen**. Die Nutzer verlieren damit deren Rechte (und
bei einer Team-Rolle ohne weitere Team-Rolle ihr [Keycloak-Konto](#rollen-in-anderen-apps-keycloak)).
Team-Rollen löschen nur Administratoren, bei allen anderen fehlt der Knopf.

### Die Standardrollen

| Rolle | Rechte | Besonderheit |
|---|---|---|
| Administrator | immer alle, auch künftige | Systemrolle, nur von Administratoren änderbar |
| Orga | Admin-Bereich öffnen, Verwaltung öffnen, Nutzer ansehen, alle News-Rechte, alle Medien-Rechte, Galerie, Team, Events, Locations, Turniere und Sponsoren verwalten, Check-in-Kasse bedienen, Plätze vergeben, Rundmails schreiben und senden, Tickets bearbeiten | frei anpassbar, gehört zum Team |
| Teilnehmer | keine (nur lesen und sich selbst anmelden) | Systemrolle, Standard bei der Registrierung |

Die Orga hat also zunächst **nicht**: Nutzer verwalten, Rollen vergeben, Nutzer übernehmen, Rollen &
Rechte verwalten, Artikel bearbeiten/löschen, Darstellung verwalten, PayPal verwalten und
PayPal-Zahlungen erstatten, ebenso wenig Keycloak, Discord, E-Mail, Web-Push und Sicherheit.

## Rollen in anderen Apps (Keycloak)

Bei angebundenem Keycloak entscheidet die Eigenschaft **Team** einer Rolle, wer überhaupt ein Konto für
Nextcloud & Co. hat:

- **Team-Rolle bekommen** (oder eine Rolle bekommt „Team“) legt das Keycloak-Konto an bzw. verknüpft es.
  Ein dort deaktiviertes Konto wird dabei wieder aktiviert, auch wenn es jemand von Hand gesperrt hat.
- **Das Team verlassen** (letzte Team-Rolle entzogen, „Team“ abgeschaltet, Rolle gelöscht) deaktiviert das
  Keycloak-Konto und löst die Verknüpfung.

Ist zusätzlich unter Admin → Keycloak „Respawn steuert Gruppen und Konten in Keycloak“ eingeschaltet, sehen
die anderen Apps deine Rollen als Gruppen:

- **Rolle anlegen oder umbenennen** legt die Gruppe an bzw. benennt sie um; im Rollenformular steht der
  Gruppenpfad (z. B. `/Respawn/Orga`).
- **Rollen eines Team-Mitglieds ändern** ändert seine Gruppen in Keycloak.
- **Sperren** eines Team-Mitglieds deaktiviert das Konto auch in Keycloak, **Entsperren** aktiviert es
  wieder. Gesperrte bleiben verknüpft.
- **Nutzer löschen** deaktiviert das verknüpfte Konto in Keycloak und nimmt es aus allen Gruppen; ist
  Keycloak gerade nicht erreichbar oder nicht vollständig eingerichtet oder lehnt es das Sperren ab, lässt sich ein verknüpftes Konto
  nicht löschen. Das alles gilt auch ohne die Steuerung.
- **Rolle löschen** löscht auch die Gruppe.

Der erste Administrator ist nie in Keycloak. Einzelheiten für den Betrieb stehen unter
[Rollen und Konten in Keycloak](../betrieb/keycloak.md#rollen-und-konten-in-keycloak).

## Rollen in Discord

Ist [Discord](discord.md) angebunden und eine Respawn-Rolle einer Discord-Rolle zugeordnet, wirkt alles hier
auch auf dem Discord-Server – für Konten, die mit Discord verknüpft sind:

- **Rollen eines Nutzers ändern** gibt bzw. nimmt ihm sofort die zugeordneten Discord-Rollen.
- **Sperren** nimmt ihm alle zugeordneten Discord-Rollen und den Server-Nickname, **Entsperren** gibt sie
  zurück.
- **Nickname ändern** ändert den Server-Nickname (wenn unter Admin → Discord eingeschaltet).
- **Nutzer löschen** nimmt dem Discord-Konto vorher alles, was Respawn vergeben hat.
- **Rolle löschen** nimmt die zugeordnete Discord-Rolle allen weg.

Ist Discord gerade nicht erreichbar, speichert Respawn trotzdem; der Abgleich alle 10 Minuten holt es nach.

Auf der Seite eines verknüpften Kontos steht die Karte **Discord** mit Discord-Konto, **Auf dem Server**
(ja/nein) und **Verknüpft seit**. Mit dem Recht **Discord-Anbindung verwalten** (`discord.manage`) löst
**Verknüpfung lösen** die Verknüpfung – das Discord-Konto verliert die Rollen von Respawn und den
Server-Nickname, bleibt aber auf dem Server. Der Teilnehmer kann sich danach selbst neu verknüpfen.

## Alle Rechte

| Gruppe | Recht | Erlaubt |
|---|---|---|
| Administration | Admin-Bereich öffnen | Zugang zum Admin-Bereich; welche Seiten sichtbar sind, regeln die übrigen Rechte |
| Administration | Verwaltung öffnen | Zugang zur Verwaltung (News, Rundmails, Events, Turniere, Locations, Support, Sponsoren); welche Seiten sichtbar sind, regeln die übrigen Rechte. Beim Update bekam jede Rolle, die den Admin-Bereich öffnen und News schreiben, Events, Turniere, Locations, Support oder Sponsoren verwalten oder Zahlungen erstatten durfte, dieses Recht automatisch |
| Nutzer | Nutzer ansehen | Nutzerliste und Konten einsehen |
| Nutzer | Nutzer verwalten | Nutzer anlegen, bearbeiten, sperren, abmelden und löschen, die Zwei-Faktor-Anmeldung eines Kontos entfernen |
| Nutzer | Rollen vergeben | Nutzern Rollen zuweisen und entziehen – nur Rollen, deren Rechte man selbst besitzt |
| Nutzer | Nutzer übernehmen | die Website als ein anderer Nutzer sehen und bedienen |
| Rollen | Rollen & Rechte verwalten | Rollen anlegen, bearbeiten und löschen – nur mit eigenen Rechten; die Eigenschaft „Team“ ändern und Team-Rollen löschen nur Administratoren |
| News | News verfassen | neue News schreiben, veröffentlichen und anpinnen; das Veröffentlichen kann eine [Push- und Discord-Nachricht](news.md#bei-veröffentlichung-benachrichtigen) auslösen |
| News | News bearbeiten | beliebige News bearbeiten, veröffentlichen und zurückziehen; auch dabei kann eine Nachricht rausgehen |
| News | News löschen | beliebige News löschen |
| Rundmails | Rundmails schreiben | [Rundmails](rundmails.md) schreiben, bearbeiten, löschen, an sich selbst testen und Empfängergruppen pflegen; dabei findet man Konten nach Name und E-Mail-Adresse |
| Rundmails | Rundmails senden | Rundmails an viele Empfänger senden, zeitlich planen und die Planung aufheben |
| Artikel | Artikel bearbeiten | Artikel (Impressum, AGBs, FAQ …) anlegen, bearbeiten und veröffentlichen |
| Artikel | Artikel löschen | Artikel endgültig löschen |
| Medien | Mediathek ansehen | die Mediathek öffnen und durchsuchen |
| Medien | Bilder hochladen | Bilder in der Mediathek und im News-Editor hochladen |
| Medien | Medien verwalten | Tags bearbeiten und ungenutzte Bilder löschen |
| Galerie | Galerie verwalten | Alben anlegen, bearbeiten, veröffentlichen, löschen, Bilder zuordnen |
| Team | Team verwalten | Motto, Foto und Reihenfolge der Teammitglieder; interne Teamübersicht |
| Darstellung | Darstellung verwalten | Seitentitel, Formate, Banner und Favicon ändern; das Theme aus dem [Theme-Ordner](darstellung.md#theme-ordner) wählen und den Ordner neu laden; die Seite [AGPL](agpl.md) ansehen; die [öffentliche Adresse](darstellung.md#öffentliche-adresse) und den Link zum Quellcode ändern nur Administratoren |
| Events | Events verwalten | Events anlegen, bearbeiten, löschen und sehen, wer angemeldet ist; die PayPal-Zahlungen eines Events ansehen |
| Events | Plätze vergeben | In der Platzvergabe eines Events Teilnehmer auf Plätze setzen, umsetzen, Plätze freigeben und sperren – zusammen mit „Events verwalten“, auch außerhalb der Platzwahl (Orga; [Platzvergabe](events.md#platzvergabe)) |
| Events | Check-in-Kasse bedienen | Am [Einlass](check-in.md) einchecken, auf „bezahlt“ setzen, vor Ort anmelden und Vorname, Nachname, Geburtsdatum, LAN-Card und [interne Notiz](#interne-notiz) angemeldeter Personen korrigieren – bei Konten mit höchstens den eigenen Rechten (Orga) |
| Events | PayPal-Zahlungen erstatten | Eintritte, die per PayPal bezahlt wurden, in der Teilnehmerliste zurückzahlen und in der Zahlungsliste eintragen, was direkt in PayPal erstattet wurde – zusammen mit „Events verwalten“ (keiner Rolle zugewiesen, nur Administratoren; [PayPal](paypal.md#erstatten)) |
| Locations | Locations verwalten | Locations und Sitzpläne anlegen, bearbeiten, löschen |
| Turniere | Turniere verwalten | Vorlagen und Turniere verwalten, starten, Ergebnisse bestätigen |
| Sponsoren | Sponsoren verwalten | Sponsoren und Stufen verwalten, Kontaktdaten und Notizen sehen |
| Support | Tickets bearbeiten | alle Support-Tickets sehen, beantworten, interne Notizen schreiben, zuweisen, den Status setzen und Kategorien pflegen; mit Zugang zur Verwaltung kann man Tickets zugewiesen bekommen ([Support](support.md)) |
| Keycloak | Keycloak-Anbindung verwalten | Einstellungen der Keycloak-Anbindung ansehen, die Verbindung testen und Konten abgleichen; Einstellungen ändern und Nutzer übertragen dürfen nur Administratoren (keiner Rolle zugewiesen, nur Administratoren) |
| Discord | Discord-Anbindung verwalten | Discord-Anbindung ansehen, ein- und ausschalten, Rollen zuordnen, abgleichen, Discord-Banner einstellen und Verknüpfungen anderer Konten lösen; Bot, Server, Client Secret und Kanäle ändern nur Administratoren (keiner Rolle zugewiesen; [Discord](discord.md#recht)) |
| E-Mail | Mailserver verwalten | Einstellungen des Mailservers und verschickte Mails ansehen und Testmails senden; Einstellungen ändern dürfen nur Administratoren (keiner Rolle zugewiesen; [E-Mail](e-mail.md#recht)) |
| PayPal | PayPal verwalten | Einstellungen des PayPal-Zugangs ansehen und die Verbindung prüfen; Einstellungen ändern dürfen nur Administratoren (keiner Rolle zugewiesen; [PayPal](paypal.md#rechte)) |
| Web-Push | Web-Push verwalten | Push-Nachrichten ein- und ausschalten, den Kontakt eintragen, neue Schlüssel erzeugen und Testnachrichten senden (keiner Rolle zugewiesen, nur Administratoren; [Web-Push](push.md)) |
| Sicherheit | Sicherheit verwalten | aktive Sperren und Vorfälle mit Netz- und E-Mail-Adressen sehen und Sperren vorzeitig aufheben (keiner Rolle zugewiesen, nur Administratoren; [Sicherheit](sicherheit.md)) |

In der Oberfläche steht neben jedem Recht sein technischer Schlüssel, z. B. `news.create`.

## Schutzregeln

Damit niemand sich selbst mehr Macht verschafft:

- Wer kein Administrator ist, kann nur Rechte und Rollen vergeben, die er selbst besitzt.
- Konten mit Rechten, die du selbst nicht hast, kannst du nur ansehen.
- Die eigenen Rollen und den eigenen Aktiv-Status kann nur jemand anderes ändern. E-Mail-Adresse und
  Passwort des eigenen Kontos änderst du unter *Mein Konto* (mit dem aktuellen Passwort), nicht in der
  Nutzerverwaltung.
- Rollen mit Rechten, die du selbst nicht hast, kannst du nur ansehen – weder ändern (auch nicht zur
  Standardrolle machen) noch löschen. Die Rolle Administrator kann deshalb nur ein Administrator ändern.
- Rollennamen wie „admin“ oder „root“ vergibt nur ein Administrator (siehe
  [Rolle anlegen oder bearbeiten](#rolle-anlegen-oder-bearbeiten)).
- Den Haken **Team** einer Rolle ändern nur Administratoren, weil er Keycloak-Konten und damit Zugang zu anderen Apps
  bringt. Ob eine Team-Rolle automatisch an neue Nutzer geht, entscheiden ebenfalls nur sie. Für alle anderen sind
  die Haken gesperrt, der gespeicherte Stand bleibt.
- Auch **löschen** können eine Team-Rolle nur Administratoren, denn Nutzer ohne andere Team-Rolle verlieren damit ihr
  Keycloak-Konto. Wer eine Rolle anlegt, ändert oder löscht, steht im Log des Servers.
- **Mailserver**, **öffentliche Adresse**, **Link zum Quellcode** (AGPL), **PayPal**, **Keycloak** und der Zugang zu
  **Discord** (Bot, Server, Client Secret, Kanäle) lassen sich nur von Administratoren ändern. Mit dem passenden Recht sieht man die Seiten und kann testen.
  Die Seite mit der **Pflicht zum zweiten Faktor** öffnen dagegen nur Administratoren.
- Der **letzte aktive Administrator** kann weder gesperrt, gelöscht noch herabgestuft werden.
- Der **erste Administrator** (das Konto aus der Ersteinrichtung) kann nie gelöscht, gesperrt oder
  herabgestuft werden – er ist die Notfalltür, wenn andere Zugänge ausfallen. In der Nutzerliste trägt
  er das Badge „Erster Admin“.

## Nutzer übernehmen

Mit dem Recht **Nutzer übernehmen** (`users.impersonate`) siehst und bedienst du die Website so, als
wärst du ein anderer Nutzer – praktisch, um ein Problem nachzustellen oder jemanden zu einem Turnier
anzumelden. Administratoren haben das Recht automatisch; der Orga kann man es unter
**Rollen & Rechte** geben.

1. Klicke in der Nutzerliste oder auf der Seite des Kontos auf **Übernehmen** und bestätige die Rückfrage.
2. Die Seite hat jetzt einen **roten Rahmen**. Oben steht eine Leiste: „Übernommen: Nickname ·
   E-Mail · angemeldet als <du>“. Menü, Rechte, Anmeldungen und Aktionen gelten nun für diesen Nutzer.
3. Klicke in der Leiste auf **Beenden**. Du landest wieder als du selbst auf der Seite des Kontos.

Regeln:

- Nur aktive Konten, nicht das eigene, und nur Konten, deren Rechte du selbst alle hast.
  Eine Übernahme in der Übernahme gibt es nicht.
- Während der Übernahme sind **E-Mail ändern**, **Passwort ändern** und die **Zwei-Faktor-Anmeldung** unter *Mein Konto* gesperrt,
  ebenso **Nutzer anlegen und bearbeiten**, **Als bestätigt markieren** und das Entfernen eines Codes unter Admin → Nutzer. Die Seite Admin → Zwei-Faktor-Anmeldung zeigt
  keine Zahlen und speichert nichts. „Abmelden“ ist ausgeblendet.
- Letzter Login und Sitzungen des Nutzers bleiben unverändert.
- Wird das Konto gesperrt oder gelöscht oder darfst du es nicht mehr übernehmen, endet die
  Übernahme beim nächsten Seitenaufruf automatisch.
- Beginn und Ende werden im Server-Protokoll festgehalten, ebenso wenn du währenddessen Konten abmeldest oder löschst,
  Rollen änderst oder Discord-Verknüpfungen löst – immer mit deinem eigenen Konto.

---

[Zurück zur Übersicht](../README.md)
