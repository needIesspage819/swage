package main

import (
	"context"
	"crypto/sha256"
	"debug/pe"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const addonID = "swage_studio"
const maxFile = 8 * 1024 * 1024

var versionLine = regexp.MustCompile(`(?m)^Blender ([0-9]{1,2})\.([0-9]{1,2})\.([0-9]{1,3})([ \r\n]|$)`)

type blenderVersion struct{ Major, Minor, Patch int }

func versionOf(text string) (blenderVersion, error) {
	m := versionLine.FindStringSubmatch(text)
	if m == nil {
		return blenderVersion{}, fmt.Errorf("the selected program did not identify itself as Blender")
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	patch, _ := strconv.Atoi(m[3])
	if major < 4 || major == 4 && minor < 3 {
		return blenderVersion{}, fmt.Errorf("Blender 4.3 or later is required")
	}
	return blenderVersion{major, minor, patch}, nil
}

func validateBlenderPath(path string) (string, error) {
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Base(path), "blender.exe") {
		return "", fmt.Errorf("select an absolute path to the official blender.exe")
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return "", fmt.Errorf("Blender must be a regular executable file")
	}
	meta, err := pe.NewFile(f)
	if err != nil {
		return "", fmt.Errorf("Blender is not a readable Windows executable")
	}
	defer meta.Close()
	if meta.FileHeader.Machine != pe.IMAGE_FILE_MACHINE_AMD64 || meta.FileHeader.Characteristics&pe.IMAGE_FILE_DLL != 0 {
		return "", fmt.Errorf("select a 64-bit x86 Blender executable")
	}
	if _, ok := meta.OptionalHeader.(*pe.OptionalHeader64); !ok {
		return "", fmt.Errorf("expected a 64-bit Windows program")
	}
	return path, nil
}

func basicEnv(from []string) []string {
	out := make([]string, 0, len(from))
	for _, v := range from {
		key, _, found := strings.Cut(v, "=")
		if !found || key == "" {
			continue
		}
		up := strings.ToUpper(key)
		if strings.HasPrefix(up, "BLENDER_") || strings.HasPrefix(up, "PYTHON") || up == "OCIO" {
			continue
		}
		out = append(out, v)
	}
	return out
}

func checkBlender(path string) (string, blenderVersion, error) {
	safe, err := validateBlenderPath(path)
	if err != nil {
		return "", blenderVersion{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, safe, "--version")
	cmd.Dir = filepath.Dir(safe)
	cmd.Env = basicEnv(os.Environ())
	hideProbe(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", blenderVersion{}, fmt.Errorf("could not verify the selected Blender version: %w", err)
	}
	v, err := versionOf(string(out))
	return safe, v, err
}

type shippedFile struct {
	Path string `json:"path"`
	SHA  string `json:"sha256"`
	Size int64  `json:"size"`
}
type shipManifest struct {
	Version string        `json:"release_version"`
	Files   []shippedFile `json:"files"`
}

func safeInstalledFile(root, rel string) (string, error) {
	if !filepath.IsAbs(root) || rel == "" || strings.ContainsAny(rel, "\\:\x00") {
		return "", fmt.Errorf("invalid installed payload path")
	}
	for _, part := range strings.Split(rel, "/") {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("installed payload path escapes install directory")
		}
	}
	// Inspect one component at a time, starting at the physical prefix. A
	// successful Lstat of a file alone says nothing about its parent junctions.
	// Modern Go marks Windows directory junctions ModeIrregular, not ModeSymlink.
	want := filepath.Join(root, filepath.FromSlash(rel))
	var parents []string
	for p := filepath.Dir(want); ; p = filepath.Dir(p) {
		parents = append(parents, p)
		if filepath.Dir(p) == p {
			break
		}
	}
	for i := len(parents) - 1; i >= 0; i-- {
		st, err := os.Lstat(parents[i])
		if err != nil || !st.IsDir() || st.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return "", fmt.Errorf("installed payload directory is missing or redirects: %s", rel)
		}
	}
	st, err := os.Lstat(want)
	if err != nil || !st.Mode().IsRegular() {
		return "", fmt.Errorf("missing, redirected, or invalid installed payload: %s", rel)
	}
	// Only normalize the verified root when constructing the expected spelling:
	// Windows expands benign 8.3 aliases through FindFirstFileW. Do not accept
	// an alias supplied by a manifest entry itself as an exact relative path.
	base, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	expected := filepath.Join(base, filepath.FromSlash(rel))
	got, err := filepath.EvalSymlinks(want)
	if err != nil {
		return "", err
	}
	if got != expected && !(runtime.GOOS == "windows" && strings.EqualFold(got, expected)) {
		return "", fmt.Errorf("installed payload redirects outside its expected path")
	}
	return got, nil
}

