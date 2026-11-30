//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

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

// ejecutarElevado lanza exe con el verbo «runas» (Windows muestra el UAC), espera a
// que termine y devuelve su código de salida.
func ejecutarElevado(exe, args string) (uint32, error) {
	const seeMaskNoCloseProcess = 0x40
	verbo, _ := syscall.UTF16PtrFromString("runas")
	f, _ := syscall.UTF16PtrFromString(exe)
	p, _ := syscall.UTF16PtrFromString(args)
	info := shellExecuteInfo{Mask: seeMaskNoCloseProcess, Verb: verbo, File: f, Parameters: p, Show: 0}
	info.Size = uint32(unsafe.Sizeof(info))
	r, _, err := syscall.NewLazyDLL("shell32.dll").NewProc("ShellExecuteExW").Call(uintptr(unsafe.Pointer(&info)))
	if r == 0 {
		if en, ok := err.(syscall.Errno); ok && en == 1223 { // ERROR_CANCELLED
			return 1223, nil
		}
		return 0, err
	}
	defer syscall.CloseHandle(info.Process)
	if ev, err := syscall.WaitForSingleObject(info.Process, syscall.INFINITE); err != nil || ev != syscall.WAIT_OBJECT_0 {
		return 0, err
	}
	var cod uint32
	if err := syscall.GetExitCodeProcess(info.Process, &cod); err != nil {
		return 0, err
	}
	return cod, nil
}
