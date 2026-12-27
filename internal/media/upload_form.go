// The HTTP side of an upload: reading the files from the form and answering, for the media library and for
// every area that takes images. Processing and storing are in service_upload.go.

package media

import (
	"encoding/json"
	"errors"
	"log/slog"
	"mime/multipart"
	"net/http"
	"strings"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// errNoFile: form without a file in the field "file".
var errNoFile = &web.UserError{Status: http.StatusBadRequest, Message: messages.Text("media.no_file")}

// maxFilesPerUpload limits the files of one request (message media.too_many_files).
// Without it, many small images would occupy both processing slots for minutes.
const maxFilesPerUpload = 10

// MaxUploadRequestBytes is the largest body of an upload request: maxFilesPerUpload images of
// web.MaxUploadBytes each plus room for the form around them. A proxy in front of the app has to
// let this much through (deploy/bunkerweb).
const MaxUploadRequestBytes = maxFilesPerUpload*web.MaxUploadBytes + 1<<20

// errTooManyFiles: more than maxFilesPerUpload files in one request.
var errTooManyFiles = &web.UserError{Status: http.StatusRequestEntityTooLarge, Message: messages.Text("media.too_many_files")}

// ParseUploads limits the request (up to maxFilesPerUpload images of web.MaxUploadMegabytes each) and
// returns the files from the form field "file". Files over 8 MB end up in
// temporary files instead of in memory; the caller must call
// r.MultipartForm.RemoveAll(). Errors carry a message for the user
// (*web.UserError); on errors the temporary files are already removed.
func ParseUploads(w http.ResponseWriter, r *http.Request) ([]*multipart.FileHeader, error) {
	r.Body = http.MaxBytesReader(w, r.Body, MaxUploadRequestBytes)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var requestTooLarge *http.MaxBytesError
		if errors.As(err, &requestTooLarge) {
			return nil, &web.UserError{Status: http.StatusRequestEntityTooLarge, Message: messages.Text("media.request_too_large")}
		}
		return nil, errNoFile
	}
	uploadedFiles := r.MultipartForm.File["file"]
	switch {
	case len(uploadedFiles) == 0:
		_ = r.MultipartForm.RemoveAll()
		return nil, errNoFile
	case len(uploadedFiles) > maxFilesPerUpload:
		_ = r.MultipartForm.RemoveAll()
		return nil, errTooManyFiles
	}
	return uploadedFiles, nil
}

// UploadFirst takes the first image of the form field "file" into the media library – for places where
// exactly one image is needed (banner, logo, photos). uploadedBy is the account that owns the image. Errors
// with a message for the user are *web.UserError.
func UploadFirst(library *Library, w http.ResponseWriter, r *http.Request, uploadedBy int64) (Uploaded, error) {
	uploadedFiles, err := ParseUploads(w, r)
	if err != nil {
		return Uploaded{}, err
	}
	defer r.MultipartForm.RemoveAll()
	return library.Upload(r.Context(), uploadedFiles[0], uploadedBy)
}

// EditorUpload returns the handler for image uploads of the Markdown editor, the counterpart
// of web.MarkdownPreview: it takes the images from the multipart field "file" into the media
// library and answers with JSON for the first stored one. Errors are plain text with their
// status – the editor's JavaScript shows them as a toast, an HTML error page would be of no
// use to it. The areas mount it under their own address and with their own permissions
// (always together with PermUpload, behind a guard that sets the current user); a new
// address also belongs to the upload routes of internal/server, which lift the body limit.
func EditorUpload(library *Library, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// 1. Accept files (size limit in ParseUploads)
		uploadedFiles, err := ParseUploads(w, r)
		if err != nil {
			var userError *web.UserError
			if !errors.As(err, &userError) {
				LogUploadError(log)(err)
				userError = &web.UserError{Status: http.StatusInternalServerError, Message: messages.Text("media.upload_failed")}
			}
			http.Error(w, userError.Message, userError.Status)
			return
		}
		defer r.MultipartForm.RemoveAll()

		// 2. Store them
		currentUser := auth.CurrentUserFrom(r.Context())
		stored, _, lastError := library.UploadAll(r.Context(), uploadedFiles, currentUser.ID, LogUploadError(log))

		// 3. Answer with the first image or, if none was stored, the error
		if len(stored) == 0 {
			http.Error(w, lastError.Message, lastError.Status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(stored[0])
	}
}

// LogUploadError returns the callback for Library.UploadAll that logs unexpected errors.
func LogUploadError(log *slog.Logger) func(error) {
	return func(err error) { log.Error("saving medium", "err", err) }
}

// UploadSummary formulates the message after an upload of several files,
// e.g. "3 Bilder hochgeladen." or "2 Bilder hochgeladen, abgelehnt: …".
// allAccepted is false if at least one file was rejected.
func UploadSummary(storedCount int, rejected []string) (message string, allAccepted bool) {
	switch {
	case len(rejected) == 0:
		return messages.TextWith("media.uploaded", ImageCountText(storedCount)), true
	case storedCount == 0:
		return strings.Join(rejected, " · "), false
	default:
		return messages.TextWith("media.uploaded_with_rejected",
			map[string]any{"Count": ImageCountText(storedCount), "Rejected": strings.Join(rejected, " · ")}), false
	}
}
