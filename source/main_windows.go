//go:build windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	comdlg32 = syscall.NewLazyDLL("comdlg32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")

	pRegisterClass   = user32.NewProc("RegisterClassExW")
	pCreateWindow    = user32.NewProc("CreateWindowExW")
	pDefWindowProc   = user32.NewProc("DefWindowProcW")
	pShowWindow      = user32.NewProc("ShowWindow")
	pUpdateWindow    = user32.NewProc("UpdateWindow")
	pGetMessage      = user32.NewProc("GetMessageW")
	pTranslate       = user32.NewProc("TranslateMessage")
	pDispatch        = user32.NewProc("DispatchMessageW")
	pIsDialogMessage = user32.NewProc("IsDialogMessageW")
	pMoveWindow      = user32.NewProc("MoveWindow")
	pSetWindowPos    = user32.NewProc("SetWindowPos")
	pGetClientRect   = user32.NewProc("GetClientRect")
	pSetWindowText   = user32.NewProc("SetWindowTextW")
	pGetWindowText   = user32.NewProc("GetWindowTextW")
	pEnableWindow    = user32.NewProc("EnableWindow")
	pPostMessage     = user32.NewProc("PostMessageW")
	pSendMessage     = user32.NewProc("SendMessageW")
	pPostQuit        = user32.NewProc("PostQuitMessage")
	pMessageBox      = user32.NewProc("MessageBoxW")
	pLoadCursor      = user32.NewProc("LoadCursorW")
	pLoadIcon        = user32.NewProc("LoadIconW")
	pGetDPI          = user32.NewProc("GetDpiForWindow")
	pSetDPI          = user32.NewProc("SetProcessDPIAware")
	pGetModule       = kernel32.NewProc("GetModuleHandleW")
	pAttachConsole   = kernel32.NewProc("AttachConsole")
	pGetStd          = kernel32.NewProc("GetStdHandle")
	pCreateFont      = gdi32.NewProc("CreateFontW")
	pDeleteObject    = gdi32.NewProc("DeleteObject")
	pGetStock        = gdi32.NewProc("GetStockObject")
	pOpenFile        = comdlg32.NewProc("GetOpenFileNameW")
	pBrowse          = shell32.NewProc("SHBrowseForFolderW")
	pPathFromID      = shell32.NewProc("SHGetPathFromIDListW")
	pOleInit         = ole32.NewProc("OleInitialize")
	pOleUninit       = ole32.NewProc("OleUninitialize")
	pCoFree          = ole32.NewProc("CoTaskMemFree")
)

const (
	wmDestroy          = 0x0002
	wmSize             = 0x0005
	wmClose            = 0x0010
	wmGetMinMax        = 0x0024
	wmSetFont          = 0x0030
	wmCommand          = 0x0111
	wmScrollCaret      = 0x00B7
	wmSetSel           = 0x00B1
	wmNewLog           = 0x8001
	wsChild            = 0x40000000
	wsVisible          = 0x10000000
	wsTabStop          = 0x00010000
	wsVScroll          = 0x00200000
	wsOverlappedWindow = 0x00CF0000
	wsClipChildren     = 0x02000000
	wsExClientEdge     = 0x00000200
	esReadOnly         = 0x0800
	esAutoHScroll      = 0x0080
	esAutoVScroll      = 0x0040
	esMultiLine        = 0x0004
	idBlender          = 101
	idWorkspace        = 102
	idProject          = 103
	idDemo             = 104
	idInspect          = 105
	idExport           = 106
	idOpen             = 107
	idCancel           = 108
	idJob              = 109
	idBudget           = 110
	idRemember         = 111
	bsAutoCheckbox     = 0x0003
	bmGetCheck         = 0x00F0
	bmSetCheck         = 0x00F1
	cbsDropdownList    = 0x0003
	esNumber           = 0x2000
	cbAddString        = 0x0143
	cbGetCurSel        = 0x0147
	cbSetCurSel        = 0x014E
	cbnSelChange       = 1
)

