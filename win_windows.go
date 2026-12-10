//go:build windows

// Windows calls, made straight through the system DLLs: no cmd.exe, no PowerShell.
package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")
	dxgi     = syscall.NewLazyDLL("dxgi.dll")
	user32   = syscall.NewLazyDLL("user32.dll")

	pSetConsoleMode       = kernel32.NewProc("SetConsoleMode")
	pSetConsoleTitleW     = kernel32.NewProc("SetConsoleTitleW")
	pSetConsoleOutputCP   = kernel32.NewProc("SetConsoleOutputCP")
	pGlobalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
	pGetLogicalDrives     = kernel32.NewProc("GetLogicalDrives")
	pGetDriveTypeW        = kernel32.NewProc("GetDriveTypeW")
	pGetDiskFreeSpaceExW  = kernel32.NewProc("GetDiskFreeSpaceExW")
	pGetConsoleWindow     = kernel32.NewProc("GetConsoleWindow")
	pShellExecuteExW      = shell32.NewProc("ShellExecuteExW")
	pSHBrowseForFolderW   = shell32.NewProc("SHBrowseForFolderW")
	pSHGetPathFromIDListW = shell32.NewProc("SHGetPathFromIDListW")
	pCoInitializeEx       = ole32.NewProc("CoInitializeEx")
	pCoTaskMemFree        = ole32.NewProc("CoTaskMemFree")
	pCreateDXGIFactory1   = dxgi.NewProc("CreateDXGIFactory1")
	pSetForegroundWindow  = user32.NewProc("SetForegroundWindow")
	pEnumDisplaySettingsW = user32.NewProc("EnumDisplaySettingsW")
)

func init() {
	// The folder picker and DXGI want one COM apartment on one thread.
	runtime.LockOSThread()
}

func platformInit() {
	pCoInitializeEx.Call(0, 2) // COINIT_APARTMENTTHREADED
	pSetConsoleOutputCP.Call(65001)
	// ANSI colours: ENABLE_PROCESSED_OUTPUT | ENABLE_WRAP_AT_EOL_OUTPUT | ENABLE_VIRTUAL_TERMINAL_PROCESSING
	if h, err := syscall.GetStdHandle(syscall.STD_OUTPUT_HANDLE); err == nil {
		var mode uint32
		if syscall.GetConsoleMode(h, &mode) == nil {
			r, _, _ := pSetConsoleMode.Call(uintptr(h), uintptr(mode|0x1|0x2|0x4))
			colorOK = r != 0
		}
	}
}

func setTitle(t string) {
	p, _ := syscall.UTF16PtrFromString(t)
	pSetConsoleTitleW.Call(uintptr(unsafe.Pointer(p)))
}

// ------------------------------------------------------------------ registry

func regString(root syscall.Handle, path, name string) string {
	var k syscall.Handle
	p, _ := syscall.UTF16PtrFromString(path)
	if syscall.RegOpenKeyEx(root, p, 0, syscall.KEY_READ, &k) != nil {
		return ""
	}
	defer syscall.RegCloseKey(k)
	return regValueString(k, name)
}

func regValueString(k syscall.Handle, name string) string {
	n, _ := syscall.UTF16PtrFromString(name)
	var typ, size uint32
	if syscall.RegQueryValueEx(k, n, nil, &typ, nil, &size) != nil || size == 0 {
		return ""
	}
	buf := make([]uint16, size/2+1)
	if syscall.RegQueryValueEx(k, n, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &size) != nil {
		return ""
	}
	if typ != syscall.REG_SZ && typ != syscall.REG_EXPAND_SZ {
		return ""
	}
	return strings.TrimSpace(syscall.UTF16ToString(buf))
}

func regQword(root syscall.Handle, path, name string) uint64 {
	var k syscall.Handle
	p, _ := syscall.UTF16PtrFromString(path)
	if syscall.RegOpenKeyEx(root, p, 0, syscall.KEY_READ, &k) != nil {
		return 0
	}
	defer syscall.RegCloseKey(k)
	n, _ := syscall.UTF16PtrFromString(name)
	var typ uint32
	var v uint64
	size := uint32(8)
	if syscall.RegQueryValueEx(k, n, nil, &typ, (*byte)(unsafe.Pointer(&v)), &size) != nil || size != 8 {
		return 0
	}
	return v
}

