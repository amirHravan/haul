package daemon

import (
	"context"
	"haul/internal/core"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestDetachedSignature(t *testing.T) {
	if _, err := exec.LookPath("gpg"); err != nil {
		t.Skip("gpg absent")
	}
	home := t.TempDir()
	t.Setenv("GNUPGHOME", home)
	defer func() { exec.Command("gpgconf", "--kill", "gpg-agent").Run() }()
	gpg := func(args ...string) []byte {
		data, err := exec.Command("gpg", append([]string{"--batch", "--pinentry-mode", "loopback", "--passphrase", ""}, args...)...).Output()
		if err != nil {
			t.Fatal(err, string(err.(*exec.ExitError).Stderr))
		}
		return data
	}
	gpg("--quick-generate-key", "Haul Test <fixture@example.invalid>", "ed25519", "sign", "0")
	key := strings.Split(strings.Split(string(gpg("--with-colons", "--list-keys")), "fpr:::::::::")[1], ":")[0]
	m := testManager(t)
	m.workerCtx = context.Background()
	m.verified = make(chan verificationResult)
	j := stagedJob(t, m, "signed")
	if err := os.Remove(j.Payload() + ".aria2"); err != nil {
		t.Fatal(err)
	}
	sig := gpg("--output", "-", "--detach-sign", j.Payload())
	j.Signature = &core.Signature{Signer: key, Data: sig}
	for _, mode := range []string{"missing tool", "missing key", "wrong signer", "invalid", "valid"} {
		t.Run(mode, func(t *testing.T) {
			j.Signature = &core.Signature{Signer: key, Data: sig}
			switch mode {
			case "missing tool":
				t.Setenv("PATH", t.TempDir())
			case "missing key":
				t.Setenv("GNUPGHOME", t.TempDir())
			case "wrong signer":
				j.Signature.Signer = strings.Repeat("0", 40)
			case "invalid":
				j.Signature.Data = []byte("bad")
			}
			j.State, j.Total = core.Publishing, 4
			if err := m.finish(j); err != nil {
				t.Fatal(err)
			}
			if err := m.acceptVerification(<-m.verified); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(j.Path)
			if mode == "valid" {
				if string(data) != "data" || j.State != core.Completed {
					t.Fatal(j.Problem, err)
				}
			} else if !os.IsNotExist(err) || j.State != core.Failed {
				t.Fatal(j.State, err)
			}
		})
	}
}
