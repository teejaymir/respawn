// The QR code of a setup as a single SVG path, so that the page needs neither an image file nor inline styles.

package secondfactor

import (
	"fmt"
	"strings"

	"rsc.io/qr"
)

// quietZone is the white edge around a QR code in modules, which scanners need.
const quietZone = 4

// QRCode is a QR code for the template: <svg viewBox="0 0 {{.Size}} {{.Size}}"><path d="{{.Path}}"/></svg>. One unit is one module.
type QRCode struct {
	Size int    // width and height with the white edge
	Path string // the black modules
}

// newQRCode encodes text. The lowest error correction keeps the modules large; a screen is never dirty. It has room for the longest title and
// address (TestQRCodeLongestSetup).
func newQRCode(text string) (QRCode, error) {
	code, err := qr.Encode(text, qr.L)
	if err != nil {
		return QRCode{}, fmt.Errorf("encoding a QR code: %w", err)
	}
	var path strings.Builder
	for y := range code.Size {
		for x := 0; x < code.Size; x++ {
			// One rectangle for all black modules side by side: separate ones would show hairlines in between
			start := x
			for code.Black(x, y) {
				x++
			}
			if width := x - start; width > 0 {
				fmt.Fprintf(&path, "M%d %dh%dv1h-%dz", start+quietZone, y+quietZone, width, width)
			}
		}
	}
	return QRCode{Size: code.Size + 2*quietZone, Path: path.String()}, nil
}
