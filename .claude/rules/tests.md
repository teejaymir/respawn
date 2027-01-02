---
paths:
  - "**/*_test.go"
  - "test/**"
---

# Tests

Aufbau, Fakes und Ablauf: [docs/entwicklung/tests.md](../../docs/entwicklung/tests.md).

- **Nie gegen die Dev-Datenbank.** e2e startet eine eigene Wegwerf-Postgres. Zwei Läufe gleichzeitig (Worktrees, Agenten)
  brauchen eigene Namen und Ports: `make e2e E2E_CONTAINER=respawn-e2e-<teil> E2E_PORT=254xx` (ab 25435,
  die Ports davor nutzen `make e2e` und die Screenshots).
- **Ports für Wegwerf-Datenbanken liegen unter 32768.** Darüber (32768–60999) vergibt Linux die Ports für ausgehende Verbindungen.
  Ist der gewünschte gerade vergeben, startet der Container nicht. Grund: So brach ein Belastungstest ab.
- **Nach Versuchen mit Containern auch nach übrigen Prozessen und Volumes sehen:** `podman ps -a`, `pgrep -af conmon`, `podman volume ls`; Container mit `podman rm -f -v` entfernen. Grund: In #300 schrieb ein vergessener Testcontainer
  rund 350 MB ins Journal des Rechners.
- **Regeln ohne HTTP und Datenbank** als Unit-Test: reine Funktionen, `Validate()`, Engine. Was an SQL, Sperren oder Rechten
  hängt, als e2e-Test über HTTP.
- **e2e-Tests** stehen im passenden `test/e2e/<bereich>_test.go`. Ein neuer Bereich bekommt eine Methode `testX` und einen Eintrag
  in `test/e2e/regression_test.go`. Die Bereiche laufen in fester Reihenfolge und bauen aufeinander auf. Prüfungen als
  `s.check(t, "Name", erwartet, bekommen)`.
- **Registrieren** nur über `s.registerPlayer` oder `client.register`/`registerFrom` (Formular-Stempel, eigene Testadresse je
  Anfrage gegen die Grenze je Netz); nie direkt `post(t, "/register", …)`. Auch `/account/email` hat eine Grenze je Netz: `post` und `postHTMX` geben dafür von selbst
  jeder Anfrage eine eigene Testadresse.
- **Negativtests gehören dazu:** Jede neue Route bekommt die Gegenprobe – ohne Login (Weiterleitung/401), ohne Recht (403),
  fremdes Objekt (403/404), Entwurf öffentlich (404). Neue Eingabefelder, die öffentlich erscheinen, bekommen einen
  XSS-Test (`<script>` erscheint nur escaped).
- **Neue Route in der Routen-Matrix einordnen** (`test/e2e/route_matrix_rules_test.go`, der Dateikopf sagt wohin): Admin und Verwaltung
  deckt sie von selbst ab, jede andere braucht einen Eintrag mit Grund, eine mit Objekt in der Adresse dazu eine Objektprüfung. Sonst
  schlägt `make e2e` fehl. Die Gegenprobe im eigenen Bereich ersetzt sie nicht: fremde Objekte und das richtige Fachrecht in
  Admin und Verwaltung prüft die Matrix nicht.
- **Gleichzeitige Vorgänge:** `s.crossLocks` (`test/e2e/lock_order_test.go`) lässt zwei Vorgänge in der ungünstigsten Reihenfolge
  ineinanderlaufen und schlägt bei jeder Verklemmung an, auch wenn eine Wiederholung sie verdeckt. `s.duringDeletion` löscht, was ein
  Vorgang gerade auswählt, und liefert seine Meldung (`s.duringChange` für jede andere Änderung). `s.deletedAfterCommit` (Store) und
  `s.deletedBeforeRead` (Anfrage) löschen den Datensatz gleich nach dem Speichern. Keine festen Pausen.
- **Ändert ein Test etwas, während ein Vorgang aufs Hashen wartet, hält er die Plätze mit `auth.HoldPasswordChecks`**, statt sie mit echter Arbeit zu füllen. Grund: Sonst
  hängt das Ergebnis davon ab, wie schnell der Rechner hasht. Dass der Vorgang schon wartet, zeigt `waitForPasswordChecks`, auch hier also keine feste Pause (Vorlage `whileHashing` in
  `test/e2e/keycloak_new_password_races_test.go`).
- **Geänderte Sperrfolgen bekommen zusätzlich einen Belastungstest**, einmalig und nicht im Repo: mindestens 20 Arbeiter mischen die
  betroffenen Vorgänge mit dem Löschen von Events und Konten, gegen eine Wegwerf-Datenbank und vorher wie nachher. Es zählt `deadlocks` in
  `pg_stat_database`. Bei #200 fand er Verklemmungen, die beim Lesen niemand gesehen hatte. **Er zählt für jeden Vorgang, wie oft er
  gelungen ist, vorher und nachher:** Ein Vorgang, der kaum je gelingt, beweist nichts. Grund: Die erste Fassung bei #205 löschte fast
  nie ein Event. **Ein Lauf dauert mindestens vier Minuten.** Grund: Bei #207 zeigte sich eine seltene Verklemmung in 60 Sekunden nicht.
  **Vorher und nachher gelten dieselben Bedingungen, nichts anderes läuft daneben, und die Auswertung nennt alle Fehler je Vorgang.** Grund: In #237 liefen neben der ersten Messung
  Tests, die Erfolge ließen sich danach nicht vergleichen. Und zuerst wurde nur einer von drei betroffenen Vorgängen bei Tickets gemeldet.
