# Zweiten Faktor verlangen

Unter **Admin → Zwei-Faktor-Anmeldung** machst du den [Code aus einer App](../teilnehmer/konto.md#zwei-faktor-anmeldung) für den Admin-Bereich, die Verwaltung oder beide zur Pflicht. Wer nur das
Passwort eines Orga-Mitglieds kennt, kommt dann nicht mehr in diese Bereiche. Anfangs sind beide Schalter aus. Bis Version `0.7.1` gibt es die Seite nicht.

![Admin → Zwei-Faktor-Anmeldung mit den beiden Schaltern und den Zahlen je Bereich](../bilder/admin-zwei-faktor.png)

## Inhalt

- [Wer das darf](#wer-das-darf)
- [Was die Pflicht bewirkt](#was-die-pflicht-bewirkt)
- [Einschalten](#einschalten)
- [Was die Zahlen sagen](#was-die-zahlen-sagen)
- [Wer hat noch keinen Code?](#wer-hat-noch-keinen-code)
- [Jemand kommt nicht in den Bereich](#jemand-kommt-nicht-in-den-bereich)
- [Ausschalten](#ausschalten)
- [Was die Pflicht nicht verhindert](#was-die-pflicht-nicht-verhindert)

## Wer das darf

Die Seite öffnen und ändern dürfen nur **Administratoren**. Zum Ändern, auch zum Ausschalten, musst du dich selbst mit einem Code angemeldet oder ihn gerade eingerichtet haben. So sperrst du dich nicht aus, und wer nur dein Passwort kennt,
kann die Pflicht nicht abschalten. Während einer [Übernahme](nutzer-und-rollen.md#nutzer-übernehmen) geht es nicht, und die Zahlen sind dann auch nicht zu sehen.

## Was die Pflicht bewirkt

- **Niemand wird abgemeldet.** Wer sich ohne Code angemeldet hat, landet beim Öffnen des Bereichs auf der Seite zum Einrichten. Alles andere auf der Website geht wie vorher, auch Anmelden, Bezahlen und „Mein Konto“.
- **Als zweiter Faktor zählt** der Code aus der App, ein Ersatzcode oder ein Code aus der gemeinsamen Anmeldung (Keycloak), wenn sie Respawn [sagt, dass sie ihn geprüft hat](../betrieb/keycloak.md#respawn-sagen-dass-der-code-geprüft-wurde).
  Es zählt, womit sich die Person **bei dieser Anmeldung** ausgewiesen hat. Wer seinen Code in der gemeinsamen Anmeldung hat und seit dem Update noch angemeldet ist, meldet sich einmal ab und mit Code wieder an ([so geht es](../teilnehmer/konto.md#anmelden)). Wer hier einen einrichtet, muss das nicht.
- **Jeder Schalter gilt nur für seinen Bereich.** Wer in beide darf, kommt ohne Code weiter in den anderen.
- **Die [Check-in-Kasse](check-in.md) liegt in der Verwaltung.** Auch wer nur dort hilft, braucht dann einen Code. Das gilt ebenso für Events, Turniere und Support.
- **Bei einer Übernahme** zählt der Code der Person, die übernimmt, nicht der des übernommenen Kontos.

## Einschalten

**Nicht während einer LAN und nicht am Tag davor.** Wer am Einlass kein Handy zur Hand oder sein Passwort vergessen hat, steht sonst vor der Kasse. Plan ein bis zwei Wochen ein.

1. **Richte deinen eigenen Code ein** ([Schritte](../teilnehmer/konto.md#einrichten)) und bewahre die Ersatzcodes getrennt vom Handy auf. Steht auf der Seite „`APP_SECRET_KEY` ist nicht gesetzt“, braucht es zuerst die Person, die
   den Server betreut ([Konfiguration](../betrieb/konfiguration.md)).
2. **Sorg für einen zweiten Administrator mit Code.** Verliert der einzige Handy und Ersatzcodes, hilft nur noch der Weg [auf dem Server](../betrieb/fehlersuche.md#der-einzige-administrator-kommt-nicht-hinein).
3. **Habt ihr Codes in der gemeinsamen Anmeldung?** Dann macht die Person, die Keycloak betreut, jetzt die Proben unter
   [Respawn sagen, dass der Code geprüft wurde](../betrieb/keycloak.md#respawn-sagen-dass-der-code-geprüft-wurde). Ohne diese Schritte zählen solche Codes nicht, und einen eigenen in Respawn können die Betroffenen nicht zusätzlich einrichten.
4. **Bitte alle mit Zugang zu Admin oder Verwaltung, einen Code einzurichten,** unter „Mein Konto“ → „Zwei-Faktor-Anmeldung“. Ihre anderen Geräte werden dabei abgemeldet. Wer schon einen in der gemeinsamen Anmeldung hat, richtet in Respawn keinen ein, sondern meldet
   sich einmal ab und mit diesem Code wieder [an](../teilnehmer/konto.md#anmelden). Ist das Konto dafür noch nicht mit Keycloak verknüpft, kommt [das](../betrieb/keycloak.md#ein-team-mitglied-mit-code-verknüpfen) zuerst. Denk an die Helfer an der Kasse.
5. **Öffne die Seite noch einmal,** bis unter den Schaltern für den Bereich „Alle … Konten haben einen Code“ steht. Fehlt noch jemand, [finde heraus, wer](#wer-hat-noch-keinen-code). Ist es bei jemandem unsicher, steht [unten](#was-die-zahlen-sagen), was zu tun ist.
   Konten, die den Zugang nicht mehr brauchen, verlieren besser die Rolle.
6. **Haken setzen und Speichern,** wenn gerade niemand im Bereich arbeitet. Es gilt sofort: Wer ohne Code angemeldet ist und dort gerade etwas in ein Formular tippt, verliert es.
7. **Prüf, ob es wirkt.** Dass du selbst hineinkommst, zeigt nichts. Lass jemanden den Bereich öffnen, der sich ohne Code angemeldet hat: Es muss die Seite zum Einrichten kommen. Hat jeder schon einen, nimm ein Konto, das den Zugang neu bekommt. Bleibt der Bereich offen, steht
   auf der Seite vermutlich ein roter Hinweis, dass die Pflicht gerade nicht gilt.

**Neue Orga-Mitglieder** richten ihren Code beim ersten Öffnen des Bereichs ein, am besten neben dir: Solange ein Konto keinen hat, kann ihn auch jemand Fremdes einrichten, der das Passwort kennt.

## Was die Zahlen sagen

Unter den Schaltern steht für jeden Bereich, ob alle Konten einen Code haben oder wie viele fehlen. Gezählt sind alle, deren Rollen den Zugang geben, höchstens 200. Gesperrte Konten zählen nicht mit. Namen stehen dort nicht.

| Anzeige | Was es heißt | Was zu tun ist |
|---|---|---|
| **Alle 8 Konten haben einen Code** | eingerichtet in Respawn, oder in Keycloak und bei einer Anmeldung, die noch läuft, auch gezählt | nichts |
| **2 von 8 Konten kämen nach dem Einschalten nicht mehr hinein**, nach dem Einschalten: **kommen gerade nicht hinein** | Sie haben nirgends einen Code. Ist die Anbindung an Keycloak ausgeschaltet, zählen Codes von dort nicht | [herausfinden, wer es ist](#wer-hat-noch-keinen-code), und den Code einrichten lassen |
| **unsicher, weil ein Code noch nicht gezählt hat** | Er liegt in Keycloak. Entweder nennt Keycloak ihn nicht, oder die Person hat sich seitdem nicht damit angemeldet | siehe unter der Tabelle |
| **unsicher, weil Keycloak keine Auskunft gab** | Respawn weiß nicht, ob die Person dort einen Code hat, auch wenn sie in Respawn einen hat | Seite nach ein paar Minuten neu laden, vorher nicht einschalten. Bleibt es dabei, siehe unter der Tabelle |

**Ein Code hat noch nicht gezählt:** Halte diese Reihenfolge ein.

1. **Zuerst die Proben in Keycloak** unter [Respawn sagen, dass der Code geprüft wurde](../betrieb/keycloak.md#respawn-sagen-dass-der-code-geprüft-wurde). Nennt Keycloak den Code nicht und hat jemand auch in Respawn einen, kommt diese Person bei der nächsten
   Anmeldung gar nicht mehr in ihr Konto, auch ohne Pflicht ([Codes auf beiden Seiten](../betrieb/keycloak.md#codes-auf-beiden-seiten)). Beides hat, bei wem unter Admin → Nutzer (beim eigenen Konto unter „Mein Konto“) „eingerichtet am …“ steht und in
   Keycloak unter **Credentials** ein Eintrag vom Typ OTP. Diese Personen bleiben angemeldet, bis das geklärt ist.
2. **Erst wenn die Proben klappen,** melden sich alle, die einen Code in Keycloak haben, einmal ab und mit ihm wieder an. Dann lädst du die Seite neu.

Die Zahl steigt wieder, sobald so eine Anmeldung abgelaufen ist oder sich jemand abgemeldet hat. Sie heißt also nicht immer, dass etwas fehlt: Sind die Proben bestanden, kommt die Person mit ihrem Code hinein, und du kannst trotzdem einschalten.

**Keycloak gibt auch später keine Auskunft:** Klicke unter Admin → Keycloak auf **Verbindung testen**. Klappt das, nennt das [Log der App](../betrieb/fehlersuche.md#logs-lesen) den Grund:

- `linked account does not exist in keycloak any more`: Jemand hat das Konto in Keycloak gelöscht. Was dann zu tun ist, sagt die Zeile „… den Keycloak nicht kennt“ unter [Keycloak lehnt etwas ab](../betrieb/keycloak.md#keycloak-lehnt-etwas-ab).
- `keycloak did not answer whether an account has a one-time code`: Keycloak hat die Frage zu diesem Konto abgelehnt oder nicht rechtzeitig beantwortet, der Grund steht dahinter.
- `keycloak does not answer who has a one-time code, stopped asking` oder `keycloak could not be asked who has a one-time code`: Keycloak war in dem Moment nicht erreichbar oder zu langsam. Klappt die Verbindung inzwischen, lade die Seite neu.
- `keycloak took too long to say who has a one-time code`: Keycloak war zu langsam für alle Konten. Versuch es, wenn dort weniger los ist.

Um welches Konto es geht, steht in den ersten beiden Zeilen hinter `user_id`. Die Zahl ist auch das Ende der Adresse, wenn du das Konto unter Admin → Nutzer öffnest: `/admin/users/17`.

## Wer hat noch keinen Code?

Die Seite nennt absichtlich keine Namen: Wer die Sitzung eines Administrators stiehlt, soll dort nicht ablesen, welches Konto am leichtesten zu übernehmen ist. So findest du es heraus:

1. **Frag in die Runde.** Das geht am schnellsten. Unter „Mein Konto“ → „Zwei-Faktor-Anmeldung“ sieht jeder nur den Code von Respawn: Wer schon einen in der gemeinsamen Anmeldung hat, richtet dort erst einmal **keinen** zweiten ein, auch wenn die Seite es anbietet, sondern wartet auf Schritt 3.
2. **Öffne die übrigen Konten** unter [Admin → Nutzer](nutzer-und-rollen.md). Der Filter nach Rollen zeigt, wer Zugang hat. Auf der Seite des Kontos steht unter **Zwei-Faktor-Anmeldung**, ob in Respawn ein Code eingerichtet ist.
3. **Steht dort „nicht eingerichtet“,** kann trotzdem einer in Keycloak liegen. Das siehst du nur dort: **Users** → Konto öffnen → **Credentials**, ein Eintrag vom Typ OTP. Er zählt nur, wenn das Konto mit Respawn
   verknüpft ist. Fehlt das bei einem Team-Mitglied, [verknüpfe es zuerst](../betrieb/keycloak.md#ein-team-mitglied-mit-code-verknüpfen). Beim ersten Administrator, bei Konten ohne Team-Rolle und bei ausgeschalteter Anbindung zählt er nie:
   Dann richtet die Person in Respawn einen ein.
4. **Kein Code auf beiden Seiten:** einrichten lassen, in Respawn unter „Mein Konto“.

## Jemand kommt nicht in den Bereich

Statt des Bereichs kommt die Seite **Zwei-Faktor-Anmeldung** mit dem Grund darüber:

| Die Person liest | So geht es weiter |
|---|---|
| „Richte ihn hier ein, danach kommst du wieder hinein.“ | [Einrichten](../teilnehmer/konto.md#einrichten), dann führt der Knopf unter den Ersatzcodes in den Bereich. Hat ein Team-Mitglied schon einen Code in Keycloak und fehlt die Frage aus der dritten Zeile, zuerst das Konto [verknüpfen](../betrieb/keycloak.md#ein-team-mitglied-mit-code-verknüpfen) |
| „Deinen Code hast du schon eingerichtet, diese Anmeldung lief aber ohne ihn.“ | abmelden und mit Code wieder anmelden |
| „Hast du in der gemeinsamen Anmeldung schon einen Code? …“ | Mit einem Code dort: abmelden und mit ihm wieder [anmelden](../teilnehmer/konto.md#anmelden). Kommt sie ohne ihn hinein oder wieder auf dieselbe Seite, zählt er nicht: [Proben in Keycloak](../betrieb/keycloak.md#respawn-sagen-dass-der-code-geprüft-wurde). Ohne Code dort: hier einrichten |
| „Beende zuerst die Übernahme“, auf der Startseite | Du hast ein Konto übernommen, dich selbst aber ohne Code angemeldet. Beende die Übernahme und richte zuerst deinen eigenen ein |

- **Handy und Ersatzcodes weg:** [Jemand hat Handy und Ersatzcodes verloren](nutzer-und-rollen.md#jemand-hat-handy-und-ersatzcodes-verloren). Nach dem Entfernen meldet sich die Person mit dem Passwort an und richtet beim Öffnen des Bereichs einen neuen ein.
- **Keycloak ist ausgefallen:** Wer angemeldet ist, bleibt drin. Wer sich jetzt anmeldet, kommt höchstens mit der lokalen Kopie des Passworts hinein, und die zählt nur zusammen mit einem Code aus Respawn. Wer seinen Code nur in Keycloak hat, kommt so lange
  nicht in den Bereich und kann auch keinen einrichten. Muss es sofort gehen, etwa am Einlass, [schalte](#ausschalten) die Pflicht aus.
- **Es trifft alle auf einmal:** [Alle sind aus Admin und Verwaltung ausgesperrt](../betrieb/fehlersuche.md#alle-sind-aus-admin-und-verwaltung-ausgesperrt).

## Ausschalten

Nimm auf derselben Seite den Haken weg und speichere. Das geht nur, wenn du dich selbst mit Code angemeldet hast. Es gilt sofort. Eingerichtete Codes bleiben, und die Anmeldung fragt weiter danach. Kommt kein Administrator mehr hinein,
geht es [auf dem Server](../betrieb/fehlersuche.md#alle-sind-aus-admin-und-verwaltung-ausgesperrt).

## Was die Pflicht nicht verhindert

- **Ein Konto ohne Code** gehört dem, der zuerst da ist: Wer das Passwort kennt, kann selbst einen einrichten. Deshalb richten zuerst alle ein, dann schaltest du ein. Die Person bekommt eine Mail, aber nur, wenn der [Mailversand](e-mail.md) eingerichtet ist. Danach: [Eine Mail, obwohl du nichts getan hast](../teilnehmer/konto.md#eine-mail-obwohl-du-nichts-getan-hast).
- **Eine fremde Sitzung.** Wer an einem Gerät sitzt, an dem die Person angemeldet ist, oder ihr Passwort und Code auf einer nachgemachten Seite abnimmt, kommt hinein. Meldet euch auf gemeinsamen Geräten ab und achtet auf die Adresse der Seite.
- **Lesen außerhalb der beiden Bereiche.** Mit den passenden Rechten sieht man auf der Website auch ohne Code Entwürfe von News und Artikeln, verborgene Alben der Galerie und eingeschränkte Events, und kann sich zu ihnen anmelden.
- **Nachrichten und Discord-Rollen.** Zu Support-Tickets gehen E-Mail, Discord-Nachricht und Push an das Konto hinaus, und das verknüpfte Discord-Konto bekommt die Rollen, die zu denen in Respawn gehören. Gerät und Discord-Konto trägt
  man unter „Mein Konto“ ein, das geht ohne Code. Wer das Passwort eines Kontos ohne Code kennt, kann dort seine eigenen eintragen. Auch dagegen hilft nur, dass wirklich alle einen Code haben.
- **Ein Code, der in Keycloak gelöscht wurde,** nimmt der laufenden Anmeldung nichts weg. Sie gilt bis zu ihrem Ende. Muss es sofort sein, melde das Konto unter [Admin → Nutzer](nutzer-und-rollen.md#sperren-abmelden-löschen) überall ab.

[Zurück zur Übersicht](../README.md)
