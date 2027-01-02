# Planen

Gilt für jede Änderung an Respawn. Was beim Planen fehlt, kommt später als Nacharbeit zurück: Das Review im
November (#52–#61) fand vor allem fremde Objekte ohne Prüfung im SQL, uneinheitliche Sperrfolgen, fehlende
Obergrenzen und mehrfach gebaute Varianten derselben Antwort. Alles davon war vor dem ersten Commit zu sehen.

## Vor dem Plan

1. Regeldateien der betroffenen Bereiche lesen (Verzeichnis in der CLAUDE.md), dazu immer `architecture.md` und
   `security.md`. Sie laden sonst erst, wenn eine passende Datei gelesen wird.
2. Vorhandenes suchen, bevor etwas Neues entworfen wird: `building-blocks.md`, `docs/entwicklung/funktionsumfang.md`,
   `graphify query "<Frage>"`, der ähnlichste vorhandene Bereich.
3. Den Code lesen, den der Plan ändert, samt Aufrufern und e2e-Tests (`test/e2e/<bereich>_test.go`). Jede Aussage im
   Plan über den Ist-Stand ist nachgesehen, nicht vermutet.

## Pflichtabschnitte

Jeder Plan hat diese zehn Abschnitte mit genau diesen Überschriften. Trifft einer nicht zu, steht dort ein Satz,
warum. Weitere Abschnitte sind erlaubt. `scripts/check-plan` liest diese Liste und weist beim Verlassen des
Planungsmodus Pläne zurück, denen ein Abschnitt fehlt oder in denen einer leer ist.

1. **Kontext** – Anlass, Ziel, Ist-Stand mit Fundstellen
2. **Nicht-Ziele** – was bewusst nicht dazugehört, auch wenn es naheliegt
3. **Wiederverwendung** – genutzte Bausteine mit Pfad; was neu geteilt wird, weil es zum zweiten Mal vorkommt
4. **Entwurf** – je Schicht: Typen und Rechte, Store, Service (Signaturen), Handler und Routen, Templates
5. **Daten und Gleichzeitigkeit** – Migration und bestehende Zeilen, Transaktionen, Sperrfolge, Zeilen, die eine Transaktion
   mehr als einmal schreibt (auch über Kaskaden), Zählgrenzen, was bei zwei gleichzeitigen Anfragen passiert und was, wenn etwas
   Ausgewähltes gerade gelöscht wird
6. **Sicherheit** – wer darf was, Objektprüfung im SQL, Höchstlängen und Höchstzahlen, was das Template bekommt,
   Negativtests
7. **Nebenwirkungen** – Mediathek, Versionen, Benachrichtigungen, Keycloak und Discord, Löschen eines Kontos, BunkerWeb,
   Theme-Ordner
8. **Randfälle** – zwei Tabs, fremdes oder gelöschtes Objekt, gelöschtes Konto, eingeschränktes Event,
   Nutzer-Übernahme, leere, zu lange und doppelte Eingaben
9. **Aufteilung** – Dateien mit voraussichtlicher Größe, Commits oder Teile in Reihenfolge, wer sie umsetzt
10. **Prüfung** – Unit- und e2e-Tests, Wiki-Seiten, Screenshots, Live-Test, bei geänderten Sperrfolgen ein Belastungstest (`tests.md`)

Eine kleine Änderung braucht die Abschnitte nicht: Tippfehler, Texte, ein Einzeiler-Fix, reine Doku, ebenso Aufgaben ohne
Änderung am Code (Recherche, Issues anlegen). Der Plan
enthält dann stattdessen diese Zeile mit einem echten Grund:

`Kleine Änderung: <Grund>`

Sobald ein neues Recht, eine neue Route, eine Migration oder eine neue Abhängigkeit dazukommt, ist es keine kleine
Änderung.

## Wann der Reviewer den Plan prüft

`respawn-reviewer` prüft den Plan **vor** `ExitPlanMode`, wenn das Feature mehrere Teile hat oder Konten, Rechte,
Zahlungen, Uploads oder Sperrfolgen berührt. Seine Funde werden eingearbeitet oder im Plan mit Grund abgelehnt.

**Das gilt auch, wenn ein Plan einen Fund zu Konten, Rechten oder Zahlungen ohne Fix schließen will,** selbst als „Kleine Änderung“. Der Reviewer liest dann die Begründung. Grund: In #263 kam er erst
nach der Freigabe dazu und widerlegte zwei Aussagen, auf denen sie beruhte.

## Beim Umsetzen

- **Zweites Vorkommen:** Taucht ein Muster zum zweiten Mal auf, wird im selben Schritt ein gemeinsamer Baustein daraus,
  mit Eintrag in `building-blocks.md`. Nicht kopieren und „später aufräumen“.
- **Gemeldete Verklemmung oder Lücke zuerst nachstellen.** Erst wenn ein Test sie zeigt, wird daraus ein Fix oder eine Regel.
  Lässt sie sich nicht nachstellen, steht das im Plan und im Pull Request.
- **Ein seltener Fund aus Review oder Belastungstest: zuerst prüfen, ob er im echten Betrieb vorkommt.** Das Issue beginnt mit dieser Frage: Wer löst den Fall aus, wie oft, und was sieht die
  Person dann? „Nein, schließen“ ist ein gültiges Ergebnis, die Begründung steht im Issue. Grund: In #265 traten Fehler im Belastungstest fast 200-mal auf, mit denen an einem
  echten Abend praktisch nicht zu rechnen ist.
  **Beantwortet ist die Frage erst, wenn drei Dinge geklärt sind:** wie oft es zufällig passiert, ob es jemand absichtlich auslösen kann (auch mit einem Skript), und was bei jeder Stellung der
  beteiligten Schalter gilt. Grund: In #263 war nur der Zufall gerechnet. Ohne die Steuerung von Keycloak hätte den Fall niemand berichtigt, und mit einem Skript ließ er sich wohl herbeiführen.
- **Der Plan trägt nicht:** Anhalten, sagen, was anders ist, und mit `EnterPlanMode` neu planen. Nicht drumherum flicken.
- **Keine neuen Ausnahmen:** `scripts/check-architecture/exceptions.txt` wird nur kürzer. Braucht eine Änderung einen
  neuen Eintrag, stimmt der Entwurf nicht. Einen Eintrag hinzufügen darf nur der User entscheiden.
- **Vor dem Pull Request vergleicht `respawn-reviewer` das Wiki mit dem Code:** die geänderten Seiten und die übrigen zum selben Thema. Grund: In
  den Teilen 8 und 9 des Umbaus (#197) standen dort je sechs falsche oder unvollständige Aussagen.
  **Klingt eine Aufzählung vollständig, geht ihr eine Suche über alle Stellen im Code voraus.** Sonst heißt es „bekannt sind“. Grund: In #237 nannte das Wiki drei Stellen, an denen sich
  das Löschen eines Kontos noch verklemmen kann, es waren deutlich mehr.
- **Eine Anleitung für die Orga geht bis zum Ende:** Sie sagt auch, in welchem Status Person und Zahlung danach stehen und was dann nicht mehr
  geht. Grund: In #233 hörten mehrere Anleitungen zu PayPal zu früh auf. Es fehlte, dass die Person nach der Barzahlung wieder auf „bezahlt“ gehört
  und dass sich das Event nicht mehr löschen lässt. Bei Zahlungen spielt sie jeden möglichen Endstatus durch, auch für mehrere Personen und für den
  Fall, dass die andere Seite weiter nicht antwortet. Grund: In #248 fehlte beides in der ersten Fassung. Hängt eine Funktion an einem Schalter, sagt
  die Anleitung, was mit und was ohne ihn gilt. Grund: In #256 stimmten drei Wiki-Stellen zu Keycloak nur mit eingeschalteter Steuerung.
  **Sie beginnt damit, den gemeldeten Vorfall nachzuprüfen,** und fragt, ob schon jemand deswegen gehandelt hat. Grund: In #255 hätte im ersten Entwurf die bloße
  Behauptung einer Abbuchung für „bezahlt“ genügt, im zweiten hätte die Orga jemandem die einzige Zahlung erstattet.
  **Steht ein Zustand in Respawn und in einem fremden System,** sagt sie, auf welcher Seite man nachsieht, und beginnt mit der, die entscheidet. Grund: In #245 fragte eine Anleitung nach dem Stand in
  Respawn, entscheidend war aber Keycloak.
  **Beginnt sie bei einer Log-Zeile,** stellt sie zuerst fest, was jetzt gilt, denn die Zeile zeigt nur einen alten Stand. Schritte, die daran etwas ändern können, stehen vor dem Nachsehen. Grund: Der erste
  Entwurf in #243 hätte jemanden ausgesperrt, dem das Keycloak-Konto inzwischen gehörte.
  **Nennt eine Meldung oder Seite einen nächsten Schritt, ist sie auch eine Anleitung.** Sie wird genauso durchgespielt, auch für den Fall, dass vorher jemand etwas falsch eingetragen hat.
  Grund: In #250 hätten zwei Hinweise in der Oberfläche dann zu einer Überweisung zu viel geführt.
  **Behebt sie einen Fehler, wird sie für jeden genannten Fall einmal am nachgestellten Fehler durchgespielt.** Grund: In #276 nannte der erste Entwurf für jede fehlende Zeile in `.env` dieselbe Lösung,
  bei `POSTGRES_DB` reichte sie nicht.
  **Setzt sie eine neue Funktion voraus,** sagt sie auch, was mit der letzten veröffentlichten Version gilt und woran man diese erkennt. Grund: In #281 hätte die Fehlersuche bei Version `0.7.1` immer wieder zu
  einem Neustart geraten, der dort nichts bringt.
  **Vor dem Schreiben klärt sie, was jeder Schritt sofort auslöst,** auch in anderen Systemen, und ordnet die Schritte danach. Grund: In #284 hätte die erste Reihenfolge fünf Testkonten mit bekanntem
  Passwort im eigenen Keycloak angelegt.
  **Nennt sie einen Knopf oder Haken,** wird er in genau dem Zustand angesehen, in dem man ihn braucht. Grund: In #284 war der Haken zum Entfernen eines nicht mehr lesbaren Secrets genau dann ausgeblendet.
  **Ein Rat, der einen Zugang schließen soll,** wird aus Sicht der Person geprüft, die ihn schon hat. Grund: In #287 war „Passwort ändern beendet die Sitzungen“ falsch, weil die eigene, womöglich
  mitgelesene Sitzung gültig bleibt.
  **Ein Schritt, den Betreiber immer wieder ausführen,** wird im Versuch auch mehrmals ausgeführt. Grund: In #296 startete Respawn mit unserem Wiki-Beispiel erst nach dem siebten Neuerzeugen der
  Container nicht mehr.
  **Hilft sie jemandem mit seinem Konto,** wird sie für jeden Zustand des Kontos durchgespielt: gesperrt, Adresse nicht bestätigt, nur in Keycloak, mit Keycloak verknüpft, erster Administrator. Dazu kommen zwei Fälle: Keycloak ist ausgefallen, und der Code vom zweiten
  Faktor fehlt. Grund: In #286 half das neue Passwort niemandem, dessen Adresse noch nicht bestätigt war. In #306 half der Rat „mit dem richtigen Passwort hinein“ in diesen beiden Fällen nicht.
  **Eine Probe am Ende zeigt auch, ob sie überhaupt etwas geprüft hat.** Grund: In #285 hätte die Probe mit `curl` Entwarnung gegeben, obwohl die Anfrage nie bei Respawn ankam.
  **Ein Prüfskript nennt am Ende auch, was es nicht geprüft hat, und unterscheidet „nicht erreichbar“ von „weicht ab“.** Grund: In #288 meldete die erste Fassung von `check-published.sh` Erfolg, obwohl sie `:latest` übersprungen hatte.
  **Eine Anleitung für den Betrieb wird mit Podman und mit Docker durchgespielt,** oder sie sagt, womit nicht. Grund: In #300 stimmten Befehle und Vorgaben zu den Container-Logs nur mit einem von beiden.
- **Erst messen, dann bauen:** Hängt der Entwurf davon ab, wie sich ein fremdes System verhält, und steht das in keiner Quelle, kommt ein Versuch am echten System vor den ersten Commit. Grund: In
  #250 hat erst der Versuch in der Sandbox gezeigt, was PayPal nach einer Erstattung von Hand meldet.
  **Vor der ersten Übertragung an ein fremdes System wird dessen echter Zustand abgefragt,** ein lokaler Nachbau genügt nicht. Grund: Die Generalprobe für `0.7.0` lief gegen ein lokales Repository. Dass
  das Repository auf GitHub mit SHA-256 angelegt war und deshalb keinen Push von uns annahm, zeigte erst der Tag.
- **Zählt, begrenzt oder ordnet etwas nach IP-Adresse,** rechnet der Plan jeden Aufbau durch: IPv4, IPv6 mit `/64` und mit `/56`, das LAN, in dem sich ein einziges Gerät viele Adressen geben kann, und alle Besucher hinter einer Adresse. Grund: In #286 rechnete der Plan mit
  vielen Adressen nur aus dem Internet, im LAN genügte ein Gerät.
- **Empfiehlt ein Text eine Schutzeinstellung,** zählt der Plan vorher auf, welche Wege sie nicht abdeckt und wo sie schadet. Grund: In #282 versprach der Hinweis am Haken zu viel, und an
  die LAN ohne Internet hatte niemand gedacht.
- **Stützt sich eine Begründung auf eine Grenze,** zählt der Plan auf, welche Ausgänge nicht mitzählen (Abbruch, 503, Ausfall). Grund: Der erste Entwurf zu #301 wollte die Lücke mit „rund 300 Adressen je Stunde“ offen lassen.
  Abgebrochene Anmeldungen zählten aber nicht, möglich waren rund 12.000.
- **Alle Wege aufzählen:** Holt eine Änderung etwas nach oder prüft etwas, zählt der Plan alle Wege auf, die dort ankommen, und jeder bekommt einen Test. Grund: In #245 holte zuerst nur einer von zwei
  Login-Wegen die Bestätigung nach.
- **Steht im Issue oder Plan, etwas sei von einem Fehler oder einer Lücke nicht betroffen,** belegt das ein Test. Grund: In #306 hieß es, „Passwort ändern“ sei nicht betroffen, der Test zeigte das Gegenteil.
- **Schützt eine Änderung einen Bereich,** zählt der Plan auch auf, was von dort hinausgeht: Mails, Push, Discord-Rollen. Grund: In #283 stand im Plan „nur Lesen“. Dass Nachrichten zu Tickets und die Rollen in Discord ohne zweiten Faktor weiterlaufen, fehlte.
- **Hängt ein Ergebnis von zwei Dingen ab** (etwa Kontoart und Antwort von Keycloak), steht im Plan eine Tabelle mit allen Kombinationen. Grund: In #301 waren beide Listen vollständig, aber die Kombination
  „Team-Konto mit lokaler Kopie, Keycloak ausgefallen, Abbruch ohne freien Platz“ fehlte.

## Nach dem Merge

Kurzer Rückblick: Was hat der Plan übersehen, was kam in Review oder Test zurück? Lässt sich daraus eine Regel machen,
kommt sie in die passende Regeldatei – am besten als maschinelle Prüfung, sonst als ein Satz mit Grund. Der Vorschlag
geht an den User und kommt mit dem nächsten Pull Request.
