//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"
)

const configKey = `Software\Swage Studio`

var user32 = syscall.NewLazyDLL("user32.dll")
var shell32 = syscall.NewLazyDLL("shell32.dll")
var ole32 = syscall.NewLazyDLL("ole32.dll")
var msgBox = user32.NewProc("MessageBoxW")
var shellExecute = shell32.NewProc("ShellExecuteW")
var knownFolder = shell32.NewProc("SHGetKnownFolderPath")
var coFree = ole32.NewProc("CoTaskMemFree")

func u(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }
func show(msg string) {
	msgBox.Call(0, uintptr(unsafe.Pointer(u(msg))), uintptr(unsafe.Pointer(u("Swage Studio"))), 0x30)
}
func hideProbe(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
func registryValue(name string) (string, error) {
	var k syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, u(configKey), 0, syscall.KEY_QUERY_VALUE, &k); err != nil {
		return "", err
	}
	defer syscall.RegCloseKey(k)
	var typ, n uint32
	if err := syscall.RegQueryValueEx(k, u(name), nil, &typ, nil, &n); err != nil {
		return "", err
	}
	if typ != syscall.REG_SZ || n < 2 || n > 64*1024 || n%2 != 0 {
		return "", fmt.Errorf("invalid Swage Studio setting")
	}
	b := make([]uint16, n/2)
	if err := syscall.RegQueryValueEx(k, u(name), nil, &typ, (*byte)(unsafe.Pointer(&b[0])), &n); err != nil {
		return "", err
	}
	if typ != syscall.REG_SZ || n%2 != 0 || n/2 > uint32(len(b)) {
		return "", fmt.Errorf("invalid Swage Studio setting")
	}
	return syscall.UTF16ToString(b[:n/2]), nil
}

type guid struct {
	A    uint32
	B, C uint16
	D    [8]byte
}

var localAppData = guid{0xF1B32785, 0x6FBA, 0x4FCF, [8]byte{0x9D, 0x55, 0x7B, 0x8E, 0x7F, 0x15, 0x70, 0x91}}

func localAppDataPath() (string, error) {
	var p *uint16
	hr, _, _ := knownFolder.Call(uintptr(unsafe.Pointer(&localAppData)), 0, 0, uintptr(unsafe.Pointer(&p)))
	if int32(hr) < 0 || p == nil {
		return "", fmt.Errorf("Windows could not locate Local AppData")
	}
	defer coFree.Call(uintptr(unsafe.Pointer(p)))
	b := unsafe.Slice(p, 32768)
	for i, v := range b {
		if v == 0 {
			return syscall.UTF16ToString(b[:i]), nil
		}
	}
	return "", fmt.Errorf("Windows returned an invalid Local AppData path")
}
func openGuide(root string) error {
	p, err := safeInstalledFile(root, "START-HERE.txt")
	if err != nil {
		return err
	}
	v, _, _ := shellExecute.Call(0, uintptr(unsafe.Pointer(u("open"))), uintptr(unsafe.Pointer(u(p))), 0, 0, 1)
	if v <= 32 {
		return fmt.Errorf("could not open the guide: %s", p)
	}
	return nil
}

func launch(root string) error {
	configured, err := registryValue("BlenderPath")
	if err != nil {
		return fmt.Errorf("run Swage Studio Setup to choose an installed copy of Blender")
	}
	mode, err := registryValue("ProfileMode")
	if err != nil {
		return fmt.Errorf("run Swage Studio Setup to choose a profile mode")
	}
	if err = packageVerified(root); err != nil {
		return fmt.Errorf("editor files could not be verified. Reinstall from the same release. %w", err)
	}
	blender, version, err := checkBlender(configured)
	if err != nil {
		return err
	}
	var profile string
	if mode == "isolated" {
		local, err := localAppDataPath()
		if err != nil {
			return err
		}
		profile, err = ensureProfile(local, version)
		if err != nil {
			return err
		}
	}
	args, env, err := launchPlan(mode, root, profile, os.Environ())
	if err != nil {
		return err
	}
	cmd := exec.Command(blender, args...)
	cmd.Dir = filepath.Dir(blender)
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		return err
	}
	// Do not wait, terminate Blender or close another Blender process.
	_ = cmd.Process.Release()
	return nil
}

func main() {
	// Called by Setup after a person explicitly chooses a trusted Blender binary.
	if len(os.Args) == 3 && os.Args[1] == "--validate" {
		if _, _, err := checkBlender(os.Args[2]); err != nil {
			os.Exit(1)
		}
		return
	}
	own, err := os.Executable()
	if err == nil {
		own, err = filepath.EvalSymlinks(own)
	}
	if err != nil {
		show("Swage Studio could not resolve its installation directory.")
		os.Exit(1)
	}
	root := filepath.Dir(own)
	if len(os.Args) == 2 && os.Args[1] == "--guide" {
		err = openGuide(root)
	} else if len(os.Args) == 1 {
		err = launch(root)
	} else {
		err = fmt.Errorf("unrecognized launcher option")
	}
	if err != nil {
		show(err.Error())
		os.Exit(1)
	}
}