type point struct{ x, y int32 }
type rect struct{ l, t, r, b int32 }
type msg struct {
	hwnd    uintptr
	id      uint32
	w, l    uintptr
	time    uint32
	pt      point
	private uint32
}
type minmax struct{ reserved, maxSize, maxPos, minTrack, maxTrack point }
type wnd struct {
	size, style                        uint32
	proc                               uintptr
	clsExtra, wndExtra                 int32
	instance, icon, cursor, background uintptr
	menuName, className                *uint16
	iconSm                             uintptr
}

type openFilename struct {
	size                         uint32
	owner, instance              uintptr
	filter, customFilter         *uint16
	maxCustomFilter, filterIndex uint32
	file                         *uint16
	maxFile                      uint32
	fileTitle                    *uint16
	maxFileTitle                 uint32
	initialDir, title            *uint16
	flags                        uint32
	fileOffset, fileExt          uint16
	defaultExt                   *uint16
	customData, hook             uintptr
	template                     *uint16
	reserved                     uintptr
	reservedFlags, flagsEx       uint32
}
type browseInfo struct {
	owner, root    uintptr
	display, title *uint16
	flags          uint32
	callback, data uintptr
	image          int32
}

func w(s string) *uint16         { p, _ := syscall.UTF16PtrFromString(s); return p }
func p(v unsafe.Pointer) uintptr { return uintptr(v) }
func text(h uintptr, s string) {
	pSetWindowText.Call(h, p(unsafe.Pointer(w(strings.ReplaceAll(s, "\x00", "�")))))
}
func textValue(h uintptr) string {
	var buf [128]uint16
	pGetWindowText.Call(h, p(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf[:])
}

func buttonEnabled(h uintptr, enabled bool) {
	if enabled {
		pEnableWindow.Call(h, 1)
	} else {
		pEnableWindow.Call(h, 0)
	}
}
func move(h uintptr, x, y, width, height int) {
	if width < 1 {
		width = 1
	}
	pMoveWindow.Call(h, uintptr(x), uintptr(y), uintptr(width), uintptr(height), 1)
}

type controls struct {
	title, subtitle, blenderLabel, workspaceLabel, projectLabel, footer, status, log, logLabel uintptr
	blenderPath, workspacePath, projectPath                                                    uintptr
	browseBlender, browseWorkspace, browseProject                                              uintptr
	demo, inspect, export, open, job, cancel                                                   uintptr
	budgetLabel, budgetChoice, budgetNumber, budgetNote, remember                              uintptr
}
type finished struct {
	result json.RawMessage
	err    error
	path   string
}
type workLog struct {
	buf  tailBuffer
	mu   sync.Mutex
	last time.Time
	hwnd uintptr
}

func (l *workLog) Write(data []byte) (int, error) {
	n, e := l.buf.Write(data)
	l.mu.Lock()
	now := time.Now()
	if now.Sub(l.last) > 100*time.Millisecond {
		l.last = now
		pPostMessage.Call(l.hwnd, wmNewLog, 0, 0)
	}
	l.mu.Unlock()
	return n, e
}

type application struct {
	hwnd, hinst                 uintptr
	dpi                         int
	font, headingFont, logFont  uintptr
	c                           controls
	blender, workspace, project string
	remember                    bool
	cancel                      context.CancelFunc
	live                        *workLog
	resultMu                    sync.Mutex
	result                      *finished
}

// Local preferences: just two explicit selection paths. Unlike job artifacts,
// this belongs to Swage under LOCALAPPDATA and is written only after opt-in.
type deskSettings struct {
	Version   int    `json:"version"`
	Blender   string `json:"blender,omitempty"`
	Workspace string `json:"workspace,omitempty"`
}

const deskSettingsLimit = 8 * 1024

func validWorkspace(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("Choose an absolute workspace folder")
	}
	p := filepath.Clean(path)
	info, err := os.Stat(p)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("Workspace is not a folder")
	}
	return p, nil
}

func checkedSettingsPath(localAppData string, create bool) (string, error) {
	root, err := validWorkspace(localAppData)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, "Swage")
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) && create {
		if err = os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return "", err
		}
		info, err = os.Lstat(dir)
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return "", fmt.Errorf("Swage settings folder is not an ordinary directory")
	}
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	canonicalDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(filepath.Join(canonicalRoot, "Swage"), canonicalDir) {
		return "", fmt.Errorf("Swage settings folder redirects elsewhere")
	}
	return filepath.Join(canonicalDir, "desktop-settings.json"), nil
}

