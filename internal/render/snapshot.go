package render

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/ignore"
)

const maxChartEntries = 4096

// ChartSnapshot binds a local chart's captured files to its evidence digest.
type ChartSnapshot struct {
	files  []*loader.BufferedFile
	SHA256 string
}

// SnapshotChart reads the chart through its rooted checkout without following links.
func SnapshotChart(ctx context.Context, root *os.Root) (ChartSnapshot, error) {
	var snapshot ChartSnapshot
	rules := ignore.Empty()
	var ignoreData []byte
	if _, err := root.Lstat(ignore.HelmIgnore); err == nil {
		var readErr error
		ignoreData, readErr = readChartFile(root, ignore.HelmIgnore, manifest.MaxFile)
		if readErr != nil {
			return snapshot, fmt.Errorf("cannot read .helmignore as a regular local file")
		}
		rules, err = ignore.Parse(bytes.NewReader(ignoreData))
		if err != nil {
			return snapshot, fmt.Errorf("invalid .helmignore")
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return snapshot, fmt.Errorf("cannot inspect .helmignore")
	}
	rules.AddDefaults()

	hash := sha256.New()
	fmt.Fprint(hash, "helm-chart-v1\n")
	if ignoreData != nil {
		fmt.Fprintf(hash, "ignore %x\n", sha256.Sum256(ignoreData))
	}
	entries, total := 0, len(ignoreData)
	err := fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("cannot read chart directory")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		entries++
		if entries > maxChartEntries {
			return fmt.Errorf("chart entry limit exceeded")
		}
		info, err := entry.Info()
		if err != nil || !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("chart members must be regular files or directories")
		}
		if rules.Ignore(name, info) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		if path.Ext(name) == ".tgz" && strings.Contains("/"+name, "/charts/") {
			return fmt.Errorf("unpack vendored Helm dependencies under charts/ before review")
		}
		raw := ignoreData
		if name != ignore.HelmIgnore {
			raw, err = readChartFile(root, name, min(manifest.MaxFile, manifest.MaxTotal-total))
			if err != nil {
				return err
			}
			total += len(raw)
		} else if ignoreData == nil {
			return fmt.Errorf(".helmignore changed while capturing the chart")
		}
		if total > manifest.MaxTotal {
			return fmt.Errorf("chart exceeds total size limit")
		}
		fmt.Fprintf(hash, "%d:%s %x\n", len(name), name, sha256.Sum256(raw))
		snapshot.files = append(snapshot.files, &loader.BufferedFile{Name: name, Data: bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})})
		return nil
	})
	if err != nil {
		return ChartSnapshot{}, err
	}
	snapshot.SHA256 = fmt.Sprintf("%x", hash.Sum(nil))
	return snapshot, nil
}

func readChartFile(root *os.Root, name string, limit int) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > int64(limit) {
		return nil, fmt.Errorf("chart file is inaccessible, irregular or exceeds size limits")
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, fmt.Errorf("cannot open chart file")
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid open chart file")
	}
	raw, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil || len(raw) > limit {
		return nil, fmt.Errorf("cannot read chart file within size limits")
	}
	return raw, nil
}

// Render passes the captured bytes to the same offline engine as scan helm.
func (s ChartSnapshot) Render(ctx context.Context, opts Options, values []byte) (Result, error) {
	if err := chartutil.ValidateReleaseName(opts.Release); err != nil {
		return Result{}, fmt.Errorf("invalid Helm release name")
	}
	return renderChart(ctx, opts, func() (*chart.Chart, error) {
		files := make([]*loader.BufferedFile, 0, len(s.files))
		for _, original := range s.files {
			file := *original
			files = append(files, &file)
		}
		loaded, err := loader.LoadFiles(files)
		if err != nil {
			return nil, fmt.Errorf("cannot load local chart")
		}
		return loaded, nil
	}, func() ([]byte, error) { return values, nil })
}
