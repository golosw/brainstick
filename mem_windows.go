//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

type memoriaStatusEx struct {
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

func memoriaDisponibleGB() float64 {
	var m memoriaStatusEx
	m.Length = uint32(unsafe.Sizeof(m))
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")
	ok, _, _ := proc.Call(uintptr(unsafe.Pointer(&m)))
	if ok == 0 {
		return 0
	}
	return float64(m.AvailPhys) / 1e9
}
