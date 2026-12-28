package asp

import (
	"errors"
	"fmt"
	"strings"

	"github.com/dmit2k/frankenasp-v3/platforms"
)

// A capture runtime is a TECHO5 capture provider: one native program that runs the front end on the device's
// audio DSP. It has no launcher, Bionic child or rootfs. Instead of libraries it needs a few factory files, which
// its release declares with their SHA-256, since most are kernel modules that must match the DSP's firmware.
const (
	CaptureAsset     = "assets/external-capture"
	CaptureInstallTo = "bin/external-capture"
	captureRole      = "capture"
)

// IsCapture is whether the release is a capture runtime.
func (r ReleaseRuntime) IsCapture() bool { return len(r.CaptureFiles) > 0 }

func validateCaptureRuntime(r ReleaseRuntime) error {
	if len(r.VendorModes) != 1 || r.VendorModes[0] != "bundled" || len(r.LibrarySearch) != 0 {
		return errors.New("a capture runtime is bundled only and has no library search list")
	}
	if len(r.CaptureFiles) > 16 {
		return errors.New("too many capture runtime files")
	}
	seen := map[string]bool{}
	installed := []string{CaptureInstallTo}
	for _, f := range r.CaptureFiles {
		if !validReleasePath(f.Path, 160, 8) || !strings.HasPrefix(f.Path, "system/") && !strings.HasPrefix(f.Path, "vendor/") || seen[f.Path] {
			return fmt.Errorf("invalid or duplicated capture runtime file %q", f.Path)
		}
		seen[f.Path] = true
		if !hexDigest.MatchString(f.SHA256) {
			return fmt.Errorf("invalid hash for capture runtime file %q", f.Path)
		}
		dir, _, nested := strings.Cut(f.InstallTo, "/")
		if !validReleasePath(f.InstallTo, 160, 8) || !nested || dir == "bin" || dir == "etc" || dir == "lib" {
			return fmt.Errorf("invalid destination %q for a capture runtime file", f.InstallTo)
		}
		installed = append(installed, f.InstallTo)
	}
	if hasReleasePathCollision(installed) {
		return errors.New("capture runtime destination collision")
	}
	return nil
}

// captureFactoryFiles picks the declared files out of a factory cache. Anything but the declared bytes is refused.
func captureFactoryFiles(files []platforms.CaptureFile, items map[string][]byte) (map[string][]byte, error) {
	picked := make(map[string][]byte, len(files))
	for _, f := range files {
		raw, ok := items[f.Path]
		if !ok {
			return nil, fmt.Errorf("factory cache has no %s: unsupported firmware, or extracted by an older version (repeat with --refresh-cache)", f.Path)
		}
		if hashText(raw) != f.SHA256 {
			return nil, fmt.Errorf("%s is from a firmware this release does not support", f.Path)
		}
		picked[f.Path] = raw
	}
	return picked, nil
}

// ValidateFactoryRuntime checks a release's program against the factory files it is to run with.
func ValidateFactoryRuntime(runtime ReleaseRuntime, files, items map[string][]byte) error {
	if runtime.IsCapture() {
		_, err := captureFactoryFiles(runtime.CaptureFiles, items)
		return err
	}
	return ValidateHelperRuntimeForPaths(files["assets/asp1-child"], items, runtime.LibrarySearch)
}

// validateRuntimeELF checks the native programs of a release.
func validateRuntimeELF(runtime ReleaseRuntime, files map[string][]byte) error {
	if runtime.IsCapture() {
		if _, err := elfNeeded(files[CaptureAsset], false, ""); err != nil {
			return fmt.Errorf("invalid capture provider ELF: %w", err)
		}
		return nil
	}
	if _, err := elfNeeded(files["assets/asp1-child"], false, "/system/bin/linker"); err != nil {
		return fmt.Errorf("invalid helper ELF: %w", err)
	}
	if _, err := elfNeeded(files["assets/external-asp"], false, ""); err != nil {
		return fmt.Errorf("invalid launcher ELF: %w", err)
	}
	return nil
}

// FactoryInstallPath is where a deployed factory file goes, relative to external-asp.
func (p AssetPlan) FactoryInstallPath(name string) string {
	for _, f := range p.Runtime.CaptureFiles {
		if f.Path == name {
			return f.InstallTo
		}
	}
	return "lib/rootfs/" + name
}