func readDeskSettings(localAppData string) (deskSettings, bool) {
	var saved deskSettings
	path, err := checkedSettingsPath(localAppData, false)
	if err != nil {
		return saved, false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > deskSettingsLimit {
		return saved, false
	}
	f, err := os.Open(path)
	if err != nil {
		return saved, false
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) {
		return saved, false
	}
	b, err := io.ReadAll(io.LimitReader(f, deskSettingsLimit+1))
	if err != nil || len(b) > deskSettingsLimit || json.Unmarshal(b, &saved) != nil || saved.Version != 1 {
		return deskSettings{}, false
	}
	if p, err := blenderExecutable(saved.Blender); err != nil {
		saved.Blender = ""
	} else {
		saved.Blender = p
	}
	if p, err := validWorkspace(saved.Workspace); err != nil {
		saved.Workspace = ""
	} else {
		saved.Workspace = p
	}
	return saved, true
}

func saveDeskSettings(localAppData string, saved deskSettings) error {
	saved.Version = 1
	if p, err := blenderExecutable(saved.Blender); err != nil {
		saved.Blender = ""
	} else {
		saved.Blender = p
	}
	if p, err := validWorkspace(saved.Workspace); err != nil {
		saved.Workspace = ""
	} else {
		saved.Workspace = p
	}
	if saved.Blender == "" && saved.Workspace == "" {
		return nil
	}
	data, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	if len(data) > deskSettingsLimit {
		return fmt.Errorf("Saved paths are too long")
	}
	path, err := checkedSettingsPath(localAppData, true)
	if err != nil {
		return err
	}
	if info, e := os.Lstat(path); e == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("Existing Swage settings are not an ordinary file")
	} else if e != nil && !os.IsNotExist(e) {
		return e
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".settings-*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if _, err = f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func clearDeskSettings(localAppData string) error {
	path, err := checkedSettingsPath(localAppData, false)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("Swage settings are not an ordinary file")
	}
	if err = os.Remove(path); os.IsNotExist(err) {
		return nil
	}
	return err
}

func applyDeskSettings(blender, workspace string, saved deskSettings) (string, string) {
	if blender == "" {
		blender = saved.Blender
	}
	if workspace == "" {
		workspace = saved.Workspace
	}
	return blender, workspace
}

// End of local preferences.

var a application
var callback = syscall.NewCallback(windowProc)

