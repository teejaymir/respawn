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
- **Erst messen, dann bauen:** Hängt der Entwurf davon ab, wie sich ein fremdes System verhält, und steht das in keiner Quelle, kommt ein Versuch am echten System vor den ersten Commit. Grund: In
  #250 hat erst der Versuch in der Sandbox gezeigt, was PayPal nach einer Erstattung von Hand meldet.
- **Alle Wege aufzählen:** Holt eine Änderung etwas nach oder prüft etwas, zählt der Plan alle Wege auf, die dort ankommen, und jeder bekommt einen Test. Grund: In #245 holte zuerst nur einer von zwei
  Login-Wegen die Bestätigung nach.

## Nach dem Merge

Kurzer Rückblick: Was hat der Plan übersehen, was kam in Review oder Test zurück? Lässt sich daraus eine Regel machen,
kommt sie in die passende Regeldatei – am besten als maschinelle Prüfung, sonst als ein Satz mit Grund. Der Vorschlag
geht an den User und kommt mit dem nächsten Pull Request.
