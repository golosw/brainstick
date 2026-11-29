//go:build windows

package main

import (
	"path/filepath"
	"syscall"
	"unsafe"
)

func espacioLibre(path string) (uint64, error) {
	raiz := filepath.VolumeName(path)
	if raiz == "" {
		raiz = path
	}
	ptr, err := syscall.UTF16PtrFromString(raiz)
	if err != nil {
		return 0, err
	}
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")
	var libre, total, totalLibre uint64
	r, _, err := proc.Call(
		uintptr(unsafe.Pointer(ptr)),
		uintptr(unsafe.Pointer(&libre)),
		uintptr(unsafe.Pointer(&total)),
		uintptr(unsafe.Pointer(&totalLibre)),
	)
	if r == 0 {
		return 0, err
	}
	return libre, nil
}
