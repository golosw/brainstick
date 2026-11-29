//go:build windows

package main

import (
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// nombreCPU lee ProcessorNameString del registro (solo lectura).
func nombreCPU() string {
	var k syscall.Handle
	ruta, _ := syscall.UTF16PtrFromString(`HARDWARE\DESCRIPTION\System\CentralProcessor\0`)
	if err := syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, ruta, 0, syscall.KEY_READ, &k); err != nil {
		return "desconocida"
	}
	defer syscall.RegCloseKey(k)
	nombre, _ := syscall.UTF16PtrFromString("ProcessorNameString")
	buf := make([]uint16, 256)
	n := uint32(len(buf) * 2)
	var tipo uint32
	if err := syscall.RegQueryValueEx(k, nombre, nil, &tipo, (*byte)(unsafe.Pointer(&buf[0])), &n); err != nil {
		return "desconocida"
	}
	return limpiarNombreCPU(syscall.UTF16ToString(buf))
}

func memoriaTotalGB() float64 {
	var m memoriaStatusEx
	m.Length = uint32(unsafe.Sizeof(m))
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")
	ok, _, _ := proc.Call(uintptr(unsafe.Pointer(&m)))
	if ok == 0 {
		return 0
	}
	return float64(m.TotalPhys) / 1e9
}

// idiomaSistema usa el idioma de la interfaz de Windows (LANGID primario).
func idiomaSistema() string {
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GetUserDefaultUILanguage")
	id, _, _ := proc.Call()
	if id == 0 {
		return ""
	}
	if id&0x3ff == 0x0a { // LANG_SPANISH
		return "es"
	}
	return "en"
}

func leerRegistroTexto(rutaClave, valor string) string {
	var k syscall.Handle
	ruta, _ := syscall.UTF16PtrFromString(rutaClave)
	if err := syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, ruta, 0, syscall.KEY_READ, &k); err != nil {
		return ""
	}
	defer syscall.RegCloseKey(k)
	nombre, _ := syscall.UTF16PtrFromString(valor)
	buf := make([]uint16, 256)
	n := uint32(len(buf) * 2)
	var tipo uint32
	if err := syscall.RegQueryValueEx(k, nombre, nil, &tipo, (*byte)(unsafe.Pointer(&buf[0])), &n); err != nil {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

// versionSistema: "Windows 11 Pro 23H2 (build 22631)". El registro sigue
// diciendo "Windows 10" en Windows 11; se corrige por el número de build.
func versionSistema() string {
	clave := `SOFTWARE\Microsoft\Windows NT\CurrentVersion`
	producto := leerRegistroTexto(clave, "ProductName")
	build := leerRegistroTexto(clave, "CurrentBuild")
	if n, err := strconv.Atoi(build); err == nil && n >= 22000 {
		producto = strings.Replace(producto, "Windows 10", "Windows 11", 1)
	}
	if producto == "" {
		producto = "Windows"
	}
	if v := leerRegistroTexto(clave, "DisplayVersion"); v != "" {
		producto += " " + v
	}
	if build != "" {
		producto += " (build " + build + ")"
	}
	return producto
}

// sistemaArchivos: NTFS, exFAT, FAT32... de la unidad que contiene ruta.
func sistemaArchivos(ruta string) string {
	raiz := filepath.VolumeName(ruta) + `\`
	p, err := syscall.UTF16PtrFromString(raiz)
	if err != nil {
		return "desconocido"
	}
	buf := make([]uint16, 64)
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GetVolumeInformationW")
	ok, _, _ := proc.Call(uintptr(unsafe.Pointer(p)), 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if ok == 0 {
		return "desconocido"
	}
	return syscall.UTF16ToString(buf)
}
