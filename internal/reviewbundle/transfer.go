package reviewbundle

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

type PackedBundle struct {
	ArchiveSHA256 string   `json:"archive_sha256"`
	Review        Metadata `json:"review"`
}

// Pack writes the verified bytes to a new, flat ZIP without replacing an existing file.
func Pack(ctx context.Context, bundle, output string) (PackedBundle, error) {
	if err := CheckContext(ctx); err != nil {
		return PackedBundle{}, err
	}
	root, err := os.OpenRoot(bundle)
	if err != nil {
		return PackedBundle{}, err
	}
	defer root.Close()
	staged, err := os.CreateTemp(filepath.Dir(output), ".kubewiser-pack-*.tmp")
	if err != nil {
		return PackedBundle{}, fmt.Errorf("stage the review ZIP: %w", err)
	}
	defer os.Remove(staged.Name())
	defer staged.Close()
	hash := sha256.New()
	writer := zip.NewWriter(io.MultiWriter(staged, hash))
	review, err := verifyDirectoryFiles(ctx, root, func(name string, data []byte) error {
		if err := CheckContext(ctx); err != nil {
			return err
		}
		header := zip.FileHeader{Name: name, Method: zip.Deflate}
		header.SetMode(0600)
		entry, err := writer.CreateHeader(&header)
		if err == nil {
			err = writeBundleBytes(ctx, entry, data)
		}
		if err != nil {
			return fmt.Errorf("write %s to the review ZIP: %w", name, err)
		}
		return nil
	})
	if err != nil {
		_ = writer.Close()
		return PackedBundle{}, err
	}
	if err := writer.Close(); err != nil {
		return PackedBundle{}, fmt.Errorf("finish the review ZIP: %w", err)
	}
	if err := staged.Sync(); err != nil {
		return PackedBundle{}, fmt.Errorf("sync the review ZIP: %w", err)
	}
	if err := staged.Close(); err != nil {
		return PackedBundle{}, err
	}
	if err := CheckContext(ctx); err != nil {
		return PackedBundle{}, err
	}
	// Linking a finished sibling file publishes it without overwriting another export.
	if err := os.Link(staged.Name(), output); err != nil {
		return PackedBundle{}, fmt.Errorf("publish a new review ZIP: %w", err)
	}
	return PackedBundle{ArchiveSHA256: fmt.Sprintf("%x", hash.Sum(nil)), Review: review.Metadata}, nil
}

// Unpack validates each entry before writing it and publishes metadata only after the full ZIP verifies.
func Unpack(ctx context.Context, archive, output string) (Metadata, error) {
	return unpack(ctx, archive, output, nil)
}

// UnpackExpectedArchive opens the report files from the same ZIP bytes checked against the run.
func UnpackExpectedArchive(ctx context.Context, archive, output, expectationFile string) (Metadata, error) {
	if err := CheckContext(ctx); err != nil {
		return Metadata{}, err
	}
	expected, err := loadArchiveExpectation(expectationFile)
	if err != nil {
		return Metadata{}, err
	}
	return unpack(ctx, archive, output, &expected)
}

func unpack(ctx context.Context, archive, output string, expected *archiveExpectation) (Metadata, error) {
	if err := CheckContext(ctx); err != nil {
		return Metadata{}, err
	}
	file, err := openArchive(archive)
	if err != nil {
		return Metadata{}, err
	}
	defer file.Close()
	var review verifiedReview
	err = publishBundleDirectory(ctx, output, writeBundleBytes, func(write func(string, []byte) error) ([]byte, error) {
		var metadata []byte
		visit := func(name string, data []byte) error {
			if name == metadataFile {
				metadata = data
				return nil
			}
			return write(name, data)
		}
		var err error
		if expected != nil {
			review, err = verifyExpectedArchive(ctx, file, *expected, visit)
		} else {
			review, err = verifyArchiveFile(ctx, file, nil, visit)
		}
		return metadata, err
	})
	if err != nil {
		return Metadata{}, err
	}
	return review.Metadata, nil
}
