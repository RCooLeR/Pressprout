package themes

import (
	"errors"
	"fmt"
	"os"
)

// ErrExpectedDigestMismatch means the prepared release, including its exact
// installed parent closure, differs from the operator's expected digest.
var ErrExpectedDigestMismatch = errors.New("prepared theme does not match expected digest")

// InstallExpected installs only the reviewed release digest. The same in-memory
// package is validated, compared and written; source files are not read again.
// A digest pin verifies bytes, not a publisher's identity or trustworthiness.
func (r *Repository) InstallExpected(source, expected string) (Release, error) {
	if err := validateExpectedDigest(expected); err != nil {
		return Release{}, err
	}
	prepared, err := r.preparedSnapshot(source)
	if err != nil {
		return Release{}, err
	}
	return r.installExpectedSnapshot(prepared, expected)
}

// InstallStarterExpected applies the same reviewed-byte check to the bundled
// starter. It does not select a theme for any site.
func (r *Repository) InstallStarterExpected(expected string) (Release, error) {
	if err := validateExpectedDigest(expected); err != nil {
		return Release{}, err
	}
	files, err := starterPackage()
	if err != nil {
		return Release{}, err
	}
	prepared, err := r.preparePackage(files)
	if err != nil {
		return Release{}, err
	}
	return r.installExpectedSnapshot(prepared, expected)
}

func validateExpectedDigest(expected string) error {
	if !digestPattern.MatchString(expected) {
		return errors.New("expected-digest must be 64 lowercase hexadecimal characters")
	}
	return nil
}

// preparePackage is shared with read-only inspection and development. Generated
// token CSS and parent digests therefore have exactly the same representation.
func (r *Repository) preparePackage(files map[string][]byte) (snapshot, error) {
	m, err := parseManifest(files)
	if err != nil {
		return snapshot{}, err
	}
	root, err := os.OpenRoot(r.dir)
	if err != nil && (m.Parent != nil || !errors.Is(err, os.ErrNotExist)) {
		return snapshot{}, fmt.Errorf("open theme repository: %w", err)
	}
	if root != nil {
		defer root.Close()
	}
	return buildSnapshot(root, m, files, map[identity]bool{m.identity: true})
}

func (r *Repository) installExpectedSnapshot(prepared snapshot, expected string) (Release, error) {
	if _, err := prepared.compile(); err != nil {
		return Release{}, fmt.Errorf("validate theme templates: %w", err)
	}
	if prepared.release.Digest != expected {
		return Release{}, fmt.Errorf("%w: expected %s, prepared %s", ErrExpectedDigestMismatch, expected, prepared.release.Digest)
	}
	// No repository creation, generated files or installation staging precedes
	// the validation and comparison above. writeRelease publishes these bytes.
	if err := os.MkdirAll(r.dir, 0o750); err != nil {
		return Release{}, err
	}
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		return Release{}, err
	}
	defer root.Close()
	if err := r.writeRelease(root, prepared); err != nil {
		return Release{}, err
	}
	return prepared.release, nil
}
