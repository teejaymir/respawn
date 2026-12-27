// Program compress compresses the docs screenshots (scripts/docs-screenshots.sh)
// more strongly than the browser does: every PNG file is read and re-encoded with
// png.BestCompression – lossless, using only the standard library.
// If the file does not get smaller, it stays unchanged.
//
// Usage: go run ./scripts/docs-screenshots/compress <file.png> …
//
// It deliberately lives as a normal package main in its own directory
// (without the build tag "ignore"): this way gofmt, go vet and make lint check it, and
// go vet ./... builds it without special treatment.
package main

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
)

// main compresses all passed files and prints the old and new size per file as well as
// in total; on an error it ends with exit code 1.
func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: compress <file.png> …")
		os.Exit(2)
	}
	var totalBytesBefore, totalBytesAfter int
	for _, path := range os.Args[1:] {
		bytesBefore, bytesAfter, err := compressFile(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", path, err)
			os.Exit(1)
		}
		totalBytesBefore += bytesBefore
		totalBytesAfter += bytesAfter
		fmt.Printf("%-40s %8d → %8d Bytes\n", filepath.Base(path), bytesBefore, bytesAfter)
	}
	fmt.Printf("%-40s %8d → %8d Bytes\n", "total", totalBytesBefore, totalBytesAfter)
}

// compressFile re-encodes a PNG file with best compression and writes it back
// only if the result is smaller. Returns the old and new size.
func compressFile(path string) (bytesBefore, bytesAfter int, err error) {
	// 1. Read and decode
	original, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, err
	}
	decodedImage, err := png.Decode(bytes.NewReader(original))
	if err != nil {
		return 0, 0, fmt.Errorf("not a valid PNG: %w", err)
	}

	// 2. Re-encode
	var compressed bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestCompression}
	if err := encoder.Encode(&compressed, decodedImage); err != nil {
		return 0, 0, err
	}
	if compressed.Len() >= len(original) {
		return len(original), len(original), nil
	}

	// 3. Write back – via a temporary file, so that an abort
	// in the middle leaves no half-written image
	temporaryPath := path + ".tmp"
	if err := os.WriteFile(temporaryPath, compressed.Bytes(), 0o644); err != nil {
		return 0, 0, err
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return 0, 0, err
	}
	return len(original), compressed.Len(), nil
}
