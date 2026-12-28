package asp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmit2k/frankenasp-v3/platforms"
)

const testDriver, testMixer = "vendor/lib/modules/voice_dsp_card.ko", "vendor/etc/mixer_paths.xml"

func capturePackage() V4Package {
	return V4Package{
		Platform: "9_dsp", Version: "3.7.test", Installer: syntheticARMExecutable(false), License: []byte("license"),
		Capture: syntheticARMExecutable(false),
		Runtime: ReleaseRuntime{VendorModes: []string{"bundled"}, CaptureFiles: []platforms.CaptureFile{
			{Path: testDriver, SHA256: hashString("driver"), InstallTo: "dsp/voice_dsp_card.ko"},
			{Path: testMixer, SHA256: hashString("mixer"), InstallTo: "dsp/mixer_paths.xml"},
		}},
	}
}

func TestCaptureReleaseRoundTrip(t *testing.T) {
	v, err := PackV4(capturePackage())
	if err != nil {
		t.Fatal(err)
	}
	if !v.Runtime.IsCapture() || len(v.Installed) != 1 || v.Installed[0].InstallTo != CaptureInstallTo {
		t.Fatalf("installs %+v", v.Installed)
	}
	dir := filepath.Join(t.TempDir(), "assets")
	writeReleasePlanAssets(t, dir, v)
	plan, err := LoadAssets(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := plan.FactoryInstallPath(testDriver); got != "dsp/voice_dsp_card.ko" {
		t.Errorf("the driver goes to %q", got)
	}
	items := map[string][]byte{testDriver: []byte("driver"), testMixer: []byte("mixer"), "vendor/lib/libasp.so": []byte("not needed")}
	got, err := PrepareFactoryDeployment(plan, items, "bundled")
	if err != nil || len(got) != 2 {
		t.Fatalf("deploys %d files, %v", len(got), err)
	}
	if err := ValidateFactoryRuntime(plan.Runtime, plan.Files, items); err != nil {
		t.Fatal(err)
	}
	items[testMixer] = []byte("another firmware's")
	if err := ValidateFactoryRuntime(plan.Runtime, plan.Files, items); err == nil || !strings.Contains(err.Error(), "does not support") {
		t.Errorf("another firmware's file: %v", err)
	}
	delete(items, testMixer)
	if err := ValidateFactoryRuntime(plan.Runtime, plan.Files, items); err == nil || !strings.Contains(err.Error(), "--refresh-cache") {
		t.Errorf("a cache without the file: %v", err)
	}
}

func TestCaptureReleaseRefusals(t *testing.T) {
	for name, change := range map[string]func(*V4Package){
		"a launcher too": func(p *V4Package) { p.Launcher = syntheticARMExecutable(false) },
		"data too": func(p *V4Package) {
			p.Data = []ReleaseResource{{Path: "assets/x", InstallTo: "lib/rootfs/factory/x", Bytes: []byte("x")}}
		},
		"no program":             func(p *V4Package) { p.Capture = nil },
		"a Bionic program":       func(p *V4Package) { p.Capture = syntheticARMExecutable(true) },
		"live vendor":            func(p *V4Package) { p.Runtime.VendorModes = []string{"bundled", "live"} },
		"library search":         func(p *V4Package) { p.Runtime.LibrarySearch = []string{"system/lib"} },
		"no hash":                func(p *V4Package) { p.Runtime.CaptureFiles[0].SHA256 = "" },
		"the same file twice":    func(p *V4Package) { p.Runtime.CaptureFiles[1].Path = testDriver },
		"the same place twice":   func(p *V4Package) { p.Runtime.CaptureFiles[1].InstallTo = "dsp/voice_dsp_card.ko" },
		"a source outside":       func(p *V4Package) { p.Runtime.CaptureFiles[0].Path = "data/x" },
		"a climbing source":      func(p *V4Package) { p.Runtime.CaptureFiles[0].Path = "vendor/../x" },
		"over the program":       func(p *V4Package) { p.Runtime.CaptureFiles[0].InstallTo = CaptureInstallTo },
		"into etc":               func(p *V4Package) { p.Runtime.CaptureFiles[0].InstallTo = "etc/installer-receipt.json" },
		"into bin":               func(p *V4Package) { p.Runtime.CaptureFiles[0].InstallTo = "bin/other" },
		"into lib":               func(p *V4Package) { p.Runtime.CaptureFiles[0].InstallTo = "lib/rootfs/x" },
		"into the top directory": func(p *V4Package) { p.Runtime.CaptureFiles[0].InstallTo = "voice_dsp_card.ko" },
		"a program, no files": func(p *V4Package) {
			p.Runtime = ReleaseRuntime{VendorModes: []string{"bundled"}, LibrarySearch: []string{"system/lib"}}
		},
	} {
		p := capturePackage()
		change(&p)
		if _, err := PackV4(p); err == nil {
			t.Errorf("%s: packed", name)
		}
	}
}

func TestExtractionTakesTheDSPFrontEnd(t *testing.T) {
	system := t.TempDir()
	put := func(name string, data []byte) {
		t.Helper()
		p := filepath.Join(system, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	extract := func() map[string][]byte {
		t.Helper()
		c := newCollector(&otaSources{system: testRoot{system}, vendor: testRoot{filepath.Join(system, "vendor")}})
		if err := c.closure(); err != nil {
			t.Fatal(err)
		}
		return c.items
	}
	put("lib/libasp.so", runtimeELF(t, true, false))
	put(testMixer, []byte("mixer"))
	if got := extract(); len(got) != 1 {
		t.Errorf("without the DSP's sound card: %d files", len(got))
	}
	put(testDriver, []byte("driver"))
	if got := extract(); len(got) != 3 || string(got[testDriver]) != "driver" || string(got[testMixer]) != "mixer" {
		t.Errorf("with it: %d files", len(got))
	}
}
