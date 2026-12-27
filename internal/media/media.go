// Package media manages uploaded images: processing (three variants,
// without metadata), storage in the file system, details in PostgreSQL, delivery,
// media library in the admin area, tags and usage records.
//
// Layers: data model (here, picker.go, usages.go), handler (handler.go, upload_form.go) → service
// (service.go, service_upload.go: the Library) → store (store.go) and files (files.go).
//
// Other areas (news, articles, gallery, team, appearance …) upload via the Library, select images via
// Library.LoadPickerPage and report with SyncUsagesInTx, in the transaction of their own change, which
// images they use – used images are protected against deletion and get an automatic tag. Each area registers
// its source with DefineUsageSource, so this package imports none of them.
package media

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"respawn/internal/auth"
	"respawn/internal/database"
	"respawn/internal/markdown"
	"respawn/internal/messages"
	"respawn/web"
)

var (
	PermView = auth.Define("media.view", messages.Text("media.permission_group"),
		messages.Text("media.permission_view"), messages.Text("media.permission_view_description"))
	PermUpload = auth.Define("media.upload", messages.Text("media.permission_group"),
		messages.Text("media.permission_upload"), messages.Text("media.permission_upload_description"))
	PermManage = auth.Define("media.manage", messages.Text("media.permission_group"),
		messages.Text("media.permission_manage"), messages.Text("media.permission_manage_description"))
)

// allowedContentTypes are the permitted image formats – detected from the file content,
// not from the extension. SVG is deliberately missing: it can contain scripts.
var allowedContentTypes = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/gif":  true,
	"image/webp": true,
}

// Kinds of media (column media.kind).
const (
	KindImage   = "image"   // normal image: original, web view, thumbnail
	KindFavicon = "favicon" // favicon: only one square PNG file (FaviconSize)
)

// TagFavicon is permanently given to every uploaded favicon; the
// favicon selection shows only images with this tag.
const TagFavicon = "favicon"

var (
	// ErrNotFound: the image does not exist (anymore).
	ErrNotFound = fmt.Errorf("medium: %w", database.ErrNotFound)
	// ErrInUse: the image is used somewhere and cannot be deleted.
	ErrInUse = errors.New("medium still in use")
)

// FileInfo contains what is needed to deliver the files of an image.
type FileInfo struct {
	ID                   string
	Kind                 string
	Filename             string
	OriginalContentType  string
	WebContentType       string
	ThumbnailContentType string
}

// ContentTypeOf returns the file type of a variant.
func (info FileInfo) ContentTypeOf(variant string) string {
	switch variant {
	case VariantWeb:
		return info.WebContentType
	case VariantThumbnail:
		return info.ThumbnailContentType
	default:
		return info.OriginalContentType
	}
}

// StoredVariant returns the variant whose file is delivered for a requested one: a favicon has only its
// original.
func (info FileInfo) StoredVariant(variant string) string {
	if info.Kind == KindFavicon {
		return VariantOriginal
	}
	return variant
}

// Item is an image in the media library.
type Item struct {
	ID                   string
	Kind                 string
	Filename             string
	ContentType          string // original
	Size                 int    // original in bytes
	Width                int
	Height               int
	WebContentType       string
	WebSize              int
	ThumbnailContentType string
	ThumbnailSize        int
	CreatedAt            time.Time
	UploadedByName       string // nickname; empty if unknown
	Tags                 []Tag
	Usages               []Usage
}

// Version describes a variant for the detail view.
type Version struct {
	Label         string
	URL           string
	ContentType   string
	Width, Height int
	Size          string // readable, e.g. "1,4 MB"
}

// Tag is a keyword on an image.
type Tag struct {
	Name   string
	IsAuto bool // derived automatically from a usage
}

// Usage describes where an image is used (e.g. in a news post). Title is the
// name of the source (news title, nickname …), empty for sources without a name
// such as the page banner. Without a permission in the area of the source, Title and URL are empty
// (hideForeignUsages).
type Usage struct {
	SourceType string
	SourceID   int64
	Title      string
	URL        string
}

