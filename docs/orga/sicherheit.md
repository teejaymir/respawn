# Sicherheit

Unter **Admin → Sicherheit** siehst du, wen Respawn gerade abweist, und kannst solche Sperren vorzeitig aufheben.
Darunter steht, was in den letzten 90 Tagen aufgefallen ist: Sperren, abgewiesene Bots und blockierte Inhalte.

![Admin → Sicherheit](../bilder/admin-sicherheit.png)

## Inhalt

- [Recht](#recht)
- [Bekannte Zugangsdaten](#bekannte-zugangsdaten)
- [Gemeinsame Adresse](#gemeinsame-adresse)
- [Aktive Sperren](#aktive-sperren)
- [Bekannte Geräte](#bekannte-geräte)
- [Eine Sperre aufheben](#eine-sperre-aufheben)
- [Jemand sperrt absichtlich immer wieder](#jemand-sperrt-absichtlich-immer-wieder)
- [Vorfälle](#vorfälle)
- [Was gespeichert wird](#was-gespeichert-wird)
- [Was hier nicht steht](#was-hier-nicht-steht)

## Recht

Die Seite braucht das Recht **Sicherheit verwalten** (`security.manage`, Gruppe „Sicherheit“). Es ist nach der
Einrichtung **keiner Rolle zugewiesen** – nur Administratoren haben es, weil die Seite Netzadressen und eingetippte
E-Mail-Adressen zeigt und eine aufgehobene Sperre auch einem Angreifer hilft. Bei Bedarf unter
[Rollen & Rechte](nutzer-und-rollen.md#rollen-und-rechte) vergeben.

## Bekannte Zugangsdaten

Diesen Abschnitt sehen nur Administratoren, und nur wenn es etwas zu tun gibt: Respawn benutzt dann Zugangsdaten, die im öffentlichen
Quellcode stehen und die jeder nachlesen kann.

| Hinweis | Wie dringend |
|---|---|
| **Testkonten des Entwicklungssystems** (rot) | sofort: Wer deine Seite erreicht, kann sich damit anmelden, vielleicht als Administrator |
| **Client-Secret für Keycloak** (rot) | sofort: Wer dein Keycloak erreicht, kann damit Konten anlegen und Passwörter ändern |
| **Passwort der Datenbank** (gelb) | bei Gelegenheit: Es nützt nur jemandem, der schon im Netz der Container ist |

Was zu tun ist, auch wenn schon jemand Fremdes da war, steht Schritt für Schritt unter
[Fehlersuche → Bekannte Zugangsdaten](../betrieb/fehlersuche.md#bekannte-zugangsdaten). Dafür brauchst du Zugang zum Server. Der Hinweis verschwindet, sobald die Ursache
behoben ist, beim Passwort der Datenbank erst, wenn die Container neu erzeugt sind.

## Gemeinsame Adresse

Respawn unterscheidet Besucher an ihrer Netzadresse. Kommen fast alle von derselben, gelten die [Grenzen je Netz](#aktive-sperren) für sie zusammen: Ein Einziger kann
dann die Anmeldung für alle sperren, die sich auf ihrem Gerät noch nie angemeldet haben. Dieser Abschnitt erscheint, sobald sich seit dem letzten Start von
Respawn mindestens 10 Konten angemeldet haben und unter den letzten 20 mindestens 90 % dieselbe Adresse hatten. Bei Adressen, die unter `APP_TRUSTED_PROXIES` stehen, genügen zusammen 3 Konten unter den letzten 20. Er nennt die Adresse und den nächsten Schritt:

| Hinweis | Was wahrscheinlich dahintersteckt | Was hilft |
|---|---|---|
| **Adressen, die unter `APP_TRUSTED_PROXIES` stehen** (rot) | ein falscher Eintrag oder ein falsch eingerichteter Reverse Proxy. **Wahrscheinlich kann dann jeder Gast eine beliebige Adresse vortäuschen:** Keine Grenze je Netz hält ihn auf, und er kann fremde Adressen sperren lassen | sofort jemanden mit Zugang zum Server die [Schritte](../betrieb/https.md#unter-app_trusted_proxies-steht-schon-etwas) machen lassen. Saßen die Leute am Server selbst oder am Rechner des Proxys, kann alles stimmen, das zeigt die [Probe](../betrieb/https.md#prüfen-ob-es-stimmt) |
| **eigene Adresse von Respawn** (gelb) | Die Portweiterleitung des Containers verdeckt die Gäste, typisch für Podman ohne Root-Rechte mit offenem Port | ein Reverse Proxy direkt auf dem Server ([Schritte](../betrieb/https.md#wenn-respawn-alle-unter-einer-adresse-sieht)) |
| **interne Adresse** (gelb) | ein Reverse Proxy, den Respawn nicht kennt, ein Router, hinter dem die Gäste sitzen, oder ein Rechner, an dem sich viele nacheinander anmelden | beim Proxy nach diesen [Schritten](../betrieb/https.md#wenn-respawn-alle-unter-einer-adresse-sieht) vorgehen, beim Router hilft nur ein anderer Aufbau des Netzes, beim Rechner ist nichts zu tun |
| **öffentliche Adresse** (Information) | eine Halle hinter einem Internetanschluss, während der Server woanders steht | nichts, das ist normal. Kommen auch Leute, die gerade zu Hause sind, unter **genau dieser** Adresse an, gehört sie einem Proxy ([Schritte](../betrieb/https.md#sie-ist-öffentlich)) |

- **Trage die angezeigte Adresse nie einfach unter `APP_TRUSTED_PROXIES` ein.** Solange Gäste unter ihr ankommen, könnte sonst jeder eine beliebige Adresse
  vortäuschen, und keine Grenze je Netz griffe mehr.
- Die Karte „Sicherheit“ auf der Übersicht bekommt dieselbe Farbe, außer sie meldet schon etwas Dringenderes. Bei einer öffentlichen Adresse bleibt sie, wie sie ist.
- Der Hinweis verschwindet mit jedem Neustart, auch wenn nichts behoben ist, und kommt erst nach neuen Anmeldungen von 10 verschiedenen Konten wieder, der rote nach 3. Ob die Umstellung gewirkt hat,
  zeigt deshalb nur das Log ([prüfen](../betrieb/https.md#prüfen-ob-es-stimmt)).
- Fehlt der Hinweis, heißt das nicht, dass alles stimmt: Er braucht genug Anmeldungen, und bis Version `0.7.1` gibt es ihn nicht. Erreichen die Gäste den Server über **IPv6**, hat jeder eine eigene Adresse, die Grenzen
  zählen aber je /64-Netz. Auch dann gelten sie für alle zusammen, ohne dass etwas falsch eingestellt ist.

## Aktive Sperren

Respawn bremst, wer zu oft etwas versucht. Diese Grenzen gibt es:

| Sperre | Grenze | gilt für |
|---|---|---|
| Anmeldung je E-Mail und Netz | 5 Fehlversuche in 10 Minuten: falsches Passwort oder falscher [Code](../teilnehmer/konto.md#zwei-faktor-anmeldung). Wer nach dem richtigen Passwort die Seite „Code eingeben“ nur ansieht, zählt nicht, außer sein Passwort fehlt in Keycloak noch. Ein fehlender Code aus Keycloak zählt | diese E-Mail-Adresse aus diesem Netz, außer auf [bekannten Geräten](#bekannte-geräte) |
| Anmeldung je E-Mail und Netz, Server ausgelastet | 15 Versuche ohne Ergebnis in 10 Minuten: Jedes Mal stand da „Gerade melden sich sehr viele Personen gleichzeitig an … in einer Minute noch einmal“. Gibt es nur, solange Keycloak eingeschaltet ist | diese E-Mail-Adresse aus diesem Netz, außer auf [bekannten Geräten](#bekannte-geräte) |
| Anmeldung je Netz | 50 solche Fehlversuche in 10 Minuten, auch für verschiedene Konten | alle Anmeldungen aus diesem Netz, außer auf [bekannten Geräten](#bekannte-geräte) |
| Registrierung | 10 neue Konten in einer Stunde | das Netz |
| E-Mail-Adressen abfragen | 30 Antworten in einer Stunde, die verraten, ob es zu einer E-Mail-Adresse ein Konto gibt. Registrieren und **E-Mail ändern** zählen zusammen | das Netz |
| Bestätigungsmail anfordern | 20 Anfragen in einer Stunde | das Netz |
| Passwort vergessen | 20 Anfragen in einer Stunde | das Netz |
| Passwortabfrage im Konto | 5 Fehlversuche in 10 Minuten beim Ändern von Passwort, E-Mail oder [Zwei-Faktor-Anmeldung](../teilnehmer/konto.md#zwei-faktor-anmeldung): falsches aktuelles Passwort, falscher oder fehlender Code (beim Einrichten der App zählt nur das Passwort) | das angemeldete Konto |
| Passwortabfrage im Konto, Server ausgelastet | 15 Versuche ohne Ergebnis in 10 Minuten, mit derselben Meldung wie bei der Anmeldung. Gibt es nur bei Team-Mitgliedern mit Keycloak-Konto | das angemeldete Konto |
| Codes der Zwei-Faktor-Anmeldung, fremde Geräte oder bekannte Geräte | 10 falsche Codes in einer Stunde. Danach gilt jeder als falsch, auch der richtige, ohne dass die Meldung es verrät. Codes, die in Keycloak eingerichtet sind, zählen hier nicht | das Konto. Seine [bekannten Geräte](#bekannte-geräte) und alle anderen zählen getrennt, es können also beide Sperren dastehen. Wer angemeldet ist, zählt als bekanntes Gerät |
| Nickname-Suche beim Bezahlen | 30 Namen in einer Stunde, für die nicht bezahlt werden kann | das angemeldete Konto |
| Team-Änderungen bei Turnieren | 30 in einer Stunde: Team gründen, beitreten, Mitglied entfernen, Kapitänsamt übergeben, auflösen. Verlassen und Auflösen gehen trotz Sperre | das angemeldete Konto |

**Netz** ist die Adresse, mit der jemand auf Respawn zugreift (bei IPv6 das ganze /64-Netz). Sitzen viele Gäste hinter
einer [gemeinsamen Adresse](#gemeinsame-adresse), trifft eine Netz-Sperre alle,
bei der Anmeldung alle außer den [bekannten Geräten](#bekannte-geräte).

- Jede Sperre läuft **von selbst** ab; die Spalte **Gesperrt bis** nennt den Zeitpunkt.
- Antwortet Keycloak nicht, zählen Anmeldungen mit unbekannten Adressen nicht zu den 50 je Netz, sonst sperrte ein Ausfall
  die ganze LAN aus. Dafür gilt solange eine eigene Grenze von 300 je Netz, auch sie nicht für bekannte Geräte. Sie steht ebenfalls als **Anmeldung je Netz** da
  und endet etwa eine Minute nach dem Ausfall, auch wenn **Gesperrt bis** später nennt.
- Melden sich in einem Augenblick sehr viele zugleich an, bittet Respawn einzelne, es gleich noch einmal zu versuchen. Das ist
  keine Sperre und steht nicht hier. Heißt es dagegen „in **einer Minute** noch einmal“, sperrt Respawn nach dem 15. Mal in 10 Minuten, solange Keycloak eingeschaltet ist (Zeilen mit **Server ausgelastet**, nicht in Version `0.7.1`). Wer das absichtlich auslöst, hält vor allem sein eigenes Netz auf (bis Version `0.7.1` alle). Hört es
  nicht auf, helfen diese [Schritte](../betrieb/fehlersuche.md#gerade-melden-sich-sehr-viele-personen-gleichzeitig-an).
- **E-Mail-Adressen abfragen:** Wer sich registriert, erfährt, ob es zu der Adresse schon ein Konto gibt. Nach 30 solchen Antworten lehnt
  Respawn aus diesem Netz jede weitere Registrierung und jede Änderung der E-Mail-Adresse ab, bis die ältesten davon eine Stunde her sind. Anmelden geht weiter.
  Es zählen „wird bereits verwendet“, „Nickname ist bereits vergeben“ (dann ist die Adresse frei), eine Ablehnung durch Keycloak (Passwort, Name
  oder andere Angaben), eine geänderte Adresse und eine abgebrochene Anfrage. Neue Konten zählen nur bei **Registrierung**, zu
  kurze oder verschieden eingetippte Passwörter gar nicht.
- Steht „noch niemand abgewiesen“ dabei, ist die Grenze erreicht, aber es kam seither kein weiterer Versuch.
- Gehört die E-Mail-Adresse zu einem Konto, steht der Nickname dabei. Eine Adresse ohne Nickname hat kein Konto –
  jemand hat sich vertippt oder rät.
- Die Liste zeigt höchstens 200 Sperren, die neuesten zuerst.

## Bekannte Geräte

Wer sich auf einem Gerät schon einmal angemeldet hat, kommt dort auch dann hinein, wenn **andere** aus demselben Netz die Anmeldung gesperrt haben. Dafür hat jedes Konto auf seinen
bekannten Geräten eigene 5 Fehlversuche in 10 Minuten und eigene 15 Versuche bei ausgelastetem Server. Sind sie verbraucht, gelten für das Gerät dieselben Grenzen wie für jedes andere.

- **Gemeint ist der Browser.** Er merkt sich bis zu 5 Konten, jedes bis 400 Tage nach der letzten Anmeldung auf diesem Gerät. Abmelden ändert daran nichts.
- **Neu ist ein Gerät,** wenn jemand einen anderen Browser oder ein privates Fenster benutzt, die Cookies gelöscht oder seine E-Mail-Adresse geändert hat, und ebenso, **wenn die Seite unter einer
  anderen Adresse aufgerufen wird:** Wer sich zu Hause unter dem Namen angemeldet hat, ist vor Ort unter der IP-Adresse des Servers wieder neu.
- **Vor der LAN:** Orga und Administratoren melden sich auf den Geräten, die sie vor Ort benutzen, einmal an, und zwar unter der Adresse, die dort gilt.
- **Seit dem Update zählt nur eine neue Anmeldung.** Bis Version `0.7.1` gibt es bekannte Geräte nicht, dort trifft eine Sperre alle. Wer beim Update angemeldet war, bleibt es, sein Gerät ist aber noch nicht bekannt: einmal
  abmelden und wieder anmelden.

## Eine Sperre aufheben

Typischer Fall: Ein Gast hat sein Passwort mehrmals falsch eingegeben und liest „Zu viele Fehlversuche“.

1. Öffne **Admin → Sicherheit** und suche die Zeile mit der E-Mail-Adresse oder dem Nickname.
2. Klicke auf **Entsperren** und bestätige die Rückfrage.
3. Der Gast kann es sofort wieder versuchen. Weiß er sein Passwort nicht mehr, hilft **Passwort vergessen** oder ein
   neues Passwort unter [Admin → Nutzer](nutzer-und-rollen.md#nutzer-anlegen-und-bearbeiten).

Gut zu wissen:

- **Vorsicht bei „Anmeldung je Netz“:** 50 Fehlversuche in 10 Minuten können auch bedeuten, dass jemand Passwörter
  durchprobiert. Nach dem Aufheben kann er sofort weitermachen. Schau vorher in den Vorfällen nach, ob viele
  verschiedene Adressen aus diesem Netz kamen.
- **Ebenso bei „E-Mail-Adressen abfragen“:** Vielleicht probiert jemand aus, welche Adressen ein Konto haben, und macht nach dem Aufheben
  weiter. Der Vorfall nennt nur das Netz. Mehr sieht, wer den Server betreut, im [Log der App](../betrieb/fehlersuche.md#logs-lesen): die Zeilen `request` mit
  `method=POST`, `path=/register` oder `path=/account/email` und diesem Netz unter `client`.
  - **Viele davon in kurzer Zeit oder in gleichen Abständen:** ein Skript. Lass die Sperre stehen. Wer aus diesem Netz auf ein Konto
    oder eine neue Adresse wartet, bekommt sie von dir unter [Admin → Nutzer](nutzer-und-rollen.md#nutzer-anlegen-und-bearbeiten).
  - **Über die Stunde verteilt, und hinter der Adresse sitzt eine ganze Halle:** Entsperren.
  - **Alle Besucher haben dieselbe Adresse, auch von zu Hause:** Dann trifft jede Netz-Sperre alle. Entsperren und nach diesen
    [Schritten](../betrieb/https.md#wenn-respawn-alle-unter-einer-adresse-sieht) vorgehen.
- **Bei „Server ausgelastet“ kommt es darauf an, wer betroffen ist:**
  - **Gäste beim Einlass:** Ihr Passwort konnte niemand prüfen, es muss nicht falsch sein. Warte, bis der Ansturm vorbei ist, und entsperre dann. Vorher lesen sie nur wieder „Gerade melden sich sehr viele Personen gleichzeitig an“.
  - **Team-Mitglieder mit Keycloak-Konto:** Sieh zuerst nach, ob Keycloak antwortet: **Admin → Keycloak → Verbindung testen**.
    - **Keycloak antwortet nicht:** Dann gilt für sie dasselbe wie für Gäste, warten und entsperren. Ein neues Passwort hilft nicht und lässt sich solange auch nicht setzen.
    - **Keycloak antwortet:** Mit richtigem Passwort und, falls eingerichtet, dem Code kommen sie meist trotz Auslastung hinein. Sind sie gesperrt, stimmt wahrscheinlich eins davon nicht. Kam die Seite „Code eingeben“, ist es der Code. Wer sein Passwort nicht mehr weiß,
      nimmt **Passwort vergessen**. Liegt es am Code, hilft [diese Liste](../teilnehmer/konto.md#ein-code-wird-abgelehnt), und sind Handy und Ersatzcodes weg, [entfernst](nutzer-und-rollen.md#jemand-hat-handy-und-ersatzcodes-verloren) du ihn. Entsperre erst danach.
  - **Viele Zeilen, obwohl kaum jemand da ist, oder immer wieder dieselbe E-Mail-Adresse, und die Person war es nicht selbst:** Dann hält wahrscheinlich jemand den Server absichtlich beschäftigt und probiert Passwörter. Lass die Sperren stehen und geh nach diesen
    [Schritten](../betrieb/fehlersuche.md#gerade-melden-sich-sehr-viele-personen-gleichzeitig-an) vor.
- **Codes zur Pflicht machen** und sehen, wie viele noch keinen haben: [Zweiten Faktor verlangen](zwei-faktor-pflicht.md).
- **Bei „Codes der Zwei-Faktor-Anmeldung“ zuerst nachfragen:** So weit kommt nur, wer das Passwort kennt (fällt Keycloak aus, genügt manchmal auch ein altes). Frag die Person, ob sie es selbst war.
  - **Ja:** Entsperren. Stimmen ihre Codes weiter nicht, geht meist die Uhr auf Handy oder [Server](../betrieb/fehlersuche.md#codes-aus-der-app-werden-abgelehnt) falsch. Ein Ersatzcode hilft, sonst [entfernst](nutzer-und-rollen.md#jemand-hat-handy-und-ersatzcodes-verloren) du den Code.
  - **Nein:** Jemand kennt ihr Passwort. Gib dem Konto zuerst ein [neues](nutzer-und-rollen.md#nutzer-anlegen-und-bearbeiten), das meldet es überall ab. Entsperre erst danach. Den Code lässt du eingerichtet, er hat das
    Konto gerade geschützt.
- Entsperren hebt genau **eine** Sperre auf. Die Fehlversuche zählen weiter für das ganze Netz, auch wenn du die Sperre
  einer einzelnen E-Mail-Adresse aufhebst.
- Entsperren ändert nichts am Konto. Ein Konto, das unter **Admin → Nutzer** gesperrt ist, bleibt gesperrt.
- Wer entsperrt hat, steht danach in den Vorfällen.
- Während du ein anderes Konto [übernommen](nutzer-und-rollen.md#nutzer-übernehmen) hast, geht Entsperren nicht.

## Jemand sperrt absichtlich immer wieder

Anzeichen: Kaum ist eine Sperre der Anmeldung aufgehoben, steht sie wieder da, für das ganze Netz oder immer für dasselbe Konto.

1. **Wer angemeldet ist, bleibt es** und arbeitet weiter: jetzt nicht abmelden. Alle anderen melden sich auf dem Gerät an, auf dem sie das schon einmal getan haben. [Bekannte Geräte](#bekannte-geräte) betrifft die
   Sperre nicht (bis Version `0.7.1` schon).
2. **Prüfe, wen die Sperre trifft.** Ist der Abschnitt [Gemeinsame Adresse](#gemeinsame-adresse) **rot,** können die Adressen bei den Sperren und im Log vorgetäuscht sein, such also kein Gerät danach. Lass zuerst den
   [falschen Eintrag entfernen](../betrieb/https.md#unter-app_trusted_proxies-steht-schon-etwas), das hebt auch alle Sperren auf. Kommt danach wieder eine, mach hier weiter. Zeigt die Probe dort, dass der Eintrag stimmt, sind die Adressen echt, lies dann gleich weiter. Nennt der Abschnitt [Gemeinsame Adresse](#gemeinsame-adresse) dieselbe Adresse wie die Spalte **Netz**, sind es alle. Sonst sieh im [Log der App](../betrieb/fehlersuche.md#logs-lesen) nach, ob auch andere
   Besucher aus diesem Netz kommen (Zeilen `request`, Angabe `client`; bei IPv6 zählen die ersten vier Blöcke). Hat es nur ein Anschluss, such das Gerät mit dieser Adresse: Alle anderen kommen weiter hinein, und du bist hier fertig.
3. **Neue Geräte hineinlassen:** Trenne das Netz der Gäste kurz vom Server, hebe alle Sperren der Anmeldung auf und lass die Leute sich einmal anmelden, zum Beispiel über das Netz der Orga und unter derselben Adresse der Seite. Danach sind ihre
   Geräte bekannt. Ohne das Trennen ist ein Skript meist schneller. Nennt der Hinweis eine **öffentliche** Adresse, geht es auch ohne: Die Person meldet sich einmal über Mobilfunk an, am PC über den Hotspot des Handys.
4. **Kommt niemand mehr mit dem Recht „Sicherheit verwalten“ hinein,** trenne ebenfalls das Netz der Gäste und starte die App neu (`podman compose restart app` auf dem Server). Das hebt alle Sperren auf. Melde dich
   an, bevor du das Netz wieder verbindest. Hat `app` keine [feste Adresse](../betrieb/https.md#was-die-app-vom-proxy-braucht), kann sie sich dabei ändern. Steht sie unter `APP_TRUSTED_PROXIES`, sieh danach nach, ob sie noch stimmt.
5. **Auf Dauer hilft nur, dass Respawn die Gäste auseinanderhält** ([Schritte](../betrieb/https.md#wenn-respawn-alle-unter-einer-adresse-sieht)). Danach trifft eine Sperre nur noch das Netz, aus dem geraten wird. Angemeldet und
   bekannt bleiben die Geräte dabei nur, wenn die Seite unter demselben Namen erreichbar bleibt. Zieht sie um, etwa von der IP-Adresse des Servers auf eine Domain, melden sich alle neu an. Mitten in der LAN lohnt sich das also nur, wenn der Name
   bleibt. Gehört die gemeinsame Adresse dem Internetanschluss der Halle, geht es nicht, dort bleiben die Schritte 1 und 3.

## Vorfälle

Die Liste zeigt die neuesten Einträge zuerst; mit dem Auswahlfeld filterst du nach einer Art.

| Art | Bedeutung |
|---|---|
| Anmeldung gesperrt, Registrierung gesperrt, Bestätigungsmail gesperrt, Passwort vergessen gesperrt, Passwortabfrage im Konto gesperrt, Codes gesperrt, Nickname-Suche gesperrt, Team-Änderungen gesperrt | Eine der [Grenzen](#aktive-sperren) hat jemanden abgewiesen, unter **Einzelheiten** steht welche („Registrierung gesperrt“ kann auch **E-Mail-Adressen abfragen** sein); „aktiv“ oder „beendet“ zeigt, ob die Sperre noch läuft |
| Bot bei der Registrierung abgewiesen | Das Formular wurde automatisch ausgefüllt; unter **Einzelheiten** steht, woran Respawn das erkannt hat |
| CSP-Verstoß | Der Browser eines Besuchers hat einen Inhalt blockiert, den die Seite nicht laden darf – meist wegen einer Browser-Erweiterung, siehe [Fehlersuche](../betrieb/fehlersuche.md#log-zeile-csp-violation) |
| Entsperrt | Jemand hat eine Sperre aufgehoben, mit Nickname |
| Weitere Vorfälle unterdrückt | Es kamen mehr Vorfälle einer Art, als Respawn speichert; die Zahl steht dabei |

- Eine Sperre steht **einmal** in der Liste, nicht jeder abgewiesene Versuch. Derselbe Bot und derselbe CSP-Verstoß
  aus einem Netz erscheinen höchstens einmal je Stunde.
- Je Art speichert Respawn höchstens 200 Einträge je Stunde und 2000 insgesamt. So kann niemand mit gefälschten Meldungen
  die Sperren aus der Liste drängen.
- Ein einzelner CSP-Verstoß oder Bot ist kein Grund zur Sorge. Auffällig sind viele Sperren der Anmeldung für
  **verschiedene** Adressen in kurzer Zeit.

## Was gespeichert wird

Für die [bekannten Geräte](#bekannte-geräte) setzt Respawn bei der Anmeldung das Cookie `respawn_known_devices` (400 Tage). Es enthält je Konto ein Kennzeichen, aus dem sich die E-Mail-Adresse nicht ablesen
lässt, und meldet niemanden an. Auf dem Server wird dazu nichts gespeichert. Nenne das Cookie in deiner Datenschutzerklärung.

Ein Vorfall enthält Zeit, Art, Netzadresse, die eingetippte E-Mail-Adresse und – wenn es eines gibt – das Konto. Passwörter
stehen nie darin. Das sind personenbezogene Daten; erwähne sie in deiner Datenschutzerklärung.

- Einträge verschwinden nach **90 Tagen** von selbst.
- Wird ein Konto gelöscht, verliert der Vorfall den Verweis auf das Konto. Die eingetippte E-Mail-Adresse bleibt bis zum
  Ablauf der 90 Tage stehen.

Hat jemand eine [Zwei-Faktor-Anmeldung](../teilnehmer/konto.md#zwei-faktor-anmeldung), speichert Respawn den Schlüssel der App verschlüsselt, die Ersatzcodes nur als Prüfwert und das Datum der Einrichtung. An jeder Anmeldung steht, ob sie mit App,
mit Ersatzcode oder über Keycloak bestätigt wurde. Alles davon verschwindet mit dem Konto, in Backups bleibt es, bis du sie löschst.

## Was hier nicht steht

- **Sperren eines vorgeschalteten Proxys**, zum Beispiel Bans von BunkerWeb. Wer die Seite „403 Forbidden“ oder „429 Too
  Many Requests“ statt einer Respawn-Seite sieht, wurde vom Proxy abgewiesen – siehe
  [BunkerWeb](../betrieb/bunkerweb.md#respawn-sperre-oder-ban-von-bunkerweb).
- **Einzelne Fehlversuche** unterhalb der Grenze.
- **Sperren vor einem Neustart:** Die Zähler liegen im Arbeitsspeicher, ein Neustart der App hebt alle Sperren auf. Die
  Vorfälle bleiben. Laufen mehrere Instanzen von Respawn, zählt jede für sich, und die Seite zeigt nur die Sperren der
  Instanz, die sie ausliefert.

---

[Zurück zur Übersicht](../README.md)
