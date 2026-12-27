---
paths:
  - "internal/media/**"
  - "internal/markdown/**"
---

# Medien

Ausführlich: [Medien](../../docs/entwicklung/medien.md). Regeln für Uploads: `security.md`.

- Dateien unter `MEDIA_DIR` (`/data/media`, Volume `media-data`): `<uuid>.original|web|thumbnail.<ext>`
  in Unterordnern aus den ersten UUID-Zeichen. Nutzereingaben nie in Pfade übernehmen.
- Alle Fassungen ohne EXIF/XMP/IPTC; Original verlustfrei bereinigt (siehe `internal/media/exif.go`).
- Markdown wird mit goldmark ohne `WithUnsafe` gerendert – Roh-HTML bleibt verboten.
- goldmark hat keine Grenzen: Ein kurzer Text kann den Speicher füllen oder einen Kern für Sekunden belegen. Deshalb nur über die Funktionen von
  `internal/markdown` parsen, nie goldmark selbst aufrufen; sie messen jeden Text vorher (`limits.go`). Zu aufwendige Texte erscheinen als Klartext.
  Nach einem Update von goldmark die Messungen in `limits.go` wiederholen.
