package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestDecodeJob(t *testing.T) {
	valid := []string{
		"\ufeff" + `{"operation":"demo","output":"Demo.blend"}`,
		`{"operation":"demo","output":"Demo Scene.blend"}`,
		`{"operation":"inspect","input":"My Scene/final.blend"}`,
		`{"operation":"export","input":"My Scene/final.blend","output":"Models/final.GLB"}`,
		`{"operation":"build","output":"Build.blend","parts":[{"kind":"box","size":[1,1,1]}]}`,
		`{"operation":"render","input":"My Scene/final.blend","output":"Views/final.PNG","width":800,"height":600,"samples":32}`,
		`{"operation":"render","input":"My Scene/final.blend","output":"Views/default.png"}`,
	}
	for _, s := range valid {
		if _, err := decodeJob(strings.NewReader(s)); err != nil {
			t.Errorf("valid %s: %v", s, err)
		}
	}
	invalid := []string{
		`{"operation":"python","input":"script.py"}`,
		`{"operation":"inspect","input":"../external.blend"}`,
		`{"operation":"inspect","input":"Folder\\..\\bad.blend"}`,
		`{"operation":"inspect","input":"C:\\external.blend"}`,
		`{"operation":"inspect","input":"\\\\server\\share\\external.blend"}`,
		`{"operation":"inspect","input":"/external.blend"}`,
		`{"operation":"demo","output":"out.blend:alternate"}`,
		`{"operation":"demo","output":"scene.blend","python":"anything"}`,
		`{"operation":"demo","output":"scene.blend"} {}`,
		`{"operation":"build","output":"outside.glb","parts":[]}`,
		`{"operation":"render","input":"../external.blend","output":"View.png"}`,
		`{"operation":"render","input":"Scene.blend","output":"View.jpg"}`,
		`{"operation":"render","input":"Scene.blend","output":"View.png","samples":2.5}`,
		`{"operation":"render","input":"Scene.blend","output":"View.png","preset":"roblox"}`,
		`{"operation":"inspect","input":"Scene.blend","samples":32}`,
		`[]`, `null`, `{`,
	}
	for _, s := range invalid {
		if _, err := decodeJob(strings.NewReader(s)); err == nil {
			t.Errorf("invalid passed: %s", s)
		}
	}
}

func TestBudgetOptions(t *testing.T) {
	for _, tc := range []struct {
		mode          int
		input, expect string
	}{
		{0, "9000", `{"operation":"demo","output":"Scene.blend"}`},
		{1, "9000", `{"operation":"demo","output":"Scene.blend","preset":"roblox"}`},
		{2, "9000", `{"operation":"demo","output":"Scene.blend","triangle_limit":9000}`},
		{2, "", ""},
		{2, "0", ""},
		{2, "-7", ""},
		{2, "7.1", ""},
		{2, "10000001", ""},
		{2, "9223372036854775808", ""},
	} {
		j := jobSpec{Operation: "demo", Output: "Scene.blend"}
		err := j.quickBudget(tc.mode, tc.input)
		if tc.expect == "" {
			if err == nil {
				t.Errorf("bad custom limit %q passed", tc.input)
			}
			continue
		}
		b, e := json.Marshal(j)
		if err != nil || e != nil || string(b) != tc.expect {
			t.Errorf("budget payload: got %q err %v %v, expected %s", b, err, e, tc.expect)
		}
	}
	for _, s := range []string{
		`{"operation":"inspect","input":"in.blend","preset":"different"}`,
		`{"operation":"inspect","input":"in.blend","triangle_limit":0}`,
		`{"operation":"inspect","input":"in.blend","triangle_limit":-1}`,
		`{"operation":"inspect","input":"in.blend","triangle_limit":1.5}`,
		`{"operation":"inspect","input":"in.blend","triangle_limit":"2"}`,
		`{"operation":"inspect","input":"in.blend","preset":"roblox","triangle_limit":100}`,
		`{"operation":"build","output":"out.blend","parts":[],"preset":"roblox","triangle_limit":100}`,
	} {
		if _, err := decodeJob(strings.NewReader(s)); err == nil {
			t.Errorf("invalid budget passed: %s", s)
		}
	}
}