func (g *application) sc(n int) int { return n * g.dpi / 96 }
func (g *application) fontAt(points, weight int, name string) uintptr {
	height := -points * g.dpi / 72
	f, _, _ := pCreateFont.Call(uintptr(height), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, p(unsafe.Pointer(w(name))))
	return f
}
func (g *application) add(ex uintptr, cls, label string, style, id uintptr) uintptr {
	h, _, _ := pCreateWindow.Call(ex, p(unsafe.Pointer(w(cls))), p(unsafe.Pointer(w(label))), wsChild|wsVisible|style, 0, 0, 100, 30, g.hwnd, id, g.hinst, 0)
	pSendMessage.Call(h, wmSetFont, g.font, 1)
	return h
}
func (g *application) init() {
	c := &g.c
	g.font = g.fontAt(10, 400, "Segoe UI")
	g.headingFont = g.fontAt(21, 600, "Segoe UI")
	g.logFont = g.fontAt(9, 400, "Consolas")
	if g.font == 0 {
		g.font, _, _ = pGetStock.Call(17)
	}
	c.title = g.add(0, "STATIC", appName, 0, 0)
	if g.headingFont != 0 {
		pSendMessage.Call(c.title, wmSetFont, g.headingFont, 1)
	}
	c.subtitle = g.add(0, "STATIC", "Local Blender workspace  /  Build, inspect and export  /  v"+appVersion, 0, 0)
	c.blenderLabel = g.add(0, "STATIC", "Blender", 0, 0)
	c.workspaceLabel = g.add(0, "STATIC", "Workspace", 0, 0)
	c.projectLabel = g.add(0, "STATIC", "Project", 0, 0)
	c.blenderPath = g.add(wsExClientEdge, "EDIT", "Select your official blender.exe", wsTabStop|esReadOnly|esAutoHScroll, 0)
	c.workspacePath = g.add(wsExClientEdge, "EDIT", "Select a folder you own", wsTabStop|esReadOnly|esAutoHScroll, 0)
	c.projectPath = g.add(wsExClientEdge, "EDIT", "Select a .blend file inside your workspace", wsTabStop|esReadOnly|esAutoHScroll, 0)
	c.browseBlender = g.add(0, "BUTTON", "Browse…", wsTabStop, idBlender)
	c.browseWorkspace = g.add(0, "BUTTON", "Choose…", wsTabStop, idWorkspace)
	c.browseProject = g.add(0, "BUTTON", "Choose…", wsTabStop, idProject)
	c.budgetLabel = g.add(0, "STATIC", "Mesh limit", 0, 0)
	c.budgetChoice = g.add(0, "COMBOBOX", "", wsTabStop|wsVScroll|cbsDropdownList, idBudget)
	for _, label := range []string{"No extra limit", "Roblox (20,000 per mesh)", "Custom triangles per mesh"} {
		pSendMessage.Call(c.budgetChoice, cbAddString, 0, p(unsafe.Pointer(w(label))))
	}
	pSendMessage.Call(c.budgetChoice, cbSetCurSel, 0, 0)
	c.budgetNumber = g.add(wsExClientEdge, "EDIT", "", wsTabStop|esAutoHScroll|esNumber, 0)
	pSendMessage.Call(c.budgetNumber, 0x00C5, 8, 0)
	c.budgetNote = g.add(0, "STATIC", "Quick actions only", 0, 0)
	c.remember = g.add(0, "BUTTON", "Remember Blender and workspace on this PC", wsTabStop|bsAutoCheckbox, idRemember)
	c.job = g.add(0, "BUTTON", "Run job…", wsTabStop, idJob)
	c.inspect = g.add(0, "BUTTON", "Inspect project", wsTabStop, idInspect)
	c.export = g.add(0, "BUTTON", "Export GLB", wsTabStop, idExport)
	c.open = g.add(0, "BUTTON", "Open in Blender", wsTabStop, idOpen)
	c.demo = g.add(0, "BUTTON", "Quick sample", wsTabStop, idDemo)
	c.cancel = g.add(0, "BUTTON", "Cancel", wsTabStop, idCancel)
	c.logLabel = g.add(0, "STATIC", "ACTIVITY LOG", 0, 0)
	c.log = g.add(wsExClientEdge, "EDIT", "Select Blender and a folder to begin. Existing projects and exports are not replaced.", wsTabStop|wsVScroll|esMultiLine|esAutoVScroll|esReadOnly, 0)
	pSendMessage.Call(c.log, 0x00C5, 290000, 0) // EM_SETLIMITTEXT
	if g.logFont != 0 {
		pSendMessage.Call(c.log, wmSetFont, g.logFont, 1)
	}
	c.status = g.add(0, "STATIC", "Ready", 0, 0)
	c.footer = g.add(0, "STATIC", "Local commands only. Embedded scripts in .blend files are disabled.", 0, 0)
	g.restoreDeskSettings()
	g.updateButtons()
	g.layout()
}

