//go:build linux

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"
)

// esTerminal dice si f es un terminal real (ioctl TCGETS). /dev/null y las tuberías no lo son.
func esTerminal(f *os.File) bool {
	var t syscall.Termios
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), uintptr(syscall.TCGETS), uintptr(unsafe.Pointer(&t)))
	return e == 0
}

// relanzarEnTerminal: al abrir el ejecutable con doble clic no hay terminal (no hay ventana
// de estado y la entrada llega cerrada). Se relanza dentro de un emulador de terminal, con
// BRAINSTICK_EN_TERMINAL=1 para no repetirlo. Devuelve true si el relanzado arrancó.
func relanzarEnTerminal() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	// (programa, argumentos antes del ejecutable)
	candidatos := [][]string{
		{"gnome-terminal", "--"},
		{"xfce4-terminal", "-x"},
		{"konsole", "-e"},
		{"mate-terminal", "-x"},
		{"xterm", "-e"},
		{"x-terminal-emulator", "-e"},
	}
	for _, c := range candidatos {
		ruta, err := exec.LookPath(c[0])
		if err != nil {
			continue
		}
		cmd := exec.Command(ruta, append(c[1:], exe)...)
		cmd.Dir = filepath.Dir(exe)
		cmd.Env = append(os.Environ(), "BRAINSTICK_EN_TERMINAL=1")
		if err := cmd.Start(); err != nil {
			continue
		}
		go cmd.Wait()
		return true
	}
	return false
}

// separarProceso: el hijo (xdg-open y lo que lance) va en su propia sesión, para que no lo
// alcance el cierre del terminal en cuanto BrainStick termina.
func separarProceso(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
