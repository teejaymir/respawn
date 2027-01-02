// The service: holds the settings in memory and saves changes to them.

package site

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/detach"
	"respawn/internal/hooks"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/internal/textcheck"
	"respawn/web"
)

// Settings is the service of this area. It reads the settings from memory and writes changes to the
// database.
type Settings struct {
	db *pgxpool.Pool

	// saveMutex covers saving and taking over the new value into the memory: two changes at the same
	// time reach both in the same order. valuesMutex only covers the values, so pages read on meanwhile
	saveMutex   sync.Mutex
	valuesMutex sync.RWMutex
	values      settingValues

	// PublicURLChanged fires after every saved public address. internal/app adds
	// discord.Service.PublicURLChanged, because the address is part of a complete Discord setup and
	// this package must not import discord.
	PublicURLChanged *hooks.Hook[struct{}]
}

// settingValues are the settings as the pages use them, with the defaults for what is not stored.
type settingValues struct {
	siteTitle string
	publicURL string // "" = not set
	banner    Banner
	favicon   Favicon
	formats   web.Formats
	// sourceLink is the link to the source code in the footer
	sourceLink SourceLink
}

// Load reads all settings at startup; log takes the errors of the receivers of PublicURLChanged.
func Load(ctx context.Context, db *pgxpool.Pool, log *slog.Logger) (*Settings, error) {
	storedValues, err := NewStore(db).LoadAll(ctx)
	if err != nil {
		return nil, err
	}
	return &Settings{db: db, values: newSettingValues(storedValues), PublicURLChanged: hooks.New[struct{}]("public address changed", log)}, nil
}

// newSettingValues replaces missing and invalid stored values with the defaults.
func newSettingValues(storedValues map[string]string) settingValues {
	valueOr := func(key, defaultValue string) string {
		if value := storedValues[key]; value != "" {
			return value
		}
		return defaultValue
	}
	defaultFormats := web.DefaultFormats()
	values := settingValues{
		siteTitle: valueOr(keySiteTitle, DefaultSiteTitle),
		publicURL: storedValues[keyPublicURL],
		banner:    Banner{MediaID: storedValues[keyBannerMediaID], AltText: valueOr(keyBannerAltText, defaultBannerAltText)},
		favicon:   Favicon{MediaID: storedValues[keyFaviconMediaID], ImageURL: storedValues[keyFaviconImageURL]},
		formats: web.Formats{
			Date:             valueOr(keyFormatDate, defaultFormats.Date),
			Time:             valueOr(keyFormatTime, defaultFormats.Time),
			DecimalSeparator: valueOr(keyFormatDecimalSeparator, defaultFormats.DecimalSeparator),
		},
		sourceLink: readStoredSourceLink(storedValues),
	}
	if !values.formats.IsValid() {
		values.formats = defaultFormats
	}
	return values
}

// ---------- Reading (from memory, without database access) ----------

// current returns the settings as they are now.
func (s *Settings) current() settingValues {
	s.valuesMutex.RLock()
	defer s.valuesMutex.RUnlock()
	return s.values
}

// SiteTitle returns the page title.
func (s *Settings) SiteTitle() string { return s.current().siteTitle }

// PublicURL returns the public address of Respawn without trailing slash, "" when it is not
// set. It is never derived from a request's Host header: links in mails and
// messages would otherwise point wherever a forged header says.
func (s *Settings) PublicURL() string { return s.current().publicURL }

// Formats returns the display formats for dates, times and numbers.
func (s *Settings) Formats() web.Formats { return s.current().formats }

// Banner returns the current banner.
func (s *Settings) Banner() Banner { return s.current().banner }

// Favicon returns the current favicon.
func (s *Settings) Favicon() Favicon { return s.current().favicon }

// SourceLink returns the link to the source code for the footer.
func (s *Settings) SourceLink() SourceLink { return s.current().sourceLink }

// ---------- Saving ----------

// saveTimeout ends a save that hangs, so that it does not keep the following ones waiting.
const saveTimeout = 10 * time.Second

// save writes stored (key → value, "" deletes the key) and then takes the change over into the memory.
// afterwards runs last in the same transaction; it may be nil. The end of ctx does not stop it: if the
// browser is gone while PostgreSQL commits, the memory would keep the old value.
func (s *Settings) save(ctx context.Context, stored []setting, afterwards func(ctx context.Context, tx pgx.Tx) error, takeOver func(values *settingValues)) error {
	s.saveMutex.Lock()
	defer s.saveMutex.Unlock()
	saveContext, cancel := detach.FromRequest(ctx, saveTimeout)
	defer cancel()
	err := pgx.BeginFunc(saveContext, s.db, func(tx pgx.Tx) error {
		for _, setting := range stored {
			if err := SaveSettingInTx(saveContext, tx, setting.key, setting.value); err != nil {
				return err
			}
		}
		if afterwards == nil {
			return nil
		}
		return afterwards(saveContext, tx)
	})
	if err != nil {
		return err
	}
	s.valuesMutex.Lock()
	takeOver(&s.values)
	s.valuesMutex.Unlock()
	return nil
}

// setting is a row of site_settings.
type setting struct{ key, value string }

