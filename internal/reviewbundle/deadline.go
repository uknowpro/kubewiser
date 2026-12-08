package reviewbundle

import (
	"context"
	"io"
	"time"
)

// CheckContext enforces the deadline even when the context timer has not fired.
func CheckContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

const bundleIOChunk = 32 << 10

type bundleContextReader struct {
	ctx context.Context
	io.Reader
}

func (r bundleContextReader) Read(p []byte) (int, error) {
	if err := CheckContext(r.ctx); err != nil {
		return 0, err
	}
	return r.Reader.Read(p[:min(len(p), bundleIOChunk)])
}
