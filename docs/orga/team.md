# Team

Die Teamseite (**Team** im Hauptmenü) stellt die Orga vor: ein gemeinsames Teamfoto und Karten mit
Foto, Nickname und Motto jedes Mitglieds. Verwaltet wird sie unter **Admin → Team**
(Recht **Team verwalten**, hat die Orga).

## Wer gehört zum Team?

Eine eigene Mitgliederliste gibt es nicht. Zum Team gehört jeder **aktive** Nutzer mit mindestens einer
Rolle, die die Eigenschaft **Team** hat. Nach der Einrichtung ist das die Rolle **Orga**.

So nimmst du jemanden ins Team auf:

1. Öffne **Admin → Nutzer** und das Konto.
2. Gib ihm unter **Rollen** eine Team-Rolle (z. B. Orga) und speichere.

Weitere Rollen machst du zur Team-Rolle unter **Rollen & Rechte**: Rolle öffnen, **Nutzer mit dieser
Rolle gehören zum Team (Teamseite, Admin → Team) und bekommen bei eingeschaltetem Keycloak ein
Keycloak-Konto** anhaken, speichern. Siehe [Nutzer und Rollen](nutzer-und-rollen.md#rollen-und-rechte).

Wer das Team verlässt (Rolle entzogen oder gesperrt), behält Motto und Foto für eine Rückkehr.
Das Foto lässt sich so lange nicht aus der Mediathek löschen. Brauchst du es nicht mehr, öffne das Bild in der
[Mediathek](mediathek.md) und klicke unter **Verwendet in** auf den Namen: Die Seite des früheren Mitglieds bietet nur noch **Foto entfernen**.

## Team und Keycloak

Ist [Keycloak](../betrieb/keycloak.md) angebunden, bestimmt die Eigenschaft **Team** auch, wer ein
Keycloak-Konto hat und damit in die anderen Apps der Orga (z. B. Nextcloud) kommt:

- Mit der ersten Team-Rolle wird das Konto in Keycloak angelegt oder verknüpft.
- Ohne Team-Rolle wird es dort deaktiviert und die Verknüpfung gelöst. Das Respawn-Konto bleibt.
- Sperren ist hier kein Austritt: Das Konto verschwindet von der Teamseite, bleibt aber verknüpft.

Einzelheiten: [Wer ein Keycloak-Konto bekommt](../betrieb/keycloak.md#wer-ein-keycloak-konto-bekommt).

## Admin → Team

Die interne Übersicht zeigt alle Mitglieder mit Rollen, E-Mail und letztem Login.

- **Reihenfolge:** Zieh eine Zeile am Griff ⠿ an die neue Stelle; die Reihenfolge wird beim Loslassen gespeichert.
  Die Pfeile ↑ und ↓ bleiben für die Tastatur und für den Betrieb ohne JavaScript. Neue Mitglieder stehen am Ende.
- **Teamseite ansehen** öffnet die öffentliche Seite.

## Motto und Foto eines Mitglieds

1. Klicke in der Übersicht auf das Mitglied.
2. Trage unter **Motto** einen Satz bis 120 Zeichen ein (z. B. „Ping or die“ oder „Wir halten das Netz am Laufen“)
   und klicke **Speichern**. Das Motto steht auf der Teamseite unter dem Namen;
   der Name ist der Nickname aus dem Nutzerkonto.
3. Unter **Foto**: ein Bild auf das Feld ziehen oder klicken, oder **Aus der Mediathek wählen**.
   Das Foto wird quadratisch gezeigt; ohne Foto erscheinen die Initialen.
4. **Foto entfernen** nimmt es von der Teamseite; das Bild bleibt in der Mediathek.

Oben zeigt die **Vorschau**, wie die Karte auf der Teamseite aussieht.

## Teamfoto

1. Klicke in **Admin → Team** auf **Teamfoto**.
2. Lade ein Bild hoch (am besten im Querformat) oder wähle eines **Aus der Mediathek**.
3. Optional: **Bildunterschrift** eintragen (z. B. „Das Team auf der Respawn 2025“) und **Speichern**.

Das Teamfoto steht auf der Teamseite über den Karten. **Teamfoto entfernen** nimmt es von der Seite;
das Bild bleibt in der Mediathek.

---

[Zurück zur Übersicht](../README.md)
