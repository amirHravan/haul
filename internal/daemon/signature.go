package daemon

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"

	"haul/internal/core"
)

type verificationResult struct {
	id   string
	file core.FileStamp
	err  error
}

func (m *manager) verify(j core.Job) {
	ctx, cancel := context.WithTimeout(m.workerCtx, 10*time.Minute)
	defer cancel()
	result := verificationResult{id: j.ID, err: errors.New("cannot read signature input")}
	if f, err := os.Lstat(j.Payload()); err == nil && f.Mode().IsRegular() {
		result.file = stamp(f)
		result.err = verifySignature(ctx, j)
	}
	select {
	case m.verified <- result:
	case <-m.workerCtx.Done():
	}
}

func verifySignature(ctx context.Context, j core.Job) error {
	cmd := exec.CommandContext(ctx, "gpg", "--no-options", "--batch", "--no-tty", "--no-auto-key-retrieve", "--status-fd=1", "--verify", "-", j.Payload())
	cmd.Stdin = bytes.NewReader(j.Signature.Data)
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrNotFound) {
		return errors.New("signature verification requires gpg")
	}
	if err == nil {
		for _, status := range []string{"EXPKEYSIG", "EXPSIG", "REVKEYSIG", "BADSIG", "ERRSIG"} {
			if bytes.Contains(out, []byte("[GNUPG:] "+status+" ")) {
				return errors.New("signature or signing key invalid")
			}
		}
		for _, line := range strings.Split(string(out), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 12 && fields[0] == "[GNUPG:]" && fields[1] == "VALIDSIG" && (fields[2] == j.Signature.Signer || len(fields) == 12 && fields[11] == j.Signature.Signer) {
				return nil
			}
		}
	}
	return errors.New("signature verification failed, check key and fingerprint")
}

func (m *manager) acceptVerification(v verificationResult) error {
	for _, j := range m.q.Jobs {
		if j.ID != v.id || j.State != core.Publishing {
			continue
		}
		if f, err := os.Lstat(j.Payload()); v.err == nil && (err != nil || stamp(f) != v.file) {
			v.err = errors.New("file changed during signature verification")
		}
		return m.finalize(j, v.err)
	}
	return nil
}