// storedUnlessDefault returns the value to store: "" for the default, so that the entry is deleted and later
// changes to the default take effect.
func storedUnlessDefault(value, defaultValue string) string {
	if value == defaultValue {
		return ""
	}
	return value
}

// SetSiteTitle saves the page title. An invalid one is a message for the user (NormalizeSiteTitle).
func (s *Settings) SetSiteTitle(ctx context.Context, title string) error {
	title, err := NormalizeSiteTitle(title)
	if err != nil {
		return err
	}
	return s.save(ctx, []setting{{keySiteTitle, storedUnlessDefault(title, DefaultSiteTitle)}}, nil,
		func(values *settingValues) { values.siteTitle = title })
}

// SetPublicURL saves the public address ("" = not set) and returns it as it was saved. An invalid one is a
// message for the user (NormalizePublicURL).
func (s *Settings) SetPublicURL(ctx context.Context, publicURL string) (string, error) {
	publicURL, err := NormalizePublicURL(publicURL)
	if err != nil {
		return "", err
	}
	err = s.save(ctx, []setting{{keyPublicURL, publicURL}}, nil, func(values *settingValues) { values.publicURL = publicURL })
	if err != nil {
		return "", err
	}
	// After the memory is up to date: the receiver (Discord) reads the address again
	s.PublicURLChanged.Fire(ctx, struct{}{})
	return publicURL, nil
}

// SetFormats saves the display formats. Unknown ones are a message for the user (*web.UserError).
func (s *Settings) SetFormats(ctx context.Context, formats web.Formats) error {
	if !formats.IsValid() {
		return &web.UserError{Message: messages.Text("site.formats_invalid")}
	}
	defaults := web.DefaultFormats()
	return s.save(ctx, []setting{
		{keyFormatDate, storedUnlessDefault(formats.Date, defaults.Date)},
		{keyFormatTime, storedUnlessDefault(formats.Time, defaults.Time)},
		{keyFormatDecimalSeparator, storedUnlessDefault(formats.DecimalSeparator, defaults.DecimalSeparator)},
	}, nil, func(values *settingValues) { values.formats = formats })
}

// SetSourceLink saves the link to the source code (an empty field = its default) and returns it as it was saved.
// Invalid input is reported per field (NormalizeSourceLink).
func (s *Settings) SetSourceLink(ctx context.Context, link SourceLink) (SourceLink, error) {
	link, err := NormalizeSourceLink(link)
	if err != nil {
		return SourceLink{}, err
	}
	err = s.save(ctx, []setting{
		{keySourceLabel, storedUnlessDefault(link.Label, defaultSourceLabel(link.URL))},
		{keySourceURL, storedUnlessDefault(link.URL, defaultSourceLink.URL)},
	}, nil, func(values *settingValues) { values.sourceLink = link })
	if err != nil {
		return SourceLink{}, err
	}
	return link, nil
}

// SetBannerImage makes an image of the media library the banner ("" = placeholder); the alternative text
// stays. If the image does not exist (anymore), the error is a message for the user (media.LockInTx).
func (s *Settings) SetBannerImage(ctx context.Context, mediaID string) error {
	return s.save(ctx, []setting{{keyBannerMediaID, mediaID}}, useImage(bannerUsageSource, mediaID),
		func(values *settingValues) { values.banner.MediaID = mediaID })
}

// SetBannerAltText saves the alternative text of the banner ("" = the default); the image stays. An invalid
// one is a message for the user (*web.UserError).
func (s *Settings) SetBannerAltText(ctx context.Context, altText string) error {
	altText = strings.Join(strings.Fields(altText), " ")
	if altText == "" {
		altText = defaultBannerAltText
	}
	switch {
	case utf8.RuneCountInString(altText) > maxAltTextLength:
		return &web.UserError{Message: messages.Text("site.alt_text_too_long")}
	case !textcheck.IsLine(altText):
		return &web.UserError{Message: messages.Text("common.invalid_characters")}
	}
	return s.save(ctx, []setting{{keyBannerAltText, storedUnlessDefault(altText, defaultBannerAltText)}}, nil,
		func(values *settingValues) { values.banner.AltText = altText })
}

// SetFavicon saves the favicon; the empty Favicon is the default one. Errors as in SetBannerImage.
func (s *Settings) SetFavicon(ctx context.Context, favicon Favicon) error {
	return s.save(ctx, []setting{{keyFaviconMediaID, favicon.MediaID}, {keyFaviconImageURL, favicon.ImageURL}},
		useImage(faviconUsageSource, favicon.MediaID), func(values *settingValues) { values.favicon = favicon })
}

// useImage returns the last step of saving a setting that shows an image ("" = none): it holds the image,
// because site_settings has no foreign key on it, and reports the usage to the media library (auto tag,
// deletion protection). Each setting exists only once, hence the source ID is always 1.
func useImage(usageSource, mediaID string) func(ctx context.Context, tx pgx.Tx) error {
	return func(ctx context.Context, tx pgx.Tx) error {
		if mediaID != "" {
			if err := media.LockInTx(ctx, tx, mediaID); err != nil {
				return err
			}
		}
		return media.SyncSingleUsageInTx(ctx, tx, usageSource, 1, "", AdminURL, mediaID)
	}
}
