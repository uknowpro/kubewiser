package reviewbundle

import (
	"archive/zip"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

// VerifyArchive validates a flat ZIP bundle in place.
func VerifyArchive(filename string) (Metadata, error) {
	review, err := verifyArchive(filename)
	return review.Metadata, err
}

func verifyArchive(filename string) (verifiedReview, error) {
	file, err := openArchive(filename)
	if err != nil {
		return verifiedReview{}, err
	}
	defer file.Close()
	return verifyArchiveFile(file, nil)
}

func openArchive(filename string) (*os.File, error) {
	info, err := os.Stat(filename)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("review archive must be a readable regular ZIP file")
	}
	file, err := os.Open(filename)
	if err != nil {
		return nil, fmt.Errorf("open review ZIP archive: %w", err)
	}
	return file, nil
}

const directoryReadLimit = 1 << 20

func reviewArchiveLimit() int64 {
	return int64(len(reportNames))*manifest.MaxTotal + maxSettings + directoryReadLimit
}

func reviewArchiveSize(file *os.File) (int64, error) {
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > reviewArchiveLimit() {
		return 0, fmt.Errorf("invalid review ZIP archive size")
	}
	return info.Size(), nil
}

func verifyArchiveFile(file *os.File, visit func(string, []byte) error) (verifiedReview, error) {
	size, err := reviewArchiveSize(file)
	if err != nil {
		return verifiedReview{}, err
	}
	bounded := &directoryReader{file: file, remaining: directoryReadLimit, opening: true}
	z, err := zip.NewReader(bounded, size)
	if err != nil || len(z.File) > len(reportNames)+1 {
		return verifiedReview{}, fmt.Errorf("invalid review ZIP or too many entries")
	}
	bounded.opening = false
	files := make(map[string]*zip.File, len(z.File))
	for _, entry := range z.File {
		if !entry.Mode().IsRegular() || files[entry.Name] != nil ||
			(entry.Name != metadataFile && !slices.Contains(reportNames, entry.Name)) {
			return verifiedReview{}, fmt.Errorf("unexpected entry in review ZIP")
		}
		files[entry.Name] = entry
	}
	return verifyFiles(func(name string, limit int) ([]byte, error) {
		f := files[name]
		if f == nil {
			return nil, fs.ErrNotExist
		}
		if f.UncompressedSize64 > uint64(limit) {
			return nil, errArtifactSize
		}
		body, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer body.Close()
		raw, err := io.ReadAll(io.LimitReader(body, int64(limit)+1))
		if err != nil {
			return nil, fmt.Errorf("invalid review ZIP entry")
		}
		if len(raw) > limit {
			return nil, errArtifactSize
		}
		return raw, nil
	}, nil, visit, nil)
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
