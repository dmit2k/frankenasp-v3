package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dmit2k/frankenasp-v3/internal/asp"
	"github.com/dmit2k/frankenasp-v3/platforms"
)

// The whole life of a capture runtime: install, check, update, rollback and uninstall, as in
// TestProductionLifecycleDisposable.
func TestCaptureRuntimeLifecycle(t *testing.T) {
	oldDestination, oldChown, oldLchown, oldOwner, oldRoot := destination, runtimeChown, runtimeLchown, runtimeOwnerUID, runtimeIsRoot
	oldDiscovery, oldScan, oldMark := discoverMiccal, scanActivity, captureMark
	t.Cleanup(func() {
		destination, runtimeChown, runtimeLchown, runtimeOwnerUID, runtimeIsRoot = oldDestination, oldChown, oldLchown, oldOwner, oldRoot
		discoverMiccal, scanActivity, captureMark = oldDiscovery, oldScan, oldMark
	})
	destination = filepath.Join(t.TempDir(), "external-asp")
	runtimeOwnerUID = uint32(os.Geteuid())
	runtimeIsRoot = func() bool { return true }
	runtimeChown = func(string, int, int) error { return nil }
	runtimeLchown = runtimeChown
	discoverMiccal = func() ([]int, error) { t.Error("calibration was looked for"); return nil, nil }
	scanActivity = func([]string) (activity, error) { return activity{}, nil }
	captureMark = filepath.Join(t.TempDir(), "used")
	m := newMeter()
	m.Out = io.Discard
	defer m.Close()

	items := map[string][]byte{"vendor/lib/modules/card.ko": []byte("driver"), "vendor/lib/libasp.so": []byte("not needed")}
	plan := func(variant byte) asp.AssetPlan {
		t.Helper()
		program := integrationARM32(false)
		program[230] = variant
		release, err := asp.PackV4(asp.V4Package{
			Platform: "9_dsp", Version: "3.7.test", Installer: integrationARM32(false), License: []byte("license"), Capture: program,
			Runtime: asp.ReleaseRuntime{VendorModes: []string{"bundled"}, CaptureFiles: []platforms.CaptureFile{
				{Path: "vendor/lib/modules/card.ko", SHA256: hashString("driver"), InstallTo: "dsp/card.ko"},
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return asp.AssetPlan{Schema: release.Schema, Platform: release.Platform, Runtime: release.Runtime, Files: release.Files, Installed: release.Installed}
	}
	run := func(p asp.AssetPlan, update bool) (map[string]any, error) {
		return installOrUpdatePlan(p, items, "cache-v2", "bundled", update, false, false, m)
	}
	matches := func(p asp.AssetPlan) bool {
		t.Helper()
		prepared, err := asp.PrepareFactoryDeployment(p, items, "bundled")
		if err != nil {
			t.Fatal(err)
		}
		cmp, err := compareInstalledWithPlan(p, prepared, "bundled", destination, []int{})
		if err != nil {
			t.Fatal(err)
		}
		return cmp.Matching
	}
	first, second := plan(1), plan(2)

	if r, err := run(first, false); err != nil || r["changed"] != true {
		t.Fatalf("install: %v, %v", r, err)
	}
	var tree []string
	_ = filepath.Walk(destination, func(p string, st os.FileInfo, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(destination, p)
		want := os.FileMode(0o600)
		if st.IsDir() {
			want = 0o700
		} else {
			tree = append(tree, rel)
			if rel == asp.CaptureInstallTo {
				want = 0o500
			}
		}
		if st.Mode().Perm() != want {
			t.Errorf("%s is %o", rel, st.Mode().Perm())
		}
		return nil
	})
	if want := []string{"bin/external-capture", "dsp/card.ko", "etc/installer-receipt.json", "etc/launcher.profile"}; !slices.Equal(tree, want) {
		t.Errorf("installed %q", tree)
	}
	if installedVersion()["installed"] != true || !matches(first) || matches(second) {
		t.Error("the installation is not recognized as the first release's")
	}
	receipt := filepath.Join(destination, "etc/installer-receipt.json")
	if err := os.Rename(receipt, receipt+".away"); err != nil {
		t.Fatal(err)
	}
	if validateManaged(destination) == nil {
		t.Error("a copy without a receipt passes for the installer's")
	}
	if err := os.Rename(receipt+".away", receipt); err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(destination, "dsp/other.ko")
	if err := os.WriteFile(extra, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if matches(first) {
		t.Error("a foreign file in the DSP's directory was not seen")
	}
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(captureMark, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := run(second, true); err == nil || !strings.Contains(err.Error(), "Built-in") {
		t.Errorf("update while TECHO5 uses it: %v", err)
	}
	if _, err := uninstallAll(false, true, m); err == nil || !matches(first) {
		t.Errorf("uninstall while TECHO5 uses it: %v", err)
	}
	if err := os.Remove(captureMark); err != nil {
		t.Fatal(err)
	}
	// Another TECHO5 may have no such mark, but the provider still runs.
	scanActivity = func([]string) (activity, error) {
		return activity{helpers: []processProof{{pid: 1, role: captureProcess}}}, nil
	}
	if _, err := run(second, true); err == nil || !strings.Contains(err.Error(), "Built-in") || !matches(first) {
		t.Errorf("update while the provider runs: %v", err)
	}
	scanActivity = func([]string) (activity, error) { return activity{}, nil }

	if r, err := run(first, true); err != nil || r["changed"] == true {
		t.Errorf("update to the same: %v, %v", r, err)
	}
	if r, err := run(second, true); err != nil || r["changed"] != true || !matches(second) || len(backupArchives()) != 1 {
		t.Fatalf("update: %v, %v", r, err)
	}
	saved := filepath.Base(knownGenerations()[0])
	if err := os.WriteFile(captureMark, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rollbackGeneration(saved, false, m); err == nil || !matches(second) {
		t.Errorf("rollback while TECHO5 uses it: %v", err)
	}
	if err := os.Remove(captureMark); err != nil {
		t.Fatal(err)
	}
	// The provider starts only after the first looks, so the last one before the change has to see it.
	for name, change := range map[string]func() error{
		"rollback":  func() error { _, err := rollbackGeneration(saved, false, m); return err },
		"update":    func() error { _, err := run(first, true); return err },
		"uninstall": func() error { _, err := uninstallAll(false, false, m); return err },
	} {
		looks := 0
		scanActivity = func([]string) (activity, error) {
			if looks++; looks > 3 {
				return activity{helpers: []processProof{{pid: 1, role: captureProcess}}}, nil
			}
			return activity{}, nil
		}
		if err := change(); err == nil || !strings.Contains(err.Error(), "Built-in") || !matches(second) {
			t.Errorf("%s with a provider started meanwhile: %v", name, err)
		}
	}
	scanActivity = func([]string) (activity, error) { return activity{}, nil }
	if r, err := rollbackGeneration(saved, false, m); err != nil || !matches(first) || r["capture"] != true {
		t.Fatalf("rollback: %v, %v", r, err)
	}
	if _, err := uninstallAll(true, false, m); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(destination); !os.IsNotExist(err) || len(knownGenerations()) != 0 {
		t.Error("something is left after uninstall")
	}
}

// A provider that starts after the first look must stop the removal too.
func TestCaptureProviderStartedMeanwhile(t *testing.T) {
	oldScan, oldMark := scanActivity, captureMark
	t.Cleanup(func() { scanActivity, captureMark = oldScan, oldMark })
	captureMark = filepath.Join(t.TempDir(), "used")
	root := t.TempDir()
	put := func(name string) {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	scanActivity = func([]string) (activity, error) { return activity{}, nil }
	put(asp.CaptureInstallTo)
	if err := requireCaptureReleased([]string{root}); err != nil {
		t.Error(err)
	}
	if err := os.WriteFile(captureMark, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := requireCaptureReleased([]string{root}); err == nil {
		t.Error("the mark was not seen")
	}
	put("bin/external-asp") // TECHO5 uses the provider beside a launcher too
	if err := requireCaptureReleased([]string{root}); err == nil {
		t.Error("the mark was not seen beside a launcher")
	}
	if err := os.Remove(filepath.Join(root, asp.CaptureInstallTo)); err != nil {
		t.Fatal(err)
	}
	if err := requireCaptureReleased([]string{root}); err != nil { // no provider: the mark is none of its business
		t.Error(err)
	}
}

func TestStopVerifiedHelpersLeavesACaptureProvider(t *testing.T) {
	old := scanActivity
	t.Cleanup(func() { scanActivity = old })
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	helper, err := processInfo(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	helper.role = "launcher"
	provider := helper
	provider.role = captureProcess
	scanActivity = func([]string) (activity, error) { return activity{helpers: []processProof{helper, provider}}, nil }
	if err := stopVerifiedHelpers(nil, &progressMeter{Out: io.Discard, Done: make(chan struct{})}); !errors.Is(err, errCaptureInUse) {
		t.Errorf("got %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	var state syscall.WaitStatus
	if pid, err := syscall.Wait4(cmd.Process.Pid, &state, syscall.WNOHANG, nil); pid != 0 || err != nil {
		t.Errorf("something was signalled: %v %v", state, err)
	}
}

// TestCaptureStandIn is not a test: the next one runs a copy of this binary as the provider, which ends with its input.
func TestCaptureStandIn(t *testing.T) {
	if os.Getenv("CAPTURE_STAND_IN") == "" {
		t.Skip("only for TestScanFindsARunningCaptureProvider")
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
}

func TestScanFindsARunningCaptureProvider(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("reading other processes' descriptors needs root")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	p := filepath.Join(root, asp.CaptureInstallTo)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, program, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(p, "-test.run=^TestCaptureStandIn$")
	cmd.Env = append(os.Environ(), "CAPTURE_STAND_IN=1")
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = input.Close(); _ = cmd.Wait() }()
	found, err := scanNativeActivity([]string{root})
	if err != nil {
		t.Fatal(err)
	}
	if len(found.helpers) != 1 || found.helpers[0].pid != cmd.Process.Pid || found.helpers[0].role != captureProcess {
		t.Errorf("found %+v", found.helpers)
	}
}

func TestCaptureInstallSaysWhatIsNext(t *testing.T) {
	for capture, want := range map[bool]bool{true: true, false: false} {
		var install, rollback strings.Builder
		printInstallResult(&install, map[string]any{"result": map[string]any{"action": "install", "changed": true, "capture": capture}})
		printMutation(&rollback, "rollback", map[string]any{"capture": capture})
		if strings.Contains(install.String(), captureNext) != want || strings.Contains(rollback.String(), captureNext) != want {
			t.Errorf("capture %v: %s%s", capture, &install, &rollback)
		}
	}
}
