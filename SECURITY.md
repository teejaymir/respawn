# Security Policy

[Deutsche Kurzfassung](#auf-deutsch)

## Supported versions

Only the [latest release](https://github.com/teejaymir/respawn/tags) gets security fixes. A fix comes as a new version, older versions are not
patched. How to update is described in the wiki, in German: [Backup und Updates](docs/betrieb/backup-und-updates.md#update-auf-eine-neue-version).

## Reporting a vulnerability

Please report it privately, not in a public issue or pull request:
**[Report a vulnerability](https://github.com/teejaymir/respawn/security/advisories/new)** (the button is also on GitHub under **Security**). You need a
GitHub account. English and German are both fine.

What helps:

- the version of Respawn (Admin → Übersicht, card "System", or the tag of the image)
- the steps to reproduce it, and the settings it needs
- what somebody gains by it, and which account or access they need first

Please test only on an installation of your own and never on somebody else's. Do not send real data of other people.

## What happens next

Respawn is a spare-time project, so an answer can take a while. If the report is confirmed and is not one of the known risks below, the fix comes with a new release and
is mentioned in the [changelog](CHANGELOG.md). Please keep the details private until then.

## Known risks

Some risks are known and either accepted or not solved yet, for example what a malicious theme can do or that the login works without HTTPS in a LAN. They are listed in the wiki, in German:
[Bewusst offen](docs/entwicklung/sicherheit.md#bewusst-offen). If you know a way that goes further than described there, please report it.

## Auf Deutsch

- **Updates:** Sicherheitslücken werden nur in der neuesten Version behoben. Wer eine ältere betreibt, muss aktualisieren.
- **Melden:** bitte nicht öffentlich, sondern über **[Report a vulnerability](https://github.com/teejaymir/respawn/security/advisories/new)** auf GitHub, gern auf Deutsch. Nenne die
  Version, die Schritte und was jemand damit erreicht. Teste nur an deiner eigenen Installation.
- **Antwort:** Respawn entsteht in der Freizeit, das kann also dauern. Der Fix kommt mit einer neuen Version und steht im [Changelog](CHANGELOG.md).
