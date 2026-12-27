// Storage of image files in the file system (MEDIA_DIR).

package media

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Variants of an image; part of the file name and the URL.
const (
	VariantOriginal  = "original"
	VariantWeb       = "web"
	VariantThumbnail = "thumbnail"
)

// fileExtensions maps the file types to their extension.
var fileExtensions = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/gif":  ".gif",
	"image/webp": ".webp",
}

// Files stores images in the file system:
//
//	<directory>/74/7b/747bd026-….original.jpg
//	<directory>/74/7b/747bd026-….web.jpg
//	<directory>/74/7b/747bd026-….thumbnail.jpg
//
// The subfolders made from the first characters of the ID keep the folders small, also
// with many thousands of images. File names consist only of the (checked) ID –
// user input never ends up in the path.
type Files struct {
	directory string
}

// NewFiles creates the directory if needed and checks that it is writable.
func NewFiles(directory string) (*Files, error) {
	if err := os.MkdirAll(directory, 0o750); err != nil {
		return nil, fmt.Errorf("creating MEDIA_DIR %q: %w", directory, err)
	}
	testFile, err := os.CreateTemp(directory, ".write-test-*")
	if err != nil {
		return nil, fmt.Errorf("MEDIA_DIR %q is not writable: %w", directory, err)
	}
	testFile.Close()
	os.Remove(testFile.Name())
	return &Files{directory: directory}, nil
}

// filePath returns the path of a variant; id must have been checked beforehand (IsID).
func (files *Files) filePath(id, variant, contentType string) string {
	return filepath.Join(files.directory, id[0:2], id[2:4], id+"."+variant+fileExtensions[contentType])
}

// WriteAll writes all three variants; on an error it cleans up.
func (files *Files) WriteAll(id string, image processedImage) error {
	if !IsID(id) {
		return ErrNotFound
	}
	for _, variant := range []struct {
		name  string
		image encodedImage
	}{{VariantOriginal, image.Original}, {VariantWeb, image.Web}, {VariantThumbnail, image.Thumbnail}} {
		if err := writeAtomically(files.filePath(id, variant.name, variant.image.ContentType), variant.image.Data); err != nil {
			return errors.Join(err, files.Remove(id))
		}
	}
	return nil
}

// WriteFavicon writes only the original – favicons have no further variants.
func (files *Files) WriteFavicon(id string, favicon encodedImage) error {
	if !IsID(id) {
		return ErrNotFound
	}
	return writeAtomically(files.filePath(id, VariantOriginal, favicon.ContentType), favicon.Data)
}

// writeAtomically writes via a temporary file, fsync and rename. A
// crash thus never leaves a half-written file under the final name.
func writeAtomically(targetPath string, data []byte) error {
	directory := filepath.Dir(targetPath)
	if err := os.MkdirAll(directory, 0o750); err != nil {
		return err
	}
	temporaryFile, err := os.CreateTemp(directory, ".upload-*")
	if err != nil {
		return err
	}
	defer os.Remove(temporaryFile.Name()) // without effect after a successful rename

	if _, err := temporaryFile.Write(data); err != nil {
		temporaryFile.Close()
		return err
	}
	if err := temporaryFile.Sync(); err != nil {
		temporaryFile.Close()
		return err
	}
	if err := temporaryFile.Close(); err != nil {
		return err
	}
	if err := os.Chmod(temporaryFile.Name(), 0o640); err != nil {
		return err
	}
	if err := os.Rename(temporaryFile.Name(), targetPath); err != nil {
		return err
	}
	// Also make the directory entry durable
	if directoryHandle, err := os.Open(directory); err == nil {
		_ = directoryHandle.Sync()
		directoryHandle.Close()
	}
	return nil
}

// Open opens a variant for delivery.
func (files *Files) Open(id, variant, contentType string) (*os.File, error) {
	if !IsID(id) {
		return nil, ErrNotFound
	}
	return os.Open(files.filePath(id, variant, contentType))
}

// Remove deletes all variants of an image. Files that are already gone do not
// count as an error; everything else is returned (joined), so that callers can
// log files that are left behind.
func (files *Files) Remove(id string) error {
	if !IsID(id) {
		return nil
	}
	matches, err := filepath.Glob(filepath.Join(files.directory, id[0:2], id[2:4], id+".*"))
	if err != nil {
		return err
	}
	var removeErrors []error
	for _, match := range matches {
		if err := os.Remove(match); err != nil && !errors.Is(err, fs.ErrNotExist) {
			removeErrors = append(removeErrors, err)
		}
	}
	return errors.Join(removeErrors...)
}

// newID creates a random UUID (version 4).
func newID() string {
	var random [16]byte
	_, _ = rand.Read(random[:])
	random[6] = random[6]&0x0f | 0x40 // version 4
	random[8] = random[8]&0x3f | 0x80 // variant according to RFC 4122
	return fmt.Sprintf("%x-%x-%x-%x-%x", random[0:4], random[4:6], random[6:8], random[8:10], random[10:16])
}