func TestRunJobPickerAcceptsLatheWithoutRewriting(t *testing.T) {
	work := t.TempDir()
	plan := []byte(`{"operation":"build","output":"lens.blend","triangle_limit":384,"parts":[{"kind":"lathe","profile":[[0,0],[1,0],[1,1],[0,1]],"closed":false,"segments":48}]}`)
	p := filepath.Join(work, "lens plan.json")
	if err := os.WriteFile(p, plan, 0600); err != nil {
		t.Fatal(err)
	}
	j, err := readWorkspaceJob(work, p)
	if err != nil || j.Operation != "build" || j.Preset != "" || j.TriangleLimit == nil || *j.TriangleLimit != 384 {
		t.Fatalf("plan: %+v  %v", j, err)
	}
	current, err := os.ReadFile(p)
	if err != nil || !bytes.Equal(plan, current) {
		t.Fatalf("selected plan changed: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "lens plan.json")
	if err = os.WriteFile(outside, plan, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = readWorkspaceJob(work, outside); err == nil {
		t.Fatal("outside plan should not be accepted in the GUI")
	}
}

func TestTemplateRecipePassThrough(t *testing.T) {
	work := t.TempDir()
	path := filepath.Join(work, "template recipe.json")
	plan := []byte(`{"operation":"build","output":"yoke.blend","preset":"roblox","templates":{"part":{"kind":"box","size":[1,2,3]}},"parts":[{"use":"part","name":"Yoke","pos":[0,1,2],"rotation":[0,20,0]}]}`)
	if err := os.WriteFile(path, plan, 0600); err != nil {
		t.Fatal(err)
	}
	job, err := readWorkspaceJob(work, path)
	if err != nil || job.Operation != "build" || job.Output != "yoke.blend" || job.Preset != "roblox" {
		t.Fatalf("template plan rejected: %+v, %v", job, err)
	}
	readback, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(readback, plan) {
		t.Fatalf("template plan rewritten: %v", err)
	}
	notBuild := `{"operation":"inspect","input":"yoke.blend","templates":{}}`
	if _, err := decodeJob(strings.NewReader(notBuild)); err == nil {
		t.Fatalf("templates should be build-only")
	}
	var stdout, stderr bytes.Buffer
	if code := cli([]string{"help"}, &stdout, &stderr); code != 0 ||
		!strings.HasPrefix(stdout.String(), appName+" "+appVersion+"\n") ||
		!strings.Contains(stdout.String(), "Optional build templates") || stderr.Len() != 0 {
		t.Fatalf("help metadata incorrect: %d %s %s", code, stdout.String(), stderr.String())
	}
}

func TestFixedArguments(t *testing.T) {
	a := blenderArgs(`C:\System Temp\job.py`, `D:\Project Folder\作業.json`)
	want := []string{"--background", "--factory-startup", "--disable-autoexec", "--python-exit-code", "1", "--python", `C:\System Temp\job.py`, "--", `D:\Project Folder\作業.json`}
	if !reflect.DeepEqual(a, want) {
		t.Fatalf("arguments changed: %#v", a)
	}
}

func TestProjectScope(t *testing.T) {
	ws := t.TempDir()
	out := filepath.Join(t.TempDir(), "outside.blend")
	project := filepath.Join(ws, "my scene.blend")
	for _, p := range []string{out, project} {
		if err := os.WriteFile(p, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if rel, err := relativeProject(ws, project); err != nil || rel != "my scene.blend" {
		t.Fatalf("valid: %s %v", rel, err)
	}
	if _, err := relativeProject(ws, out); err == nil {
		t.Fatal("accepted outside workspace")
	}
	link := filepath.Join(ws, "link.blend")
	if err := os.Symlink(out, link); err == nil {
		if _, err := relativeProject(ws, link); err == nil {
			t.Fatal("accepted outside symlink")
		}
	}
}

func TestSubprocess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake Blender test uses a local POSIX shell fixture")
	}
	jobRoot := filepath.Join(t.TempDir(), "Scène with spaces")
	if err := os.Mkdir(jobRoot, 0700); err != nil {
		t.Fatal(err)
	}
	path, clean, err := makeJob(jobRoot, jobSpec{Operation: "demo", Output: "New Scene.blend", Preset: "roblox"})
	if err != nil {
		t.Fatal(err)
	}
	defer clean()
	blender := filepath.Join(jobRoot, "blender")
	const fake = `#!/bin/sh
set -eu
test "$#" = 9
test "$1" = --background
test "$2" = --factory-startup
test "$3" = --disable-autoexec
test "$4" = --python-exit-code
test "$5" = 1
test "$6" = --python
test -s "$7"
test ! -e "$PWD/job.py"
test "$8" = --
test -f "$9"
test "${9%/*}" = "$PWD"
grep -F '"preset":"roblox"' "$9" >/dev/null
printf 'BLENDER_AGENT_RESULT {"ok":true,"operation":"demo"}\n'
`
	for name, tc := range map[string]struct {
		payload string
		want    string
	}{
		"success":         {`{"ok":true,"operation":"demo"}`, ""},
		"missing-success": {`{"operation":"demo"}`, "did not report success"},
		"false":           {`{"ok":false,"operation":"demo"}`, "did not report success"},
		"wrong-operation": {`{"ok":true,"operation":"build"}`, "does not match"},
		"wrong-type":      {`{"ok":"true","operation":"demo"}`, "invalid Blender worker result"},
	} {
		t.Run(name, func(t *testing.T) {
			body := strings.Replace(fake, `{"ok":true,"operation":"demo"}`, tc.payload, 1)
			if err = os.WriteFile(blender, []byte(body), 0700); err != nil {
				t.Fatal(err)
			}
			var log bytes.Buffer
			res, err := runJob(context.Background(), blender, path, &log)
			if tc.want == "" && (err != nil || !strings.Contains(string(res), `"ok":true`)) {
				t.Fatalf("subprocess: %s %v + %q", res, err, log.String())
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("wanted %q: result %s; err %v + %q", tc.want, res, err, log.String())
			}
		})
	}
}

// Blender is killed while it owns a partial stage file. The launcher must
// remove only its private staging and leave the source and final path alone.
func TestRenderCancellationCleansOwnedStage(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake Blender fixture uses a local POSIX shell")
	}
	work := t.TempDir()
	recipe := filepath.Join(work, "render.json")
	source := filepath.Join(work, "Source.blend")
	blender := filepath.Join(work, "blender")
	const fixture = `#!/bin/sh
set -eu
test -d "$SWAGE_RENDER_STAGE"
printf partial > "$SWAGE_RENDER_STAGE/preview.png"
exec sleep 30
`
	for file, payload := range map[string]string{
		recipe:  `{"operation":"render","input":"Source.blend","output":"Latest.png"}`,
		source:  "trusted local mock scene",
		blender: fixture,
	} {
		if err := os.WriteFile(file, []byte(payload), 0700); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := runJob(ctx, blender, recipe, nil); done <- err }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if hits, _ := filepath.Glob(filepath.Join(work, ".swage-render-*", "preview.png")); len(hits) == 1 {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("worker never wrote partial staging: %v", <-done)
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != context.Canceled {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if files, err := os.ReadDir(work); err != nil || len(files) != 3 {
		t.Fatalf("staging was not isolated and cleaned: %v %v", files, err)
	}
	got, err := os.ReadFile(source)
	if err != nil || string(got) != "trusted local mock scene" {
		t.Fatalf("source touched: %q %v", got, err)
	}
}
