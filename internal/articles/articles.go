// Package articles manages articles: permanent texts without a
// publication date, such as the legal notice, terms, privacy policy or FAQ.
//
// Each article has a slug and is publicly reachable under
// /articles/<slug> once it is published. Published
// articles can be linked in the footer or in the main menu "Infos"
// (links.go); /info lists all published articles. The text is
// Markdown (same editor as for news); embedded images are reported to the
// media library (auto tag "article"), each state is versioned
// (revisions.go).
package articles

import (
	"errors"
	"fmt"
	"html/template"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"respawn/internal/auth"
	"respawn/internal/database"
	"respawn/internal/markdown"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/internal/textcheck"
)

var (
	PermEdit = auth.Define("articles.edit", messages.Text("articles.permission_group"),
		messages.Text("articles.permission_edit"), messages.Text("articles.permission_edit_description"))
	PermDelete = auth.Define("articles.delete", messages.Text("articles.permission_group"),
		messages.Text("articles.permission_delete"), messages.Text("articles.permission_delete_description"))
)

var (
	// ErrNotFound: article does not exist or is not visible to the caller (draft).
	ErrNotFound = fmt.Errorf("article: %w", database.ErrNotFound)
	// ErrChanged: article was saved by somebody else after it was loaded.
	ErrChanged = fmt.Errorf("article: %w", database.ErrChanged)
	// ErrSlugTaken: the slug is already used by another article.
	ErrSlugTaken = errors.New("slug already taken")
)

// mediaUsageSource is the name under which articles report their images to the
// media library; it appears there as an auto tag. PermDelete alone does not show
// the title there: this area lists its drafts only with PermEdit, too.
var mediaUsageSource = media.DefineUsageSource("article", PermEdit)

// Linking of an article on the site (column placement).
const (
	PlacementNone     = "none"      // not linked (only reachable via /info and the address)
	PlacementFooter   = "footer"    // footer next to the copyright
	PlacementInfoMenu = "info_menu" // dropdown of the main menu item "Infos"
)

// isKnownPlacement reports whether placement is one of the three placements.
func isKnownPlacement(placement string) bool {
	return placement == PlacementNone || placement == PlacementFooter || placement == PlacementInfoMenu
}

// placementLabel returns a placement in readable form for list and versions
// (message articles.placement_label, e.g. "Fußleiste").
func placementLabel(placement string) string {
	return messages.TextWith("articles.placement_label", placement)
}

// Article is an article.
type Article struct {
	ID            int64
	Slug          string
	Title         string
	Body          string // Markdown
	IsPublished   bool
	Placement     string // PlacementNone, PlacementFooter or PlacementInfoMenu
	UpdatedByName string // nickname of the last edit (empty if unknown)
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// URL is the public address of the article.
func (article Article) URL() string { return publicURL(article.Slug) }

// publicURL is the public address for a slug.
func publicURL(slug string) string { return "/articles/" + slug }

// PlacementLabel returns the linking in readable form (e.g. "Fußleiste").
func (article Article) PlacementLabel() string { return placementLabel(article.Placement) }

// Excerpt returns a shortened plain-text version for the /info overview.
func (article Article) Excerpt() string { return markdown.Excerpt(article.Body, maxExcerptLength) }

// maxExcerptLength limits the teaser text in the /info overview in characters.
const maxExcerptLength = 200

// HTML returns the text rendered.
func (article Article) HTML() template.HTML { return markdown.Render(article.Body) }

// Input holds the form data of an article.
type Input struct {
	Title       string
	Slug        string
	Body        string
	IsPublished bool
	Placement   string
}

// slugPattern: lowercase letters and digits, separated by single hyphens.
var slugPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// maxSlugLength limits the slug (also checked in the database).
const maxSlugLength = 80

// maxBodyLength limits the text in characters (message common.text_too_long).
// Every save also stores a full version, so the limit keeps the history small.
const maxBodyLength = 100_000

// Normalize cleans up the input; an empty slug is built from the title.
func (input *Input) Normalize() {
	input.Title = strings.Join(strings.Fields(input.Title), " ")
	input.Body = strings.TrimSpace(input.Body)
	input.Slug = Slugify(input.Slug)
	if input.Slug == "" {
		input.Slug = Slugify(input.Title)
	}
	if input.Placement == "" {
		input.Placement = PlacementNone
	}
}

// Validate checks the input; returns error messages per field.
func (input Input) Validate() map[string]string {
	fieldErrors := map[string]string{}
	switch titleLength := utf8.RuneCountInString(input.Title); {
	case titleLength == 0:
		fieldErrors["title"] = messages.Text("common.title_required")
	case titleLength > 200:
		fieldErrors["title"] = messages.Text("common.title_too_long")
	case !textcheck.IsLine(input.Title):
		fieldErrors["title"] = messages.Text("common.invalid_characters")
	}
	if !slugPattern.MatchString(input.Slug) || len(input.Slug) > maxSlugLength {
		fieldErrors["slug"] = messages.Text("articles.slug_invalid")
	}
	switch {
	case input.IsPublished && input.Body == "":
		fieldErrors["body"] = messages.Text("articles.body_required")
	case utf8.RuneCountInString(input.Body) > maxBodyLength:
		fieldErrors["body"] = messages.Text("common.text_too_long")
	case !textcheck.IsStorable(input.Body):
		fieldErrors["body"] = messages.Text("common.invalid_characters")
	case markdown.CheckLimits(input.Body) != nil:
		fieldErrors["body"] = messages.Text("common.text_too_complex")
	}
	// Comes from radio buttons; other values only with tampered requests
	if !isKnownPlacement(input.Placement) {
		fieldErrors["placement"] = messages.Text("articles.placement_invalid")
	}
	return fieldErrors
}

// umlautReplacer translates umlauts and "ß", so that e.g. "Datenschutzerklärung"
// becomes "datenschutzerklaerung" instead of losing letters.
var umlautReplacer = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss",
	"Ä", "ae", "Ö", "oe", "Ü", "ue")

// Slugify turns a text into a slug: lowercase letters, digits and
// single hyphens; everything else becomes a separator. German umlauts are
// transliterated ("ä" → "ae"), other accents removed ("é" → "e").
func Slugify(text string) string {
	text = removeAccents(strings.ToLower(umlautReplacer.Replace(text)))
	var builder strings.Builder
	lastWasHyphen := false
	for _, character := range text {
		switch {
		case character >= 'a' && character <= 'z' || character >= '0' && character <= '9':
			builder.WriteRune(character)
			lastWasHyphen = false
		case builder.Len() > 0 && !lastWasHyphen:
			builder.WriteByte('-')
			lastWasHyphen = true
		}
	}
	slug := strings.TrimSuffix(builder.String(), "-")
	if len(slug) > maxSlugLength {
		slug = strings.TrimSuffix(slug[:maxSlugLength], "-")
	}
	return slug
}

// removeAccents removes accents: decomposes into base letter + mark (NFD),
// then drops the marks. This turns "é" into "e" and "ç" into "c".
func removeAccents(text string) string {
	var builder strings.Builder
	for _, character := range norm.NFD.String(text) {
		if !unicode.Is(unicode.Mn, character) {
			builder.WriteRune(character)
		}
	}
	return builder.String()
}
