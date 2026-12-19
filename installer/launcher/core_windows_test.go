//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestInstalledPayloadWindowsRootSpelling(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Swage Windows Long Folder With Spaces")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(root, "Windows Long Payload Manifest.json")
	if err := os.WriteFile(f, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Run("ordinary lowercase Windows spelling", func(t *testing.T) {
		rootSpelling := filepath.Join(filepath.Dir(root), strings.ToLower(filepath.Base(root)))
		got, err := safeInstalledFile(rootSpelling, filepath.Base(f))
		want, canonErr := filepath.EvalSymlinks(f)
		if err != nil || canonErr != nil || got != want {
			t.Fatalf("benign Windows path spelling rejected: %q vs %q: %v and %v", got, want, err, canonErr)
		}
	})
	t.Run("existing NTFS short-name alias", func(t *testing.T) {
		alias := shortWindowsPath(t, root)
		want, err := filepath.EvalSymlinks(f)
		if err != nil {
			t.Fatal(err)
		}
		got, err := safeInstalledFile(alias, filepath.Base(f))
		if err != nil || got != want {
			t.Fatalf("short install root %q -> %q, expected %q: %v", alias, got, want, err)
		}
	})
	t.Run("short relative alias is not an exact manifest filename", func(t *testing.T) {
		alias := shortWindowsPath(t, f)
		if strings.EqualFold(filepath.Base(alias), filepath.Base(f)) {
			t.Skip("only an ancestor has an 8.3 alias")
		}
		if _, err := safeInstalledFile(root, filepath.Base(alias)); err == nil {
			t.Fatal("accepted alias as exact relative path")
		}
	})
}

func shortWindowsPath(t *testing.T, path string) string {
	t.Helper()
	path16, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	short16 := make([]uint16, 32768)
	n, err := syscall.GetShortPathName(path16, &short16[0], uint32(len(short16)))
	if err != nil || n == 0 || n >= uint32(len(short16)) {
		t.Skipf("OS did not provide a short path: %v", err)
	}
	short := syscall.UTF16ToString(short16[:n])
	if strings.EqualFold(short, path) {
		t.Skip("8.3 names are disabled on this volume; case and junction checks still run")
	}
	return short
}

func TestInstalledPayloadWindowsJunction(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	target := filepath.Join(outside, "payload.json")
	if err := os.WriteFile(target, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	junction := filepath.Join(root, "junction")
	systemRoot := os.Getenv("SystemRoot")
	if !filepath.IsAbs(systemRoot) {
		t.Fatal("Windows SystemRoot missing")
	}
	// mklink is used solely to create a disposable NTFS test fixture.
	// Refuse cmd expansion metacharacters even though these are generated paths.
	if strings.ContainsAny(junction+outside, "&^%|<>!\"") {
		t.Fatal("unexpected junction fixture path")
	}
	cmd := filepath.Join(systemRoot, "System32", "cmd.exe")
	out, err := exec.Command(cmd, "/d", "/c", "mklink", "/J", junction, outside).CombinedOutput()
	if err != nil {
		t.Fatalf("Windows could not create the disposable NTFS junction: %v: %s", err, out)
	}
	defer os.Remove(junction)
	if _, err := os.Stat(filepath.Join(junction, "payload.json")); err != nil {
		t.Fatalf("junction did not resolve to real test payload: %v", err)
	}
	if _, err := safeInstalledFile(root, "junction/payload.json"); err == nil {
		t.Fatal("accepted a redirected payload directory")
	}
	if _, err := safeInstalledFile(junction, "payload.json"); err == nil {
		t.Fatal("accepted a redirected install root")
	}
	info, err := os.Lstat(junction)
	if err != nil || info.Mode()&(os.ModeSymlink|os.ModeIrregular) == 0 {
		t.Fatalf("expected non-followed junction: %v %v", info, err)
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "{}" {
		t.Fatal("untouched target changed")
	}
}