func (g *application) layout() {
	var b rect
	pGetClientRect.Call(g.hwnd, p(unsafe.Pointer(&b)))
	c := g.c
	s := g.sc
	m := s(22)
	right := int(b.r) - m
	move(c.title, m, s(13), right-m, s(38))
	move(c.subtitle, m, s(52), right-m, s(22))
	labelWidth := s(93)
	choice := s(98)
	for i, row := range [][3]uintptr{{c.blenderLabel, c.blenderPath, c.browseBlender}, {c.workspaceLabel, c.workspacePath, c.browseWorkspace}, {c.projectLabel, c.projectPath, c.browseProject}} {
		y := s(89 + i*38)
		move(row[0], m, y+s(4), labelWidth, s(25))
		move(row[1], m+labelWidth, y, right-choice-s(10)-m-labelWidth, s(28))
		move(row[2], right-choice, y, choice, s(28))
	}
	move(c.budgetLabel, m, s(207), labelWidth, s(25))
	move(c.budgetChoice, m+labelWidth, s(203), s(245), s(125))
	move(c.budgetNumber, m+labelWidth+s(255), s(203), s(101), s(28))
	move(c.budgetNote, m+labelWidth+s(367), s(207), right-m-labelWidth-s(367), s(24))
	move(c.remember, m, s(241), right-m, s(23))
	x := m
	for i, btn := range []uintptr{c.job, c.inspect, c.export, c.open, c.demo, c.cancel} {
		size := []int{96, 109, 94, 113, 105, 67}[i]
		move(btn, x, s(273), s(size), s(32))
		x += s(size + 6)
	}
	move(c.logLabel, m, s(326), right-m, s(24))
	move(c.log, m, s(351), right-m, int(b.b)-s(410))
	move(c.status, m, int(b.b)-s(52), right-m, s(24))
	move(c.footer, m, int(b.b)-s(27), right-m, s(20))
}
func (g *application) updateButtons() {
	c := g.c
	busy := g.cancel != nil
	buttonEnabled(c.browseBlender, !busy)
	buttonEnabled(c.browseWorkspace, !busy)
	buttonEnabled(c.browseProject, !busy && g.workspace != "")
	buttonEnabled(c.demo, !busy && g.blender != "" && g.workspace != "")
	ready := !busy && g.blender != "" && g.workspace != "" && g.project != ""
	buttonEnabled(c.inspect, ready)
	buttonEnabled(c.export, ready)
	buttonEnabled(c.open, ready)
	buttonEnabled(c.job, !busy && g.blender != "" && g.workspace != "")
	buttonEnabled(c.cancel, busy)
	buttonEnabled(c.budgetChoice, !busy)
	buttonEnabled(c.remember, !busy && filepath.IsAbs(os.Getenv("LOCALAPPDATA")))
	buttonEnabled(c.budgetNumber, !busy && g.budgetMode() == 2)
}
func (g *application) restoreDeskSettings() {
	saved, ok := readDeskSettings(os.Getenv("LOCALAPPDATA"))
	if !ok {
		return
	}
	g.remember = true
	g.blender, g.workspace = applyDeskSettings(g.blender, g.workspace, saved)
	pSendMessage.Call(g.c.remember, bmSetCheck, 1, 0)
	if g.blender != "" {
		text(g.c.blenderPath, g.blender)
	}
	if g.workspace != "" {
		text(g.c.workspacePath, g.workspace)
	}
	if g.blender != "" && g.workspace != "" {
		text(g.c.log, "Blender and workspace restored. Choose a project or run a job.")
	}
}
func (g *application) storeDeskSettings() error {
	return saveDeskSettings(os.Getenv("LOCALAPPDATA"), deskSettings{Blender: g.blender, Workspace: g.workspace})
}
func (g *application) toggleRemember() {
	if g.cancel != nil {
		return
	}
	check, _, _ := pSendMessage.Call(g.c.remember, bmGetCheck, 0, 0)
	if check == 1 {
		if err := g.storeDeskSettings(); err != nil {
			pSendMessage.Call(g.c.remember, bmSetCheck, 0, 0)
			g.fail(fmt.Errorf("Could not save local settings: %w", err))
			return
		}
		g.remember = true
		text(g.c.status, "Remembering selected paths on this PC.")
		return
	}
	if err := clearDeskSettings(os.Getenv("LOCALAPPDATA")); err != nil {
		pSendMessage.Call(g.c.remember, bmSetCheck, 1, 0)
		g.fail(fmt.Errorf("Could not clear local settings: %w", err))
		return
	}
	g.remember = false
	text(g.c.status, "Local paths will not be remembered.")
}

func (g *application) budgetMode() int {
	mode, _, _ := pSendMessage.Call(g.c.budgetChoice, cbGetCurSel, 0, 0)
	return int(mode)
}

