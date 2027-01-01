//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	shell32              = syscall.NewLazyDLL("shell32.dll")
	ole32                = syscall.NewLazyDLL("ole32.dll")
	procSHGetKnownFolder = shell32.NewProc("SHGetKnownFolderPath")
	procShellExecute     = shell32.NewProc("ShellExecuteW")
	procCoTaskMemFree    = ole32.NewProc("CoTaskMemFree")
)

// FOLDERID_Downloads {374DE290-123F-4565-9164-39C4925E467B}
var folderDownloads = syscall.GUID{Data1: 0x374DE290, Data2: 0x123F, Data3: 0x4565,
	Data4: [8]byte{0x91, 0x64, 0x39, 0xC4, 0x92, 0x5E, 0x46, 0x7B}}

func downloadsDir() string {
	var p *uint16
	r, _, _ := procSHGetKnownFolder.Call(uintptr(unsafe.Pointer(&folderDownloads)), 0, 0, uintptr(unsafe.Pointer(&p)))
	if r != 0 || p == nil {
		return ""
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	return syscall.UTF16ToString(unsafe.Slice(p, 32768))
}

func saveDirs() []string {
	home, _ := os.UserHomeDir()
	return []string{downloadsDir(), filepath.Join(home, "Downloads"), home}
}

func afterSave(string) {}

func platformSave(string, []byte) (string, bool, error) { return "", false, nil }

// printPDF открывает лист в программе просмотра PDF по умолчанию (обычно Edge).
func printPDF(path, _ string, _ bool) error {
	verb, _ := syscall.UTF16PtrFromString("open")
	file, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	r, _, _ := procShellExecute.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(file)), 0, 0, 1)
	if r <= 32 {
		return errors.New(T("Could not open the PDF: no PDF viewer. File:") + " " + path)
	}
	return nil
}

func printHint() string {
	return T("The sheet is open in the PDF viewer — print it from there (Ctrl+P), scale “Actual size” / 100%.")
}
