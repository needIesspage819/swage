package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Worker source is copied here from the engine before compilation. An empty or
// missing worker cannot execute; no loose Python next to the EXE is trusted.
//
//go:embed job.py
var worker []byte

const appName = "Swage"
const appVersion = "0.1.5"
const resultPrefix = "BLENDER_AGENT_RESULT "
const jobTimeout = 5 * time.Minute
const maxCustomTriangles = 10_000_000 // Matches the bundled worker input bound.

type jobSpec struct {
	Operation     string `json:"operation"`
	Input         string `json:"input,omitempty"`
	Output        string `json:"output,omitempty"`
	Preset        string `json:"preset,omitempty"`
	TriangleLimit *int64 `json:"triangle_limit,omitempty"`
	Width         *int   `json:"width,omitempty"`
	Height        *int   `json:"height,omitempty"`
	Samples       *int   `json:"samples,omitempty"`
}

// Budget auditing never simplifies a mesh. An omitted budget means the engine
// still performs its normal validation but adds no user-specified triangle cap.
func (j jobSpec) validateBudget() error {
	if j.Preset != "" && j.TriangleLimit != nil {
		return fmt.Errorf("choose either a mesh preset or a custom limit, not both")
	}
	if j.Preset != "" && j.Preset != "roblox" {
		return fmt.Errorf("unknown mesh preset (supported: roblox)")
	}
	if j.TriangleLimit != nil && (*j.TriangleLimit <= 0 || *j.TriangleLimit > maxCustomTriangles) {
		return fmt.Errorf("triangle_limit must be a whole number from 1 to 10,000,000")
	}
	return nil
}

func (j *jobSpec) quickBudget(selection int, custom string) error {
	j.Preset = ""
	j.TriangleLimit = nil
	switch selection {
	case 0:
		return nil
	case 1:
		j.Preset = "roblox"
	case 2:
		custom = strings.TrimSpace(custom)
		if custom == "" || strings.ContainsAny(custom, "+-") {
			return fmt.Errorf("Enter a whole number from 1 to 10,000,000 triangles per mesh.")
		}
		max, err := strconv.ParseInt(custom, 10, 64)
		if err != nil || max <= 0 || max > maxCustomTriangles {
			return fmt.Errorf("Enter a whole number from 1 to 10,000,000 triangles per mesh.")
		}
		j.TriangleLimit = &max
	default:
		return fmt.Errorf("Choose a mesh budget.")
	}
	return j.validateBudget()
}

func regularAbsolute(p, label string) (string, error) {
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("%s must be an absolute path", label)
	}
	p = filepath.Clean(p)
	s, err := os.Stat(p)
	if err != nil {
		return "", fmt.Errorf("%s: %w", label, err)
	}
	if !s.Mode().IsRegular() {
		return "", fmt.Errorf("%s must be a file", label)
	}
	return p, nil
}

func blenderExecutable(path string) (string, error) {
	p, e := regularAbsolute(path, "Blender executable")
	if e != nil {
		return "", e
	}
	name := strings.ToLower(filepath.Base(p))
	if (runtime.GOOS == "windows" && name != "blender.exe") || (runtime.GOOS != "windows" && name != "blender" && name != "blender.exe") {
		return "", fmt.Errorf("Choose the official blender.exe, not a shortcut or installer")
	}
	return p, nil
}

func checkJobPath(p, ext string) error {
	if strings.EqualFold(filepath.Ext(p), ext) == false || filepath.IsAbs(p) || filepath.VolumeName(p) != "" || strings.ContainsAny(p, ":\x00") {
		return fmt.Errorf("expected a relative %s path", ext)
	}
	// Check both separator styles before normalizing; no ancestor traversal,
	// Unix symlink escapes, Windows ADS, or drive-relative data paths by syntax.
	for _, part := range strings.Split(strings.ReplaceAll(p, "\\", "/"), "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("path must stay inside the workspace")
		}
	}
	return nil
}

