package reviewbundle

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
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
			err := persistBundle(output, payloads, metadata, func(file *os.File, data []byte) error {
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
			if err := persistBundle(output, payloads, metadata, testWrite); err != nil {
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
		winner <- persistBundle(dir, payloads, []byte("winner"), func(file *os.File, data []byte) error {
			if !signaled {
				signaled = true
				close(started)
				<-release
			}
			return testWrite(file, data)
		})
	}()
	select {
	case <-started:
	case err := <-winner:
		t.Fatalf("initial save did not start writing: %v", err)
	}
	second := persistBundle(dir, payloads, []byte("loser"), testWrite)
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

func testWrite(file *os.File, data []byte) error {
	_, err := file.Write(data)
	return err
}
