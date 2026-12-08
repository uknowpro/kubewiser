package reviewbundle

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPersistBundleCleansPartialWrites(t *testing.T) {
	payloads := make([][]byte, len(reportNames))
	for i, name := range reportNames {
		payloads[i] = []byte(name)
	}
	metadata := []byte("completed metadata")
	failWrite := errors.New("test write failure")

	for failAt := range len(payloads) + 1 {
		t.Run(fmt.Sprint(failAt), func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "new")
			writeIndex := 0
			err := persistBundle(t.Context(), output, payloads, metadata, func(ctx context.Context, file io.Writer, data []byte) error {
				index := writeIndex
				writeIndex++
				if index != failAt {
					_, err := file.Write(data)
					return err
				}
				if _, err := file.Write(data[:1]); err != nil {
					return err
				}
				return failWrite
			})
			if !errors.Is(err, failWrite) {
				t.Fatalf("expected write failure, got %v", err)
			}
			if _, err := os.Stat(output); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("partial output still exists or could not be checked: %v", err)
			}
			if err := persistBundle(t.Context(), output, payloads, metadata, testWrite); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(output, metadataFile))
			if err != nil || !bytes.Equal(data, metadata) {
				t.Fatalf("retry left unexpected metadata %q: %v", data, err)
			}
		})
	}
}

func TestPersistBundleKeepsTheConcurrentWinner(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "shared")
	started, release := make(chan struct{}), make(chan struct{})
	winner := make(chan error, 1)
	payloads := make([][]byte, len(reportNames))
	go func() {
		signaled := false
		winner <- persistBundle(t.Context(), dir, payloads, []byte("winner"), func(ctx context.Context, file io.Writer, data []byte) error {
			if !signaled {
				signaled = true
				close(started)
				<-release
			}
			return testWrite(ctx, file, data)
		})
	}()
	select {
	case <-started:
	case err := <-winner:
		t.Fatalf("initial save did not start writing: %v", err)
	}
	second := persistBundle(t.Context(), dir, payloads, []byte("loser"), testWrite)
	close(release)
	if err := <-winner; err != nil {
		t.Fatal(err)
	}
	if !errors.Is(second, fs.ErrExist) {
		t.Fatalf("concurrent save did not respect the existing output: %v", second)
	}
	data, err := os.ReadFile(filepath.Join(dir, metadataFile))
	if err != nil || string(data) != "winner" {
		t.Fatalf("concurrent save changed completed metadata %q: %v", data, err)
	}
}

func testWrite(_ context.Context, file io.Writer, data []byte) error {
	_, err := file.Write(data)
	return err
}

func TestVerifyArtifactDigestStopsAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	data := bytes.Repeat([]byte("report"), bundleIOChunk)
	artifact := Artifact{Name: "review.en.html", Bytes: len(data), SHA256: digest(data)}
	reader := &cancelingArtifactReader{Reader: bytes.NewReader(data), cancel: cancel}
	err := verifyArtifactDigest(ctx, reader, artifact, make([]byte, 16<<10))
	if !errors.Is(err, context.Canceled) || reader.calls != 1 {
		t.Fatalf("canceled hash continued reading: %d calls, %v", reader.calls, err)
	}
}

type cancelingArtifactReader struct {
	io.Reader
	cancel context.CancelFunc
	calls  int
}

func (r *cancelingArtifactReader) Read(p []byte) (int, error) {
	r.calls++
	n, err := r.Reader.Read(p)
	r.cancel()
	return n, err
}

func TestPersistBundleCanceledBeforePublication(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "canceled")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	payloads := make([][]byte, len(reportNames))
	calls := 0
	err := persistBundle(ctx, dir, payloads, []byte("complete"), func(ctx context.Context, file io.Writer, data []byte) error {
		calls++
		if calls == len(payloads)+1 {
			cancel()
		}
		return testWrite(ctx, file, data)
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled review unexpectedly published: %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("partial canceled output still exists: %v", err)
	}
}

type deadlineWithoutSignal struct {
	context.Context
	deadline time.Time
}

func (ctx *deadlineWithoutSignal) Deadline() (time.Time, bool) {
	return ctx.deadline, true
}

func TestPersistBundleDeadlineBeforePublication(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "expired")
	ctx := &deadlineWithoutSignal{Context: context.Background(), deadline: time.Now().Add(time.Hour)}
	payloads := make([][]byte, len(reportNames))
	calls := 0
	err := persistBundle(ctx, dir, payloads, []byte("complete"), func(writeCtx context.Context, file io.Writer, data []byte) error {
		calls++
		if calls == len(payloads)+1 {
			ctx.deadline = time.Now().Add(-time.Second)
		}
		return testWrite(writeCtx, file, data)
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired review unexpectedly published: %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("partial expired output still exists: %v", err)
	}
}
