package update

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"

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
		// The file name comes from the browser. A validly signed package for another architecture or an older
		// version must not pass, so the name has to match this device and the version must not go backwards.
		base := filepath.Base(name)
		tag, ok := m.tagFromName(base)
		if !ok {
			return fmt.Errorf("the file name must be minenewpeon-<version>-alpine-%s.apkovl.tar.gz (this device is %s)", m.Arch, m.Arch)
		}
		if _, cur := parseTag(m.Current); cur && Newer(m.Current, tag) {
			return fmt.Errorf("%s is older than the installed %s; downgrades are not accepted with signatures enforced", tag, m.Current)
		}
		if err := verify.CheckSum(sums, base, sum); err != nil {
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

// tagFromName returns the version in a package name for this device's architecture.
func (m *Manager) tagFromName(name string) (string, bool) {
	re := regexp.MustCompile(`^minenewpeon-(v[0-9]+\.[0-9]+\.[0-9]+)-alpine-` + regexp.QuoteMeta(m.Arch) + `\.apkovl\.tar\.gz$`)
	g := re.FindStringSubmatch(name)
	if g == nil {
		return "", false
	}
	return g[1], true
}