func fileDigest(path string, max int64) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, max+1))
	if err != nil {
		return "", 0, err
	}
	if n > max {
		return "", n, fmt.Errorf("installed blob exceeds its stated maximum size")
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func packageVerified(appRoot string) error {
	p, err := safeInstalledFile(appRoot, "editor-payload.json")
	if err != nil {
		return err
	}
	fi, err := os.Stat(p)
	if err != nil || fi.Size() > 64*1024 {
		return fmt.Errorf("bad editor package manifest")
	}
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 64*1024+1))
	var release shipManifest
	if err != nil || len(data) > 64*1024 || json.Unmarshal(data, &release) != nil || len(release.Files) < 4 || len(release.Files) > 160 {
		return fmt.Errorf("bad editor package manifest")
	}
	var init, archive, extension, guide bool
	seen := map[string]bool{}
	for _, item := range release.Files {
		prefix := "studio-scripts/addons/" + addonID + "/"
		if !strings.HasPrefix(item.Path, prefix) && item.Path != "swage_studio.zip" && item.Path != "swage_studio-extension.zip" && item.Path != "START-HERE.txt" {
			return fmt.Errorf("unexpected editor package path")
		}
		lower := strings.ToLower(item.Path)
		if seen[lower] || item.Size <= 0 || item.Size > maxFile || len(item.SHA) != 64 {
			return fmt.Errorf("bad editor package member")
		}
		seen[lower] = true
		path, e := safeInstalledFile(appRoot, item.Path)
		if e != nil {
			return e
		}
		h, n, e := fileDigest(path, item.Size)
		if e != nil || h != item.SHA || n != item.Size {
			return fmt.Errorf("editor package file changed: %s", item.Path)
		}
		if item.Path == prefix+"__init__.py" {
			init = true
		}
		if item.Path == "swage_studio.zip" {
			archive = true
		}
		if item.Path == "swage_studio-extension.zip" {
			extension = true
		}
		if item.Path == "START-HERE.txt" {
			guide = true
		}
	}
	if !(init && archive && extension && guide) {
		return fmt.Errorf("editor package is incomplete")
	}
	return nil
}

func ensureProfile(local string, v blenderVersion) (string, error) {
	root, err := filepath.EvalSymlinks(local)
	if err != nil || !filepath.IsAbs(root) {
		return "", fmt.Errorf("could not access Local AppData")
	}
	for _, piece := range []string{"Swage Studio", "Profiles", fmt.Sprintf("%d.%d", v.Major, v.Minor)} {
		root = filepath.Join(root, piece)
		if err = os.Mkdir(root, 0700); err != nil && !os.IsExist(err) {
			return "", err
		}
		s, err := os.Lstat(root)
		if err != nil || !s.IsDir() || s.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return "", fmt.Errorf("Swage profile directory redirects elsewhere")
		}
		check, err := filepath.EvalSymlinks(root)
		if err != nil || !strings.EqualFold(check, root) {
			return "", fmt.Errorf("Swage profile directory redirects elsewhere")
		}
	}
	return root, nil
}

func launchPlan(mode, appRoot, profile string, inherited []string) ([]string, []string, error) {
	env := basicEnv(inherited)
	switch mode {
	case "personal":
		return []string{"--disable-autoexec"}, env, nil
	case "isolated":
		if !filepath.IsAbs(appRoot) || !filepath.IsAbs(profile) {
			return nil, nil, fmt.Errorf("expected absolute app/profile paths")
		}
		return []string{"--disable-autoexec", "--offline-mode", "--addons", addonID},
			append(env, "BLENDER_USER_RESOURCES="+profile,
				"BLENDER_USER_CONFIG="+filepath.Join(profile, "config"),
				"BLENDER_USER_SCRIPTS="+filepath.Join(appRoot, "studio-scripts"),
				"BLENDER_USER_EXTENSIONS="+filepath.Join(profile, "extensions"),
				"BLENDER_USER_DATAFILES="+filepath.Join(profile, "datafiles")), nil
	default:
		return nil, nil, fmt.Errorf("unknown Blender profile choice")
	}
}