// Label returns how the media library names the usage, e.g. "Artikel: Impressum"
// (message media.usage_label, depending on the source type).
func (usage Usage) Label() string {
	return messages.TextWith("media.usage_label", usage)
}

// TagCount is a tag with the number of images (for filters and suggestions).
type TagCount struct {
	Name   string
	IsAuto bool // assigned automatically only
	Count  int
}

// URL points to the web view – this is how images are embedded in news.
func URL(id string) string { return "/media/" + id }

// ThumbnailURL points to the thumbnail of an image.
func ThumbnailURL(id string) string { return URL(id) + "/" + VariantThumbnail }

// OriginalURL points to the original at full resolution.
func OriginalURL(id string) string { return URL(id) + "/" + VariantOriginal }

// URL points to the web view (this is how images are embedded in news).
func (item Item) URL() string { return URL(item.ID) }

// ThumbnailURL points to the thumbnail (media library grid); favicons only have their original.
func (item Item) ThumbnailURL() string {
	if item.IsFavicon() {
		return item.OriginalURL()
	}
	return ThumbnailURL(item.ID)
}

// IsFavicon reports whether the medium is a favicon (only one file).
func (item Item) IsFavicon() bool { return item.Kind == KindFavicon }

// OriginalURL points to the original at full resolution.
func (item Item) OriginalURL() string { return OriginalURL(item.ID) }

// Versions lists the variants with dimensions and size for the detail page.
func (item Item) Versions() []Version {
	if item.IsFavicon() {
		return []Version{{messages.Text("media.version_favicon"), item.OriginalURL(), item.ContentType, item.Width, item.Height, formatFileSize(item.Size)}}
	}
	webWidth, webHeight := fitWithin(item.Width, item.Height, WebSize)
	if item.WebContentType == "image/gif" { // GIFs are not downscaled, to keep the animation
		webWidth, webHeight = item.Width, item.Height
	}
	thumbnailWidth, thumbnailHeight := fitWithin(item.Width, item.Height, ThumbnailSize)
	return []Version{
		{messages.Text("media.version_original"), item.OriginalURL(), item.ContentType, item.Width, item.Height, formatFileSize(item.Size)},
		{messages.Text("media.version_web"), item.URL(), item.WebContentType, webWidth, webHeight, formatFileSize(item.WebSize)},
		{messages.Text("media.version_thumbnail"), item.ThumbnailURL(), item.ThumbnailContentType, thumbnailWidth, thumbnailHeight, formatFileSize(item.ThumbnailSize)},
	}
}

// Markdown returns the snippet for embedding in a news post (points to the web view).
func (item Item) Markdown() string {
	return "![" + AltTextFromFilename(item.Filename) + "](" + item.URL() + ")"
}

// AutoTags returns the automatically assigned tags (derived from usages).
func (item Item) AutoTags() []Tag {
	var autoTags []Tag
	for _, tag := range item.Tags {
		if tag.IsAuto {
			autoTags = append(autoTags, tag)
		}
	}
	return autoTags
}

// ManualTagsText returns the manually assigned tags comma-separated (for the input field).
func (item Item) ManualTagsText() string {
	var names []string
	for _, tag := range item.Tags {
		if !tag.IsAuto {
			names = append(names, tag.Name)
		}
	}
	return strings.Join(names, ", ")
}

// HasTag reports whether the image carries a tag (manual or automatic).
func (item Item) HasTag(name string) bool {
	for _, tag := range item.Tags {
		if strings.EqualFold(tag.Name, name) {
			return true
		}
	}
	return false
}

// FileSize returns the size of the original, readable.
func (item Item) FileSize() string { return formatFileSize(item.Size) }

