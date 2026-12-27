# Sicherheit

Unter **Admin → Sicherheit** siehst du, wen Respawn gerade abweist, und kannst solche Sperren vorzeitig aufheben.
Darunter steht, was in den letzten 90 Tagen aufgefallen ist: Sperren, abgewiesene Bots und blockierte Inhalte.

![Admin → Sicherheit](../bilder/admin-sicherheit.png)

## Inhalt

- [Recht](#recht)
- [Aktive Sperren](#aktive-sperren)
- [Eine Sperre aufheben](#eine-sperre-aufheben)
- [Vorfälle](#vorfälle)
- [Was gespeichert wird](#was-gespeichert-wird)
- [Was hier nicht steht](#was-hier-nicht-steht)

## Recht

Die Seite braucht das Recht **Sicherheit verwalten** (`security.manage`, Gruppe „Sicherheit“). Es ist nach der
Einrichtung **keiner Rolle zugewiesen** – nur Administratoren haben es, weil die Seite Netzadressen und eingetippte
E-Mail-Adressen zeigt und eine aufgehobene Sperre auch einem Angreifer hilft. Bei Bedarf unter
[Rollen & Rechte](nutzer-und-rollen.md#rollen-und-rechte) vergeben.

## Aktive Sperren

Respawn bremst, wer zu oft etwas versucht. Diese Grenzen gibt es:

| Sperre | Grenze | gilt für |
|---|---|---|
| Anmeldung je E-Mail und Netz | 5 falsche Passwörter in 10 Minuten | diese E-Mail-Adresse aus diesem Netz |
| Anmeldung je Netz | 50 falsche Passwörter in 10 Minuten, auch für verschiedene Konten | alle Anmeldungen aus diesem Netz |
| Registrierung | 10 neue Konten in einer Stunde | das Netz |
| Bestätigungsmail anfordern | 20 Anfragen in einer Stunde | das Netz |
| Passwort vergessen | 20 Anfragen in einer Stunde | das Netz |
| Passwortabfrage im Konto | 5 falsche aktuelle Passwörter in 10 Minuten beim Ändern von Passwort oder E-Mail | das angemeldete Konto |
| Nickname-Suche beim Bezahlen | 30 Namen in einer Stunde, für die nicht bezahlt werden kann | das angemeldete Konto |
| Team-Änderungen bei Turnieren | 30 in einer Stunde: Team gründen, beitreten, Mitglied entfernen, Kapitänsamt übergeben, auflösen. Verlassen und Auflösen gehen trotz Sperre | das angemeldete Konto |

**Netz** ist die Adresse, mit der jemand auf Respawn zugreift (bei IPv6 das ganze /64-Netz). Sitzen viele Gäste hinter
einer gemeinsamen Adresse, trifft eine Netz-Sperre alle.

- Jede Sperre läuft **von selbst** ab; die Spalte **Gesperrt bis** nennt den Zeitpunkt.
- Antwortet Keycloak nicht, zählen Anmeldungen mit unbekannten Adressen nicht zu den 50 je Netz, sonst sperrte ein Ausfall
  die ganze LAN aus. Dafür gilt solange eine eigene Grenze von 300 je Netz. Sie steht ebenfalls als **Anmeldung je Netz** da
  und endet etwa eine Minute nach dem Ausfall, auch wenn **Gesperrt bis** später nennt.
- Melden sich in einem Augenblick sehr viele zugleich an, bittet Respawn einzelne, es gleich noch einmal zu versuchen. Das ist
  keine Sperre und steht nicht hier.
- Steht „noch niemand abgewiesen“ dabei, ist die Grenze erreicht, aber es kam seither kein weiterer Versuch.
- Gehört die E-Mail-Adresse zu einem Konto, steht der Nickname dabei. Eine Adresse ohne Nickname hat kein Konto –
  jemand hat sich vertippt oder rät.
- Die Liste zeigt höchstens 200 Sperren, die neuesten zuerst.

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
- Entsperren hebt genau **eine** Sperre auf. Die Fehlversuche zählen weiter für das ganze Netz, auch wenn du die Sperre
  einer einzelnen E-Mail-Adresse aufhebst.
- Entsperren ändert nichts am Konto. Ein Konto, das unter **Admin → Nutzer** gesperrt ist, bleibt gesperrt.
- Wer entsperrt hat, steht danach in den Vorfällen.
- Während du ein anderes Konto [übernommen](nutzer-und-rollen.md#nutzer-übernehmen) hast, geht Entsperren nicht.

## Vorfälle

Die Liste zeigt die neuesten Einträge zuerst; mit dem Auswahlfeld filterst du nach einer Art.

| Art | Bedeutung |
|---|---|
| Anmeldung gesperrt, Registrierung gesperrt, Bestätigungsmail gesperrt, Passwort vergessen gesperrt, Passwortabfrage im Konto gesperrt, Nickname-Suche gesperrt, Team-Änderungen gesperrt | Eine der [Grenzen](#aktive-sperren) hat jemanden abgewiesen; „aktiv“ oder „beendet“ zeigt, ob die Sperre noch läuft |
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

Ein Vorfall enthält Zeit, Art, Netzadresse, die eingetippte E-Mail-Adresse und – wenn es eines gibt – das Konto. Passwörter
stehen nie darin. Das sind personenbezogene Daten; erwähne sie in deiner Datenschutzerklärung.

- Einträge verschwinden nach **90 Tagen** von selbst.
- Wird ein Konto gelöscht, verliert der Vorfall den Verweis auf das Konto. Die eingetippte E-Mail-Adresse bleibt bis zum
  Ablauf der 90 Tage stehen.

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