// driverInfo finds the display driver's version and its own video-memory figure (MB) for the
// adapter named desc.
func driverInfo(desc string) (string, uint64) {
	const class = `SYSTEM\CurrentControlSet\Control\Class\{4d36e968-e325-11ce-bfc1-08002be10318}`
	var k syscall.Handle
	p, _ := syscall.UTF16PtrFromString(class)
	if syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, p, 0, syscall.KEY_READ, &k) != nil {
		return "", 0
	}
	defer syscall.RegCloseKey(k)
	for i := uint32(0); i < 64; i++ {
		name := make([]uint16, 256)
		n := uint32(len(name))
		if syscall.RegEnumKeyEx(k, i, &name[0], &n, nil, nil, nil, nil) != nil {
			break
		}
		sub := class + `\` + syscall.UTF16ToString(name[:n])
		if strings.EqualFold(regString(syscall.HKEY_LOCAL_MACHINE, sub, "DriverDesc"), desc) {
			return regString(syscall.HKEY_LOCAL_MACHINE, sub, "DriverVersion"),
				regQword(syscall.HKEY_LOCAL_MACHINE, sub, "HardwareInformation.qwMemorySize") >> 20
		}
	}
	return "", 0
}

// ------------------------------------------------------------------ hardware

type guid struct {
	d1     uint32
	d2, d3 uint16
	d4     [8]byte
}

var iidIDXGIFactory1 = guid{0x770aae78, 0xf26f, 0x4dba, [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}

type adapterDesc1 struct {
	Description           [128]uint16
	VendorID              uint32
	DeviceID              uint32
	SubSysID              uint32
	Revision              uint32
	DedicatedVideoMemory  uintptr
	DedicatedSystemMemory uintptr
	SharedSystemMemory    uintptr
	LuidLow               uint32
	LuidHigh              int32
	Flags                 uint32
}

// comObj is a COM object: its first word points at its table of methods.
type comObj struct{ vtbl *[64]uintptr }

// vcall calls method i of a COM object.
func vcall(obj *comObj, i int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(obj.vtbl[i], append([]uintptr{uintptr(unsafe.Pointer(obj))}, args...)...)
	return r
}

// bestAdapter asks DXGI for the hardware adapter with the most video memory.
func bestAdapter() (name string, vendor uint32, vram uint64) {
	if pCreateDXGIFactory1.Find() != nil {
		return
	}
	var factory *comObj
	if r, _, _ := pCreateDXGIFactory1.Call(uintptr(unsafe.Pointer(&iidIDXGIFactory1)), uintptr(unsafe.Pointer(&factory))); r != 0 || factory == nil {
		return
	}
	defer vcall(factory, 2) // Release
	for i := uintptr(0); i < 16; i++ {
		var adapter *comObj
		if vcall(factory, 12, i, uintptr(unsafe.Pointer(&adapter))) != 0 || adapter == nil { // EnumAdapters1
			break
		}
		var d adapterDesc1
		ok := vcall(adapter, 10, uintptr(unsafe.Pointer(&d))) == 0 // GetDesc1
		vcall(adapter, 2)
		if !ok || d.Flags&2 != 0 || d.VendorID == 0x1414 { // software / Microsoft Basic Render
			continue
		}
		if m := uint64(d.DedicatedVideoMemory); m >= vram {
			name, vendor, vram = syscall.UTF16ToString(d.Description[:]), d.VendorID, m
		}
	}
	return
}

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

func detectHardware() Hardware {
	h := Hardware{Threads: runtime.NumCPU(), GPU: "unknown"}
	var m memoryStatusEx
	m.Length = uint32(unsafe.Sizeof(m))
	if r, _, _ := pGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m))); r != 0 {
		h.RAMGB = int((m.TotalPhys + (1 << 29)) >> 30)
	}
	h.CPU = regString(syscall.HKEY_LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, "ProcessorNameString")
	if name, vendor, vram := bestAdapter(); name != "" {
		var regMB uint64
		h.GPU, h.VendorID = name, vendor
		h.Driver, regMB = driverInfo(name)
		h.VramMB = SaneVramMB(vram>>20, regMB)
	}
	return h
}

// ------------------------------------------------------------------ drives, folders

func fixedDrives() []string {
	mask, _, _ := pGetLogicalDrives.Call()
	var out []string
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		p, _ := syscall.UTF16PtrFromString(root)
		if t, _, _ := pGetDriveTypeW.Call(uintptr(unsafe.Pointer(p))); t == 3 { // DRIVE_FIXED
			out = append(out, root)
		}
	}
	return out
}

type browseInfo struct {
	Owner       uintptr
	Root        uintptr
	DisplayName *uint16
	Title       *uint16
	Flags       uint32
	Callback    uintptr
	LParam      uintptr
	Image       int32
}

// pickFolder shows Windows' own folder picker; "" when cancelled.
func pickFolder(title string) string {
	disp := make([]uint16, 260)
	t, _ := syscall.UTF16PtrFromString(title)
	hwnd, _, _ := pGetConsoleWindow.Call()
	if theUI != nil && theUI.hwnd != 0 {
		hwnd = theUI.hwnd
	}
	bi := browseInfo{Owner: hwnd, DisplayName: &disp[0], Title: t, Flags: 0x1 | 0x40} // BIF_RETURNONLYFSDIRS | BIF_NEWDIALOGSTYLE
	pidl, _, _ := pSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return ""
	}
	defer pCoTaskMemFree.Call(pidl)
	path := make([]uint16, 32768)
	if r, _, _ := pSHGetPathFromIDListW.Call(pidl, uintptr(unsafe.Pointer(&path[0]))); r == 0 {
		return ""
	}
	if hwnd != 0 {
		pSetForegroundWindow.Call(hwnd)
	}
	return syscall.UTF16ToString(path)
}

// ------------------------------------------------------------------ starting programs

type shellExecuteInfo struct {
	Size       uint32
	Mask       uint32
	Hwnd       uintptr
	Verb       *uint16
	File       *uint16
	Parameters *uint16
	Directory  *uint16
	Show       int32
	InstApp    uintptr
	IDList     uintptr
	Class      *uint16
	KeyClass   uintptr
	HotKey     uint32
	Icon       uintptr
	Process    syscall.Handle
}

func shellExecute(verb, file, params, dir string, wait bool) (int, error) {
	v, _ := syscall.UTF16PtrFromString(verb)
	f, _ := syscall.UTF16PtrFromString(file)
	p, _ := syscall.UTF16PtrFromString(params)
	d, _ := syscall.UTF16PtrFromString(dir)
	hwnd, _, _ := pGetConsoleWindow.Call()
	sei := shellExecuteInfo{Mask: 0x40 | 0x400, Hwnd: hwnd, Verb: v, File: f, Parameters: p, Directory: d, Show: 1} // NOCLOSEPROCESS | FLAG_NO_UI
	sei.Size = uint32(unsafe.Sizeof(sei))
	if r, _, err := pShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei))); r == 0 {
		return -1, err
	}
	if sei.Process == 0 {
		return 0, nil
	}
	defer syscall.CloseHandle(sei.Process)
	if !wait {
		return 0, nil
	}
	syscall.WaitForSingleObject(sei.Process, syscall.INFINITE)
	var code uint32
	syscall.GetExitCodeProcess(sei.Process, &code)
	return int(code), nil
}

// runElevated starts a program as administrator (Windows asks first) and waits for it.
func runElevated(file, params, dir string) (int, error) {
	return shellExecute("runas", file, params, dir, true)
}

// openShell opens a file, folder or link the way Explorer does.
func openShell(target string) { shellExecute("open", target, "", "", false) }

// freeBytes is the space free to this user on the drive holding path (0: unknown).
func freeBytes(path string) uint64 {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0
	}
	var free uint64
	if r, _, _ := pGetDiskFreeSpaceExW.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&free)), 0, 0); r == 0 {
		return 0
	}
	return free
}

var pShowWindow = user32.NewProc("ShowWindow")

// hideConsole hides the console window once the ITZBINAR window is open.
func hideConsole() {
	if hwnd, _, _ := pGetConsoleWindow.Call(); hwnd != 0 {
		pShowWindow.Call(hwnd, 0) // SW_HIDE
	}
}

// appBrowser finds Edge, else Chrome: both have an app mode (a window of its own).
func appBrowser() string {
	const appPaths = `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\`
	for _, exe := range []string{"msedge.exe", "chrome.exe"} {
		for _, root := range []syscall.Handle{syscall.HKEY_LOCAL_MACHINE, syscall.HKEY_CURRENT_USER} {
			if p := regString(root, appPaths+exe, ""); p != "" {
				if _, err := os.Stat(strings.Trim(p, `"`)); err == nil {
					return strings.Trim(p, `"`)
				}
			}
		}
		sub := `Microsoft\Edge\Application\msedge.exe`
		if exe == "chrome.exe" {
			sub = `Google\Chrome\Application\chrome.exe`
		}
		for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
			if base := os.Getenv(env); base != "" {
				p := filepath.Join(base, sub)
				if _, err := os.Stat(p); err == nil {
					return p
				}
			}
		}
	}
	return ""
}