// formatFileSize formats bytes readably ("1,4 MB").
func formatFileSize(bytes int) string {
	switch {
	case bytes >= 1<<20:
		return strings.Replace(fmt.Sprintf("%.1f MB", float64(bytes)/(1<<20)), ".", web.DecimalSeparator(), 1)
	case bytes >= 1<<10:
		return fmt.Sprintf("%d KB", bytes>>10)
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}

// AltTextFromFilename turns the file name into a usable alternative text
// ("sieger_2025-final.jpg" → "sieger 2025 final").
func AltTextFromFilename(filename string) string {
	name := strings.TrimSuffix(filename, path.Ext(filename))
	name = strings.NewReplacer("_", " ", "-", " ", "[", "", "]", "").Replace(name)
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || name == "image" {
		return messages.Text("media.default_alt_text")
	}
	return name
}

// ImageCountText formats "1 Bild" / "3 Bilder" for messages.
func ImageCountText(count int) string {
	return messages.TextWith("media.image_count", count)
}

// idPattern is the format of the image IDs (UUID in lowercase).
var idPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// IsID reports whether id is a valid image ID – e.g. before other areas pass IDs
// from forms on to the database or build file paths from them.
func IsID(id string) bool { return idPattern.MatchString(id) }

// IDsInMarkdown returns the IDs of all media library images a text uses
// (without duplicates): embedded images and links, each to the image itself or
// to one of its variants (/media/<id>/thumbnail, /media/<id>/original). Links count
// too – a download link to the original breaks just like an image when the
// image is deleted. A stored text beyond the Markdown limits keeps its images as well: its
// addresses are then searched without parsing it.
func IDsInMarkdown(source string) []string {
	if markdown.CheckLimits(source) != nil {
		return idsInPlainText(source)
	}
	var ids []string
	for _, target := range slices.Concat(markdown.ImageURLs(source), markdown.LinkURLs(source)) {
		if id := idFromMediaPath(target); id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// mediaPathPattern finds the image ID in every local media path of a text.
var mediaPathPattern = regexp.MustCompile(`/media/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})`)

// idsInPlainText returns the IDs behind every "/media/" in source, without duplicates. It may
// find more than the links and images; that only protects an image from being deleted.
func idsInPlainText(source string) []string {
	var ids []string
	isKnown := map[string]bool{}
	for _, match := range mediaPathPattern.FindAllStringSubmatch(source, -1) {
		if id := match[1]; !isKnown[id] {
			isKnown[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

// mediaVariantSuffixes are the path endings of the variant routes (see Handler.Register).
var mediaVariantSuffixes = []string{"/" + VariantThumbnail, "/" + VariantOriginal}

// idFromMediaPath returns the image ID of a local media path such as
// /media/<id> or /media/<id>/thumbnail (query and fragment ignored) or "".
func idFromMediaPath(target string) string {
	target, _, _ = strings.Cut(target, "#")
	target, _, _ = strings.Cut(target, "?")
	id, isMediaURL := strings.CutPrefix(target, "/media/")
	if !isMediaURL {
		return ""
	}
	for _, suffix := range mediaVariantSuffixes {
		if withoutSuffix, hasSuffix := strings.CutSuffix(id, suffix); hasSuffix {
			id = withoutSuffix
			break
		}
	}
	if !IsID(id) {
		return ""
	}
	return id
}

// tagPattern: letter or digit at the start, then also spaces, _ . -
var tagPattern = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} _.-]*$`)

// ParseTags splits a comma-separated input into normalized tags
// (lowercase, without double spaces and without duplicates).
func ParseTags(input string) ([]string, error) {
	var tags []string
	for _, part := range strings.Split(input, ",") {
		tag := strings.ToLower(strings.Join(strings.Fields(part), " "))
		if tag == "" || slices.Contains(tags, tag) {
			continue
		}
		if utf8.RuneCountInString(tag) > 32 || !tagPattern.MatchString(tag) {
			return nil, errors.New(messages.TextWith("media.tag_invalid", tag))
		}
		tags = append(tags, tag)
	}
	if len(tags) > 20 {
		return nil, errors.New(messages.Text("media.tags_too_many"))
	}
	return tags, nil
}
