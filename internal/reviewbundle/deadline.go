package reviewbundle

import (
	"context"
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
