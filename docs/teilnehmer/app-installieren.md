# Respawn als App installieren

Respawn lässt sich wie eine App auf dem Handy installieren: Es bekommt ein eigenes Symbol auf dem
Startbildschirm, öffnet sich in einem eigenen Fenster ohne Adressleiste und startet direkt bei
[Meine LAN](meine-lan.md) – dem, was für dich auf der Lanparty gerade wichtig ist.

Es bleibt dieselbe Seite: Du musst nichts herunterladen, es gibt keinen App-Store, und alles, was du im Browser
kannst, kannst du auch in der App.

## Inhalt

- [Voraussetzung: eine sichere Verbindung](#voraussetzung-eine-sichere-verbindung)
- [Android (Chrome, Edge, Samsung Internet)](#android-chrome-edge-samsung-internet)
- [iPhone und iPad (Safari)](#iphone-und-ipad-safari)
- [Computer (Chrome, Edge)](#computer-chrome-edge)
- [Seite neu laden](#seite-neu-laden)
- [Was ohne Verbindung geht](#was-ohne-verbindung-geht)
- [Mitteilungen (Push)](#mitteilungen-push)
- [Wenn es nicht klappt](#wenn-es-nicht-klappt)

## Voraussetzung: eine sichere Verbindung

Browser installieren eine Seite nur, wenn die Adresse mit **`https://`** beginnt. Steht in der Adressleiste
`http://` (so laufen viele Lanpartys im lokalen Netz), gibt es keinen Installieren-Knopf – die Seite funktioniert
dann nur als Seite im Browser. Andere im selben Netz können dabei mitlesen: Nimm für Respawn ein Passwort, das du sonst nirgends benutzt. Als Lesezeichen auf dem Startbildschirm lässt sie sich trotzdem
ablegen. Ob die Lanparty HTTPS anbietet, weiß die Orga; für sie steht die Einrichtung unter
[HTTPS](../betrieb/https.md#respawn-als-app-ermöglichen).

## Android (Chrome, Edge, Samsung Internet)

1. Öffne Respawn im Browser und melde dich an.
2. Öffne **Meine LAN** (oben neben deinem Nickname). Dort erscheint der Knopf **App installieren** – sobald der
   Browser die Seite für installierbar hält, meist gleich nach dem ersten Laden.
3. Tippe darauf und bestätige das Fenster des Browsers.

Ohne den Knopf geht es auch über das Browser-Menü (drei Punkte): **App installieren** bzw. **Zum Startbildschirm
hinzufügen** und dann **Installieren**.

## iPhone und iPad (Safari)

1. Öffne Respawn in **Safari** (nicht in der App eines anderen Browsers) und melde dich an.
2. Tippe auf **Teilen** (das Quadrat mit dem Pfeil) und wähle **Zum Home-Bildschirm**.
3. Bestätige mit **Hinzufügen**.

Safari kennt keinen Installieren-Knopf, den die Seite zeigen könnte – der Weg geht immer über **Teilen**. Die
App auf dem Home-Bildschirm hat **eigene Anmeldedaten**: Du meldest dich dort einmal neu an, auch wenn du im
Browser schon angemeldet bist.

## Computer (Chrome, Edge)

In der Adressleiste erscheint rechts ein Symbol zum Installieren (ein Bildschirm mit Pfeil); alternativ im Menü
**App installieren**. Die App öffnet sich dann in einem eigenen Fenster.

## Seite neu laden

Die App hat keine Adressleiste und damit auch keinen Neu-laden-Knopf des Browsers. Deshalb steht in der Kopfzeile
ein Knopf mit einem Kreispfeil vor deinem Nickname (ohne Anmeldung vor **Anmelden**). Er lädt die Seite mit allen
Filtern neu und bleibt an derselben Stelle. In einem normalen Browser-Tab erscheint er nicht.

## Was ohne Verbindung geht

Die App zeigt immer den **aktuellen Stand vom Server** – Spielzeiten und Gegner ändern sich, deshalb merkt sie
sich keine Seiten. Ist der Server nicht erreichbar (kein WLAN, Server neu gestartet), erscheint statt der
Fehlerseite des Browsers die Seite **Keine Verbindung** mit dem Knopf **Erneut versuchen**. Sobald die Verbindung
wieder da ist, geht es dort weiter, wo du warst.

Persönliches wie dein nächstes Spiel wird bewusst **nicht** auf dem Handy zwischengespeichert: Gibst du das Gerät
weiter oder meldest dich ab, bleibt nichts von dir zurück.

## Mitteilungen (Push)

Hat die Orga Push eingeschaltet, kann die App dir Mitteilungen schicken – dein nächstes Spiel, eine Antwort auf
dein Ticket, den Beginn der Platzwahl –, auch wenn sie gerade nicht offen ist. Du schaltest das unter *Mein Konto →
Benachrichtigungen* mit **Auf diesem Gerät aktivieren** frei, siehe
[Push auf deinen Geräten](konto.md#push-auf-deinen-geräten).

**Auf dem iPhone und iPad geht das nur in der installierten App** (iOS 16.4 oder neuer): Lege Respawn zuerst über
*Teilen → Zum Home-Bildschirm* ab, öffne es von dort, melde dich an und aktiviere Push in *Mein Konto*. Im Safari-Tab
fehlt der Knopf. Auf Android und am Computer klappt es im Browser genauso wie in der installierten App.

## Wenn es nicht klappt

- **Kein Installieren-Knopf:** Prüfe, ob die Adresse mit `https://` beginnt und das Schloss-Symbol keine
  Warnung zeigt. Bei einer Zertifikatswarnung („Verbindung nicht sicher“) installiert der Browser nichts.
  Die App ist außerdem schon installiert, wenn der Knopf fehlt und das Symbol auf dem Startbildschirm liegt.
- **Das Symbol ist unscharf:** Das Favicon der Seite ist kleiner als 512 × 512 px. Die Orga kann unter
  [Darstellung](../orga/darstellung.md#favicon) ein größeres hochladen.
- **Ein altes Aussehen oder alter Name:** Der Name und die Farben der App kommen vom Server und stehen beim
  Installieren fest. Deinstalliere die App und installiere sie neu, wenn sich der Seitentitel geändert hat.

---

[Zurück zur Übersicht](../README.md)
