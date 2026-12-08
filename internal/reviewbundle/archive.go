package reviewbundle

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

// VerifyArchive validates a flat ZIP bundle in place.
func VerifyArchive(filename string) (Metadata, error) {
	return VerifyArchiveContext(context.Background(), filename)
}

func VerifyArchiveContext(ctx context.Context, filename string) (Metadata, error) {
	review, err := verifyArchive(ctx, filename)
	return review.Metadata, err
}

func verifyArchive(ctx context.Context, filename string) (verifiedReview, error) {
	if err := CheckContext(ctx); err != nil {
		return verifiedReview{}, err
	}
	file, err := openArchive(filename)
	if err != nil {
		return verifiedReview{}, err
	}
	defer file.Close()
	return verifyArchiveFile(ctx, file, nil, nil)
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

func verifyArchiveFile(ctx context.Context, file *os.File, checkMetadata func(Metadata) error, visit func(string, []byte) error) (verifiedReview, error) {
	if err := CheckContext(ctx); err != nil {
		return verifiedReview{}, err
	}
	size, err := reviewArchiveSize(file)
	if err != nil {
		return verifiedReview{}, err
	}
	bounded := &directoryReader{ctx: ctx, file: file, remaining: directoryReadLimit, opening: true}
	z, err := zip.NewReader(bounded, size)
	if err != nil || len(z.File) > len(reportNames)+1 {
		if ctxErr := CheckContext(ctx); ctxErr != nil {
			return verifiedReview{}, ctxErr
		}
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
	open := func(name string, limit int) (io.ReadCloser, error) {
		f := files[name]
		if f == nil {
			return nil, fs.ErrNotExist
		}
		if f.UncompressedSize64 > uint64(limit) {
			return nil, errArtifactSize
		}
		return f.Open()
	}
	var buffer []byte
	return verifyFiles(ctx, func(name string, limit int) ([]byte, error) {
		body, err := open(name, limit)
		if err != nil {
			return nil, err
		}
		defer body.Close()
		raw, err := io.ReadAll(io.LimitReader(bundleContextReader{ctx, body}, int64(limit)+1))
		if err != nil {
			return nil, err
		}
		if len(raw) > limit {
			return nil, errArtifactSize
		}
		return raw, nil
	}, checkMetadata, visit, func(artifact Artifact) error {
		body, err := open(artifact.Name, artifact.Bytes)
		if err != nil {
			return describeReadError(artifact.Name, err)
		}
		defer body.Close()
		if buffer == nil {
			buffer = make([]byte, 16<<10)
		}
		return verifyArtifactDigest(ctx, body, artifact, buffer)
	})
}

// Limit ZIP directory parsing separately from the validated payload reads.
type directoryReader struct {
	ctx       context.Context
	file      *os.File
	remaining int
	opening   bool
}

func (r *directoryReader) ReadAt(b []byte, off int64) (int, error) {
	if err := CheckContext(r.ctx); err != nil {
		return 0, err
	}
	if r.opening {
		if len(b) > r.remaining {
			return 0, fmt.Errorf("review ZIP directory exceeds size limit")
		}
		r.remaining -= len(b)
	}
	return r.file.ReadAt(b, off)
}