func (g *application) fail(err error) {
	text(g.c.status, "Could not continue.")
	text(g.c.log, err.Error())
}
func (g *application) pick(id int) {
	if g.cancel != nil {
		return
	}
	pathChanged := false
	switch id {
	case idBlender:
		hint := ""
		if g.blender != "" {
			hint = filepath.Dir(g.blender)
		}
		if found := chooseFile(g.hwnd, "Choose official Blender", "Blender (blender.exe)\x00blender.exe\x00\x00", hint); found != "" {
			b, err := blenderExecutable(found)
			if err != nil {
				g.fail(err)
				return
			}
			pathChanged = g.blender != b
			g.blender = b
			text(g.c.blenderPath, b)
		}
	case idWorkspace:
		folder := chooseFolder(g.hwnd)
		if folder != "" {
			folder, err := validWorkspace(folder)
			if err != nil {
				g.fail(err)
				return
			}
			pathChanged = g.workspace != folder
			g.workspace = folder
			text(g.c.workspacePath, folder)
			if g.project != "" {
				if _, err := relativeProject(folder, g.project); err != nil {
					g.project = ""
					text(g.c.projectPath, "Select a .blend file inside your workspace")
				}
			}
		}
	case idProject:
		if g.workspace == "" {
			return
		}
		if found := chooseFile(g.hwnd, "Choose a project in the workspace", "Blender Project (*.blend)\x00*.blend\x00\x00", g.workspace); found != "" {
			if _, err := relativeProject(g.workspace, found); err != nil {
				g.fail(err)
				return
			}
			g.project = found
			text(g.c.projectPath, found)
		}
	}
	text(g.c.status, "Ready")
	if g.remember && pathChanged {
		if err := g.storeDeskSettings(); err != nil {
			g.fail(fmt.Errorf("Selected path usable, but local settings were not updated: %w", err))
		}
	}
	g.updateButtons()
}