// openAppWindow opens url in Edge's (or Chrome's) app mode with its own profile folder; with
// neither, in the default browser.
func openAppWindow(url, profile string) error {
	if b := appBrowser(); b != "" {
		_ = os.MkdirAll(profile, 0o755)
		cmd := exec.Command(b, "--app="+url, "--user-data-dir="+profile, "--window-size=1320,860",
			"--no-first-run", "--no-default-browser-check", "--disable-features=Translate")
		if err := cmd.Start(); err == nil {
			go cmd.Wait()
			return nil
		}
	}
	if _, err := shellExecute("open", url, "", "", false); err != nil {
		return err
	}
	return nil
}

// screenSize is the main screen's mode in pixels (not scaled by Windows' display scaling), 0 0
// when it cannot be read: EnumDisplaySettingsW's DEVMODEW, dmPelsWidth and dmPelsHeight.
func screenSize() (int, int) {
	var dm [220]byte
	*(*uint16)(unsafe.Pointer(&dm[68])) = uint16(len(dm)) // dmSize
	const enumCurrentSettings = 0xFFFFFFFF
	if r, _, _ := pEnumDisplaySettingsW.Call(0, uintptr(enumCurrentSettings), uintptr(unsafe.Pointer(&dm[0]))); r == 0 {
		return 0, 0
	}
	return int(*(*uint32)(unsafe.Pointer(&dm[172]))), int(*(*uint32)(unsafe.Pointer(&dm[176])))
}

