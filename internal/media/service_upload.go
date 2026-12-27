// Taking images into the library: read, check, process, store files and details.

package media

import (
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"path"
	"slices"
	"strings"

	"respawn/internal/messages"
	"respawn/internal/textcheck"
	"respawn/web"
)

// errFileTooLarge: file larger than web.MaxUploadBytes.
var errFileTooLarge = &web.UserError{Status: http.StatusRequestEntityTooLarge, Message: messages.TextWith("media.file_too_large", web.MaxUploadMegabytes)}

// Uploaded describes a stored image; also the JSON response for the editor.
type Uploaded struct {
	ID       string `json:"id"`
	URL      string `json:"url"`
	AltText  string `json:"alt"`
	Markdown string `json:"markdown"`
}

// UploadAll processes several files. Errors are collected per file instead of
// aborting: rejected contains "file name: message", lastError the last
// error (for the matching HTTP status). Unexpected errors are reported to onInternalError.
func (library *Library) UploadAll(ctx context.Context, uploadedFiles []*multipart.FileHeader, uploadedBy int64,
	onInternalError func(error)) (stored []Uploaded, rejected []string, lastError *web.UserError) {
	for _, fileHeader := range uploadedFiles {
		uploaded, err := library.Upload(ctx, fileHeader, uploadedBy)
		if err != nil {
			var userError *web.UserError
			if !errors.As(err, &userError) {
				onInternalError(err)
				userError = &web.UserError{Status: http.StatusInternalServerError, Message: messages.Text("media.upload_failed")}
			}
			lastError = userError
			rejected = append(rejected, cleanFilename(fileHeader.Filename)+": "+userError.Message)
			continue
		}
		stored = append(stored, uploaded)
	}
	return stored, rejected, lastError
}

// readInSlot checks the size of an uploaded file, waits for a free processing slot and only then reads the
// file (at most web.MaxUploadBytes): the waiting uploads would otherwise all hold their content in memory.
// The caller frees the slot with release, which is only set without an error.
func (library *Library) readInSlot(ctx context.Context, fileHeader *multipart.FileHeader) (data []byte, release func(), err error) {
	if fileHeader.Size > web.MaxUploadBytes {
		return nil, nil, errFileTooLarge
	}
	if release, err = library.waitForProcessingSlot(ctx); err != nil {
		return nil, nil, err
	}
	if data, err = readUploadedFile(fileHeader); err != nil {
		release()
		return nil, nil, err
	}
	return data, release, nil
}

