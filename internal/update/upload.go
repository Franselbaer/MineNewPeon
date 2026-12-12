package update

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Franselbaer/MineNewPeon/internal/verify"
)

// MaxUpload is the largest accepted update file.
const MaxUpload = maxApkovl

// StageUpload copies an uploaded update file into the work directory and returns its path.
// The caller passes the path to InstallStaged, which also removes the file.
func (m *Manager) StageUpload(r io.Reader) (string, error) {
	if ok, why := m.bootReady(); !ok {
		return "", errors.New(why)
	}
	if err := os.MkdirAll(m.WorkDir, 0o755); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(m.WorkDir, ".upload-*")
	if err != nil {
		return "", err
	}
	n, err := io.Copy(f, io.LimitReader(r, MaxUpload+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > MaxUpload {
		err = errors.New("file is too large")
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// InstallStaged checks an uploaded update file, replaces the boot configuration and restarts the device.
// name is the original file name. sums and sig are the optional checksum file and its signature.
// With release keys built in, the update is only accepted when sums and sig verify (same rule as the download).
func (m *Manager) InstallStaged(path, name string, sums, sig []byte) (err error) {
	defer os.Remove(path)
	if !m.mu.TryLock() {
		return errors.New("an update is already running")
	}
	defer m.mu.Unlock()
	defer func() {
		if err != nil {
			m.set("error", "", err.Error())
		}
	}()
	if ok, why := m.bootReady(); !ok {
		return errors.New(why)
	}
	m.set("verifying", "", "Checking the uploaded file")
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if len(m.Keys) > 0 && m.RequireSig {
		if len(sums) == 0 || len(sig) == 0 {
			return errors.New("a signed checksum file (SHA256SUMS-alpine-<arch> and .sig) is required with the upload")
		}
		if err := verify.VerifySums(sums, sig, m.Keys); err != nil {
			return fmt.Errorf("signature invalid: %w", err)
		}
		if err := verify.CheckSum(sums, filepath.Base(name), sum); err != nil {
			return fmt.Errorf("checksum does not match the signed list: %w", err)
		}
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := checkApkovl(f); err != nil {
		return fmt.Errorf("invalid content: %w", err)
	}
	m.set("writing", "", "Writing to the boot partition")
	if err := m.swap(f, sum); err != nil {
		return err
	}
	m.set("restarting", "", "The device is restarting")
	return m.Restart()
}
