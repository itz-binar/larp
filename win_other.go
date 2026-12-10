//go:build !windows

// Stand-ins so the logic builds and is tested off Windows. The real calls are in win_windows.go.
package main

import (
	"os/exec"
	"runtime"
)

func platformInit()   {}
func setTitle(string) {}
func detectHardware() Hardware {
	// Off Windows (tests and previews of the window): a sample PC.
	return Hardware{GPU: "NVIDIA GeForce RTX 5080", VendorID: 0x10DE, VramMB: 16303, Driver: "32.0.16.2124",
		RAMGB: 56, Threads: runtime.NumCPU(), CPU: "AMD Ryzen 7 9800X3D 8-Core Processor"}
}
func fixedDrives() []string                             { return nil }
func pickFolder(string) string                          { return "" }
func runElevated(file, params, dir string) (int, error) { return 1, nil }
func openShell(string)                                  {}

func freeBytes(string) uint64 { return 0 }

// screenSize off Windows: the sample PC's screen.
func screenSize() (int, int) { return 1920, 1080 }

func hideConsole()                            {}
func openAppWindow(url, profile string) error { return nil }

func command(name string, args ...string) *exec.Cmd { return exec.Command(name, args...) }
func noteConsole()                                  {}
func ensureConsole()                                {}
func showError(text string)                         { println(text) }

var guiOnly bool
