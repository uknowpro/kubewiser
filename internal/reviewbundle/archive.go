package reviewbundle

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

// VerifyArchive validates a flat ZIP bundle in place.
func VerifyArchive(filename string) (Metadata, error) {
	info, err := os.Stat(filename)
	if err != nil || !info.Mode().IsRegular() {
		return Metadata{}, fmt.Errorf("review archive must be a readable regular ZIP file")
	}
	file, err := os.Open(filename)
	if err != nil {
		return Metadata{}, fmt.Errorf("open review ZIP archive: %w", err)
	}
	defer file.Close()
	const directoryReadLimit = 1 << 20
	maxSize := int64(len(reportNames))*manifest.MaxTotal + maxSettings + directoryReadLimit
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxSize {
		return Metadata{}, fmt.Errorf("invalid review ZIP archive size")
	}
	bounded := &directoryReader{file: file, remaining: directoryReadLimit, opening: true}
	z, err := zip.NewReader(bounded, info.Size())
	if err != nil || len(z.File) != len(reportNames)+1 {
		return Metadata{}, fmt.Errorf("review ZIP must contain exactly one complete bundle")
	}
	bounded.opening = false
	files := make(map[string]*zip.File, len(z.File))
	for _, entry := range z.File {
		if !entry.Mode().IsRegular() || files[entry.Name] != nil ||
			(entry.Name != metadataFile && !slices.Contains(reportNames, entry.Name)) {
			return Metadata{}, fmt.Errorf("unexpected entry in review ZIP")
		}
		files[entry.Name] = entry
	}
	return verifyFiles(func(name string, limit int) ([]byte, error) {
		f := files[name]
		if f == nil || f.UncompressedSize64 > uint64(limit) {
			return nil, fmt.Errorf("missing or oversized review ZIP entry")
		}
		body, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer body.Close()
		raw, err := io.ReadAll(io.LimitReader(body, int64(limit)+1))
		if err != nil || len(raw) > limit {
			return nil, fmt.Errorf("invalid review ZIP entry")
		}
		return raw, nil
	})
}

// Limit ZIP directory parsing separately from the validated payload reads.
type directoryReader struct {
	file      *os.File
	remaining int
	opening   bool
}

func (r *directoryReader) ReadAt(b []byte, off int64) (int, error) {
	if r.opening {
		if len(b) > r.remaining {
			return 0, fmt.Errorf("review ZIP directory exceeds size limit")
		}
		r.remaining -= len(b)
	}
	return r.file.ReadAt(b, off)
}