- **Was ein Template bekommt,** zeigt `s.startDumpApp`: eine zweite App, deren Seiten nur ihre Daten ausgeben. So lässt sich auch prüfen, dass eine Liste etwas nicht mehr lädt.
- **Doppeltes Absenden im Browser prüfen:** mit echten Tastendrücken, während die Datenbank die Anfrage festhält (`LOCK TABLE`).
  `requestSubmit()` umgeht den gesperrten Knopf und beweist nichts.
- **Ein Fehler bekommt zuerst einen Test**, der fehlschlägt, dann den Fix.
- **Ein roter Test nennt den genauen Fehler:** Er vergleicht mit dem erwarteten Fehlerwert, Status oder Text, nie mit „irgendein
  Fehler“. Vor dem Fix nachsehen, dass er aus dem erwarteten Grund rot ist. Grund: Ein Test auf „irgendein Fehler“ war grün, obwohl
  die Prüfung umgangen wurde. **Ein Test für eine Ablehnung prüft auch den Text, nicht nur den Status.** Grund: Bei #208 blieben sieben Tests
  mit 409 grün, obwohl die Ablehnung längst einen anderen Grund hatte.
- **Nach dem Fix jeden seiner Teile einmal wieder ausbauen:** Genau die passenden Tests müssen rot werden, in einer Kopie und nicht im Repo. Grund: In #248
  waren alle sechs neuen Tests vor dem Fix rot, und trotzdem prüfte keiner, dass die Suche nach späten Abbuchungen auch nach dem zweiten Ausfall läuft.
  **Nach jeder Korrektur am Fix wiederholen.** Wird beim Ausbauen kein Test mehr rot, ist der Teil überflüssig, oder es fehlt ein Test. Grund: In #253 kam nach einer Korrektur im Review ein
  Teil des Fixes ohne Wirkung zurück, und die Tests blieben grün. **Nutzen mehrere Stellen denselben Baustein, wird er an jeder Stelle einzeln ausgebaut.** Grund: In #237 bemerkte kein Test, wenn
  nur „Event löschen“ seine Wiederholung verlor.
- **Ändert sich die Reihenfolge eines Ablaufs, alle Tests ansehen, die ihn an einer bestimmten Stelle anhalten oder scheitern lassen.** Danach greift der Test vielleicht erst, wenn das Geprüfte schon
  vorbei ist. Grund: In #253 war ein solcher Test nach dem Umstellen wirkungslos und trotzdem grün.
- **Ein Test für einen Abbruch mitten im Lauf lässt vorher mindestens einen Eintrag gelingen** und prüft, dass er gezählt ist. Grund: In #256 begann der Ausfall beim
  ersten Konto, ein leerer Bericht wäre nicht aufgefallen.
- **Greift ein Test in einem bestimmten Moment ein, prüft er auch, dass dieser Moment wirklich da war** (Vorlage `waitRestarted` in `test/e2e/lock_order_late_rows_test.go`). Grund: Der neue
  Abbruch-Test in #243 brach schon nach einer abgelehnten Anfrage ab. Er prüfte also nichts und war trotzdem grün, aufgefallen ist es erst beim Ausbauen.
- **Verspricht ein Test „genau eins“, muss er auch eins zu viel bemerken.** Grund: In #301 prüfte einer nur „mindestens einen“ Platz fürs Hashen, eine doppelte Berechnung wäre durchgerutscht.
- **Ändert eine Anfrage nach außen etwas, bricht ein Test genau während dieser Anfrage ab**, nicht erst danach (Vorlage `abortRequest` in `test/e2e/keycloak_move_test.go`). Grund: In #245 hielt Respawn
  das Einschalten in Keycloak für gescheitert, obwohl es geklappt hatte, und das Konto blieb offen.
- **Wird ein Vergleich oder eine Prüfung strenger, zeigt ein Test auch, was weiter durchgehen muss**, etwa Großschreibung und Umlaute. Grund: Bei #242 schloss
  der genaue Vergleich von E-Mail-Adressen auch Leute mit großem `Ü` aus, und kein Test zeigte es.
- **Ein Test prüft nur Konten und Zeilen, die er selbst angelegt hat**, nie „alle“ oder „keine anderen“. Grund: Ein Test war nur im vollen Lauf rot,
  weil ein früherer Bereich ein Push-Gerät hinterlassen hatte.
- **Legt ein Test viele Events an, löscht er sie am Ende wieder.** Grund: Die Startseite zeigt höchstens 100 kommende Events (`maxUpcomingEvents`). Bei #249 fehlten im vollen
  Lauf dadurch die Events späterer Bereiche, im Teillauf war alles grün.
- **Nach außen geht nichts:** Discord, PayPal, Keycloak, SMTP und Push-Dienste haben Fakes im Prozess (`discordtest`,
  `paypaltest`, `keycloaktest`, `mailtest`, `webpushtest`).
- **Ein Fake lehnt ab, was das echte System ablehnt.** Vorher am echten System nachmessen und dessen Version im Fake vermerken. Grund: Der Fake
  von Keycloak überging den abgelehnten Benutzernamen stillschweigend. So sah niemand, dass verknüpfte Konten ihre Adresse nicht ändern konnten.
- **Ein Umbau ändert keine Erwartungen.** Muss sich eine ändern, steht der Grund im Pull Request.
- Sprache: Meldungen in Unit-Tests englisch, `test/e2e` darf deutsch sein.
