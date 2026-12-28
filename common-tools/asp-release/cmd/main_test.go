package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlatformReleaseContractStrictIdentityAndRequiredResources(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"installer", "launcher", "child", "LICENSE"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("test fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	contract := filepath.Join(dir, "contract.json")
	params := []string{
		"--platform", "9_test-model", "--version", "3.6",
		"--launcher", filepath.Join(dir, "launcher"),
		"--child", filepath.Join(dir, "child"),
		"--installer", filepath.Join(dir, "installer"),
		"--license", filepath.Join(dir, "LICENSE"),
		"--out-dir", dir,
		"--contract", contract,
	}
	write := func(contents string) {
		t.Helper()
		if err := os.WriteFile(contract, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"platform":"wrong-model","runtime":{"vendor_modes":["bundled"],"library_search":["system/lib"]}}`)
	if err := run(params); err == nil || !strings.Contains(err.Error(), "identity mismatch") {
		t.Fatalf("foreign platform contract accepted: %v", err)
	}
	write(`{"platform":"9_test-model","platform":"9_test-model","runtime":{"vendor_modes":["bundled"],"library_search":["system/lib"]}}`)
	if err := run(params); err == nil || !strings.Contains(err.Error(), "duplicate JSON key") {
		t.Fatalf("duplicate contract field accepted: %v", err)
	}
	write(`{"platform":"9_test-model","runtime":{"vendor_modes":["bundled"],"library_search":["system/lib"]},"required_data":[{"path":"assets/resource","install_to":"lib/rootfs/factory/resource"}]}`)
	if err := run(params); err == nil || !strings.Contains(err.Error(), "missing required platform release data") {
		t.Fatalf("required platform-owned resource ignored: %v", err)
	}
}

func TestCaptureContractNeedsCaptureAlone(t *testing.T) {
	dir := t.TempDir()
	file := func(name, contents string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	program := file("program", "test fixture")
	capture := file("capture.json", `{"platform":"9_dsp","runtime":{"vendor_modes":["bundled"],"capture_files":[{"path":"vendor/lib/x.ko","sha256":"`+strings.Repeat("a", 64)+`","install_to":"dsp/x.ko"}]}}`)
	helper := file("helper.json", `{"platform":"9_dsp","runtime":{"vendor_modes":["bundled"],"library_search":["system/lib"]}}`)
	for _, c := range []struct {
		contract string
		programs []string
		ok       bool
	}{
		{capture, []string{"--capture", program}, true},
		{capture, []string{"--launcher", program, "--child", program}, false},
		{capture, []string{"--capture", program, "--launcher", program, "--child", program}, false},
		{capture, nil, false},
		{helper, []string{"--launcher", program, "--child", program}, true},
		{helper, []string{"--launcher", program}, false},
		{helper, []string{"--capture", program}, false},
		{helper, nil, false},
	} {
		err := run(append([]string{"--platform", "9_dsp", "--version", "3.7", "--installer", program, "--license", program,
			"--out-dir", dir, "--contract", c.contract}, c.programs...))
		// The fixture is no program, so where the arguments fit, packing fails on that instead.
		if refused := err != nil && strings.Contains(err.Error(), "needs --capture alone"); err == nil || refused == c.ok {
			t.Errorf("%s with %q: %v", filepath.Base(c.contract), c.programs, err)
		}
	}
}