func decodeJob(r io.Reader) (jobSpec, error) {
	var j jobSpec
	data, err := io.ReadAll(io.LimitReader(r, 64*1024+1))
	if err != nil {
		return j, err
	}
	if len(data) > 64*1024 {
		return j, fmt.Errorf("job JSON is too large")
	}
	// Primitive-scene job contents are validated by the bundled worker. Only
	// that engine knows the declarative build fields and templates; this launcher never turns
	// them into Python source or process arguments.
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	if err = json.Unmarshal(data, &j); err != nil {
		return j, fmt.Errorf("invalid job: %w", err)
	}
	if err = j.validateBudget(); err != nil {
		return j, err
	}
	if j.Operation == "build" {
		if j.Input != "" {
			return j, fmt.Errorf("build must not include an input path")
		}
		return j, checkJobPath(j.Output, ".blend")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err = d.Decode(&j); err != nil {
		return j, fmt.Errorf("invalid job: %w", err)
	}
	if d.Decode(&struct{}{}) != io.EOF {
		return j, fmt.Errorf("expected a single JSON job object")
	}
	if j.Operation != "render" && (j.Width != nil || j.Height != nil || j.Samples != nil) {
		return j, fmt.Errorf("width, height, and samples are render-only fields")
	}
	switch j.Operation {
	case "demo":
		if j.Input != "" {
			return j, fmt.Errorf("demo must not include an input path")
		}
		err = checkJobPath(j.Output, ".blend")
	case "inspect":
		if j.Output != "" {
			return j, fmt.Errorf("inspect must not include an output path")
		}
		err = checkJobPath(j.Input, ".blend")
	case "export":
		if err = checkJobPath(j.Input, ".blend"); err == nil {
			err = checkJobPath(j.Output, ".glb")
		}
	case "render":
		if j.Preset != "" || j.TriangleLimit != nil {
			return j, fmt.Errorf("render does not use a triangle budget")
		}
		if err = checkJobPath(j.Input, ".blend"); err == nil {
			err = checkJobPath(j.Output, ".png")
		}
	default:
		err = fmt.Errorf("unsupported operation: use demo, inspect, export, build, or render")
	}
	return j, err
}

func verifyJob(path string) (string, jobSpec, error) {
	var j jobSpec
	p, err := regularAbsolute(path, "Job file")
	if err != nil {
		return "", j, err
	}
	if !strings.EqualFold(filepath.Ext(p), ".json") {
		return "", j, fmt.Errorf("job file must end in .json")
	}
	f, err := os.Open(p)
	if err != nil {
		return "", j, err
	}
	defer f.Close()
	j, err = decodeJob(f)
	if err != nil {
		return "", j, err
	}
	return p, j, nil
}

// The Run job file picker and tests use this exact boundary. The job is
// inspected, not rewritten: a quick-action preset won't affect a chosen file.
func readWorkspaceJob(workspace, path string) (jobSpec, error) {
	if _, err := relativeAsset(workspace, path, ".json"); err != nil {
		return jobSpec{}, err
	}
	_, job, err := verifyJob(path)
	return job, err
}

func makeJob(workspace string, j jobSpec) (string, func(), error) {
	if !filepath.IsAbs(workspace) {
		return "", nil, fmt.Errorf("choose an absolute workspace folder")
	}
	data, err := json.Marshal(j)
	if err != nil {
		return "", nil, err
	}
	if _, err = decodeJob(bytes.NewReader(data)); err != nil {
		return "", nil, err
	}
	f, err := os.CreateTemp(workspace, ".blender-agent-*.json")
	if err != nil {
		return "", nil, err
	}
	clear := func() { _ = os.Remove(f.Name()) }
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if anyErr := errors.Join(writeErr, closeErr); anyErr != nil {
		clear()
		return "", nil, anyErr
	}
	return f.Name(), clear, nil
}

func relativeAsset(workspace, project, ext string) (string, error) {
	rw, e := filepath.EvalSymlinks(workspace)
	if e != nil {
		return "", fmt.Errorf("workspace: %w", e)
	}
	if _, e = regularAbsolute(project, "Selected file"); e != nil {
		return "", e
	}
	rp, e := filepath.EvalSymlinks(project)
	if e != nil {
		return "", fmt.Errorf("project: %w", e)
	}
	rel, e := filepath.Rel(rw, rp)
	if e != nil {
		return "", e
	}
	if e = checkJobPath(rel, ext); e != nil {
		return "", fmt.Errorf("select a %s file inside the workspace: %w", ext, e)
	}
	return filepath.ToSlash(rel), nil
}

func relativeProject(workspace, project string) (string, error) {
	return relativeAsset(workspace, project, ".blend")
}

func blenderArgs(script, job string) []string {
	return []string{"--background", "--factory-startup", "--disable-autoexec", "--python-exit-code", "1", "--python", script, "--", job}
}

type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	const limit = 256 * 1024
	if len(b.buf) > limit {
		b.buf = append([]byte(nil), b.buf[len(b.buf)-limit:]...)
	}
	return len(p), nil
}
func (b *tailBuffer) String() string { b.mu.Lock(); defer b.mu.Unlock(); return string(b.buf) }

