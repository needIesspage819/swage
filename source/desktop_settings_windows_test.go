package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func settingsFixture(t *testing.T) (string, string, string) {
	t.Helper()
	root := t.TempDir()
	blenderDir := filepath.Join(root, "Blender ñ 1")
	workspace := filepath.Join(root, "Workspace ñ 1")
	for _, d := range []string{blenderDir, workspace} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	blender := filepath.Join(blenderDir, "blender.exe")
	if err := os.WriteFile(blender, []byte("fixture; not executed"), 0600); err != nil {
		t.Fatal(err)
	}
	return root, blender, workspace
}

func TestSettingsStartupIsReadOnly(t *testing.T) {
	root := t.TempDir()
	if _, ok := readDeskSettings(root); ok {
		t.Fatal("fresh startup must default to no remember")
	}
	if _, err := os.Lstat(filepath.Join(root, "Swage")); !os.IsNotExist(err) {
		t.Fatalf("startup wrote or changed the config directory: %v", err)
	}
	if err := saveDeskSettings(root, deskSettings{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, "Swage")); !os.IsNotExist(err) {
		t.Fatalf("opt-in without paths must not write: %v", err)
	}
}

func TestSettingsRoundTripAndClear(t *testing.T) {
	root, b, workspace := settingsFixture(t)
	if err := saveDeskSettings(root, deskSettings{Blender: b, Workspace: workspace}); err != nil {
		t.Fatal(err)
	}
	saved, ok := readDeskSettings(root)
	if !ok || saved.Version != 1 || saved.Blender != b || saved.Workspace != workspace {
		t.Fatalf("got %+v, %v", saved, ok)
	}
	if first, second := applyDeskSettings("active Blender", "", saved); first != "active Blender" || second != workspace {
		t.Fatal("active Blender path was overwritten")
	}
	if first, second := applyDeskSettings("", "active workspace", saved); first != b || second != "active workspace" {
		t.Fatal("active workspace was overwritten")
	}
	path, _ := checkedSettingsPath(root, false)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]json.RawMessage
	if err = json.Unmarshal(data, &keys); err != nil || len(keys) != 3 {
		t.Fatalf("unexpected persisted fields: %v %s", err, data)
	}
	if err = saveDeskSettings(root, deskSettings{Blender: b, Workspace: root}); err != nil {
		t.Fatalf("update: %v", err)
	}
	next, ok := readDeskSettings(root)
	if !ok || next.Workspace != root {
		t.Fatalf("update was not stored: %+v", next)
	}
	files, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(files) != 1 {
		t.Fatal("an update left a temporary file")
	}
	if err = clearDeskSettings(root); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if _, err = os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("uncheck did not clear local preference: %v", err)
	}
	for _, p := range []string{b, workspace} {
		if _, err = os.Stat(p); err != nil {
			t.Fatalf("uncheck affected original file/folder %s: %v", p, err)
		}
	}
}

func TestSettingsInvalidPathsAndCorruptBytes(t *testing.T) {
	root, b, workspace := settingsFixture(t)
	path, err := checkedSettingsPath(root, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		saved        deskSettings
		wantB, wantW string
	}{
		{deskSettings{Version: 1, Blender: b, Workspace: filepath.Join(workspace, "moved")}, b, ""},
		{deskSettings{Version: 1, Blender: filepath.Join(root, "missing.exe"), Workspace: workspace}, "", workspace},
	} {
		body, _ := json.Marshal(tc.saved)
		if err = os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
		read, ok := readDeskSettings(root)
		if !ok || read.Blender != tc.wantB || read.Workspace != tc.wantW {
			t.Fatalf("invalid path was retained: %+v", read)
		}
		same, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(same, body) {
			t.Fatal("startup wrote settings")
		}
	}
	for _, blob := range [][]byte{[]byte("{"), []byte(`{"version":2}`), bytes.Repeat([]byte("x"), deskSettingsLimit+1)} {
		if err = os.WriteFile(path, blob, 0600); err != nil {
			t.Fatal(err)
		}
		if _, ok := readDeskSettings(root); ok {
			t.Fatalf("accepted corrupt/unknown settings of size %v", len(blob))
		}
	}
}

func TestSettingsDoNotFollowRedirectedFile(t *testing.T) {
	root, b, workspace := settingsFixture(t)
	path, err := checkedSettingsPath(root, true)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "external.json")
	original := []byte(`{"version":1,"blender":"never read this"}`)
	if err = os.WriteFile(target, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(target, path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, ok := readDeskSettings(root); ok {
		t.Fatal("symbolic config read")
	}
	if err = saveDeskSettings(root, deskSettings{Blender: b, Workspace: workspace}); err == nil {
		t.Fatal("symbolic config replaced")
	}
	if err = clearDeskSettings(root); err == nil {
		t.Fatal("symbolic config removed")
	}
	left, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(left, original) {
		t.Fatalf("external file changed: %v", err)
	}
}
