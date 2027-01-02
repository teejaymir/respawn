# Keycloak

Respawn kann optional an einen **Keycloak**-Server angebunden werden. Die Nutzer merken davon nichts:
Sie melden sich weiter mit E-Mail und Passwort an, dazu mit einem Code, wenn sie
in Keycloak einen [eingerichtet haben](#zweiter-faktor-in-keycloak). Ein Keycloak-Konto bekommen nur **Team-Mitglieder**,
Teilnehmer bleiben in Respawn. Diese Seite zeigt, wie du Keycloak dafür vorbereitest und die Verbindung
in Respawn einträgst.

## Inhalt

- [Was die Anbindung macht](#was-die-anbindung-macht)
- [Wer ein Keycloak-Konto bekommt](#wer-ein-keycloak-konto-bekommt)
- [Voraussetzungen](#voraussetzungen)
- [Realm und Client einrichten](#realm-und-client-einrichten)
- [Beispiel: Keycloak im Compose-Stack](#beispiel-keycloak-im-compose-stack)
- [Verbindung in Respawn eintragen](#verbindung-in-respawn-eintragen)
- [Verbindung testen](#verbindung-testen)
- [Nutzerverwaltung](#nutzerverwaltung)
- [Anmeldung und Konten](#anmeldung-und-konten)
- [Zweiter Faktor in Keycloak](#zweiter-faktor-in-keycloak)
- [Nutzer nach Keycloak übertragen](#nutzer-nach-keycloak-übertragen)
- [Nutzer aus Keycloak übernehmen](#nutzer-aus-keycloak-übernehmen)
- [Rollen und Konten in Keycloak](#rollen-und-konten-in-keycloak)
- [Update: nur noch Team-Mitglieder](#update-nur-noch-team-mitglieder)
- [Beispiel: Nextcloud](#beispiel-nextcloud)
- [Keycloak wieder loswerden](#keycloak-wieder-loswerden)

## Was die Anbindung macht

- **Transparenter Login:** Respawn prüft E-Mail und Passwort im Hintergrund bei Keycloak
  (Token-Endpunkt, „Direct Access Grant“). Das normale Anmeldeformular bleibt. Das Passwort läuft also durch Respawn: Auch vor
  Respawn gehört deshalb [HTTPS](https.md), im LAN ebenso ([warum](lan-betrieb.md#http-oder-https)).
- **Konten verwalten:** Über die Admin-REST-API von Keycloak legt Respawn die Konten der Team-Mitglieder an,
  setzt Passwörter, ändert E-Mail-Adressen und sperrt die Konten ehemaliger Mitglieder. Dafür nutzt es ein
  **Service-Account** des Clients.
- **Respawn löscht nie Nutzer, Realms oder Clients in Keycloak** – der Realm kann auch anderen
  Anwendungen dienen. Gelöscht werden höchstens die Gruppen, die Respawn selbst angelegt hat
  (siehe [Rollen und Konten in Keycloak](#rollen-und-konten-in-keycloak)).
- **Das Client-Secret** wird verschlüsselt in der Datenbank abgelegt (AES-256-GCM, Schlüssel
  `APP_SECRET_KEY`) und nie wieder im Browser angezeigt. Wird der Schlüssel geändert, lässt es sich nicht mehr
  lesen; Admin → Keycloak weist darauf hin – dann das Client-Secret neu eintragen.

Ist Keycloak nicht erreichbar, startet und läuft Respawn trotzdem; was das für die Anmeldung bedeutet,
steht unter [Anmeldung und Konten](#anmeldung-und-konten).

## Wer ein Keycloak-Konto bekommt

Ein Keycloak-Konto öffnet auch die anderen Apps der Orga (z. B. Nextcloud). Deshalb haben nur
**Team-Mitglieder** eines: Konten mit mindestens einer Rolle mit der Eigenschaft **Team**
([Team](../orga/team.md)). Alle anderen bleiben lokal, ebenso Administratoren ohne Team-Rolle. Der erste
Administrator bleibt immer lokal.

**Eintritt ins Team** (Rolle zugewiesen, oder eine Rolle bekommt „Team“): Respawn legt in Keycloak ein
Konto **ohne Passwort** an und verknüpft es. Ist die Adresse in Respawn nicht bestätigt, steht sie auch dort als nicht
bestätigt (siehe [Neues Mitglied mit unbestätigter Adresse](#neues-mitglied-mit-unbestätigter-adresse)). Gibt es dort schon ein Konto mit der E-Mail-Adresse, wird es
nur verknüpft – und nur, wenn die Adresse in Keycloak **und** in Respawn bestätigt ist. Sie muss bis auf Groß- und
Kleinschreibung genau dieselbe sein. Findet Keycloak ein Konto, dessen Adresse nur gleich aussieht (etwa mit dem
Kelvin-Zeichen statt `k`), meldet der Bericht sie als in Keycloak nicht bestätigt. Gesperrte Konten
und Konten, die noch auf die Bestätigung ihrer Adresse warten, kommen erst dazu, wenn sie entsperrt bzw.
bestätigt sind – für ein gesperrtes Konto legt Respawn nie ein neues Keycloak-Konto an.

**Welches Passwort nach dem Verknüpfen gilt:** Hat das Keycloak-Konto noch keins, wandert das lokale beim
nächsten Login dorthin ([Ausnahme](#codes-auf-beiden-seiten): Codes auf beiden Seiten). Hat es schon eins, gilt das aus Keycloak. Ein neues Passwort setzt sich trotzdem durch,
wenn es zusammen mit der Team-Rolle gespeichert oder über „Passwort vergessen?“ gesetzt wird: Respawn gibt es
dann zuerst an Keycloak. Dafür muss die Adresse auf beiden Seiten bestätigt sein; ein eingelöster Link zählt als
Bestätigung in Respawn.

Willst du jemandem **mit der Team-Rolle ein neues Passwort** geben und gibt es in Keycloak schon ein Konto mit der Adresse, halte diese Reihenfolge ein:

1. Sieh in Keycloak beim Nutzer nach, ob **Email verified** an ist, auch wenn die Adresse in Respawn bestätigt ist: Hat die Person sie erst nach
   dem Austritt aus dem Team bestätigt, etwa mit „Passwort vergessen?“, weiß Keycloak nichts davon. Ist es aus, prüfe, dass die Adresse der Person gehört, und
   schalte es ein.
2. Steht die Adresse in Respawn auf „nicht bestätigt“, klicke auf **Als bestätigt markieren**.
3. Speichere Team-Rolle und neues Passwort zusammen.

Andersherum, oder ohne **Email verified**, gilt nach dem Verknüpfen weiter das alte aus Keycloak. Ist das schon passiert, setze das Passwort unter Admin → Nutzer noch einmal: Bei einem verknüpften
Konto geht es direkt nach Keycloak.

Ist das Keycloak-Konto, das verknüpft wird, deaktiviert, **aktiviert Respawn es wieder** (wenn das Mitglied
sich in Respawn anmelden darf) – auch bei abgeschalteter Steuerung und auch, wenn es jemand von Hand in
Keycloak deaktiviert hat. Wer nicht hineinkommen soll, wird in Respawn gesperrt oder verliert die
Team-Rolle.

**Austritt aus dem Team** (Team-Rolle entzogen, „Team“ an der Rolle abgeschaltet, Rolle gelöscht): Das
Keycloak-Konto wird **sofort deaktiviert** und aus den Rollengruppen genommen, danach wird die
Verknüpfung gelöst. Respawn löscht es nie. Ab dann prüft Respawn das Passwort selbst: Mit einer lokalen
Kopie klappt die Anmeldung sofort, sonst braucht die Person „Passwort vergessen?“, oder ein Administrator
setzt ein Passwort. Ist Keycloak dabei nicht erreichbar, bleibt die Verknüpfung bestehen, bis der nächste
vollständige Lauf den Austritt nachholt.

**Rückkehr ins Team mit unbestätigter Adresse:** Wer seine Adresse bis zum Austritt aus dem Team nicht bestätigt hat, ob nie oder
seit der letzten Änderung, wird bei der Rückkehr nicht von selbst wieder verknüpft. Dasselbe gilt, wenn das Konto in Respawn gelöscht
wurde und später eins mit derselben Adresse neu entsteht. Die Adresse muss dafür auf
beiden Seiten bestätigt sein, und das gelöste Keycloak-Konto erreicht Respawn nicht mehr.

1. Prüfe, dass die Adresse wirklich dieser Person gehört, zum Beispiel mit einer Mail, auf die sie antwortet. Ist sie falsch,
   berichtige sie zuerst in Respawn. Gibt es zur richtigen Adresse in Keycloak noch kein Konto, legt Respawn beim Speichern eins an, und du musst sie nur noch
   bestätigen lassen. Gibt es eins, mach mit diesem weiter. Hat jemand bei dem Konto mit der falschen Adresse schon **Email verified** eingeschaltet, schalte es dort wieder aus.
2. Setze in Keycloak beim Nutzer **Email verified**.
3. Lass danach die Adresse in Respawn bestätigen (oder klicke auf **Als bestätigt markieren**), dann verknüpft Respawn das Konto. War
   sie in Respawn schon bestätigt, speichere das Konto unter Admin → Nutzer noch einmal; mit Steuerung genügt der nächste Abgleich.

Bis dahin meldet sich die Person bei Respawn
mit ihrem lokalen Passwort oder über „Passwort vergessen?“ an. Solange die Adresse in Keycloak unbestätigt ist, bleibt
ein neues Passwort nur in Respawn, und nach dem Verknüpfen gilt das aus Keycloak. Setze es deshalb danach noch einmal.

**Sperren ist kein Austritt:** Ein gesperrtes Team-Mitglied bleibt verknüpft.

Das gilt immer, wenn die Anbindung aktiv ist – **auch ohne** „Respawn steuert Gruppen und Konten in
Keycloak“:

| Wann | Mit Steuerung | Ohne Steuerung |
|---|---|---|
| Änderung in Respawn (Rollen, „Team“, Entsperren, Adresse bestätigt) | Eintritt und Austritt sofort | Eintritt und Austritt sofort |
| Vollständiger Lauf: etwa eine Minute nach dem Start, dann alle 10 Minuten und beim Speichern der Einstellungen | löst Verknüpfte ohne Team-Rolle und verknüpft fehlende Team-Mitglieder | löst nur Verknüpfte ohne Team-Rolle; fehlende Mitglieder legt er nicht an (dafür gibt es [die Übertragung](#nutzer-nach-keycloak-übertragen)) |

Was bei einem vollständigen Lauf nicht geklappt hat (z. B. ein Mitglied, dessen Adresse in Keycloak
unbestätigt ist), steht unter Admin → Keycloak → „Abgleich mit Keycloak“ bei den Problemen
(siehe [Keycloak lehnt etwas ab](#keycloak-lehnt-etwas-ab)). Eine abgelehnte
Verknüpfung steht zusätzlich als Warnung mit der Nutzer-ID im Log – ohne Steuerung nur dort.

### Neues Mitglied mit unbestätigter Adresse

Eine Adresse, die jemand für sein Konto einträgt, muss nicht ihm gehören, und bei einem Konto, das die Orga anlegt, hat sie noch niemand bestätigt.
In Keycloak steht so eine Adresse deshalb ohne **Email verified**, bis sie in Respawn bestätigt ist: Sonst hielten andere Apps die Person für die Besitzerin eines fremden
Postfachs.

- **Bei Respawn** meldet sich das Mitglied trotzdem an, außer es hat sich mit [Bestätigungspflicht](../orga/e-mail.md#bestätigte-e-mail-adressen) registriert und wartet noch darauf. Apps, die eine bestätigte Adresse verlangen, lassen es so lange nicht hinein.
- **Bestätigen** geht mit dem Link aus der Bestätigungsmail, mit „Passwort vergessen?“ oder mit **Als bestätigt markieren** unter Admin → Nutzer. Klicke
  darauf nur, wenn du weißt, dass die Adresse stimmt. Respawn schaltet dann auch **Email verified** in Keycloak ein.
- **War Keycloak dabei nicht erreichbar,** holt das mit Steuerung der nächste Abgleich nach, ohne sie der nächste Login der Person bei Respawn. Nur wenn das
  Konto dort noch gesperrt ist, weil die Registrierung auf die Bestätigung gewartet hat, geht es ohne Steuerung nicht von selbst: Schalte dann in Keycloak **Enabled** und **Email verified** ein.
- **Email verified** von Hand auszuschalten hält nicht, solange die Adresse in Respawn als bestätigt gilt. Ändere dafür die Adresse in Respawn.
- Verlässt jemand das Team, **bevor** die Adresse bestätigt ist, braucht die Rückkehr einen Handgriff (siehe „Rückkehr ins Team mit unbestätigter
  Adresse“ oben).

Ältere Versionen von Respawn legten diese Konten in Keycloak als bestätigt an. Sie bleiben, wie sie sind. Welche das sein können, zeigt diese Abfrage:

```sql
SELECT id, nickname, email FROM users WHERE keycloak_subject IS NOT NULL AND email_confirmed_at IS NULL;
```

Meist sind es Konten, die die Orga selbst angelegt hat; markiere die Adresse dann als bestätigt. Kommt dir eine Adresse zweifelhaft vor, schalte in Keycloak
**Email verified** aus und lass die Person ihre Adresse bestätigen.

### Eine Adresse mit einem Zeichen, das nur so aussieht

Manche Zeichen sehen aus wie ein normaler Buchstabe, das Kelvin-Zeichen (U+212A) zum Beispiel wie ein `K`. Für einen Mailserver sind das zwei Postfächer,
Keycloak macht daraus aber ein normales `k`. Respawn nimmt solche Adressen nicht mehr an („Das Zeichen … geht in E-Mail-Adressen nicht“). Umlaute, `ß` und Großbuchstaben
sind nicht betroffen. Ein älteres Konto mit so einer Adresse funktioniert weiter. Diese Abfrage findet sie:

```sql
SELECT id, nickname, email, keycloak_subject IS NOT NULL AS is_linked FROM users
WHERE email ~ '[\u212A\u212B\u2126\u0130\u1E9E\u03F4\u01C5\u01C8\u01CB\u01F2\u017F]';
```

1. Frag die Person nach ihrer richtigen Adresse und trag sie unter Admin → Nutzer ein, mit normalen Buchstaben getippt. Bei deinem eigenen Konto geht es nur unter
   „Mein Konto“, und dort kann es jede Person auch selbst tun.
2. Danach steht dort **nicht bestätigt**, denn bestätigt war das andere Postfach. Ist das Konto verknüpft, ist auch **Email verified** in Keycloak aus.
   Hat die Person sie selbst geändert und [müssen Adressen bestätigt werden](../orga/e-mail.md#bestätigte-e-mail-adressen), steht dort noch die alte: Die
   neue ist erst vorgemerkt.
3. Lass die Person ihre Adresse bestätigen, eine vorgemerkte mit dem Link in der Mail dorthin. Damit steht beides wieder.

Schalte **Email verified** nicht vorher von Hand aus: Solange die alte Adresse in Respawn bestätigt ist, schaltet der nächste Abgleich es wieder ein.

## Voraussetzungen

- Keycloak ab Version 26 mit einem Realm für Respawn.
- Der Schlüssel `APP_SECRET_KEY` in der `.env` (siehe [Konfiguration](konfiguration.md)):

  ```sh
  openssl rand -hex 32
  ```

  Den Wert in die `.env` eintragen und die App neu starten. Ohne den Schlüssel lässt sich das
  Client-Secret nicht speichern. **Den Schlüssel nicht ändern**, solange verschlüsselte Werte existieren –
  sonst müssen alle Zugangsdaten neu eingetragen werden. Einzige Ausnahme ist der [Schlüssel des Entwicklungssystems](fehlersuche.md#entwicklungsschlüssel).

## Realm und Client einrichten

In der Keycloak-Verwaltung, im Realm für Respawn:

1. **Client anlegen:** Clients → Create client. Client-Typ **OpenID Connect**, eine Client-ID wie `respawn`.
2. **Capability config:**
   - **Client authentication:** an (der Client bekommt ein Secret).
   - **Direct access grants:** an.
   - **Standard flow** kann aus bleiben.
   - **Service accounts roles:** an.
3. **Secret kopieren:** Reiter Credentials → Client secret.
4. **Rollen des Service-Accounts:** Reiter Service accounts roles → Assign role → Filter by clients →
   `realm-management`: **`view-users`**, **`manage-users`** und **`query-users`** zuweisen.
5. **Realm-Einstellungen** (Realm settings → Login):
   - **Login with email:** an – Respawn meldet Nutzer mit der E-Mail-Adresse an.
   - **Duplicate emails:** aus – jede Adresse darf nur einmal vorkommen.
   - **Edit username:** wie du willst. Respawn legt Konten mit der E-Mail-Adresse als Benutzernamen an.
     - **An:** Der Benutzername wechselt bei einem Adresswechsel mit.
     - **Aus** (Standard): Der Benutzername bleibt die alte Adresse. In Keycloak und anderen Apps geht die
       Anmeldung dann mit beiden, in Respawn nur mit der neuen. Bekommt später jemand anderes die alte Adresse und
       eine Team-Rolle, legt Keycloak dafür kein Konto an: Respawn meldet die Adresse als vergeben oder das Konto
       als Problem im Abgleich (ohne Steuerung nur im Log). Schalte dann **Edit username** kurz ein, ändere den
       Benutzernamen des vorigen Besitzers auf dessen neue Adresse und schalte es wieder aus.
   - **Verify email:** aus. Trägt die Orga einem Team-Mitglied eine andere Adresse ein, ändert es sie selbst, ohne dass
     [Adressen bestätigt werden müssen](../orga/e-mail.md#bestätigte-e-mail-adressen), oder kommt jemand mit unbestätigter Adresse neu ins Team, gilt sie
     in Keycloak als unbestätigt, bis sie bestätigt ist. Mit „Verify email“ käme es so lange nicht herein, auch nicht bei Respawn. Aus dieser
     Lage helfen der Link aus der Bestätigungsmail (geht ohne Anmeldung), „Passwort vergessen?“ (bestätigt die
     Adresse) und **Als bestätigt markieren** in der Nutzerverwaltung.
   - Keine **Required actions** wie „E-Mail bestätigen“ oder „Passwort aktualisieren“ für Respawn-Nutzer:
     Ein Konto mit offenen Aktionen kann sich nicht anmelden („Account is not fully set up“). Die Person liest dann „Dein Konto braucht noch einen Schritt, der hier nicht geht.
     Frag bitte die Orga.“ Das gilt auch für [„Configure OTP“](#zweiter-faktor-in-keycloak).
   - Die **Passwort-Richtlinie** des Realms gilt auch für Passwörter, die Respawn setzt. Wird ein Passwort
     abgelehnt, sehen die Nutzer nur „Dieses Passwort wird nicht akzeptiert“ (der Grund steht im Log,
     damit die Nutzer nichts von Keycloak merken).

## Beispiel: Keycloak im Compose-Stack

Nur ein **Beispiel**, keine unterstützte Bereitstellung. Ein Keycloak mit eigener PostgreSQL-Datenbank
neben Respawn (Werte aus `.env`; Hostname und Zugangsdaten anpassen):

```yaml
  keycloak:
    image: quay.io/keycloak/keycloak:26.8.1
    command: ["start"]
    environment:
      KC_DB: postgres
      KC_DB_URL: jdbc:postgresql://keycloak-db:5432/keycloak
      KC_DB_USERNAME: keycloak
      KC_DB_PASSWORD: ${KEYCLOAK_DB_PASSWORD}
      KC_BOOTSTRAP_ADMIN_USERNAME: ${KEYCLOAK_ADMIN_USER}
      KC_BOOTSTRAP_ADMIN_PASSWORD: ${KEYCLOAK_ADMIN_PASSWORD}
      # Öffentliche Adresse, wie sie der Browser sieht (hinter einem Proxy mit HTTPS)
      KC_HOSTNAME: https://login.example.org
      KC_PROXY_HEADERS: xforwarded
      KC_HTTP_ENABLED: "true"
      # Respawn darf Keycloak über das Compose-Netz erreichen und bekommt trotzdem den öffentlichen Issuer
      KC_HOSTNAME_BACKCHANNEL_DYNAMIC: "true"
```

Den Realm legst du an wie unter [Realm und Client einrichten](#realm-und-client-einrichten). Wie die Einstellungen fertig aussehen, zeigt
`deploy/keycloak/realm-dev.json`, der Realm des Entwicklungssystems.

> **Diese Datei nur zum Nachlesen, nie importieren.** Ihr Client-Secret und die Passwörter ihrer zehn Konten stehen im öffentlichen Quellcode. Wer dein
> Keycloak erreicht, könnte damit Konten anlegen und Passwörter ändern. Außerdem verlangt der Realm kein HTTPS. Hast du sie schon importiert, siehe
> [Bekannte Zugangsdaten](fehlersuche.md#3-client-secret-von-keycloak).

## Verbindung in Respawn eintragen

Unter **Admin → Keycloak** (Recht „Keycloak-Anbindung verwalten“, Administratoren haben es immer).
**Ändern** dürfen die Einstellungen nur Administratoren; mit dem Recht allein lassen sie sich nur ansehen
und testen (und Konten abgleichen). Grund: Wer Issuer-URL oder interne URL umstellt, bekäme jedes
Passwort zu sehen, das Keycloak prüft, und könnte sich mit selbst ausgestellten Tokens als jedes
verknüpfte Konto anmelden. Jede Änderung und jeder von Hand gestartete Abgleich steht mit dem Konto, von dem sie
kommen, im Log des Servers, ebenso das Übertragen (`users transferred to keycloak`), das Übernehmen (`users imported from keycloak`) und
das Löschen der Passwort-Kopien (`local password copies cleared`).

| Feld | Bedeutung |
|---|---|
| Keycloak-Anbindung aktiv | Schaltet die Anbindung ein. Erst aktivieren, wenn der Test (unten) grün ist. |
| Issuer-URL | Adresse des Realms, wie sie der Browser erreicht, z. B. `https://id.example.org/realms/respawn`. Ein Schrägstrich am Ende wird entfernt. |
| Interne URL | Optional. Nur nötig, wenn Respawn Keycloak über eine andere Adresse erreicht als die Nutzer, z. B. `http://keycloak:8080/realms/respawn` im Container-Netz. |
| Client-ID | Die ID des Clients, z. B. `respawn`. |
| Client-Secret | Das Secret aus dem Reiter Credentials. Bleibt das Feld leer, behält Respawn das gespeicherte Secret – außer Issuer-URL, interne URL oder Client-ID ändern sich: Dann verwirft Respawn das gespeicherte Secret, und es muss neu eingegeben werden. |
| Unbekannte Keycloak-Nutzer dürfen sich anmelden | Wer in Keycloak existiert, aber in Respawn noch kein Konto hat, bekommt beim ersten Login eins (siehe [Anmeldung und Konten](#anmeldung-und-konten)). |
| Passwörter beim Anmelden lokal speichern | Respawn behält eine bcrypt-Kopie des Passworts, damit der Ausstieg aus Keycloak später möglich bleibt. Was sie sonst noch bewirkt, steht [unten](#was-eine-lokale-kopie-bewirkt). |

**Interne URL und Hostname:** Keycloak nennt in seinen Antworten die Adressen, die es für öffentlich hält
(`KC_HOSTNAME`). Respawn ersetzt beim Zugriff über die interne URL diese öffentliche Adresse durch die
interne. Damit Keycloak auch über die interne Adresse die richtigen Endpunkte meldet, setze
`KC_HOSTNAME` auf die öffentliche Adresse und `KC_HOSTNAME_BACKCHANNEL_DYNAMIC=true`.

### Was eine lokale Kopie bewirkt

Ist Keycloak nicht erreichbar, meldet Respawn verknüpfte Konten mit ihrer Kopie an. Das gilt auch dann, wenn sie nicht mehr aktuell ist:

- **Passwort direkt in Keycloak geändert:** Die Kopie enthält weiter das alte, bis sich die Person das nächste Mal mit dem neuen bei Respawn anmeldet. Fällt
  Keycloak vorher aus, kommt man so lange mit dem alten hinein. Außerdem bleibt angemeldet, wer es in Respawn schon ist. Ändere ein Passwort nach einem Leck
  deshalb in Respawn: Die Person nimmt „Passwort vergessen?“, oder die Orga setzt unter Admin → Nutzer ein neues. Dann gilt es sofort auf beiden Seiten, und
  Respawn meldet das Konto überall ab. „Mein Konto“ genügt dafür nicht ganz, dort bleibt die Sitzung bestehen, mit der man es ändert. Ist Keycloak gerade
  ausgefallen, geht beides nicht: Sperre das Konto dann unter Admin → Nutzer, bis Keycloak wieder da ist.
- **Konto nur in Keycloak gesperrt:** Während eines Ausfalls kommt die Person mit der Kopie hinein, und mit Steuerung schaltet der nächste Abgleich das Konto in
  Keycloak wieder ein. Sperre es deshalb unter Admin → Nutzer, das gilt auch während eines Ausfalls. Ohne Steuerung sperre es in Keycloak zusätzlich, sonst
  bleiben andere Apps offen.

Ist ein Passwort in Keycloak länger als 72 Bytes, kann Respawn keine Kopie davon behalten. Die des vorigen verschwindet dann beim Anmelden.

Schaltest du den Haken aus, verschwindet die Kopie eines Kontos bei seiner nächsten Anmeldung. „Lokale Passwort-Kopien löschen“ entfernt sie auf einmal, außer bei
Konten, die in Keycloak noch kein Passwort haben ([Keycloak wieder loswerden](#keycloak-wieder-loswerden)).

## Verbindung testen

Der Knopf „Verbindung testen“ prüft die **gespeicherten** Einstellungen in drei Schritten:

1. **Realm gefunden:** Respawn lädt die Discovery-Daten und vergleicht den Issuer mit der Einstellung.
2. **Service-Account:** Respawn holt ein Token für den Service-Account.
3. **Nutzer lesen:** Respawn zählt die Nutzer im Realm.

Typische Fehler:

| Meldung | Ursache |
|---|---|
| „Keycloak ist nicht erreichbar …“ | Adresse falsch, Keycloak aus, Firewall oder Container-Netz. Details stehen im Log (Zeile `keycloak connection test`). |
| „Keycloak meldet den Issuer … eingetragen ist …“ | Die Issuer-URL stimmt nicht mit `KC_HOSTNAME` überein (Schreibweise, `http`/`https`, Port, Pfad `/realms/…`). |
| „Kein Token erhalten“ | Client-ID oder Secret falsch, oder **Service accounts roles** am Client ist aus. |
| „Keycloak verweigert den Zugriff“ (401/403) | Dem Service-Account fehlen die Rollen `view-users`, `query-users` oder `manage-users` aus `realm-management`. |

## Nutzerverwaltung

Admin → Nutzer zeigt je Konto, woher das Passwort kommt (Lokal, Keycloak, Keycloak + Kopie, Kein
Passwort), und filtert danach. Bei Team-Mitgliedern laufen Anlegen, Passwort setzen und E-Mail ändern über
Keycloak, alle anderen Konten bleiben lokal. Beim Löschen eines verknüpften Kontos wird das Keycloak-Konto
deaktiviert, nicht gelöscht. Einzelheiten stehen unter [Nutzer und Rollen](../orga/nutzer-und-rollen.md#zugang-und-keycloak).

## Anmeldung und Konten

Registrierung und Anmeldung sehen mit und ohne Keycloak gleich aus. Unter „Mein Konto“ haben nur verknüpfte Konten ein Feld für den Code. Im Hintergrund
gilt:

- **Der erste Admin bleibt immer lokal.** Das Konto aus der Ersteinrichtung wird nie mit Keycloak
  verknüpft oder dort angelegt. Sein Passwort prüft immer Respawn selbst – so kommst du auch hinein,
  wenn Keycloak ausfällt.
- **Teilnehmer bleiben lokal.** Bei Konten ohne Team-Rolle, die nicht verknüpft sind, prüft Respawn nur das
  lokale Passwort. Ihr Passwort verlässt Respawn nie. Ohne lokales Passwort hilft „Passwort vergessen?“
  oder die Orga.
- **Verknüpfte Konten prüft Keycloak.** Ein Konto, das mit einem Keycloak-Nutzer verknüpft ist, meldet sich
  mit dem Passwort aus Keycloak an, dazu mit dem [Code](#zweiter-faktor-in-keycloak), wenn dort einer eingerichtet ist. Hat das Keycloak-Konto noch keins, gilt das lokale und wandert dabei
  nach Keycloak. Ändert jemand seine E-Mail-Adresse direkt in Keycloak, folgt Respawn beim ersten Login
  mit der neuen Adresse, statt ein zweites Konto anzulegen (das Konto wird an der Keycloak-Nutzer-ID erkannt).
  Ist die neue Adresse in Keycloak nicht bestätigt, gilt sie auch in Respawn als unbestätigt. Die alte Adresse
  bekommt dieselbe Mail wie nach einer Änderung unter „Mein Konto“. Steuert Respawn die Konten in Keycloak, bleibt
  dafür nur Zeit bis zum nächsten Abgleich: Der setzt die Adresse in Keycloak auf die aus Respawn zurück.
- **Unverknüpfte Team-Mitglieder wandern beim ersten Login.** Wer sich mit seinem lokalen Passwort
  anmeldet, bekommt dabei in Keycloak ein Konto oder wird mit dem vorhandenen Konto gleicher E-Mail-Adresse
  verknüpft – nur, wenn die Adresse in Keycloak und in Respawn bestätigt ist und das Konto dort noch kein
  oder dasselbe Passwort hat. Das Passwort wird in Keycloak gesetzt und lokal gelöscht – außer
  „Passwörter beim Anmelden lokal speichern“ ist an. Klappt etwas in Keycloak nicht, kommt das Mitglied
  trotzdem herein, und es wird beim nächsten Login erneut versucht. Ein Team-Mitglied **ohne** lokales
  Passwort meldet sich mit dem Keycloak-Passwort an und wird über die in Keycloak bestätigte Adresse
  verknüpft.
- **Unbekannte Keycloak-Nutzer bekommen ein Konto,** wenn „Unbekannte Keycloak-Nutzer dürfen sich
  anmelden“ an ist und die E-Mail-Adresse in Keycloak bestätigt ist. Respawn legt es beim ersten Login mit
  den Standardrollen an (nach der Einrichtung: Teilnehmer). Gehört keine davon zum Team, ist das Konto
  **unverknüpft**: Respawn speichert das gerade geprüfte Passwort lokal und fasst das Keycloak-Konto nie
  an. Gehört eine Standardrolle zum Team, wird das Konto verknüpft angelegt. Die fehlenden Angaben
  (Anschrift, Geburtsdatum …) fragt Respawn direkt danach ab; bis dahin sind andere Seiten gesperrt, und
  Events mit Mindestalter sind nicht möglich.
- **Unverknüpfte Konten sind unabhängig von Keycloak.** Wer den Nutzer in Keycloak deaktiviert, sperrt
  damit **nicht** das Respawn-Konto – das sperrt die Orga in Respawn.
- **Neue Registrierungen und von der Orga angelegte Nutzer** bleiben lokal. Nur wenn eine ihrer Rollen
  (bei der Registrierung: eine Standardrolle) zum Team gehört, legt Respawn sie zuerst in Keycloak an und
  danach verknüpft in Respawn. Ihre Adresse gilt dann auf beiden Seiten als unbestätigt. Heißt es dabei „wird bereits verwendet“, obwohl in Respawn niemand die Adresse hat, siehe
  [Die Adresse gibt es nur in Keycloak](#die-adresse-gibt-es-nur-in-keycloak).
- **Passwort und E-Mail ändern** („Mein Konto“) wirkt bei verknüpften Konten in Keycloak und in Respawn
  gleichzeitig, sonst nur in Respawn. Bei der Adresse hängt es an [Admin → E-Mail](../orga/e-mail.md#bestätigte-e-mail-adressen):
  - **Müssen Adressen bestätigt werden,** ist die neue zuerst nur vorgemerkt. In Keycloak ändert sich nichts, bis die Person den Link in der Mail
    bestätigt. Danach steht sie dort gleich als bestätigt. War Keycloak nur für diesen letzten Schritt nicht erreichbar, holt es der nächste Login
    bei Respawn nach, mit Steuerung auch der nächste Abgleich. Ein Passwort, das jemand direkt in Keycloak ändert, beendet eine vorgemerkte Adresse
    nicht, eines aus Respawn schon.
  - **Sonst** gilt die neue sofort, aber in beiden als **unbestätigt**, bis sie bestätigt ist. Andere Apps, die eine bestätigte Adresse verlangen,
    lassen das Mitglied so lange nicht hinein: Sonst könnte sich jemand eine fremde Adresse eintragen und dort als deren Besitzer gelten.
- **„Passwort vergessen?“** setzt bei verknüpften Konten das Passwort in Keycloak, bei lokalen in Respawn. Bei einem
  Team-Mitglied, das noch nicht verknüpft ist, setzt es beides, wenn es in Keycloak schon ein Konto mit seiner
  bestätigten Adresse und einem Passwort gibt: Sonst gälte nach dem Verknüpfen das alte.
  Wer nur in Keycloak existiert, bekommt einen Link, wenn „Unbekannte Keycloak-Nutzer dürfen sich anmelden“ an ist und
  sein Konto dort aktiv und die Adresse dort bestätigt ist. Die Mail geht an die Adresse aus Keycloak, und der Link gilt nur, solange
  sie dieselbe bleibt. Würde sein Konto nicht ins Team gehören, entsteht es beim Einlösen lokal mit
  dem neuen Passwort; in Keycloak ändert sich nichts.
- **Keycloak nicht erreichbar:** Lokale Konten melden sich weiter an. Nur ein neues Passwort für ein Team-Mitglied,
  das noch nicht verknüpft ist, lehnt Respawn ab (Admin → Nutzer mit bestätigter Adresse, „Passwort vergessen?“),
  weil es Keycloak sonst nie erreicht. Der Passwort-Link ist dann verbraucht. Verknüpfte Konten mit lokaler Kopie
  des Passworts kommen weiter herein, die übrigen sehen „Die Anmeldung ist gerade nicht möglich“.
  Adressen ohne Respawn-Konto, auch reine Keycloak-Nutzer, sehen „E-Mail-Adresse oder Passwort ist falsch, oder es fehlt der Code aus der gemeinsamen Anmeldung.“ Fällt nur
  die Admin-Schnittstelle aus oder fehlen dem Dienstkonto Rechte, zählen falsche Passwörter weiter als Fehlversuche.
- **Ausstieg aus Keycloak:** Verknüpfte Konten brauchen vorher eine lokale Kopie; die Schritte stehen unter
  [Keycloak wieder loswerden](#keycloak-wieder-loswerden).

### Die Adresse gibt es nur in Keycloak

Beim Anlegen eines Team-Kontos steht „Diese E-Mail-Adresse wird bereits verwendet.“, aber unter Admin → Nutzer findest du sie nicht.
Dann hat sie ein Nutzer in Keycloak. Such sie dort unter „Users“, öffne den Nutzer und sieh nach, wann er entstanden ist:

- **Gerade eben, beim letzten Versuch.** Das Anlegen ist nach dem Schritt in Keycloak gescheitert, meist weil im selben Moment jemand anderes denselben Nickname bekam. Im Log steht
  dazu `keycloak user created but the local account failed` mit der Nutzer-ID aus Keycloak (`subject`). Kam nur die Antwort von Keycloak nicht an, steht dort
  `keycloak: creating the user failed` ohne Nutzer-ID; dann müssen Uhrzeit und Name passen. Trifft eins von beiden zu, lösche den Nutzer in Keycloak und leg das Konto noch einmal an.
- **Früher.** Er gehört einem ehemaligen Mitglied oder einer anderen App. Lösche ihn nicht. Leg das Konto in Respawn **ohne Team-Rolle** an und gib ihm die Rolle danach.
  Respawn verknüpft dann den vorhandenen Nutzer, sobald die Adresse auf beiden Seiten bestätigt ist (siehe „Rückkehr ins Team mit unbestätigter Adresse“ unter
  [Wer ein Keycloak-Konto bekommt](#wer-ein-keycloak-konto-bekommt)).
- **Er hat inzwischen eine andere Adresse,** und diese ist nur noch sein Benutzername: siehe **Edit username** unter [Realm und Client einrichten](#realm-und-client-einrichten).

Bei einer Registrierung, deren Standardrolle zum Team gehört, sieht die Person dieselbe Meldung und wendet sich an dich.

**Dieselbe Meldung kommt, wenn ein verknüpftes Konto diese Adresse bekommen soll,** unter „Mein Konto“ oder von der Orga unter Admin → Nutzer. Such den Nutzer
auch dann in Keycloak. Ist die Adresse nur noch sein Benutzername, gilt der letzte Punkt oben. [Müssen Adressen bestätigt
werden](../orga/e-mail.md#bestätigte-e-mail-adressen), zeigt sich dieser Fall erst beim Klick auf den Link („gehört inzwischen zu einem anderen Konto“). Der Link
ist dann verbraucht: Berichtige zuerst den Benutzernamen, danach trägt die Person die Adresse noch einmal ein. Gehört er derselben Person und braucht sie ihn nirgends mehr, lösche ihn dort und trag die Adresse noch einmal ein. Braucht sie ihn noch
oder gehört er jemand anderem, bleibt es bei der bisherigen Adresse.

## Zweiter Faktor in Keycloak

Wer in Keycloak einen Code aus einer Authenticator-App eingerichtet hat und dessen Konto verknüpft ist, tippt ihn bei Respawn mit ein: bei der Anmeldung unter
**Code aus der gemeinsamen Anmeldung**, unter „Mein Konto“ im Feld unter dem aktuellen Passwort. Respawn gibt ihn zusammen mit dem Passwort an Keycloak weiter und speichert ihn
nicht. Mit den [Codes, die Respawn selbst prüft](../teilnehmer/konto.md#zwei-faktor-anmeldung), hat das nichts zu tun.

**Bei der Anmeldung braucht es dafür jedes Mal zwei Anläufe.** Das Feld erscheint erst nach einer gescheiterten Anmeldung, dann für alle, denn Keycloak sagt nicht, ob nur der Code fehlte. Der erste Anlauf ohne Code zählt als Fehlversuch: in Keycloak für das
Konto, in Respawn für E-Mail-Adresse und Netz, auf [bekannten Geräten](../orga/sicherheit.md#bekannte-geräte) nur für das Konto. Die Anmeldung mit Code löscht ihn bei Adresse und Konto wieder, für das Netz (50 in 10 Minuten) bleibt er stehen.

**Bis Version `0.7.1` geht das nicht:** Respawn gibt den Code nicht weiter, und das Feld fehlt. Wer in Keycloak einen Code hat, liest dort „E-Mail-Adresse oder Passwort ist falsch.“ und kommt nicht hinein. Abhilfe ist ein
[Update](backup-und-updates.md#update-auf-eine-neue-version).

- **Es braucht nur einen von beiden.** Wer in Keycloak schon einen Code hat, kann in Respawn keinen zweiten einrichten. Respawn meldet dann „Das Passwort ist falsch, oder dein Konto hat schon einen Code in der
  gemeinsamen Anmeldung“. Soll stattdessen der von Respawn gelten, lösche in Keycloak beim Nutzer unter **Credentials** den Eintrag vom Typ OTP. Danach schützt das Konto in den
  anderen Apps nur noch das Passwort.
- **Beide zugleich** können jemanden aussperren, siehe [Codes auf beiden Seiten](#codes-auf-beiden-seiten).
- **Zum Einrichten in Respawn muss Keycloak antworten,** denn nur mit seinem Ja steht fest, dass dort kein Code eingerichtet ist. Das Entfernen geht bei einem Ausfall mit der lokalen Kopie, falls es eine gibt.

**Was Keycloak antwortet** (nachgemessen mit 26.8.1):

| Konto in Keycloak | nur Passwort | mit richtigem Code | mit falschem Code |
|---|---|---|---|
| kein Code eingerichtet | kommt herein | kommt herein, der Code zählt nicht | kommt herein |
| Code eingerichtet, Ablauf wie ausgeliefert | abgelehnt | kommt herein | abgelehnt |
| Code eingerichtet, Ablauf `direct grant` fragt nicht danach | kommt herein | kommt herein | kommt herein |
| offene Aktion „Configure OTP“ | „Dein Konto braucht noch einen Schritt, der hier nicht geht“ | ebenso | ebenso |

Mit falschem Passwort lehnt Keycloak immer ab, ebenso ein deaktiviertes Konto. Die Tabelle gilt für Personen ohne Code **in Respawn**. Mit einem kommt die Person nach dem Ja von Keycloak erst mit ihm hinein
([Codes auf beiden Seiten](#codes-auf-beiden-seiten)). Auch den Hinweis zur offenen Aktion „Configure OTP“ liest sie erst, wenn sie ihn auf der Seite „Code eingeben“ getippt hat.

- **Ob das Passwort falsch war oder nur der Code fehlte,** sagt Keycloak nicht. Bei der Anmeldung heißt es deshalb für alle „E-Mail-Adresse oder Passwort ist
  falsch, oder es fehlt der Code aus der gemeinsamen Anmeldung.“
- **Ein Code gilt genau einmal.** Wer sich gerade damit angemeldet hat und gleich danach das Passwort ändern will, wartet auf den nächsten.
- **Ein fehlender oder falscher Code zählt in Keycloak als Fehlversuch.** Ist dort der Schutz vor dem Durchprobieren von Passwörtern an, sperren zwei Fehlversuche
  innerhalb einer Sekunde das Konto dort für eine Minute, auch für andere Apps. Respawn fragt mit demselben Code deshalb höchstens einmal.
- **Nur Codes aus einer App** gehen hier, sechs oder acht Ziffern. Passkeys und Ersatzcodes (*Recovery codes*) von Keycloak fragt die Anmeldung mit Passwort nicht ab. Wer
  sein Gerät verloren hat, braucht dich: Lösche in Keycloak beim Nutzer unter **Credentials** den Eintrag vom Typ OTP, danach genügt wieder
  das Passwort, auch in den anderen Apps. Prüfe vorher, dass wirklich diese Person fragt.
- **„Configure OTP“ nicht als Standard-Aktion setzen** (Authentication → Required actions, „Set as default action“). Sonst bekommt jedes neue Konto die Aktion und kommt bei
  Respawn nicht hinein, bis die Person den Code einmal im Browser bei Keycloak eingerichtet hat. Dasselbe gilt, wenn du die Aktion bei einem einzelnen Nutzer einträgst.
- **Ein Team-Mitglied, das noch nicht verknüpft ist** und in Keycloak schon einen Code hat, kommt mit seinem lokalen Passwort ohne Code herein und bleibt unverknüpft. Im Log steht dann
  `keycloak: the account needs a one-time code and none was typed, not linking`. Weil nichts scheitert, sieht es das Feld für den Code nie. [So verknüpfst du es](#ein-team-mitglied-mit-code-verknüpfen).
- **Wer nur in Keycloak existiert,** braucht den Code bei der ersten Anmeldung bei Respawn („Unbekannte Keycloak-Nutzer dürfen sich anmelden“). Gehört keine Standardrolle zum Team, hat er
  danach ein unverknüpftes Respawn-Konto mit eigenem Passwort und meldet sich **ohne Code** an. Das ist so gewollt: Unverknüpfte Konten sind unabhängig von Keycloak. Soll der Code weiter gelten, gib dem
  Konto eine Team-Rolle; verknüpft wird es dann wie im Punkt davor.
- **Mit einer [lokalen Kopie](#was-eine-lokale-kopie-bewirkt)** kommt während eines Ausfalls von Keycloak herein, wer das Passwort kennt, auch ohne den Code aus Keycloak: Prüfen kann ihn dann niemand. Einen in Respawn
  eingerichteten Code verlangt Respawn auch dann.

### Ein Team-Mitglied mit Code verknüpfen

Unter **Admin → Nutzer** steht beim Zugang noch **Lokal**, in Keycloak hat die Person aber schon einen Code. Mit [Konten-Steuerung](#rollen-und-konten-in-keycloak) verknüpft der Abgleich solche Konten meist von selbst. Sonst machst du es.

**Ohne Team-Rolle und beim ersten Administrator geht es nicht.** Diese Konten melden sich immer mit dem Passwort aus Respawn an. Sie richten ihren Code unter „Mein Konto“ ein, der in Keycloak stört dabei nicht.

1. **Ist es dieselbe Person?** Nach dem Verknüpfen gelten Passwort und Code aus Keycloak für das Team-Konto. Prüfe deshalb, dass die E-Mail-Adresse und das Konto in Keycloak wirklich ihr gehören.
2. **Ist es dieselbe Adresse?** Steht sie in Keycloak unter einer anderen, legt Respawn dort ein zweites Konto an. Gleiche sie vorher an.
3. **Hat sie in Respawn schon einen eigenen Code?** Das zeigt die Karte **Zwei-Faktor-Anmeldung** unter Admin → Nutzer, bei dir selbst die unter „Mein Konto“. Dann muss zuerst [einer der beiden weg](#codes-auf-beiden-seiten), sonst kommt sie danach vielleicht nicht mehr
   hinein.
4. **Sag ihr Bescheid,** dass ab gleich ihr Passwort aus Keycloak gilt und sie dazu den Code von dort braucht.
5. Ist in Keycloak **Email verified** aus, schalte es ein. Ist die Adresse in Respawn nicht bestätigt, klicke auf **Als bestätigt markieren**.
6. Speichere das Konto unter **Admin → Nutzer**, ohne etwas zu ändern. Statt **Lokal** steht dann **Keycloak + Kopie** oder **Keycloak** da. Bleibt es bei **Lokal**, ist das Konto gesperrt oder hat keine Team-Rolle, oder das Log nennt den Grund.

### Codes auf beiden Seiten

Prüft Keycloak das Passwort, gilt für einen Code, der in Respawn eingerichtet ist:

| Code in Respawn | Code in Keycloak | So kommt die Person hinein |
|---|---|---|
| nein | nein | mit dem Passwort |
| nein | ja | mit dem Code aus Keycloak |
| ja | nein | mit dem Code aus Respawn oder einem Ersatzcode, auf der Seite „Code eingeben“ |
| ja | ja, und Keycloak [nennt den geprüften Code](#respawn-sagen-dass-der-code-geprüft-wurde) | mit dem Code aus Keycloak. Der von Respawn wird nicht verlangt und bleibt unbenutzt |
| ja | ja, aber Keycloak nennt ihn nicht | **gar nicht:** Nach dem Code aus Keycloak kommt die Seite „Code eingeben“, gleich mit „Dieser Code stimmt nicht“. Was die Person dort eintippt, geht wieder auch an Keycloak, und das nimmt nur seinen eigenen Code an. Also geht es zurück auf die erste Seite. Jeder Versuch mit dem Code aus Keycloak zählt in Respawn als falscher Code |

Nennt Keycloak den Code, fragt Respawn dort noch nach, ob das Konto wirklich einen eingerichtet hat. Bekommt es darauf keine Antwort, gilt der Code nicht als geprüft: Wer in Respawn keinen hat, kommt trotzdem hinein, mit Codes auf beiden
Seiten gilt so lange die letzte Zeile. Im Log steht dann `keycloak: checking for a one-time code failed, the login does not count as proven`.

**Liegt in Keycloak ein Code, aber kein Passwort,** prüft Respawn das Passwort selbst. Die Person kommt mit dem Code aus Respawn hinein, und ihr Passwort bleibt hier, statt nach Keycloak zu wandern: Sonst verlangten ab dann beide Seiten ihren
Code. In den anderen Apps kann sie sich so noch nicht mit einem Passwort anmelden. Bei jeder Anmeldung steht im Log
`keycloak: the account has a one-time code there and another one here, keeping the password here`. **Ein neues Passwort ändert das:** Über „Passwort vergessen?“, „Mein Konto“ oder die Nutzerverwaltung kommt es nach Keycloak, und danach gelten die
beiden letzten Zeilen der Tabelle. Entferne deshalb vorher einen der beiden Codes (Abhilfe unten). Mit der nächsten Anmeldung wandert dann auch das Passwort.

Wie es zu zwei Codes kommt:

- Die Person richtet in Respawn einen ein und später noch einen in Keycloak, zum Beispiel weil eine andere App ihn verlangt.
- Sie hat in Respawn einen, ist noch nicht verknüpft, und ihr Keycloak-Konto hat auch einen. Eine Anmeldung verknüpft die beiden dann nicht. Im Log steht
  `keycloak: the account has a one-time code there and another one here, not linking`. Andere Wege verknüpfen sie trotzdem: der [Abgleich der Konten](#rollen-und-konten-in-keycloak) (auch gleich nach dem Speichern in der Nutzerverwaltung), das
  [Übertragen nach Keycloak](#nutzer-nach-keycloak-übertragen) und selten „Passwort vergessen?“: Der Link ging an jemanden, der nur ein Keycloak-Konto hatte, und beim Einlösen gibt es hier ein Team-Konto mit dieser Adresse, aber ohne
  Passwort. Keiner dieser Wege meldet jemanden an, deshalb fragt auch keiner nach dem Code.

**Abhilfe:** Einer der beiden muss weg. Prüf vorher, dass wirklich diese Person fragt, denn danach schützt nur noch der andere.

1. **Der in Keycloak soll bleiben** (er gilt auch für die anderen Apps): Entferne den von Respawn unter **Admin → Nutzer** ([Schritte](../orga/nutzer-und-rollen.md#jemand-hat-handy-und-ersatzcodes-verloren)). Kommt die Person noch hinein,
   macht sie es selbst unter „Mein Konto“, mit beiden Codes. Danach meldet sie sich mit dem Code aus Keycloak an.
2. **Der in Respawn soll bleiben:** Lösche in Keycloak beim Nutzer unter **Credentials** den Eintrag vom Typ OTP. Danach meldet sie sich mit dem Code aus Respawn an, und die anderen Apps schützt nur noch das Passwort.

### Respawn sagen, dass der Code geprüft wurde

Aus der Antwort von Keycloak geht von Haus aus nicht hervor, ob ein Code nur eingetippt oder wirklich geprüft wurde. Mit diesen drei Schritten steht es darin (Claim `amr`), und Respawn merkt es sich an der Sitzung.
**Wer nur in Keycloak einen Code hat, meldet sich auch ohne sie genauso an.** Eine Folge hat es für Personen mit [Codes auf beiden Seiten](#codes-auf-beiden-seiten): Ohne diese Schritte kommen sie nicht hinein.

1. **Clients → `respawn` → Reiter „Client scopes“ → `respawn-dedicated`.** Ohne Mapper heißt der Knopf „Configure a new mapper“, sonst „Add mapper → By configuration“.
   Wähle „Authentication Method Reference (AMR)“, Name `amr`, „Add to ID token“ bleibt an, **Save**.
2. **Authentication → `direct grant`.** Zeile „Password“, Zahnrad: Alias `respawn-pwd`, „Authenticator Reference“ `pwd`, „Authenticator Reference Max Age“ leer, **Save**.
3. Dort Zeile „OTP“ (unter „Direct Grant - Conditional OTP“): Alias `respawn-otp`, „Authenticator Reference“ `otp`, **Save**.

Heißt dein Client anders, gilt sein Name statt `respawn`. Hat er unter „Advanced → Authentication flow overrides“ einen eigenen Ablauf bei „Direct Grant Flow“, gelten Schritt 2 und 3 für diesen.

**Nachsehen, ob es wirkt:** Dafür braucht es drei Anmeldungen bei Respawn. **Das Feld für den Code steht erst nach einer Ablehnung da.** Melde dich deshalb vor der ersten und der zweiten zuerst absichtlich mit einem falschen Passwort an, warte ein paar Sekunden und
schick dann Passwort und Code zusammen ab. Vor der dritten steht es noch von der Gegenprobe da. Ohne diesen Schritt kommst du vielleicht allein mit dem Passwort hinein, und die Probe hat nichts gezeigt. Frage nach jeder die Datenbank, die neueste Sitzung steht oben (mit Docker `docker compose` statt
`podman compose`; Benutzer und Datenbank anpassen, falls du sie in `.env` geändert hast):

```sh
podman compose exec db psql -U respawn -d respawn -c "SELECT users.nickname, sessions.second_factor, sessions.created_at FROM sessions JOIN users ON users.id = sessions.user_id ORDER BY sessions.created_at DESC LIMIT 5"
```

1. **Ein verknüpftes Konto mit Code in Keycloak** meldet sich mit diesem Code an. Bei `second_factor` muss `keycloak` stehen. Steht dort `app_code` oder `recovery_code`, hat das Konto auch in Respawn einen Code, nimm ein anderes. Ist das Feld leer,
   trifft eins davon zu:
   - Der Mapper oder ein Wert aus den drei Schritten fehlt, oder die Werte stehen im falschen Ablauf (eigener „Direct Grant Flow“ am Client).
   - Respawn konnte nicht nachsehen, ob dort ein Code eingerichtet ist. Im Log steht `keycloak: checking for a one-time code failed, the login does not count as proven`. Steht in derselben Zeile `service account lacks permissions`, fehlt dem
     Service-Account eine Rolle ([Realm und Client einrichten](#realm-und-client-einrichten), Schritt 4), sonst hat Keycloak gerade nicht geantwortet.
   - Das Konto hat in Keycloak keinen Code. Steht dazu `keycloak names a one-time code for an account without one, check the reference values of the login flow` im Log, steht `otp` an der Zeile „Password“ statt an „OTP“: Berichtige Schritt 2 und 3.
   - Das Konto ist in Respawn nicht verknüpft.
   - Keycloak war gerade ausgefallen, und die lokale Kopie des Passworts galt.
   - Der Ablauf `direct grant` fragt nicht nach dem Code, nur der im Browser.
2. **Gegenprobe: Dasselbe Konto** meldet sich ab und mit dem richtigen Passwort und sechs **falschen** Ziffern an. Es muss abgelehnt werden. Kommt es hinein, fragt der Ablauf `direct grant` nicht nach dem Code, und der Code in Keycloak schützt
   Respawn nicht. Sieh in der Datenbank nach, was bei dieser Anmeldung steht:
   - **leer:** Respawn weiß, dass nichts geprüft wurde. Ein in Respawn eingerichteter Code wird weiter verlangt.
   - **`keycloak`:** Zusätzlich steht `otp` an der falschen Zeile. Dann ersetzen bei Konten mit Code in Keycloak sechs beliebige Ziffern auch den Code aus Respawn. Lösche den Mapper aus Schritt 1 sofort, bis der Ablauf stimmt.

   Abhilfe in beiden Fällen: Unter **Authentication → `direct grant`** muss „Direct Grant - Conditional OTP“ auf „Conditional“ stehen und die Zeile „OTP“ darin auf „Required“. Wiederhole danach alle Anmeldungen.

3. **Zum Schluss** meldet es sich noch einmal mit demselben Passwort und dem nächsten **richtigen** Code an. Klappt das, lag die Ablehnung in der Gegenprobe wirklich am Code. Klappt es nicht, war vielleicht das Passwort falsch, und die Gegenprobe
   hat nichts gezeigt.

**Was die Proben nicht zeigen:** Die erste gelingt auch mit `otp` an der falschen Zeile. Solange die Gegenprobe abgelehnt wird, schadet das nicht: Ohne den richtigen Code lässt Keycloak niemanden mit Code hinein, und bei Konten ohne Code zählt
Respawn die Angabe nicht. Jede absichtlich falsche Anmeldung und die Gegenprobe zählen in Keycloak als Fehlversuch. Eine Runde genügt.

### Zweiten Faktor für Admin und Verwaltung verlangen

Administratoren können für beide Bereiche [einen zweiten Faktor verlangen](../orga/zwei-faktor-pflicht.md). Ein Code aus Keycloak zählt dafür nur, wenn die Sitzung `keycloak` trägt, also wenn die erste Probe oben gelingt. Die Reihenfolge:

1. **Zuerst die drei Schritte und alle drei Anmeldungen** von oben. Ohne sie kommt niemand, der nur in Keycloak einen Code hat, in den Bereich, und Respawn lässt ihn auch keinen eigenen einrichten.
2. **Wer einen Code in Keycloak hat, meldet sich einmal ab und mit ihm wieder an.** Unter **Admin → Zwei-Faktor-Anmeldung** sinkt danach die Zahl der unsicheren Konten ([was die Zahlen sagen](../orga/zwei-faktor-pflicht.md#was-die-zahlen-sagen)).
3. **Erst dann einschalten.**

Danach gilt:

- **Mapper, Ablauf und Referenzwerte nicht mehr ändern,** ohne die Proben zu wiederholen, auch nicht beim Umzug auf einen anderen Realm oder Client. Fehlen sie, kommen die Betroffenen ab ihrer nächsten Anmeldung nicht mehr in die Bereiche
  ([Abhilfe](fehlersuche.md#alle-sind-aus-admin-und-verwaltung-ausgesperrt)).
- **Während eines Ausfalls von Keycloak** zählt eine Anmeldung mit der lokalen Kopie nicht als zweiter Faktor. Wer hinein muss, wenn Keycloak fehlt, etwa auf einer LAN ohne Internet, hat besser einen Code in Respawn und keinen in Keycloak.
- **Verlangt Keycloak den Code nur im Browser,** nicht im Ablauf `direct grant`, zählt er hier nicht.
- **Löschst du bei jemandem den Code,** erfährt Respawn es nicht: Eine laufende Anmeldung bleibt bis zu ihrem Ende gültig, höchstens 30 Tage. Muss es sofort sein, melde das Konto unter **Admin → Nutzer** überall ab.
- **Ist die Anbindung ausgeschaltet,** zählen nur Codes aus Respawn.

## Nutzer nach Keycloak übertragen

Unter Admin → Keycloak erscheint bei nutzbarer Anbindung die Karte „Nutzer übertragen“ (nur für
Administratoren). „Nutzer nach Keycloak übertragen“ geht alle noch nicht verknüpften **Team-Mitglieder**
durch; alle anderen Konten und der erste Administrator bleiben lokal. Die Rückfrage nennt die Zahl. Für
**gesperrte** Team-Mitglieder legt die Übertragung kein neues Keycloak-Konto an (der Bericht nennt sie als
übersprungen, sie treten beim Entsperren bei). Gibt es in Keycloak schon ein Konto mit ihrer Adresse, wird
es verknüpft: Mit [Steuerung](#rollen-und-konten-in-keycloak) deaktiviert der anschließende Abgleich es dann;
ohne Steuerung bleibt sein Zustand und muss bei Bedarf in Keycloak geändert werden.

- Gibt es in Keycloak noch kein Konto mit der E-Mail-Adresse, legt Respawn es **ohne Passwort** an und
  verknüpft es. **Email verified** ist dort nur an, wenn die Adresse in Respawn bestätigt ist.
- Gibt es eins mit bestätigter E-Mail-Adresse, wird es nur verknüpft.
- Ist die Adresse in Keycloak **nicht bestätigt**, wird das Konto übersprungen (die Adresse könnte
  jemand anderem gehören). Ebenso, wenn es in Keycloak schon ein Konto gibt, die Adresse **in Respawn**
  aber nicht bestätigt ist – sie kann jemand anderem gehören (eingetragen von der Orga, bei der Registrierung oder unter „Mein Konto“), und
  beim nächsten Login bekäme das fremde Keycloak-Konto sonst das lokale Passwort. Steht im Bericht „in Respawn nicht bestätigt“, lass die Adresse
  bestätigen oder klicke unter Admin → Nutzer auf „Als bestätigt markieren“. Steht dort „in Keycloak nicht bestätigt“, geh die Schritte unter „Rückkehr ins Team mit unbestätigter Adresse“
  ([Wer ein Keycloak-Konto bekommt](#wer-ein-keycloak-konto-bekommt)).
- Nimmt Keycloak den **Namen** nicht an, legt Respawn dort nichts an und überspringt das Konto. Abhilfe:
  [Namen ändern oder in Keycloak erlauben](#ein-name-den-keycloak-nicht-annimmt).

Übersprungene und fehlgeschlagene Konten stehen mit Grund im Bericht (höchstens 50 je Liste); Fehler stehen zusätzlich als Warnung im Log.

Das lokale Passwort bleibt zunächst liegen und wandert beim **nächsten Login** des Mitglieds nach Keycloak (außer bei [Codes auf beiden Seiten](#codes-auf-beiden-seiten)). Hat das
Konto dort schon ein Passwort, gilt ab dem Verknüpfen dieses.
Die Aktion lässt sich gefahrlos wiederholen. Nötig ist das, wenn im Bericht „E-Mail-Adresse wurde gerade geändert“ steht.

Für alle drei Aktionen der Karte, also auch „Nutzer aus Keycloak übernehmen“ und „Lokale Passwort-Kopien löschen“, gilt:

- **Keycloak meldet zu einem Konto einen Fehler:** Es steht im Bericht als fehlgeschlagen, die übrigen kommen trotzdem dran. Lies den Grund im Log,
  behebe ihn und starte die Aktion noch einmal.
- **Keycloak fällt mittendrin aus** (es antwortet auch auf eine einfache Anfrage nicht mehr, oder drei Anfragen laufen in die Zeitgrenze von je
  10 Sekunden): Du siehst nur eine Fehlermeldung. Was bis dahin geschehen ist, bleibt; die Zahlen stehen im Log mit
  `is_complete=false`. Starte die Aktion noch einmal, sobald Keycloak wieder da ist.

## Nutzer aus Keycloak übernehmen

„Nutzer aus Keycloak übernehmen“ holt nur **Team-Konten** herein. Passwörter wandern nicht.

| Keycloak-Nutzer | Was passiert |
|---|---|
| Passt per E-Mail zu einem Team-Mitglied | Wird verknüpft – auch wenn das Konto ein lokales Passwort hat –, sofern die Adresse in Keycloak **und** in Respawn bestätigt ist; sonst übersprungen. |
| Passt per E-Mail zu einem Konto ohne Team-Rolle | Nichts, das Konto bleibt lokal. |
| Hat kein Respawn-Konto, und eine **Standardrolle gehört zum Team** | Bekommt ein verknüpftes Konto mit den Standardrollen, ohne Passwort und mit **unvollständigem Profil**. Ist der Nutzer in Keycloak deaktiviert, ist das Konto gesperrt. Mit unbestätigter Adresse wird er übersprungen. |
| Hat kein Respawn-Konto, und **keine Standardrolle gehört zum Team** (der Normalfall) | Es wird nichts angelegt; der Bericht zählt diese Nutzer nur („Ohne Respawn-Konto“). |

Wer so ohne Konto bleibt, bekommt es beim **ersten Anmelden**, wenn „Unbekannte Keycloak-Nutzer dürfen
sich anmelden“ an und die Adresse in Keycloak bestätigt ist. Sonst registriert sich die Person selbst, oder
die Orga legt sie unter Admin → Nutzer an.

Service-Accounts, Nutzer ohne E-Mail-Adresse und bereits verknüpfte Nutzer zählen nicht.

## Rollen und Konten in Keycloak

Optional steuert Respawn Gruppen und Konten in Keycloak, damit andere Apps (z. B. Nextcloud) über Keycloak
dieselben Rollen und Sperren sehen. Einschalten: Admin → Keycloak → „Respawn steuert Gruppen und Konten in
Keycloak“, dazu der Name der Obergruppe (Standard „Respawn“). Respawn ist dabei das **führende System**.
Eintritt und Austritt aus dem Team wirken [auch ohne diese Steuerung](#wer-ein-keycloak-konto-bekommt).

**Was Respawn steuert**

- **Gruppen:** Unter der Obergruppe liegt je Rolle eine Untergruppe mit dem Namen der Rolle
  (`/Respawn/Orga`), auch für die Rolle Administrator.
- **Mitglieder:** Verknüpfte, aktive Team-Mitglieder sind in den Gruppen aller ihrer Rollen – auch in
  denen ohne „Team“. Die Gruppe einer Rolle wie Teilnehmer enthält also nur Team-Mitglieder.
- **Aktiv-Flag:** Gesperrte Team-Mitglieder werden in Keycloak deaktiviert, entsperrte wieder aktiviert.
- **Namen und E-Mail:** Vorname, Nachname und E-Mail-Adresse verknüpfter Konten kommen aus Respawn.

**Wann**

- sofort, wenn sich in Respawn etwas ändert (Rollen eines Kontos, Sperren, Profil, Rolle anlegen/umbenennen/löschen);
  läuft gerade ein vollständiger Lauf, wartet das Speichern nicht auf ihn – die Änderung wird vorgemerkt und
  am Ende des Laufs übertragen,
- alle 10 Minuten als vollständiger Lauf, der alles Verpasste nachholt, dazu nach dem Speichern der Einstellungen und nach dem
  Übertragen oder Übernehmen,
- auf Knopfdruck unter Admin → Keycloak → „Abgleich mit Keycloak“ → „Jetzt abgleichen“; dort steht auch das
  Ergebnis des letzten Laufs (Zähler, darunter verknüpfte und gelöste Konten, und Probleme). Was bei welchem Problem zu tun ist:
  [Keycloak lehnt etwas ab](#keycloak-lehnt-etwas-ab).

**Regeln**

- Die **Obergruppe gehört Respawn**: Untergruppen darin, die zu keiner Rolle gehören, werden gelöscht.
  Gruppen außerhalb der Obergruppe werden nie angefasst.
- **Manuelle Änderungen in Keycloak werden rückgängig gemacht** (Gruppenmitgliedschaften, Aktiv-Flag, Namen,
  E-Mail-Adressen verknüpfter Konten) – beim nächsten Lauf spätestens. Keycloak-Nutzer ohne verknüpftes
  Respawn-Konto nimmt Respawn nur aus seinen Gruppen, sonst ändert es sie nicht. Ausnahmen:
  - Nach dem Löschen eines Kontos sperrt Respawn dessen Keycloak-Konto noch einmal.
  - Beim Verknüpfen schaltet es das Keycloak-Konto ein und sperrt es wieder, wenn die Verknüpfung scheitert.
  - Wer über **Passwort vergessen?** zum ersten Mal kommt und eine Team-Rolle erhält, bekommt sein neues Passwort in Keycloak.
  - Ein neues Passwort für ein Team-Mitglied, das noch nicht verknüpft ist, setzt Respawn auch in dem Keycloak-Konto, mit
    dem es verknüpft wird, wenn dieses schon eins hat und die Adresse auf beiden Seiten bestätigt ist.
  - Wird jemand aus dem Team genommen, während seine Adresse geändert oder bestätigt wird, sperrt Respawn das eben gelöste Keycloak-Konto noch einmal.

  Scheitert dieses Sperren, steht es im Log: [Ein Keycloak-Konto ist vielleicht noch offen](#ein-keycloak-konto-ist-vielleicht-noch-offen).
- **Sperren und Entsperren** eines Team-Mitglieds wirken in Keycloak und damit in allen angebundenen Apps.
- **Konto löschen:** Das Keycloak-Konto eines verknüpften Kontos wird deaktiviert und aus allen Gruppen
  genommen, aber nicht gelöscht – auch ohne Steuerung.
- **Rolle löschen:** Die zugehörige Gruppe wird gelöscht.
- **Abschalten** der Steuerung löscht die Obergruppe mit allen Untergruppen. Der Status der Konten bleibt,
  wie er ist; Sperren in Respawn wirken dann nicht mehr nach Keycloak. Sperre ein Team-Mitglied
  dann zuerst in Respawn und schalte danach sein Konto in Keycloak selbst aus (unter „Users“ den Nutzer öffnen, oben rechts „Enabled“).
  Lade die Seite nach etwa einer Minute neu und sieh nach, ob es aus geblieben ist: Wurde genau dann die Adresse des Kontos in Respawn
  geändert oder bestätigt, kann es wieder an sein, und kein Lauf berichtigt das. Schalte es dann noch einmal aus.
  Entsperrst du die Person später in Respawn, schalte es in Keycloak nur wieder ein, wenn sie noch eine Team-Rolle hat und an der Adresse nicht
  „Anmelden erst nach der Bestätigung“ steht. Steht es dort, schaltet die Bestätigung das Konto ein.
- **Der erste Administrator** ist nie in Keycloak und wird nie abgeglichen.

### Keycloak lehnt etwas ab

Scheitert ein einzelnes Konto oder eine einzelne Gruppe, gleicht Respawn alles andere trotzdem ab. Unter Admin → Keycloak →
„Abgleich mit Keycloak“ steht dann je Fall ein Problem (höchstens 50 Texte), und die Karte „Keycloak“ in der Übersicht wird gelb. Wo „Details im Log“
steht, nennt das Log den genauen Grund in einer Warnung, die mit `keycloak sync:` beginnt. Jeder Lauf versucht es wieder. Ist die Ursache behoben, verschwindet das Problem mit dem nächsten
Lauf, sofort mit **Jetzt abgleichen**.

| Problem | Was bis dahin gilt | Was du tust |
|---|---|---|
| „Keycloak nimmt den Namen des Kontos … nicht an“ | In Keycloak steht weiter der alte Name, bei einem gesperrten Konto manchmal der aus Respawn ohne die abgelehnten Zeichen. Adresse, Status und Gruppen stimmen, auch Sperren kommt an. | [Namen ändern oder in Keycloak erlauben](#ein-name-den-keycloak-nicht-annimmt) |
| „Das Konto … konnte in Keycloak nicht aktualisiert werden (E-Mail-Adresse vergeben oder Nutzer nicht gefunden)“ | Name und Adresse sind alt. Sperren kommt an, **Entsperren nicht**: Mit einer fremden Adresse schaltet Respawn kein Konto ein. | In Keycloak unter „Users“ nachsehen, wer die Adresse hat, und sie dort freigeben, auch als Benutzername (siehe **Edit username** unter [Realm und Client einrichten](#realm-und-client-einrichten)). Hat sie niemand, wurde der Nutzer gerade gelöscht; der nächste Lauf meldet dann „… den Keycloak nicht kennt“. |
| „Das Konto … ist mit einem Keycloak-Nutzer verknüpft, den Keycloak nicht kennt“ | Jemand hat den Nutzer in Keycloak gelöscht. Die Person kommt mit ihrem Passwort weder in Respawn noch in andere Apps, und Respawn legt keinen neuen Nutzer an. | Der Person in Respawn **alle** Rollen mit „Team“ nehmen und speichern: Das löst die Verknüpfung. Danach die Rollen wieder geben, dann legt Respawn einen neuen Nutzer ohne Passwort an. Gibt es in Respawn noch eine Kopie des Passworts, wandert sie beim nächsten Login dorthin, sonst setzt die Person ein neues über „Passwort vergessen?“. |
| „Das Konto … konnte in Keycloak nicht aktualisiert werden (Details im Log)“ | Das Konto kann in Keycloak **noch aktiv sein, obwohl es in Respawn gesperrt ist**. | Grund im Log lesen. Steht dort `error-person-name-invalid-character`, ist auch der Name ungültig, der in Keycloak schon gespeichert ist: Namen in Respawn ändern, dann kommt alles auf einmal an. Eine Sperre scheitert daran nicht. Nennt das Log hinter `field` etwas anderes, etwa `email`, den Wert in Keycloak unter „Users“ berichtigen. |
| „Das Konto … konnte in Keycloak nicht verknüpft oder gelöst werden“ | Wer neu im Team ist, hat noch keinen Zugang zu anderen Apps und meldet sich in Respawn wie bisher an. Wer es **verlassen** hat, ist weiter verknüpft und kann in Keycloak noch aktiv sein. | Grund im Log lesen. Steht dort `error-person-name-invalid-character`, soll ein in Keycloak gesperrtes Konto wieder eingeschaltet werden, das dort einen ungültigen Namen hat: den Namen **in Keycloak** berichtigen (Users → Nutzer öffnen). Nennt das Log hinter `field` etwas anderes, diesen Wert dort berichtigen. Ist die Adresse vergeben, sie in Keycloak freigeben, auch als Benutzername (siehe **Edit username** unter [Realm und Client einrichten](#realm-und-client-einrichten)). |
| „Die Konten in Keycloak konnten nicht gelesen werden“ | Namen, Adressen und Status holt der Lauf nicht nach, auch keine verpasste Sperre. Was du in Respawn änderst, kommt weiter sofort an, und die Gruppen stimmen. | Grund im Log lesen. Eilt eine Sperre, das gesperrte Konto unter Admin → Nutzer noch einmal speichern. |
| „… wurde nicht verknüpft: Die E-Mail-Adresse ist in Keycloak nicht bestätigt“ | Die Person hat noch keinen Zugang zu anderen Apps und meldet sich in Respawn mit ihrem lokalen Passwort an. | Prüfen, dass das Konto in Keycloak **und die Adresse** wirklich dieser Person gehören: Respawn hat es vielleicht selbst mit einer Adresse angelegt, die nie jemand bestätigt hat. Ist die Adresse in Respawn falsch, sie dort berichtigen: Respawn legt dann meist selbst ein Konto mit der richtigen an und verknüpft es, und hier ist nichts mehr zu tun. Stimmt sie, die in Keycloak aber nicht genau, sie in Keycloak berichtigen. Erst dann in Keycloak **Email verified** einschalten (alle Schritte unter „Rückkehr ins Team mit unbestätigter Adresse“, [Wer ein Keycloak-Konto bekommt](#wer-ein-keycloak-konto-bekommt)). Hat das Konto dort schon ein Passwort, gilt nach dem Verknüpfen dieses statt des lokalen ([Wer ein Keycloak-Konto bekommt](#wer-ein-keycloak-konto-bekommt)). |
| „… wurde nicht verknüpft: Die E-Mail-Adresse ist in Respawn nicht bestätigt“ | Wie oben. | Die Person bestätigt ihre Adresse, oder du klickst beim Konto auf **Als bestätigt markieren**. Für das Passwort gilt dasselbe wie oben. |
| „… wurde nicht verknüpft: Keycloak nimmt den Namen nicht an“ | Wie oben. | [Namen ändern oder in Keycloak erlauben](#ein-name-den-keycloak-nicht-annimmt). Nach dem Ändern legt Respawn den Nutzer in Keycloak sofort an, nach dem Erlauben beim nächsten Lauf. |
| „… wurde nicht verknüpft: Der Keycloak-Nutzer gehört zu einem anderen Konto“ | Wie oben. | In Keycloak hat ein anderes Respawn-Konto noch diese Adresse, in Respawn nicht mehr. Derselbe Lauf überträgt dessen neue Adresse (klappt das nicht, steht auch das andere Konto im Bericht; behebe das zuerst). Ist **Edit username** an, legt der nächste Lauf für diese Person einen eigenen Nutzer an. Ist es aus (Standard), bleibt die alte Adresse dort als Benutzername stehen, und der nächste Lauf meldet „… nicht verknüpft oder gelöst“: Ändere dann dort den Benutzernamen, wie unter [Realm und Client einrichten](#realm-und-client-einrichten) beschrieben. |
| „… konnte nicht aus der Gruppe der Rolle … entfernt werden“ | Die Person ist weiter in der Gruppe und behält, was andere Apps dieser Gruppe erlauben. | Grund im Log lesen. Eilt es, die Person in Keycloak unter „Groups“ von Hand herausnehmen. |
| „… konnte nicht in die Gruppe der Rolle … aufgenommen werden“ | Der Person fehlt diese Gruppe in anderen Apps. | Grund im Log lesen. |
| „Die Gruppe der Rolle … konnte nicht angelegt oder umbenannt werden“, „Die überzählige Gruppe …“, „Die Mitglieder der Gruppe zur Rolle …“ | Nur diese Gruppe ist nicht auf dem neuesten Stand. Unter dem alten Namen bleibt sie in Gebrauch. | Grund im Log lesen; ist der Name vergeben, die andere Gruppe in Keycloak umbenennen. |
| „Die Gruppen in Keycloak konnten nicht abgeglichen werden“ | Gruppen werden weder angelegt, umbenannt noch gelöscht. Mitglieder der bekannten Gruppen und alle Konten gleicht Respawn trotzdem ab. | Grund im Log lesen. |

Stehen dort **fast alle** Konten und nennt das Log `service account lacks permissions`, fehlt dem Service-Account meist die Rolle `manage-users`
(siehe [Realm und Client einrichten](#realm-und-client-einrichten)). Kennt Keycloak fast alle Konten nicht, zeigt Respawn auf einen anderen oder neu
angelegten Realm: Prüfe zuerst die Issuer-URL, statt allen die Rollen zu nehmen. Wurde der Realm neu angelegt, hole ihn aus einer Sicherung zurück; geht das nicht, bleibt nur
der Weg über die Team-Rollen.

Steht vor Keycloak ein BunkerWeb, zählt es jede abgelehnte Änderung als Fehlerantwort (400). Bei vielen abgelehnten Konten kann es
Respawn deshalb aussperren. Behebe die Ursache oder nimm die Adresse von Respawn dort von „Bad Behavior“ aus.

#### Ein Name, den Keycloak nicht annimmt

Keycloak erlaubt in Vor- und Nachnamen in der Voreinstellung diese Zeichen nicht: `( ) [ ] { } < > & / \ | ~ # * ! ? " $ % ; ^ = §`.
Respawn erlaubt sie. Heißt ein Team-Mitglied in Respawn „Muster (Orga)“, lehnt Keycloak den Namen ab. Bindestrich, Apostroph, Punkt und Umlaute gehen.

- **Namen in Respawn ändern** (die Person unter „Mein Konto“ oder ein Administrator unter Admin → Nutzer). Ist das Konto noch nicht verknüpft, entsteht es beim Speichern
  in Keycloak. Bei einem verknüpften geht der neue Name mit [Steuerung](#rollen-und-konten-in-keycloak) sofort dorthin. **Ohne Steuerung** überträgt Respawn keine Namen: Berichtige
  ihn dann auch in Keycloak (Users → Nutzer öffnen), sonst lehnt es die nächste Änderung wieder ab.
- **Oder die Zeichen in Keycloak erlauben:** Realm settings → User profile → `firstName` und `lastName` öffnen und unter „Validations“
  `person-name-prohibited-characters` entfernen. Prüfe vorher, ob andere Apps am selben Realm mit solchen Namen umgehen können. Mit Steuerung überträgt der nächste Lauf
  die Namen und verknüpft, wer noch fehlt. Ohne Steuerung verknüpft kein Lauf: Starte „Nutzer nach Keycloak übertragen“ noch einmal, oder speichere das Konto unter Admin → Nutzer.

Wo ein solcher Name auffällt und was dann gilt:

- **Team-Konto anlegen** (Admin → Nutzer): Die Meldung steht am Vor- oder Nachnamen. Angelegt wird nichts, weder in Respawn noch in Keycloak. Dasselbe gilt
  für die Registrierung, wenn eine Standardrolle zum Team gehört; dort nennt die Meldung Keycloak nicht.
- **E-Mail-Adresse ändern:** Keycloak prüft bei jeder Änderung das ganze Konto. Steht dort schon ein ungültiger Name, etwa aus der Zeit vor Keycloak 24, lehnt es auch
  eine neue Adresse ab. Gespeichert wird dann nichts, auch nicht in Respawn. Unter Admin → Nutzer steht „Keycloak nimmt diese Angaben nicht an“, unter „Mein Konto“ „Diese
  Änderung wird nicht angenommen. Bitte wende dich an die Orga.“ [Müssen Adressen bestätigt werden](../orga/e-mail.md#bestätigte-e-mail-adressen), erscheint es
  erst nach dem Klick auf den Link: „Diese E-Mail-Adresse wird nicht angenommen.“ Der Link ist dann verbraucht. Berichtige den Namen in Keycloak (Users → Nutzer öffnen) und ändere die Adresse dann noch
  einmal, unter „Mein Konto“ mit einem neuen Link. Mit [Steuerung](#rollen-und-konten-in-keycloak) genügt es, vorher in Respawn einen gültigen Namen zu speichern.
- **E-Mail-Adresse bestätigen:** In Respawn ist die Adresse danach bestätigt, in Keycloak nicht, und ein dort noch gesperrtes Konto bleibt gesperrt. Nach **Als bestätigt markieren** steht
  dann ebenfalls „Keycloak war nicht erreichbar“. Ob es am Namen liegt, sagt die Log-Zeile `keycloak: enabling the account after the confirmation failed`: Steht dort
  `error-person-name-invalid-character`, warte nicht auf den Abgleich. Berichtige den Namen in Keycloak und schalte dort „Email verified“ ein, oben rechts auch „Enabled“, außer das
  Konto ist in Respawn gesperrt.
- **Austritt aus dem Team und Löschen** kommen trotzdem in Keycloak an, mit Steuerung auch das **Sperren** (ohne Steuerung überträgt Respawn Sperren nicht).
  Lehnt Keycloak die Sperre wegen des gespeicherten Namens ab, schickt Respawn den eigenen Namen mit, aber ohne die verbotenen Zeichen: Aus „Muster (Orga)“ wird in Keycloak „Muster Orga“. In Respawn bleibt der Name, wie er ist. In
  Keycloak bleibt der bereinigte Name stehen, auch wenn Respawn das Löschen danach noch ablehnt. Wer nur gesperrt ist, steht weiter im Bericht, bis der Name berichtigt ist.
- **Zurück ins Team:** Hat das gesperrte Keycloak-Konto noch einen ungültigen Namen, lässt es sich nicht einschalten, und die Person wird nicht verknüpft. Berichtige den
  Namen in Keycloak und speichere das Konto unter Admin → Nutzer noch einmal.

### Keycloak nicht erreichbar

Änderungen in Respawn bleiben lokal gespeichert, der nächste Lauf holt sie nach. Antwortet Keycloak mitten in einem Lauf nicht mehr oder laufen drei Anfragen
in die Zeitgrenze von je 10 Sekunden, bricht Respawn ihn ab; im Bericht steht „Der Lauf wurde abgebrochen“.

Eine Änderung holt er nicht nach, sondern lehnt sie gleich ab: Ein **verknüpftes Konto wird nicht gelöscht**, solange Keycloak nicht erreichbar ist – sonst käme die Person
weiter in andere Apps. Das gilt auch ohne Steuerung, solange die Anbindung aktiv ist, und ebenso, wenn

- das Client-Secret nach einem neuen `APP_SECRET_KEY` nicht mehr lesbar ist (neu eintragen, dann geht es wieder),
- ein Proxy vor Keycloak mit „404“ antwortet, obwohl das Konto dort noch da ist,
- Keycloak das Sperren ablehnt, weil es einen anderen gespeicherten Wert des Kontos heute nicht mehr annimmt (ein ungültiger Name hält es nicht auf). Das Log nennt ihn in der Zeile
  `keycloak sync: disabling the account before deleting it failed` hinter `field`; berichtige ihn in Keycloak und lösche noch einmal.

Auch die E-Mail-Adresse eines verknüpften Kontos ändert sich dann nicht. [Müssen Adressen bestätigt werden](../orga/e-mail.md#bestätigte-e-mail-adressen), lässt
sich eine neue nicht einmal vormerken. Fällt Keycloak erst beim Klick auf den Link aus, gilt er weiter, und die Person öffnet ihn später noch einmal. Kam in
diesem Moment nur die Antwort nicht an, hat Keycloak die neue Adresse schon: Meldet sich die Person mit ihr an, übernimmt Respawn sie als unbestätigt, und der
Link bestätigt sie danach. Mit Steuerung geht das nur bis zum nächsten Abgleich, der dort wieder die bisherige einträgt. Der Link gilt auch dann weiter.

Scheitert das Löschen erst, wenn das Konto in Keycloak schon gesperrt ist, versucht Respawn einmal, es dort wieder zu
entsperren. Dasselbe tut es, wenn Respawn selbst das Löschen ablehnt (zum Beispiel beim letzten Administrator). War das Konto in Keycloak schon
vorher gesperrt, bleibt es das, ebenso ein Konto, das in Respawn gesperrt ist. Nur mit Steuerung schaltet der Abgleich ein dort von Hand gesperrtes Konto wie immer wieder ein, außer seine
Adresse ist in Keycloak vergeben. Ist Keycloak ganz ausgefallen, scheitert auch der
Versuch, es zu entsperren: Das Konto bleibt in Respawn bestehen und in Keycloak gesperrt, und im Log steht
`keycloak sync: enabling the account again failed` mit der `user_id`. Mit Steuerung entsperrt es der nächste vollständige
Lauf. Ohne Steuerung bleibt es gesperrt, bis jemand eingreift: Soll das Konto weg, lösche es noch einmal, sobald Keycloak
wieder da ist. Soll es bleiben, schalte es selbst ein: Die Seite `/admin/users/<user_id>` zeigt, wem es gehört; suche die
E-Mail-Adresse in Keycloak unter „Users“, öffne den Nutzer und schalte oben rechts „Enabled“ ein.

Nach dem Löschen in Respawn sperrt Respawn das Keycloak-Konto noch einmal, falls ein Abgleich es zwischendurch entsperrt
hat. Fällt Keycloak genau dann aus, ist das Konto in Respawn trotzdem gelöscht, und im Log steht
`keycloak sync: a deleted account may still be enabled in keycloak`. Von selbst holt Respawn das nicht nach. Was zu tun ist, steht unter
[Ein Keycloak-Konto ist vielleicht noch offen](#ein-keycloak-konto-ist-vielleicht-noch-offen).

Läuft gerade ein vollständiger Lauf, kommt das zweite Sperren erst danach an die Reihe. Endet der Server vorher, fällt es
aus. Deshalb steht bei jedem Löschen vorab `keycloak sync: disabling a deleted account once more` mit derselben ID im Log.
Ist der Server kurz nach einer solchen Zeile abgestürzt oder beendet worden, prüfe den Nutzer in Keycloak auf demselben Weg.

Hast du die Anbindung **bewusst ausgeschaltet**, lassen sich Konten löschen. In Keycloak bleiben sie dann aktiv –
sperre sie dort von Hand. Ein Konto, das in Keycloak schon gelöscht ist, lässt sich in Respawn weiter löschen.

**Rechte des Service-Accounts:** `view-users`, `manage-users` und `query-users` aus `realm-management` genügen (Gruppen
werden darüber mit verwaltet).

### Ein Keycloak-Konto ist vielleicht noch offen

Steht eine dieser Zeilen im Log, wollte Respawn ein Keycloak-Konto sperren, das niemandem mehr gehört, und Keycloak hat nicht geantwortet oder abgelehnt:

- `keycloak: an account that may have been released meanwhile was not checked, it may still be enabled in keycloak`: Jemand hat die Adresse eines Kontos
  geändert oder bestätigt, während es das Team verließ oder gelöscht wurde.
- `keycloak sync: a deleted account may still be enabled in keycloak`: Das Konto ist in Respawn gelöscht, aber das zweite Sperren danach ist gescheitert.
- `keycloak: cleaning up after a failed link failed`: Respawn hat das Keycloak-Konto für ein Mitglied eingeschaltet oder angelegt, und danach scheiterte die Verknüpfung.

Solange das Keycloak-Konto niemandem gehört, sperrt es kein Lauf, auch nicht mit Steuerung. Wer es benutzen darf, entscheidet Respawn, also fang dort an:

1. Frag die Datenbank von Respawn, wem das Keycloak-Konto jetzt gehört. Die ID steht in der Zeile hinter `subject`:

   ```sql
   SELECT id, nickname FROM users WHERE keycloak_subject = '7b2c4618-…';
   ```

2. Findet die Abfrage nichts, öffne `/admin/users/<user_id>` mit der `user_id` aus der Zeile. Ist das Konto aktiv, hat eine Team-Rolle und wartet nicht auf die Bestätigung seiner Adresse, speichere es einmal:
   Respawn verknüpft es dann und schaltet das Keycloak-Konto selbst ein. Am Passwortfeld steht danach „Das Passwort wird in Keycloak gesetzt“. Wenn nicht, nennt das Log den Grund; bis er behoben ist, meldet
   sich die Person mit ihrem lokalen Passwort oder über „Passwort vergessen?“ an. In allen anderen Fällen ist an diesem Konto nichts zu tun, auch bei „Dieses Konto gibt es nicht (mehr).“
3. Stelle dieselbe Abfrage noch einmal. Findet sie jetzt ein Konto, öffne es unter `/admin/users/<id>`. Lies ab, was für das Keycloak-Konto gilt:

   | In Respawn | Keycloak-Konto |
   |---|---|
   | Die Abfrage findet nichts | aus |
   | Das Konto hat keine Team-Rolle, ist gesperrt, oder an der Adresse steht „Anmelden erst nach der Bestätigung“ | aus |
   | Sonst: Das Konto ist aktiv und hat eine Team-Rolle | an |

4. Gib in Keycloak unter „Users“ im Suchfeld `id:` und dahinter dieselbe ID ein (`id:7b2c4618-…`; ohne `id:` findet Keycloak nichts). Öffne den Nutzer und stelle oben rechts
   „Enabled“ passend ein. Steht es schon richtig, bist du fertig.

Hast du das Keycloak-Konto eines **gesperrten** Mitglieds ausgeschaltet und entsperrst es später in Respawn, schaltet nur die Steuerung es wieder ein. Ohne „Respawn steuert Gruppen und Konten in
Keycloak“ schalte es dann auch dort ein, sonst liest die Person bei der Anmeldung weiter, ihr Konto sei gesperrt. Wartet es auf die Bestätigung der Adresse, schaltet die Bestätigung es ein.

## Update: nur noch Team-Mitglieder

Frühere Versionen haben für jedes Konto ein Keycloak-Konto angelegt. Nach dem Update löst der erste
vollständige Lauf – **etwa eine Minute nach dem Start** – jede Verknüpfung eines Kontos ohne Team-Rolle:
Das Keycloak-Konto wird deaktiviert, aus den Gruppen genommen und gelöst.

1. **Vor dem Update** sicherstellen, dass **jedes Orga-Konto eine Rolle mit „Team“** hat. Das gilt auch
   für Administratoren: Wer nur die Rolle Administrator hat (außer dem ersten Administrator), wird
   ebenfalls gelöst und verliert den Zugang zu den anderen Apps.
2. Updaten wie unter [Backup und Updates](backup-und-updates.md).
3. **Nach dem ersten Lauf** unter Admin → Keycloak den Bericht ansehen und unter Admin → Nutzer den Filter
   **Zugang: Ohne Passwort** prüfen. Gelöste Konten ohne lokale Passwort-Kopie (Badge **Kein Passwort**)
   können sich erst wieder anmelden, wenn sie über „Passwort vergessen?“ ein Passwort setzen (braucht den
   [Mailserver](e-mail.md) und die öffentliche Adresse) oder ein Administrator eins setzt. Der Filter zeigt
   auch verknüpfte Konten ohne lokale Kopie (Badge **Keycloak**); die sind nicht betroffen.

Wer versehentlich gelöst wurde, bekommt die Team-Rolle und wird dabei mit demselben Keycloak-Konto wieder
verknüpft und dort aktiviert (Adresse in Keycloak und Respawn bestätigt).

## Beispiel: Nextcloud

So übernimmt Nextcloud die Gruppen aus Respawn über Keycloak. Getestet mit Nextcloud 35.0.2, der App
„OpenID Connect user backend“ 8.13.0 und Keycloak 26.8.1; Menünamen können je nach Version abweichen.

> **Achtung, Gruppennamen haben in anderen Apps eine Bedeutung.** Nextcloud gibt der Gruppe `admin` volle
> Rechte. Solche Rollennamen vergibt in Respawn deshalb nur ein Administrator (siehe
> [Rollen](../orga/nutzer-und-rollen.md#rolle-anlegen-oder-bearbeiten)). Alle anderen Namen darf jeder mit dem Recht
> „Rollen & Rechte verwalten“ anlegen: Gib in anderen Apps nur Gruppen Rechte, zu denen es in Respawn eine **Team-Rolle**
> gibt.

1. **Client für Nextcloud in Keycloak anlegen:** Client-Typ OpenID Connect, Client-ID z. B. `nextcloud`,
   Client authentication **an** (vertraulich), **Standard flow** an. Gültige Redirect-URI:
   `https://cloud.example.org/apps/user_oidc/code`.
2. **Mapper „Group Membership“ am Client:** Clients → `nextcloud` → Client scopes → `nextcloud-dedicated` →
   Configure a new mapper → Group Membership. Token Claim Name `groups`, **Full group path aus**,
   hinzufügen zu ID-Token, Access-Token und Userinfo. Keinen eigenen Client-Scope im Realm-Import
   anlegen: Ein Import mit eigener Scope-Liste lässt Keycloaks eingebaute Scopes weg, dann scheitert jeder
   Login – auch der von Respawn.
3. **Nextcloud-App „OpenID Connect user backend“** (`user_oidc`) installieren und den Anbieter einrichten:

   ```sh
   occ app:install user_oidc
   occ user_oidc:provider Keycloak --clientid=nextcloud --clientsecret=<Secret> \
     --discoveryuri=https://id.example.org/realms/respawn/.well-known/openid-configuration \
     --mapping-groups=groups --group-provisioning=1
   ```

4. **Keycloak im lokalen Netz** (z. B. auf der LAN-Party): Nextcloud verweigert Verbindungen zu lokalen
   Adressen, bis das erlaubt ist:

   ```sh
   occ config:system:set allow_local_remote_servers --value=true --type=boolean
   ```

5. **HTTPS:** Die App verlangt, dass Nextcloud über HTTPS läuft („You must access Nextcloud with HTTPS to
   use OpenID Connect“). Nur für Tests ohne HTTPS gibt es
   `occ config:app:set user_oidc allow_insecure_http --value=1 --type=boolean --lazy`.
6. **Ergebnis:** Nextcloud legt beim Login die Gruppen mit den Namen aus Respawn an („Orga“ …) und gleicht
   die Mitgliedschaften eines Nutzers bei **jedem Login dort** an: Wer in Respawn eine von mehreren
   Team-Rollen verliert, ist nach dem nächsten Nextcloud-Login nicht mehr in deren Gruppe. Wer in Respawn
   gesperrt wird oder das Team verlässt, kommt nicht mehr hinein (Keycloak meldet „Account is disabled“);
   eine bestehende Nextcloud-Sitzung läuft bis zu ihrem Ablauf weiter.

## Keycloak wieder loswerden

Betroffen sind nur verknüpfte Konten, also Team-Mitglieder; alle anderen sind schon lokal.

1. Unter Admin → Keycloak „Passwörter beim Anmelden lokal speichern“ einschalten.
2. Warten, bis sich alle Team-Mitglieder einmal angemeldet haben (dabei entsteht die lokale Kopie).
3. Wer nur in Keycloak existiert und künftig in Respawn gebraucht wird, meldet sich noch bei aktiver
   Anbindung einmal an („Unbekannte Keycloak-Nutzer dürfen sich anmelden“ – so entsteht ein Konto), oder
   die Orga legt ihn an.
4. Unter Admin → Nutzer den Filter „Zugang: Ohne Passwort“ prüfen und dort fehlende Passwörter setzen.
5. Die Anbindung abschalten.
6. **Wer seinen Code in Keycloak hatte,** richtet jetzt einen in Respawn ein ([Schritte](../teilnehmer/konto.md#einrichten)). Vorher geht es nicht. Bis dahin schützt nur das Passwort das Konto.
   [Verlangt ein Bereich einen zweiten Faktor](../orga/zwei-faktor-pflicht.md), kommt die Person ab der nächsten Anmeldung erst danach wieder hinein. Mach das also nicht kurz vor einer LAN.

„Lokale Passwort-Kopien löschen“ ist das Gegenstück beim Einstieg: Es entfernt die Kopie nur bei Konten,
deren Keycloak-Konto ein Passwort hat, damit niemand ausgesperrt wird. Auch ein Konto, zu dem Keycloak einen Fehler meldet, behält
seine Kopie und steht im Bericht als fehlgeschlagen. Steht im Log dazu 404, hat meist jemand den Nutzer in Keycloak gelöscht: Was dann zu tun ist, sagt die Zeile
„… den Keycloak nicht kennt“ unter [Keycloak lehnt etwas ab](#keycloak-lehnt-etwas-ab). Mit der Kopie behält die Person dabei ihr Passwort.

[Zurück zur Übersicht](../README.md)