func lastResult(log string) json.RawMessage {
	var out json.RawMessage
	for _, line := range strings.Split(log, "\n") {
		if strings.HasPrefix(line, resultPrefix) {
			p := strings.TrimSpace(strings.TrimPrefix(line, resultPrefix))
			if strings.HasPrefix(p, "{") && json.Valid([]byte(p)) {
				out = json.RawMessage(p)
			}
		}
	}
	return out
}

func runJob(ctx context.Context, executable, path string, out io.Writer) (json.RawMessage, error) {
	blender, err := blenderExecutable(executable)
	if err != nil {
		return nil, err
	}
	job, spec, err := verifyJob(path)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(worker)) < 64 {
		return nil, fmt.Errorf("this build is missing its bundled Blender worker")
	}

	tmp, err := os.MkdirTemp("", "blender-agent-worker-")
	if err != nil {
		return nil, fmt.Errorf("could not stage bundled worker: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	workerPath := filepath.Join(tmp, "job.py")
	if err = os.WriteFile(workerPath, worker, 0600); err != nil {
		return nil, err
	}

	tail := &tailBuffer{}
	var log io.Writer = tail
	if out != nil {
		log = io.MultiWriter(tail, out)
	}

	ctx, cancel := context.WithTimeout(ctx, jobTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, blender, blenderArgs(workerPath, job)...)
	cmd.Dir = filepath.Dir(job)
	if spec.Operation == "render" {
		// The parent owns cleanup even if Blender is canceled or times out.
		// Resolve only the verified job folder; the worker validates the final path.
		root, e := filepath.EvalSymlinks(cmd.Dir)
		if e != nil {
			return nil, e
		}
		stage, e := os.MkdirTemp(root, ".swage-render-")
		if e != nil {
			return nil, fmt.Errorf("could not reserve render staging: %w", e)
		}
		defer func() { _ = os.RemoveAll(stage) }()
		cmd.Env = append(cmd.Environ(), "SWAGE_RENDER_STAGE="+stage)
	}
	cmd.WaitDelay = 2 * time.Second
	cmd.Stdout = log
	cmd.Stderr = log
	hideBackgroundConsole(cmd)
	err = cmd.Run()
	result := lastResult(tail.String())
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if err != nil {
		return result, fmt.Errorf("Blender did not complete: %w", err)
	}
	if result == nil {
		return nil, fmt.Errorf("Blender exited without a valid worker result; see the log")
	}
	if err = checkResult(result, spec.Operation); err != nil {
		return result, err
	}
	return result, nil
}

func checkResult(result json.RawMessage, operation string) error {
	var summary struct {
		OK        bool   `json:"ok"`
		Operation string `json:"operation"`
		Error     string `json:"error"`
	}
	if err := json.Unmarshal(result, &summary); err != nil {
		return fmt.Errorf("invalid Blender worker result")
	}
	if !summary.OK {
		if summary.Error != "" {
			return fmt.Errorf("%s", summary.Error)
		}
		return fmt.Errorf("worker did not report success; see the log")
	}
	if summary.Operation != operation {
		return fmt.Errorf("worker result does not match the requested operation")
	}
	return nil
}

func cli(args []string, stdout, stderr io.Writer) int {
	usage := func(w io.Writer) {
		fmt.Fprintf(w, "%s %s\n\nGUI: open the application and choose blender.exe and a project folder.\nCLI: run --blender ABSOLUTE_PATH --job ABSOLUTE_JSON\nOperations: demo, inspect, export, build, render. Jobs can only read or write inside the job file's folder.\nOptional JSON budget: preset=\"roblox\" or triangle_limit (1–10,000,000); omit both for no budget.\nOptional build templates: refer to a defined part with use; override only name, pos, and rotation.\nRender: Studio Draft PNG from a trusted local .blend; optional width, height, and samples.\n", appName, appVersion)
	}
	if len(args) == 1 && (args[0] == "--version" || args[0] == "version") {
		fmt.Fprintf(stdout, "%s %s\n", appName, appVersion)
		return 0
	}
	if len(args) == 0 || len(args) == 1 && (args[0] == "help" || args[0] == "--help" || args[0] == "-h") {
		usage(stdout)
		return 0
	}
	if args[0] != "run" {
		usage(stderr)
		return 2
	}
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	flags.SetOutput(stderr)
	blender := flags.String("blender", "", "absolute path to official Blender")
	job := flags.String("job", "", "absolute path to job .json")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *blender == "" || *job == "" || flags.NArg() != 0 {
		usage(stderr)
		return 2
	}
	_, err := runJob(context.Background(), *blender, *job, stdout)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