func (g *application) execute(id int) {
	if id == idCancel {
		if g.cancel != nil {
			g.cancel()
			text(g.c.status, "Cancelling the Blender operation…")
		}
		return
	}
	if g.cancel != nil {
		return
	}
	if g.blender == "" || g.workspace == "" {
		g.fail(fmt.Errorf("Choose a Blender executable and a workspace"))
		return
	}
	b, err := blenderExecutable(g.blender)
	if err != nil {
		g.fail(err)
		return
	}
	if id == idOpen {
		if _, err = relativeProject(g.workspace, g.project); err != nil {
			g.fail(err)
			return
		}
		cmd := exec.Command(b, "--disable-autoexec", g.project)
		cmd.Dir = g.workspace
		if err = cmd.Start(); err != nil {
			g.fail(err)
			return
		}
		go func() { _ = cmd.Wait() }()
		text(g.c.status, "Opened in Blender with auto-execution disabled.")
		return
	}
	var j jobSpec
	var jobFile string
	if id == idJob {
		jobFile = chooseFile(g.hwnd, "Run a local JSON job", "Blender Agent Job (*.json)\x00*.json\x00\x00", g.workspace)
		if jobFile == "" {
			return
		}
		j, err = readWorkspaceJob(g.workspace, jobFile)
		if err != nil {
			g.fail(err)
			return
		}
	} else if id == idDemo {
		j = jobSpec{Operation: "demo", Output: "Swage Quick Sample.blend"}
	} else {
		r, err := relativeProject(g.workspace, g.project)
		if err != nil {
			g.fail(err)
			return
		}
		j = jobSpec{Operation: "inspect", Input: r}
		if id == idExport {
			base := filepath.Base(r)
			j.Operation = "export"
			j.Output = strings.TrimSuffix(base, filepath.Ext(base)) + ".glb"
		}
	}
	if jobFile == "" {
		if err = j.quickBudget(g.budgetMode(), textValue(g.c.budgetNumber)); err != nil {
			g.fail(err)
			return
		}
	}
	var dest string
	if j.Output != "" {
		jobDir := g.workspace
		if jobFile != "" {
			jobDir = filepath.Dir(jobFile)
		}
		dest = filepath.Join(jobDir, filepath.FromSlash(j.Output))
		if _, err = os.Lstat(dest); err == nil {
			g.fail(fmt.Errorf("Already exists. Nothing overwritten:\n%s", dest))
			return
		} else if !os.IsNotExist(err) {
			g.fail(err)
			return
		}
	}
	path, clean := jobFile, func() {}
	if path == "" {
		path, clean, err = makeJob(g.workspace, j)
		if err != nil {
			g.fail(err)
			return
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	g.cancel = cancel
	g.live = &workLog{hwnd: g.hwnd}
	log := g.live
	text(g.c.log, "Starting Blender…")
	if j.Operation == "demo" {
		text(g.c.status, "Making quick sample…")
	} else {
		text(g.c.status, "Running "+j.Operation+"…")
	}
	g.updateButtons()
	go func() {
		defer clean()
		result, err := runJob(ctx, b, path, log)
		if err == nil && dest != "" {
			if _, checkErr := regularAbsolute(dest, "Expected output"); checkErr != nil {
				err = checkErr
			}
		}
		cancel()
		g.resultMu.Lock()
		g.result = &finished{result: result, err: err, path: dest}
		g.resultMu.Unlock()
		pPostMessage.Call(g.hwnd, wmNewLog, 0, 0)
	}()
}

func (g *application) refreshLog() {
	if g.live == nil {
		return
	}
	log := g.live.buf.String()
	g.resultMu.Lock()
	result := g.result
	if result != nil {
		g.result = nil
	}
	g.resultMu.Unlock()
	if result != nil {
		if result.err != nil {
			log += "\n\n" + result.err.Error()
			text(g.c.status, "Operation did not complete. See the log.")
		} else {
			if result.path != "" {
				log += "\n\nSaved: " + result.path
			}
			if strings.EqualFold(filepath.Ext(result.path), ".blend") {
				g.project = result.path
				text(g.c.projectPath, result.path)
			}
			if len(result.result) > 0 {
				var resultBuf strings.Builder
				var data any
				if json.Unmarshal(result.result, &data) == nil {
					formatted, _ := json.MarshalIndent(data, "", "  ")
					resultBuf.Write(formatted)
				}
				if resultBuf.Len() > 0 {
					log += "\n\nSummary:\n" + resultBuf.String()
				}
			}
			status := "Finished."
			var check struct {
				Budget *struct {
					Within     bool              `json:"within_budget"`
					Violations []json.RawMessage `json:"violations"`
				} `json:"triangle_budget"`
			}
			if json.Unmarshal(result.result, &check) == nil && check.Budget != nil {
				if check.Budget.Within {
					status = "Finished. Meshes are within the selected limit."
				} else {
					status = fmt.Sprintf("Finished. %d mesh(es) exceed the selected limit. See the summary.", len(check.Budget.Violations))
				}
			}
			text(g.c.status, status)
		}
		g.cancel = nil
		g.live = nil
		g.updateButtons()
	}
	if strings.TrimSpace(log) != "" {
		log = strings.ReplaceAll(strings.ReplaceAll(log, "\r\n", "\n"), "\n", "\r\n")
		text(g.c.log, log)
		pSendMessage.Call(g.c.log, wmSetSel, ^uintptr(0), ^uintptr(0))
		pSendMessage.Call(g.c.log, wmScrollCaret, 0, 0)
	}
}

func chooseFile(hwnd uintptr, title, filter, initial string) string {
	buf := make([]uint16, 32768)
	pattern := utf16.Encode([]rune(filter))
	f := openFilename{owner: hwnd, filter: &pattern[0], filterIndex: 1, file: &buf[0], maxFile: uint32(len(buf)), title: w(title), flags: 0x00080000 | 0x00001000 | 0x00000800 | 0x00000008 | 0x00000004}
	if initial != "" {
		f.initialDir = w(initial)
	}
	f.size = uint32(unsafe.Sizeof(f))
	ok, _, _ := pOpenFile.Call(p(unsafe.Pointer(&f)))
	runtime.KeepAlive(pattern)
	runtime.KeepAlive(&f)
	if ok == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}
func chooseFolder(hwnd uintptr) string {
	var display [260]uint16
	flags := uint32(0x0001 | 0x0040 | 0x0010)
	b := browseInfo{owner: hwnd, display: &display[0], title: w("Choose a local folder for projects and exports."), flags: flags}
	id, _, _ := pBrowse.Call(p(unsafe.Pointer(&b)))
	if id == 0 {
		return ""
	}
	defer pCoFree.Call(id)
	var out [260]uint16
	ok, _, _ := pPathFromID.Call(id, p(unsafe.Pointer(&out[0])))
	if ok == 0 {
		return ""
	}
	return syscall.UTF16ToString(out[:])
}
func windowProc(h uintptr, m uint32, wparam, lparam uintptr) uintptr {
	switch m {
	case wmGetMinMax:
		k := (*minmax)(unsafe.Pointer(lparam))
		k.minTrack.x = int32(a.sc(660))
		k.minTrack.y = int32(a.sc(566))
		return 0
	case wmSize:
		if a.c.title != 0 {
			a.layout()
		}
		return 0
	case wmCommand:
		id := int(wparam & 0xFFFF)
		if id == idRemember {
			if wparam>>16 == 0 {
				a.toggleRemember()
			}
			return 0
		}
		if id == idBudget {
			if wparam>>16 == cbnSelChange {
				a.updateButtons()
			}
			return 0
		}
		if id >= idBlender && id <= idProject {
			a.pick(id)
			return 0
		}
		if id >= idDemo && id <= idJob {
			a.execute(id)
			return 0
		}
	case wmNewLog:
		a.refreshLog()
		return 0
	case wmClose:
		if a.cancel != nil {
			answer, _, _ := pMessageBox.Call(h, p(unsafe.Pointer(w("Cancel the active Blender task? The window stays open until it stops."))), p(unsafe.Pointer(w(appName))), 0x24)
			if answer == 6 {
				a.execute(idCancel)
			}
			return 0
		}
	case wmDestroy:
		for _, font := range []uintptr{a.headingFont, a.logFont, a.font} {
			if font != 0 {
				pDeleteObject.Call(font)
			}
		}
		pPostQuit.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProc.Call(h, uintptr(m), wparam, lparam)
	return r
}

func hideBackgroundConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

func getConsoleFile(num uint32, fallback *os.File) *os.File {
	value, _, _ := pGetStd.Call(uintptr(num))
	if value == 0 || value == ^uintptr(0) {
		return fallback
	}
	return os.NewFile(value, fallback.Name())
}
func main() {
	if len(os.Args) > 1 {
		pAttachConsole.Call(0xFFFFFFFF)
		os.Exit(cli(os.Args[1:], getConsoleFile(0xFFFFFFF5, os.Stdout), getConsoleFile(0xFFFFFFF4, os.Stderr)))
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if pSetDPI.Find() == nil {
		pSetDPI.Call()
	}
	hr, _, _ := pOleInit.Call(0)
	if int32(hr) >= 0 {
		defer pOleUninit.Call()
	}
	a.dpi = 96
	a.hinst, _, _ = pGetModule.Call(0)
	cursor, _, _ := pLoadCursor.Call(0, 32512)
	icon, _, _ := pLoadIcon.Call(0, 32512)
	class := w("SwageWindow")
	c := wnd{style: 3, proc: callback, instance: a.hinst, cursor: cursor, icon: icon, background: 6, className: class}
	c.size = uint32(unsafe.Sizeof(c))
	atom, _, _ := pRegisterClass.Call(p(unsafe.Pointer(&c)))
	if atom == 0 {
		return
	}
	h, _, _ := pCreateWindow.Call(0, p(unsafe.Pointer(class)), p(unsafe.Pointer(w(appName))), wsOverlappedWindow|wsClipChildren, 0x80000000, 0x80000000, 820, 630, 0, 0, a.hinst, 0)
	if h == 0 {
		return
	}
	a.hwnd = h
	if pGetDPI.Find() == nil {
		if d, _, _ := pGetDPI.Call(h); d >= 96 {
			a.dpi = int(d)
		}
	}
	pSetWindowPos.Call(h, 0, 0, 0, uintptr(a.sc(820)), uintptr(a.sc(692)), 0x0002|0x0004)
	a.init()
	pShowWindow.Call(h, 1)
	pUpdateWindow.Call(h)
	var message msg
	mp := p(unsafe.Pointer(&message))
	for {
		res, _, _ := pGetMessage.Call(mp, 0, 0, 0)
		if int32(res) <= 0 {
			break
		}
		consumed, _, _ := pIsDialogMessage.Call(h, mp)
		if consumed == 0 {
			pTranslate.Call(mp)
			pDispatch.Call(mp)
		}
	}
	runtime.KeepAlive(class)
}
