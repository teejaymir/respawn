// Unit tests for the pure helpers in media.go, service_upload.go and upload_form.go (no database):
// image IDs in Markdown, tags, file names and messages.

package media

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"respawn/internal/markdown"
	"respawn/web"
)

const (
	firstTestID  = "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d"
	secondTestID = "11111111-2222-4333-8444-555555555555"
)

func TestIDsInMarkdown(t *testing.T) {
	cases := []struct {
		name   string
		source string
		want   []string
	}{
		{"image", "![Logo](/media/" + firstTestID + ")", []string{firstTestID}},
		{"thumbnail variant", "![Logo](/media/" + firstTestID + "/thumbnail)", []string{firstTestID}},
		{"original variant", "![Logo](/media/" + firstTestID + "/original)", []string{firstTestID}},
		{"download link", "[Original](/media/" + firstTestID + "/original)", []string{firstTestID}},
		{"reference image", "![Logo][logo]\n\n[logo]: /media/" + firstTestID, []string{firstTestID}},
		{"query and fragment", "![a](/media/" + firstTestID + "?v=2) [b](/media/" + secondTestID + "#top)", []string{firstTestID, secondTestID}},
		{"duplicates once", "![a](/media/" + firstTestID + ") ![b](/media/" + firstTestID + "/thumbnail) [c](/media/" + firstTestID + ")", []string{firstTestID}},
		{"order of appearance", "![a](/media/" + secondTestID + ") ![b](/media/" + firstTestID + ")", []string{secondTestID, firstTestID}},
		{"uppercase ID is no media ID", "![a](/media/0A1B2C3D-4E5F-4A6B-8C7D-9E0F1A2B3C4D)", nil},
		{"unknown variant", "![a](/media/" + firstTestID + "/web)", nil},
		{"path traversal", "![a](/media/../" + firstTestID + ")", nil},
		{"other host", "![a](https://evil.example/media/" + firstTestID + ")", nil},
		{"no image", "Nur Text mit /media/" + firstTestID, nil},
	}
	for _, testCase := range cases {
		if got := IDsInMarkdown(testCase.source); !slices.Equal(got, testCase.want) {
			t.Errorf("%s: IDsInMarkdown = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestIDsInTooComplexMarkdown checks that a text beyond the Markdown limits still reports its
// images, so that nobody deletes them from the media library.
func TestIDsInTooComplexMarkdown(t *testing.T) {
	source := "![a](/media/" + secondTestID + "/thumbnail) [b](/media/" + firstTestID + ") ![c](/media/" + secondTestID + ")\n\n" +
		"/media/no-id\n\n" + strings.Repeat(">", 101)
	if err := markdown.CheckLimits(source); err == nil {
		t.Fatal("the text is within the limits, the test needs one beyond them")
	}
	if got, want := IDsInMarkdown(source), []string{secondTestID, firstTestID}; !slices.Equal(got, want) {
		t.Errorf("IDsInMarkdown = %v, want %v", got, want)
	}
}

// uploadRequest builds a multipart request with fileCount small files in the field "file".
func uploadRequest(t *testing.T, fileCount int) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for fileIndex := range fileCount {
		part, err := writer.CreateFormFile("file", fmt.Sprintf("bild-%d.png", fileIndex))
		if err != nil {
			t.Fatal(err)
		}
		part.Write([]byte("not really an image"))
	}
	writer.Close()
	request := httptest.NewRequest(http.MethodPost, "/admin/media", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	return request
}

func TestParseUploadsLimitsFileCount(t *testing.T) {
	uploadedFiles, err := ParseUploads(httptest.NewRecorder(), uploadRequest(t, maxFilesPerUpload))
	if err != nil || len(uploadedFiles) != maxFilesPerUpload {
		t.Errorf("%d files: %d accepted, err %v", maxFilesPerUpload, len(uploadedFiles), err)
	}

	_, err = ParseUploads(httptest.NewRecorder(), uploadRequest(t, maxFilesPerUpload+1))
	var userError *web.UserError
	if !errors.As(err, &userError) || userError.Status != http.StatusRequestEntityTooLarge {
		t.Errorf("%d files: err = %v, want 413", maxFilesPerUpload+1, err)
	}

	if _, err := ParseUploads(httptest.NewRecorder(), uploadRequest(t, 0)); err != errNoFile {
		t.Errorf("no file: err = %v", err)
	}
}

func TestFilesRemove(t *testing.T) {
	files, err := NewFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	variant := encodedImage{Data: []byte("pixels"), ContentType: "image/png"}
	if err := files.WriteAll(firstTestID, processedImage{Original: variant, Web: variant, Thumbnail: variant}); err != nil {
		t.Fatal(err)
	}
	if err := files.Remove(firstTestID); err != nil {
		t.Errorf("Remove: %v", err)
	}
	for _, variantName := range []string{VariantOriginal, VariantWeb, VariantThumbnail} {
		if _, err := os.Stat(files.filePath(firstTestID, variantName, "image/png")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s still there: %v", variantName, err)
		}
	}
	if err := files.Remove(firstTestID); err != nil {
		t.Errorf("removing again must not fail: %v", err)
	}
	if err := files.Remove("../../etc/passwd"); err != nil {
		t.Errorf("invalid ID must be ignored: %v", err)
	}
}

func TestParseTags(t *testing.T) {
	tags, err := ParseTags(" LAN  Party , lan party,Turnier_2026, ,cs-2.0 ")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"lan party", "turnier_2026", "cs-2.0"}; !slices.Equal(tags, want) {
		t.Errorf("tags = %v, want %v (normalized, duplicates once)", tags, want)
	}
	if tags, err := ParseTags(strings.Repeat("ä", 32)); err != nil || len(tags) != 1 {
		t.Errorf("32 characters should be valid: %v %v", tags, err)
	}
	invalidInputs := map[string]string{
		"33 characters":           strings.Repeat("a", 33),
		"special character first": "-tag",
		"underscore first":        "ok, _unterstrich",
		"markup":                  "<script>",
	}
	for name, input := range invalidInputs {
		if _, err := ParseTags(input); err == nil {
			t.Errorf("%s: %q accepted", name, input)
		}
	}
	var twentyOneTags []string
	for tagIndex := range 21 {
		twentyOneTags = append(twentyOneTags, fmt.Sprintf("tag%d", tagIndex))
	}
	if _, err := ParseTags(strings.Join(twentyOneTags, ",")); err == nil {
		t.Error("21 tags accepted")
	}
	if tags, err := ParseTags(strings.Join(twentyOneTags[:20], ",")); err != nil || len(tags) != 20 {
		t.Errorf("20 tags: %d, %v", len(tags), err)
	}
}

func TestCleanFilename(t *testing.T) {
	cases := map[string]string{
		`C:\fotos\urlaub.jpg`: "urlaub.jpg",
		"../../x.jpg":         "x.jpg",
		"/etc/passwd":         "passwd",
		"bild.png":            "bild.png",
		// What PostgreSQL refuses and what breaks a line is left out
		"foto\x00.png":                 "foto.png",
		"zeile\r\neins\u2028.png":      "zeileeins.png",
		"gr\xf6\xdfe.jpg":              "gre.jpg", // Latin-1 instead of UTF-8
		"Größe 🎮 \uFFFD.png":           "Größe 🎮 \uFFFD.png",
		`C:\fotos` + "\x00" + `\a.gif`: "a.gif",
		// Nothing usable left
		"": "Bild", ".": "Bild", "..": "Bild", "/": "Bild", " ": "Bild", "\x00": "Bild", "fotos/\x01": "fotos",
		// At most 200 characters; a short extension stays, a long one is no extension
		strings.Repeat("ä", 196) + ".jpg":     strings.Repeat("ä", 196) + ".jpg",
		strings.Repeat("ä", 197) + ".jpg":     strings.Repeat("ä", 196) + ".jpg",
		strings.Repeat("ä", 5000) + ".jpeg":   strings.Repeat("ä", 195) + ".jpeg",
		"a." + strings.Repeat("b", 5000):      "a." + strings.Repeat("b", 198),
		strings.Repeat("a", 250):              strings.Repeat("a", 200),
		strings.Repeat("a", 195) + "  c.jpeg": strings.Repeat("a", 195) + ".jpeg",
	}
	for input, want := range cases {
		if got := cleanFilename(input); got != want {
			t.Errorf("cleanFilename(%.80q) = %.80q (%d characters), want %.80q", input, got, utf8.RuneCountInString(got), want)
		}
	}
}

// TestRejectedFilesAreNamedClean checks that the message about a rejected file shows the cleaned name.
func TestRejectedFilesAreNamedClean(t *testing.T) {
	tooLarge := &multipart.FileHeader{Filename: "fotos/\x00" + strings.Repeat("a", 5000) + ".png", Size: 1 << 40}
	_, rejected, _ := NewLibrary(nil, nil).UploadAll(t.Context(), []*multipart.FileHeader{tooLarge}, 1, func(err error) { t.Error(err) })
	if want := strings.Repeat("a", 196) + ".png: " + errFileTooLarge.Message; len(rejected) != 1 || rejected[0] != want {
		t.Errorf("rejected = %.300q, want %q", rejected, want)
	}
}

func TestAltTextFromFilename(t *testing.T) {
	cases := map[string]string{
		"LAN_Party-2026.jpg": "LAN Party 2026",
		"[team]  foto.png":   "team foto",
		"image.png":          "Bild",
		".png":               "Bild",
	}
	for filename, want := range cases {
		if got := AltTextFromFilename(filename); got != want {
			t.Errorf("AltTextFromFilename(%q) = %q, want %q", filename, got, want)
		}
	}
}

func TestUploadSummary(t *testing.T) {
	cases := []struct {
		storedCount     int
		rejected        []string
		wantMessage     string
		wantAllAccepted bool
	}{
		{3, nil, "3 Bilder hochgeladen.", true},
		{0, []string{"a.txt: kein Bild", "b.svg: kein Bild"}, "a.txt: kein Bild · b.svg: kein Bild", false},
		{1, []string{"a.txt: kein Bild"}, "1 Bild hochgeladen, abgelehnt: a.txt: kein Bild", false},
	}
	for _, testCase := range cases {
		message, allAccepted := UploadSummary(testCase.storedCount, testCase.rejected)
		if message != testCase.wantMessage || allAccepted != testCase.wantAllAccepted {
			t.Errorf("UploadSummary(%d, %v) = %q, %v", testCase.storedCount, testCase.rejected, message, allAccepted)
		}
	}
}

func TestFitWithin(t *testing.T) {
	cases := []struct{ width, height, limit, wantWidth, wantHeight int }{
		{400, 300, 480, 400, 300}, // smaller: unchanged, never scaled up
		{4000, 3000, 1920, 1920, 1440},
		{3000, 4000, 1920, 1440, 1920},
		{1, 10000, 480, 1, 480}, // extremely narrow: at least 1 pixel
		{10000, 1, 480, 480, 1},
	}
	for _, testCase := range cases {
		width, height := fitWithin(testCase.width, testCase.height, testCase.limit)
		if width != testCase.wantWidth || height != testCase.wantHeight {
			t.Errorf("fitWithin(%d, %d, %d) = %d×%d, want %d×%d", testCase.width, testCase.height, testCase.limit,
				width, height, testCase.wantWidth, testCase.wantHeight)
		}
	}
}