// readUploadedFile reads an uploaded file (at most web.MaxUploadBytes).
func readUploadedFile(fileHeader *multipart.FileHeader) ([]byte, error) {
	file, err := fileHeader.Open()
	if err != nil {
		return nil, err
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, web.MaxUploadBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > web.MaxUploadBytes {
		return nil, errFileTooLarge
	}
	return data, nil
}

// waitForProcessingSlot waits for a free processing slot (limits the
// memory requirement); release frees it again.
func (library *Library) waitForProcessingSlot(ctx context.Context) (release func(), err error) {
	select {
	case library.processingSlots <- struct{}{}:
		return func() { <-library.processingSlots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

const (
	// maxFilenameLength limits a file name in characters; what is longer is cut off.
	maxFilenameLength = 200
	// maxExtensionLength limits what counts as the extension of a file name and survives the cut, including the dot.
	maxExtensionLength = 10
)

// cleanFilename turns the submitted file name into one that can be stored and shown: only the last part
// (browsers sometimes send whole paths, also with backslashes), without control characters and broken
// UTF-8, at most maxFilenameLength characters with the extension kept. If nothing is left, it is the
// default alternative text.
func cleanFilename(filename string) string {
	// 1. Leave out what PostgreSQL refuses or what breaks the line
	filename = strings.Map(func(character rune) rune {
		if !textcheck.IsLine(string(character)) {
			return -1
		}
		return character
	}, strings.ToValidUTF8(filename, ""))

	// 2. The last part of the path; without one, path.Base returns "." or "/"
	filename = strings.TrimSpace(path.Base(strings.ReplaceAll(filename, `\`, "/")))
	if slices.Contains([]string{"", ".", "..", "/"}, filename) {
		return messages.Text("media.default_alt_text")
	}

	// 3. Cut the name before the extension
	characters := []rune(filename)
	if len(characters) <= maxFilenameLength {
		return filename
	}
	extension := []rune(path.Ext(filename))
	if len(extension) > maxExtensionLength {
		extension = nil
	}
	name := strings.TrimSpace(string(characters[:maxFilenameLength-len(extension)]))
	return name + string(extension)
}

// Upload processes an uploaded file: read, check, create three variants,
// write files, save details. If the last step
// fails, the files are removed again.
func (library *Library) Upload(ctx context.Context, fileHeader *multipart.FileHeader, uploadedBy int64) (Uploaded, error) {
	data, releaseSlot, err := library.readInSlot(ctx, fileHeader)
	if err != nil {
		return Uploaded{}, err
	}
	defer releaseSlot()
	return library.storeImage(ctx, data, fileHeader.Filename, uploadedBy)
}

// ImportImage stores an image that is already in memory – the same steps and checks as an
// upload (image type by content, pixel limit, three variants without metadata). The sample data
// uses it for the generated sponsor logos.
// originalFilename only becomes the name in the library (and the alt text); uploadedBy
// is the account that owns the image.
func (library *Library) ImportImage(ctx context.Context, data []byte, originalFilename string, uploadedBy int64) (Uploaded, error) {
	releaseSlot, err := library.waitForProcessingSlot(ctx)
	if err != nil {
		return Uploaded{}, err
	}
	defer releaseSlot()
	return library.storeImage(ctx, data, originalFilename, uploadedBy)
}

// storeImage processes and stores the content of an image; the caller holds a processing slot.
func (library *Library) storeImage(ctx context.Context, data []byte, originalFilename string, uploadedBy int64) (Uploaded, error) {
	// 1. Create the variants (process.go)
	processed, err := processUpload(data)
	if err != nil {
		return Uploaded{}, err
	}

	// 2. Write files, then details – without a database entry an image is not reachable
	id := newID()
	if err := library.files.WriteAll(id, processed); err != nil {
		return Uploaded{}, err
	}
	filename := cleanFilename(originalFilename)
	if err := library.store.Create(ctx, id, filename, KindImage, processed, uploadedBy); err != nil {
		return Uploaded{}, errors.Join(err, library.files.Remove(id)) // the caller logs both
	}
	altText := AltTextFromFilename(filename)
	return Uploaded{ID: id, URL: URL(id), AltText: altText, Markdown: "![" + altText + "](" + URL(id) + ")"}, nil
}

// UploadFavicon processes a file for the favicon: cropped to a square,
// FaviconSize × FaviconSize, PNG, without metadata – stored as the only
// file. The favicon permanently gets the tag "favicon".
func (library *Library) UploadFavicon(ctx context.Context, fileHeader *multipart.FileHeader, uploadedBy int64) (Uploaded, error) {
	// 1. Read and process (with the same limits as normal uploads)
	data, releaseSlot, err := library.readInSlot(ctx, fileHeader)
	if err != nil {
		return Uploaded{}, err
	}
	defer releaseSlot()
	favicon, err := processFavicon(data)
	if err != nil {
		return Uploaded{}, err
	}

	// 2. Write file, save details (all variants = the same file) with the tag
	id := newID()
	if err := library.files.WriteFavicon(id, favicon); err != nil {
		return Uploaded{}, err
	}
	filename := cleanFilename(fileHeader.Filename)
	processed := processedImage{Original: favicon, Web: favicon, Thumbnail: favicon, SHA256: sha256Hex(favicon.Data)}
	if err := library.store.Create(ctx, id, filename, KindFavicon, processed, uploadedBy, TagFavicon); err != nil {
		return Uploaded{}, errors.Join(err, library.files.Remove(id)) // the caller logs both
	}
	return Uploaded{ID: id, URL: OriginalURL(id), AltText: AltTextFromFilename(filename)}, nil
}
