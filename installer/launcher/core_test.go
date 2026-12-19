package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestProfileModes(t *testing.T) {
	input := []string{"APPDATA=personal", "SystemRoot=win", "BlEnDeR_uSeR_sCrIpTs=outside", "BLENDER_SYSTEM_SCRIPTS=outside", "PythonPath=outside", "OCIO=outside"}
	app, profile := t.TempDir(), t.TempDir()
	a, e, err := launchPlan("personal", app, profile, input)
	if err != nil || !reflect.DeepEqual(a, []string{"--disable-autoexec"}) || !reflect.DeepEqual(e, input[:2]) {
		t.Fatalf("personal: %v %v %v", a, e, err)
	}
	a, e, err = launchPlan("isolated", app, profile, input)
	if err != nil || !reflect.DeepEqual(a, []string{"--disable-autoexec", "--offline-mode", "--addons", "swage_studio"}) {
		t.Fatalf("isolated: %v %v", a, err)
	}
	if strings.Contains(strings.Join(e, "\n"), "outside") || !strings.Contains(strings.Join(e, "\n"), "BLENDER_USER_CONFIG="+filepath.Join(profile, "config")) || !strings.Contains(strings.Join(e, "\n"), "BLENDER_USER_SCRIPTS="+filepath.Join(app, "studio-scripts")) {
		t.Fatalf("bad isolated env: %v", e)
	}
	if _, _, err = launchPlan("inherited", app, profile, input); err == nil {
		t.Fatal("unrecognized mode accepted")
	}
}
func TestVersionAndPaths(t *testing.T) {
	for _, version := range []string{"Blender 4.3.2\r\n", "Blender 4.5.0\n", "Blender 5.3.0 (hash ...)"} {
		if _, err := versionOf(version); err != nil {
			t.Fatal(err)
		}
	}
	for _, version := range []string{"Blender 4.2.9", "Blender NO", "fake Blender 5.3.0"} {
		if _, err := versionOf(version); err == nil {
			t.Fatal("accepted", version)
		}
	}
	if _, err := validateBlenderPath("blender.exe"); err == nil {
		t.Fatal("search path must not be consulted")
	}
	f := filepath.Join(t.TempDir(), "blender.exe")
	if err := os.WriteFile(f, []byte("not-executable"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := validateBlenderPath(f); err == nil {
		t.Fatal("non-PE accepted")
	}
}
func TestInstalledPayload(t *testing.T) {
	root := t.TempDir()
	prefix := "studio-scripts/addons/" + addonID + "/"
	m := shipManifest{Version: "0.1.0"}
	for _, name := range []string{prefix + "__init__.py", prefix + "workspace.py", prefix + "studio_ui.py", "swage_studio.zip", "swage_studio-extension.zip", "START-HERE.txt"} {
		dest := filepath.Join(root, filepath.FromSlash(name))
		if e := os.MkdirAll(filepath.Dir(dest), 0700); e != nil {
			t.Fatal(e)
		}
		data := []byte("test " + name)
		if e := os.WriteFile(dest, data, 0600); e != nil {
			t.Fatal(e)
		}
		h := sha256.Sum256(data)
		m.Files = append(m.Files, shippedFile{Path: name, Size: int64(len(data)), SHA: hex.EncodeToString(h[:])})
	}
	jsonbytes, _ := json.Marshal(m)
	if e := os.WriteFile(filepath.Join(root, "editor-payload.json"), jsonbytes, 0600); e != nil {
		t.Fatal(e)
	}
	if e := packageVerified(root); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(root, "START-HERE.txt"), []byte("tamper"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := packageVerified(root); e == nil {
		t.Fatal("tampering missed")
	}
	if _, e := safeInstalledFile(root, "../outside"); e == nil {
		t.Fatal("escape approved")
	}
}
func TestProfileDoesNotUseExistingRedirect(t *testing.T) {
	local, outside := t.TempDir(), t.TempDir()
	path := filepath.Join(local, "Swage Studio")
	if err := os.Symlink(outside, path); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := ensureProfile(local, blenderVersion{4, 3, 2}); err == nil {
		t.Fatal("redirected profile was approved")
	}
	dirs, err := os.ReadDir(outside)
	if err != nil || len(dirs) != 0 {
		t.Fatal("redirected location was touched")
	}
}

func TestInstalledPayloadRejectsNestedRedirects(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	target := filepath.Join(outside, "payload.json")
	if err := os.WriteFile(target, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "redirect.json")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := safeInstalledFile(root, "redirect.json"); err == nil {
		t.Fatal("redirected payload file accepted")
	}
	if err := os.Symlink(outside, filepath.Join(root, "redirect-dir")); err != nil {
		t.Fatal(err)
	}
	if _, err := safeInstalledFile(root, "redirect-dir/payload.json"); err == nil {
		t.Fatal("redirected payload directory accepted")
	}
	// The target file exists under both spellings. Reject a redirect even
	// when it occurs above the nominal installation root.
	if _, err := safeInstalledFile(filepath.Join(root, "redirect-dir"), "payload.json"); err == nil {
		t.Fatal("redirected install root accepted")
	}
	child := filepath.Join(outside, "nested")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(child, "payload.json"), []byte("nested"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := safeInstalledFile(filepath.Join(root, "redirect-dir", "nested"), "payload.json"); err == nil {
		t.Fatal("redirected ancestor above install root accepted")
	}
	direct := filepath.Join(root, "direct")
	if err := os.Mkdir(direct, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(direct, "payload.json"), []byte("direct"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(direct, filepath.Join(root, "internal")); err != nil {
		t.Fatal(err)
	}
	if _, err := safeInstalledFile(root, "internal/payload.json"); err == nil {
		t.Fatal("symlink inside the payload root accepted")
	}
}
