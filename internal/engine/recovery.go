package engine

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"strings"

	"haul/internal/core"
)

type VerificationRequired struct{ Bytes int64 }

func (e *VerificationRequired) Error() string {
	return "Network verification needs " + core.Bytes(e.Bytes) + ". Saved data kept."
}

// aria2 unlinks its control file on completion, before the daemon may have
// observed the final event. Size and the last progress sample are not proof.
func VerifyFinished(ctx context.Context, j core.Job, check *Check) error {
	if j.Total <= 0 || j.SourceSize > 0 && j.SourceSize != j.Total || j.Candidate != "" {
		return errors.New("missing checkpoint, cannot confirm original size or source")
	}
	if j.Checksum != "" {
		f, err := os.Open(j.Payload())
		if err != nil {
			return err
		}
		defer f.Close()
		h := sha256.New()
		buf := make([]byte, 128<<10)
		for check.Verified.Load() < j.Total {
			if err := ctx.Err(); err != nil {
				return err
			}
			n, err := f.Read(buf)
			if err != nil {
				return errCheckpoint
			}
			h.Write(buf[:n])
			check.Verified.Add(int64(n))
		}
		if !strings.EqualFold(fmt.Sprintf("%x", h.Sum(nil)), j.Checksum) {
			return errors.New("missing checkpoint and SHA-256 mismatch, keeping staged data")
		}
		return nil
	}
	if j.ETag == "" {
		return errors.New("missing checkpoint and no strong validator, keeping staged data")
	}
	if !j.AllowVerification {
		return &VerificationRequired{Bytes: j.Total}
	}
	client, err := networkClient(check.Network)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	check.client = client
	src, err := metadata(ctx, client, j.URL)
	if err != nil {
		return err
	}
	if src.ETag != j.ETag || src.SourceSize != j.Total {
		return errors.New("cannot confirm original ETag and size, keeping staged data")
	}
	err = verifyRanges(ctx, j, j.Total, []span{{0, j.Total}}, check)
	if errors.Is(err, errChanged) {
		return errors.New("staged bytes or source changed, keeping data")
	}
	return err
}
