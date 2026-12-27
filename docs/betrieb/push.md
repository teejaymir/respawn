# Web-Push im Betrieb

Mit Web-Push erscheinen Benachrichtigungen als Mitteilung auf dem Handy oder im Browser – auch wenn Respawn gerade
nicht geöffnet ist. Es ist der dritte Weg neben Discord und E-Mail und kommt ohne zusätzliche Software aus.
Eingerichtet wird es in der Oberfläche unter **Admin → Web-Push** ([Web-Push](../orga/push.md)); Umgebungsvariablen
gibt es dafür nicht. Diese Seite sagt, was der Server und die Geräte dafür brauchen.

## Inhalt

- [Wie es funktioniert](#wie-es-funktioniert)
- [Was du brauchst](#was-du-brauchst)
- [Firewall und Proxy](#firewall-und-proxy)
- [Ohne Internet](#ohne-internet)
- [Schlüssel](#schlüssel)
- [Fehlersuche](#fehlersuche)
- [Entwicklung](#entwicklung)

## Wie es funktioniert

Respawn schickt eine Nachricht nicht direkt aufs Handy. Der Browser jedes Geräts hat einen **Push-Dienst** seines
Herstellers (Google, Mozilla, Apple, Microsoft) und gibt Respawn beim Freischalten eine Adresse dort – das
**Abo** – samt zwei Schlüsseln. Respawn verschlüsselt die Nachricht für genau dieses Gerät (RFC 8291), weist sich
beim Push-Dienst mit seinem eigenen Schlüsselpaar aus (VAPID, RFC 8292) und übergibt sie dort. Der Push-Dienst
reicht sie an das Gerät weiter und kann den Inhalt nicht lesen.

Daraus folgt, was Respawn **nicht** braucht: keine Webhooks, keinen Zugang von außen, keinen Dienst-Account bei
Google oder Apple. Es braucht eine **ausgehende** HTTPS-Verbindung zu den Push-Diensten.

## Was du brauchst

- **HTTPS mit einem Zertifikat, dem die Handys vertrauen.** Browser erlauben Push nur auf sicheren Seiten (oder auf
  `localhost`). Einrichtung: [HTTPS](https.md#respawn-als-app-ermöglichen).
- **Internet auf dem Server** (ausgehend) **und auf dem Gerät.** Die Nachricht läuft über die Server des
  Herstellers, auch wenn Server und Handy im selben WLAN sind.
- **`APP_SECRET_KEY`.** Der private Schlüssel von Respawn wird damit verschlüsselt gespeichert
  ([Konfiguration](konfiguration.md)). Ohne ihn lässt sich Web-Push nicht einschalten.
- **Einen Kontakt** (E-Mail-Adresse oder Internetadresse), den Respawn den Push-Diensten nennt. Er geht nur dorthin,
  nicht an die Teilnehmer.
- **Für iPhone und iPad:** iOS 16.4 oder neuer, und Respawn muss über *Teilen → Zum Home-Bildschirm* als
  [App installiert](../teilnehmer/app-installieren.md) sein. In einem normalen Safari-Tab gibt es auf dem iPhone
  kein Push.

Respawn sendet mit der Go-Standardbibliothek; es kommt kein zusätzlicher Container und keine Bibliothek dazu.

## Firewall und Proxy

Der Server verbindet sich ausgehend per **HTTPS (Port 443)** mit diesen Adressen – nur sie nimmt Respawn als Ziel an:

| Browser | Push-Dienst |
|---|---|
| Chrome, Edge, Opera, Samsung Internet (Android und Computer) | `fcm.googleapis.com` |
| Firefox | `*.push.services.mozilla.com` |
| Safari (iPhone, iPad, Mac) | `*.push.apple.com` |
| Edge unter Windows (teils) | `*.notify.windows.com` |

Filtert eine Firewall ausgehenden Verkehr, müssen diese Namen erreichbar sein. Respawn verbindet direkt; die
üblichen Proxy-Variablen des Containers (`HTTPS_PROXY`, `NO_PROXY`) gelten wie bei jedem Go-Programm. Weiterleitungen
folgt Respawn nicht, und eine Adresse außerhalb der Liste nimmt es nicht an, auch wenn ein Browser sie meldet. Erlaubt
sind nur gewöhnliche Hostnamen: Eine IP-Adresse ist kein Push-Dienst, auch nicht in einer Schreibweise, die auf einen Namen der
Liste endet. Ein Gerät, das so gespeichert ist, löscht Respawn beim nächsten Versand, ohne sich zu verbinden.

## Ohne Internet

Fällt die Verbindung zu den Push-Diensten aus, läuft Respawn normal weiter: Push-Nachrichten warten in der
Warteschlange und werden nachgeschickt (Turnierstart und nächstes Spiel verfallen nach 2 Stunden, alle übrigen
nach 24 Stunden). Ist ein Push-Dienst nicht erreichbar, pausiert der Push-Kanal für den Durchlauf, statt bei jeder
Nachricht zu warten (Zeitlimit je Versuch 10 Sekunden). Discord und E-Mail laufen unabhängig davon. Siehe auch
[LAN-Betrieb](lan-betrieb.md).

Als Ausfall zählt das nur bei den festen Adressen `fcm.googleapis.com`, `updates.push.services.mozilla.com` und
`web.push.apple.com`. Jeder andere Name unter einem `*.` der Liste kommt allein vom Gerät und könnte erfunden sein. Er
hält deshalb niemanden auf: Zeitlimit 3 Sekunden, nur diese eine Nachricht wartet auf den nächsten Versuch.

Antwortet ein Push-Dienst nur gelegentlich mit „später noch einmal“ (Status 429 oder 5xx), versucht Respawn es mit
zunehmendem Abstand erneut.

## Schlüssel

Beim ersten Einschalten erzeugt Respawn ein Schlüsselpaar (P-256). Der **öffentliche** Schlüssel geht an die
Browser und steckt in jedem Abo; der **private** liegt verschlüsselt in der Datenbank und wird nie angezeigt.

- **Ein Abo gilt nur für den Schlüssel, mit dem es angelegt wurde.** *Neue Schlüssel erzeugen* unter Admin →
  Web-Push macht deshalb **alle Geräte** ungültig; sie werden gelöscht, und jedes Mitglied schaltet Push neu frei.
  Nötig ist das nur, wenn der private Schlüssel nicht mehr lesbar ist oder in falsche Hände geraten sein könnte.
- **`APP_SECRET_KEY` ändern** macht den privaten Schlüssel unlesbar. Admin → Web-Push zeigt dann einen roten Hinweis;
  Push bleibt aus, bis neue Schlüssel erzeugt sind.
- **Datenbank wiederherstellen** ([Backup und Updates](backup-und-updates.md)): Die Abos und der Schlüssel sind
  Teil der Datenbank und kommen mit. Das gilt nur mit demselben `APP_SECRET_KEY`.
- **Sitzung und Gerät hängen zusammen:** Meldet sich ein Mitglied ab (oder endet die Sitzung nach 30 Tagen),
  bekommt sein Gerät sofort keine Nachrichten mehr und steht in keiner Liste. So bekommt ein geteiltes Handy nach dem
  Abmelden keine Nachrichten der letzten Person mehr.

## Fehlersuche

- **Testnachricht** unter Admin → Web-Push an die eigenen Geräte; der **Letzte Fehler** nennt das Problem. Ist nur die
  Adresse eines einzelnen Geräts nicht erreichbar, steht das nicht dort, sondern nur im Log.
- Admin → Web-Push → *Push-Nachrichten* zeigt je Nachricht, ob sie gesendet wurde, wartet oder verworfen wurde
  (mit Grund, z. B. *kein Gerät (mehr) hinzugefügt* oder *vom Push-Dienst abgelehnt*).
- Im Log stehen Zeilen wie `push services unreachable, the other push messages wait for the next run`,
  `push message not sent, trying again later` oder `push service rejected a notification` mit der Fehlermeldung.
  Wer die Einstellungen ändert oder neue Schlüssel erzeugt, steht mit `push settings saved` und `push keys regenerated` darin.
- **Kein Knopf „Auf diesem Gerät aktivieren“:** Der Browser unterstützt kein Push oder die Seite ist nicht über HTTPS
  geöffnet; auf dem iPhone muss Respawn als App auf dem Home-Bildschirm liegen.
- **Erlaubnis verweigert:** Hat jemand die Frage des Browsers abgelehnt, fragt der Browser nicht noch einmal. Die
  Erlaubnis gibt es dann nur in den Einstellungen des Browsers (Seiteneinstellungen → Benachrichtigungen) zurück.
- **Nachricht kommt nicht an, obwohl „gesendet“ steht:** „Gesendet“ heißt, der Push-Dienst hat sie angenommen.
  Ob das Gerät sie anzeigt, hängt vom Gerät ab: Sparmodus, „Nicht stören“ und Akku-Optimierung unterdrücken sie.
- **Status 403 oder „abgelehnt“ bei allen Geräten:** Meist stimmen Schlüssel und Abos nicht zusammen (z. B. nach
  einer Wiederherstellung mit anderem Schlüssel). Neue Schlüssel erzeugen und die Geräte neu freischalten.

## Entwicklung

Im Dev-Stack läuft Push auf `http://localhost:8080`: Browser behandeln `localhost` als sichere Adresse, der Weg zum
Push-Dienst braucht aber Internet (Chrome und Edge sprechen mit Google, Firefox mit Mozilla). Die Tests sprechen
nie mit einem echten Push-Dienst; sie nutzen einen Fake im Prozess, der Signatur und Verschlüsselung unabhängig
prüft (`internal/webpush/webpushtest`, [Tests](../entwicklung/tests.md)).

---

[Zurück zur Übersicht](../README.md)