// guiOnly: started with no console (ITZBINAR.exe is a windows program): the game layer and its
// tools then run with no console window of their own either.
var guiOnly bool

// command is exec.Command, its program shown no console window when ITZBINAR has none.
func command(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	if guiOnly {
		c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	}
	return c
}

var (
	pAllocConsole  = kernel32.NewProc("AllocConsole")
	pAttachConsole = kernel32.NewProc("AttachConsole")
	pSetStdHandle  = kernel32.NewProc("SetStdHandle")
)

// noteConsole: whether ITZBINAR has a console (started from one, or a console build).
func noteConsole() {
	h, _, _ := pGetConsoleWindow.Call()
	guiOnly = h == 0
}

// ensureConsole gives the console menu and the direct starts a console window of their own
// (the window build has none), and points the standard streams at it.
func ensureConsole() {
	if h, _, _ := pGetConsoleWindow.Call(); h != 0 {
		return
	}
	if r, _, _ := pAttachConsole.Call(^uintptr(0)); r == 0 { // ATTACH_PARENT_PROCESS
		pAllocConsole.Call()
	}
	if out, err := os.OpenFile("CONOUT$", os.O_RDWR, 0); err == nil {
		os.Stdout, os.Stderr = out, out
		pSetStdHandle.Call(uintptr(^uint32(10)), out.Fd()) // STD_OUTPUT_HANDLE (-11)
		pSetStdHandle.Call(uintptr(^uint32(11)), out.Fd()) // STD_ERROR_HANDLE (-12)
	}
	if in, err := os.OpenFile("CONIN$", os.O_RDWR, 0); err == nil {
		os.Stdin = in
		pSetStdHandle.Call(uintptr(^uint32(9)), in.Fd()) // STD_INPUT_HANDLE (-10)
	}
	guiOnly = false
	platformInit()
}

// showError: a message box, for an error before any window (the window build has no console).
func showError(text string) {
	pMessageBoxW.Call(0, uintptr(unsafe.Pointer(u16(text))), uintptr(unsafe.Pointer(u16("ITZBINAR"))), 0x10)
}
