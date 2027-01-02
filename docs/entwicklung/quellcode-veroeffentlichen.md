# Quellcode veröffentlichen

Entwickelt wird in einem privaten Repository in Gitea. Auf [GitHub](https://github.com/teejaymir/respawn) erscheinen nur die Releases,
ab `0.7.0` und je Version genau ein Commit. Diese Seite erklärt, wie das geht, was privat bleibt, was einmalig einzurichten ist und
was bei einem Fehler zu tun ist.

## Inhalt

- [Was ein Versions-Tag auslöst](#was-ein-versions-tag-auslöst)
- [Was privat bleibt](#was-privat-bleibt)
- [Einmalig einrichten](#einmalig-einrichten)
- [Wenn etwas schiefgeht](#wenn-etwas-schiefgeht)

## Was ein Versions-Tag auslöst

Der Workflow `.gitea/workflows/publish-source.yaml` startet bei jedem Tag `v*` und ruft `scripts/publish-source.sh` auf. Das Skript

1. nimmt nur Tags der Form `vX.Y.Z` an, die auf einem Commit von `main` selbst sitzen, eine `LICENSE` enthalten und in `deploy/.env.example` ihre eigene Version nennen
   (`scripts/check-release-tag.sh`, dieselbe Prüfung wie vor dem Push zu Docker Hub). Ein Commit, der nur über einen Merge aus `develop`
   in `main` steckt, zählt nicht,
2. sucht mit `scripts/check-private-data.sh` nach privaten Angaben,
3. holt den Stand von GitHub und bricht ab, wenn dort etwas anderes liegt als Releases (siehe [unten](#wenn-etwas-schiefgeht)),
4. baut einen einzigen Commit „Release X.Y.Z“ mit genau den Dateien des Tags. Sein Vorgänger ist das letzte Release auf GitHub,
5. zählt nach: Auf GitHub darf genau ein Commit dazukommen,
6. pusht `main` und den Tag `vX.Y.Z`, beides zusammen oder nichts, nie mit Gewalt.

Ein zweiter Lauf für dieselbe Version ändert nichts. Das Image desselben Tags baut ein eigener Workflow, siehe
[Container-Image](container-image.md). Die beiden warten nicht aufeinander: Der Quellcode ist ein paar Minuten früher da als das Image, und er erscheint auch, wenn das Image scheitert.
Bis es da ist, endet eine neue Installation mit `manifest unknown`, weil die Vorlage die neue Version schon nennt.

**Was einmal auf GitHub liegt, gilt als veröffentlicht**, auch wenn man es später löscht: Andere können es längst kopiert haben.

## Was privat bleibt

- **Alle alten Commits, `develop` und die Feature-Branches.** Deshalb wird der Tag aus Gitea nie selbst gepusht: An ihm hängt die ganze
  Historie, und mit ihm wäre sie öffentlich. `v0.7.0` zeigt auf GitHub auf einen anderen Commit als in Gitea, mit denselben Dateien.
- **Issues und Pull Requests** in Gitea.
- **Die E-Mail-Adressen der Commits.** Autor auf GitHub ist „Teeja“ mit der Noreply-Adresse von GitHub, beides steht im Workflow.
- **Die Adresse der eigenen Gitea.** `check-private-data.sh` sucht in allen Dateien nach dem Host aus der Variable `HOMELAB_REPOSITORY`, nach
  seiner Domain (aus `git.example.org` wird `example.org`) und nach den E-Mail-Adressen aus Commits und Tag. Es nennt nur die Datei, nicht
  den Fund, außer er steht im Dateinamen. Nichts sieht es in gepackten Teilen einer Datei (etwa komprimierten Texten in einem PNG), in
  UTF-16 und in Zielen symbolischer Links. Was ein Screenshot zeigt, kann es nicht lesen: neue Bilder vor dem Release ansehen.

Dieselbe Prüfung läuft bei jedem Build von `develop` und gehört vor jedem Tag auf `main` von Hand dazu ([Release](branching.md#release-erstellen), Schritt 5):

```sh
HOMELAB_REPOSITORY=git.example.org bash scripts/check-private-data.sh HEAD
```

**Öffentlich wird alles andere**, auch das Wiki, `CLAUDE.md` und die Regeln unter `.claude/`.

## Einmalig einrichten

**Auf GitHub:**

1. Leeres öffentliches Repository anlegen, ohne README und ohne Lizenz. Bietet GitHub ein Hash-Verfahren an, **SHA-1** wählen: Unser
   Repository nutzt es, und Git überträgt nicht zwischen SHA-1 und SHA-256. Der erste Lauf füllt das Repository.
2. Unter **Settings → Developer settings → Fine-grained tokens** ein Token nur für dieses Repository erstellen, mit dem Recht
   **Contents: Read and write**. Den Ablauf notieren, danach scheitert der Workflow bis zum neuen Token.
3. Unter **Settings → Emails** die Noreply-Adresse nachsehen und mit `PUBLISH_AUTHOR_EMAIL` im Workflow vergleichen. Bei neueren Konten steht
   eine Nummer davor (`ID+name@users.noreply.github.com`); dann den Workflow vor dem ersten Release per Pull Request ändern. **Keep my email
   addresses private** einschalten, das gilt für Änderungen über die Webseite.
4. Im Repository unter **Settings → Advanced Security** die private Meldefunktion für Sicherheitslücken einschalten (**Private vulnerability
   reporting**). GitHub bietet sie nur für öffentliche Repositorys an, und die README und `SECURITY.md` verweisen auf sie. GitHub zeigt
   `SECURITY.md` unter **Security**. Wird das Repository neu angelegt, die Einstellung noch einmal
   prüfen.
5. **Zweiter Faktor** für das Konto. Die Wiederherstellungscodes gehören nicht auf denselben Rechner.
6. **Schutzregeln,** nachdem das erste Release dort liegt: unter **Settings → Rules → Rulesets** zwei Regelsätze anlegen, beide **Active** und ohne Einträge in der Bypass-Liste:

   | Regelsatz | Ziel | Einschalten |
   |---|---|---|
   | für Tags | Muster `v*` | **Restrict updates**, **Restrict deletions**, **Block force pushes** |
   | für Branches | `main` | **Restrict deletions**, **Block force pushes** |

   Ein gestohlenes Token kann ein Release dann nicht mehr verändern. Neue Commits und neue Tags legt es weiter an. Bemerkt wird das erst beim nächsten Release ([Auf GitHub liegt ein fremder Commit](#auf-github-liegt-ein-fremder-commit)), geänderte Dateien auf `main` auch beim
   [Vergleich](container-image.md#ein-veröffentlichtes-image-prüfen).
   **Mehr nicht einschalten:** Mit „Restrict creations“, „Restrict updates“ für `main`, Pull-Request-Pflicht oder signierten Commits scheitert der Workflow.
7. **Ausprobieren:** den letzten Lauf von **publish-source** in Gitea wiederholen. Er meldet sich an, stellt fest, dass die Version schon öffentlich ist, und ändert nichts. So lässt sich auch ein neues Token
   prüfen, bevor du das alte löschst. Ob es schreiben darf, zeigt erst das nächste Release.

**In Gitea** (Repository → Einstellungen → Actions):

- Variable `HOMELAB_REPOSITORY`: nur der Host, wie beim [Container-Image](container-image.md#voraussetzungen-in-gitea),
- Secret `PUBLISH_GITHUB_TOKEN`: das Token von GitHub. Namen, die mit `GITHUB_` beginnen, lehnt Gitea ab.

Die automatischen Tests des Skripts (`scripts/publish_test.go`) laufen gegen Repositorys auf demselben Rechner, nie gegen GitHub.

## Wenn etwas schiefgeht

Bricht der Lauf ab, steht der Grund am Ende seines Logs. Beginnt die letzte Zeile nicht mit `push failed`, hat sich auf GitHub nichts
geändert. Das Image desselben Tags kann trotzdem schon auf Docker Hub liegen, dort nachsehen.

„Lauf wiederholen“ meint hier immer **publish-source** unter **Actions**, nicht **container-image**: Dessen zweiter Lauf baut neu und scheitert am Schutz der Versionen, wenn das Image schon veröffentlicht
ist ([Container-Image](container-image.md#was-der-workflow-tut)). Ist die Version schon öffentlich, meldet der Lauf das und ändert nichts. Er nutzt
Dateien, Skript und Workflow **aus dem Tag**. Liegt der Fehler darin, hilft nur eine neue Patch-Version.

| Meldung | Was zu tun ist |
|---|---|
| `private data: … in <Datei>` | Siehe [Private Angaben im Release](#private-angaben-im-release) |
| `public repository not reachable or login refused`, `fetching from the public repository failed` | GitHub nicht erreichbar oder Token abgelaufen. Token bei Bedarf in Gitea erneuern, dann den Lauf wiederholen |
| `push failed, v0.7.0 is not public so far` | Der Grund steht darüber. Bei fehlendem Schreibrecht das Token berichtigen und den Lauf wiederholen, nach einem Abbruch der Verbindung oder zwei Läufen zugleich nur wiederholen. Bei `the receiving end does not support this repository's hash algorithm` ist das Repository auf GitHub mit SHA-256 angelegt: löschen, mit SHA-1 [neu anlegen](#einmalig-einrichten), das Token dem neuen Repository zuordnen und den Lauf wiederholen. Lehnt GitHub den Inhalt ab, ihn mit einer neuen Patch-Version korrigieren |
| `push failed and the public repository does not answer` | **Unklar, ob die Version öffentlich ist.** Auf GitHub nachsehen, ob es den Tag gibt, dann den Lauf wiederholen |
| `PUBLISH_TOKEN missing`, `HOMELAB_REPOSITORY missing`, `HOMELAB_REPOSITORY must be only a host` | Secret oder Variable anlegen oder berichtigen, dann den Lauf wiederholen |
| `commit … in the public repository is no release` | Siehe [Auf GitHub liegt ein fremder Commit](#auf-github-liegt-ein-fremder-commit) |
| `the public repository is not empty but has no branch main` | Auf GitHub liegt etwas anderes als Releases. Ansehen, was es ist. Alte Commits aus Gitea: siehe [Auf GitHub liegt ein fremder Commit](#auf-github-liegt-ein-fremder-commit), letzter Teil. Sonst die [Schutzregeln](#einmalig-einrichten) ausschalten, alle Branches und Tags dort löschen, die Regeln wieder einschalten und den Lauf wiederholen |
| `v0.7.0 is public with other files` | Die Version ist mit anderem Inhalt veröffentlicht. Sie bleibt so, die Korrektur bekommt eine neue Patch-Version |
| `v0.7.1 is older than the public v0.8.0` | Inzwischen ist eine neuere Version öffentlich. Nichts tun, die ältere wird nicht nachgereicht |
| `tag v0.7.0 is not on main`, `tag v0.7.0 contains no LICENSE` | Der Tag sitzt auf dem falschen Commit. Er bleibt stehen, auch das Image geht nicht zu Docker Hub. Das Release bekommt eine neue Version auf `main` |
| `deploy/.env.example in tag v0.8.0 installs …`, `… must set RESPAWN_VERSION once`, `tag v0.8.0 contains no deploy/.env.example` | Die Vorlage im Tag nennt eine andere Version, neue Installationen bekämen sie. Vor dem Push des Tags fällt das in [Schritt 5](branching.md#release-erstellen) auf. Danach bleibt der Tag stehen, und das Release bekommt eine neue Version |
| `… is not published (only tags vX.Y.Z)` | Ein Tag wie `v0.8.0-rc1` wird nicht veröffentlicht. Nichts tun |
| `the history is incomplete`, `git … is too old` | Der Workflow holt nicht die ganze Historie (`fetch-depth: 0`) bzw. das Job-Image des Runners ist zu alt |
| `… commits would be public, expected …` | **Nicht wiederholen.** Fast wäre private Historie veröffentlicht worden; der Fehler steckt im Skript und muss zuerst gefunden werden |

Fällt eine Version auf GitHub aus, zeigt ihr Link im CHANGELOG ins Leere. Beim nächsten Release den Link entfernen.

### Private Angaben im Release

Der Tag existiert dann schon in Gitea, veröffentlicht ist nichts: Auch der Build des Images prüft vorher und bricht ab. Tags werden nie
verschoben, die Version fällt also öffentlich aus.

1. Die Angabe entfernen, als [Hotfix](branching.md#hotfix) mit der nächsten Patch-Version. Alle betroffenen Dateien stehen im Log über der
   letzten Zeile.
2. Den neuen Tag setzen und beide Läufe abwarten.

### Auf GitHub liegt ein fremder Commit

Auf GitHub gehört jeder Commit auf `main` und an einem Tag zu einem Release, und jeder andere Branch zweigt von einem ab. Findet das Skript etwas
anderes, erscheint kein neues Release, bis das bereinigt ist. Die Meldung nennt den Commit; zuerst auf GitHub ansehen, woher er kommt.

**Jemand hat auf GitHub eine Datei bearbeitet oder einen Pull Request gemergt:**

1. Soll die Änderung bleiben, sie als eigenes Feature in Gitea nach `develop` bringen.
2. Die [Schutzregeln](#einmalig-einrichten) auf GitHub kurz auf **Disabled** stellen, sonst lehnt es die nächsten beiden Schritte ab.
3. `main` auf GitHub auf das letzte Release zurücksetzen, in einem **frischen Klon von GitHub**, nie im Repository aus Gitea (hier für `v0.7.0`):

   ```sh
   git clone https://github.com/teejaymir/respawn.git respawn-github
   cd respawn-github
   git push --force origin v0.7.0:main
   ```

4. Trägt der Commit auch einen Tag, etwa von „Create release“ auf der Webseite, auch diesen löschen. `git tag --contains <Commit>` nennt ihn,
   `git push origin --delete <Tag>` löscht ihn.
5. Die Schutzregeln wieder auf **Active** stellen.
6. Den Lauf in Gitea wiederholen. Er veröffentlicht den Stand seines Tags; die Änderung von GitHub ist erst im nächsten Release dabei,
   wenn sie in Schritt 1 übernommen wurde.

**War es niemand von euch,** hat jemand Zugang: zuerst auf GitHub das Passwort ändern, den zweiten Faktor prüfen und alle Tokens, SSH-Schlüssel und Deploy Keys löschen, denn ein neues Passwort entfernt sie nicht. Dann erst zurücksetzen und ein neues Token in Gitea eintragen.
Wer in der Zwischenzeit neu installiert hat, hat vielleicht eine fremde `compose.yaml`: ansehen, was sich dort geändert hat, und die Leute warnen.

Solche Änderungen am besten vermeiden: Pull Requests auf GitHub nie mergen, sondern den Inhalt in Gitea übernehmen.

**Dort liegen alte Commits aus Gitea**, weil jemand einen Branch oder Tag von Hand gepusht hat. Dann ist private Historie öffentlich, samt
E-Mail-Adressen und der Adresse der Gitea:

1. Das Repository auf GitHub sofort löschen. Zurücksetzen genügt nicht, die Commits blieben über ihre Nummer abrufbar. Issues und Pull
   Requests auf GitHub gehen dabei verloren, Forks anderer bleiben bestehen.
2. Davon ausgehen, dass jemand sie schon kopiert hat. Standen je Zugangsdaten in einem Commit, diese jetzt ändern.
3. Repository und Token neu anlegen, samt Schutzregeln ([Einmalig einrichten](#einmalig-einrichten)), und **publish-source** für jede
   Version wiederholen, die älteste zuerst. Jeden Lauf abwarten, bevor der nächste beginnt: Eine ältere Version lehnt das Skript ab, sobald
   eine neuere öffentlich ist.

---

[Zurück zur Übersicht](../README.md)
