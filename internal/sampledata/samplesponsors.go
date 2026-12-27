// Sample sponsors: three sponsor levels and four invented sponsors
// (domains under example.org, addresses in "Osnabrück") – one without a level, one
// inactive. Two of them get a generated logo (sponsorlogo.go), so the sponsor sidebar shows
// both a logo and a plain name.

package sampledata

import (
	"context"
	"fmt"
	"image/color"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/media"
	"respawn/internal/sponsors"
)

// sampleSponsorLevel is a sample level with its order.
type sampleSponsorLevel struct {
	Name     string
	Position int
}

// sampleSponsorLevels are the levels of the sample data, from top to bottom.
var sampleSponsorLevels = []sampleSponsorLevel{{"Hauptsponsor", 1}, {"Gold", 2}, {"Partner", 3}}

// sampleSponsor is a sample sponsor; LevelName empty = no level, Logo nil = no logo.
type sampleSponsor struct {
	LevelName string
	Logo      *sampleLogo
	sponsors.SponsorInput
}

// sampleLogo describes a generated logo: the library file name, the wordmark (one entry per
// line, capital letters and ASCII only – the pixel font has nothing else) and its colour.
type sampleLogo struct {
	Filename string
	Lines    []string
	Ink      color.RGBA
}

// sampleSponsors returns the sample sponsors (all details invented).
func sampleSponsors() []sampleSponsor {
	return []sampleSponsor{
		{LevelName: "Hauptsponsor", Logo: &sampleLogo{"logo-netzwerkhaus-hase.png", []string{"NETZWERKHAUS", "HASE GMBH"}, color.RGBA{0x38, 0x48, 0x98, 0xff}}, SponsorInput: sponsors.SponsorInput{
			Name: "Netzwerkhaus Hase GmbH", IsActive: true, WebsiteURL: "https://netzwerkhaus.example.org",
			Info: "Das **Netzwerkhaus Hase** stellt seit Jahren Switches, Kabel und Server für unsere LAN-Partys.\n\n" +
				"- 48-Port-Switches für alle Tischreihen\n- Ersatzkabel am Infostand\n- Glasfaser-Uplink in die Halle",
			Street: "Hasestraße 12", PostalCode: "49074", City: "Osnabrück",
			ContactPerson: "Petra Hase", Email: "sponsoring@netzwerkhaus.example.org", Phone: "0541 123456",
			InternalNotes: "Vertrag läuft bis Ende nächsten Jahres.\nLogo in Farbe und einfarbig anfragen.",
		}},
		{LevelName: "Gold", Logo: &sampleLogo{"logo-pizzeria-bella.png", []string{"PIZZERIA", "BELLA VITISCHANZE"}, color.RGBA{0xa2, 0x27, 0x1f, 0xff}}, SponsorInput: sponsors.SponsorInput{
			Name: "Pizzeria Bella Vitischanze", IsActive: true, WebsiteURL: "https://bella-vitischanze.example.org",
			Info:   "Liefert in der Nacht von Samstag auf Sonntag Pizza zum Sonderpreis direkt an die Halle.",
			Street: "Vitihof 3", PostalCode: "49074", City: "Osnabrück",
			ContactPerson: "Marco Bianchi", Email: "info@bella-vitischanze.example.org", Phone: "0541 987654",
			InternalNotes: "Bestellung spätestens 20 Uhr durchgeben.",
		}},
		{LevelName: "Partner", SponsorInput: sponsors.SponsorInput{
			Name: "Energie-Drinks Westerberg", IsActive: true, WebsiteURL: "https://westerberg-drinks.example.org",
			Info:   "Stellt Getränke für die Turnier-Gewinner.\n\nAbholung am Freitag im Lager.",
			Street: "Westerbergweg 7", PostalCode: "49076", City: "Osnabrück",
			ContactPerson: "Jan Westerberg", Email: "jan@westerberg-drinks.example.org", Phone: "0541 445566",
		}},
		{SponsorInput: sponsors.SponsorInput{
			Name: "Druckerei Schinkel (ehemals)", IsActive: false, WebsiteURL: "https://druckerei-schinkel.example.org",
			Info:   "Hat früher Flyer und Plakate gedruckt.",
			Street: "Schinkelstraße 40", PostalCode: "49084", City: "Osnabrück",
			ContactPerson: "Uwe Schinkel", Phone: "0541 778899",
			InternalNotes: "Betrieb aufgegeben – nur noch zur Erinnerung.",
		}},
	}
}

// createSampleSponsors creates the levels and sponsors via the service (as in the admin). The
// generated logos go into the media library (owned by the account uploadedBy) and are then set
// as the sponsor's logo – like an upload in Verwaltung → Sponsoren.
func createSampleSponsors(ctx context.Context, db *pgxpool.Pool, mediaFiles *media.Files, uploadedBy int64, log *slog.Logger) error {
	sponsorService := sponsors.NewService(db, log)
	mediaLibrary := media.NewLibrary(media.NewStore(db), mediaFiles)

	// 1. Levels
	levelIDsByName := map[string]int64{}
	for _, sampleLevel := range sampleSponsorLevels {
		position := sampleLevel.Position
		err := sponsorService.CreateLevel(ctx, sponsors.LevelInput{Name: sampleLevel.Name, Position: &position})
		if err != nil {
			return fmt.Errorf("beispiel-stufe %s: %w", sampleLevel.Name, err)
		}
	}
	levels, err := sponsorService.ListLevels(ctx)
	if err != nil {
		return fmt.Errorf("beispiel-stufen: %w", err)
	}
	for _, level := range levels {
		levelIDsByName[level.Name] = level.ID
	}

	// 2. Sponsors with their level
	for _, sample := range sampleSponsors() {
		input := sample.SponsorInput
		if sample.LevelName != "" {
			levelID := levelIDsByName[sample.LevelName]
			input.LevelID = &levelID
		}
		sponsorID, err := sponsorService.Create(ctx, input)
		if err != nil {
			return fmt.Errorf("beispiel-sponsor %s: %w", input.Name, err)
		}
		if sample.Logo == nil {
			continue
		}
		logoPNG, err := drawSampleLogo(sample.Logo.Lines, sample.Logo.Ink)
		if err != nil {
			return fmt.Errorf("beispiel-logo %s: %w", input.Name, err)
		}
		uploadedLogo, err := mediaLibrary.ImportImage(ctx, logoPNG, sample.Logo.Filename, uploadedBy)
		if err != nil {
			return fmt.Errorf("beispiel-logo %s: %w", input.Name, err)
		}
		if err := sponsorService.SetLogo(ctx, sponsorID, uploadedLogo.ID); err != nil {
			return fmt.Errorf("beispiel-logo %s: %w", input.Name, err)
		}
	}
	return nil
}
