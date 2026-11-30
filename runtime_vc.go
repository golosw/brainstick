package main

// Requisito de Windows (mejora 9): llama-server.exe necesita el «Visual C++
// Redistributable 2015-2022 (x64)». Un PC limpio no lo trae y el servidor muere al
// arrancar con 0xc0000135 (STATUS_DLL_NOT_FOUND) sin escribir nada. BrainStick lo
// detecta, descarga el instalador oficial de Microsoft, comprueba su firma y lo
// instala (Windows pide permiso de administrador en una ventana). .NET/Framework no
// hace falta: BrainStick es un exe de Go y llama-server es nativo.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	codigoDLLNoEncontrada = 0xc0000135
	urlVCRedist           = "https://aka.ms/vs/17/release/vc_redist.x64.exe"
)

// dllsVC son las DLL de runtime que necesita llama-server.
var dllsVC = []string{"vcruntime140.dll", "vcruntime140_1.dll", "msvcp140.dll"}

// faltanDLLsVC devuelve las DLL de dllsVC que no están en dir.
func faltanDLLsVC(dir string) []string {
	var f []string
	for _, d := range dllsVC {
		if _, err := os.Stat(filepath.Join(dir, d)); err != nil {
			f = append(f, d)
		}
	}
	return f
}

func system32() string {
	r := os.Getenv("SystemRoot")
	if r == "" {
		r = `C:\Windows`
	}
	return filepath.Join(r, "System32")
}

// codigoSalida devuelve el código de salida de un error de exec (o -1).
func codigoSalida(err error) uint32 {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return uint32(ee.ExitCode())
	}
	return 0
}

// necesitaVCRedist: el motor no arranca por DLL ausente Y es porque faltan las del
// runtime de VC (no vulkan-1.dll u otra, que el redistributable no arregla).
func necesitaVCRedist(codigo uint32, faltan []string) bool {
	return codigo == codigoDLLNoEncontrada && len(faltan) > 0
}

// interpretarInstalacionVC traduce el código de salida de vc_redist.
func interpretarInstalacionVC(codigo uint32) (ok bool, detalle string) {
	switch codigo {
	case 0:
		return true, ""
	case 3010:
		return true, tr("instalado; Windows pide reiniciar, pero normalmente ya funciona", "installed; Windows asks for a restart, but it usually works already")
	case 1638:
		return true, tr("ya había una versión igual o más nueva", "an equal or newer version was already present")
	case 1223, 1602:
		return false, tr("cancelaste el permiso de administrador", "the administrator prompt was cancelled")
	}
	return false, fmt.Sprintf(tr("el instalador devolvió el código %d", "the installer returned code %d"), codigo)
}

// verificarFirmaMicrosoft comprueba la firma Authenticode del instalador con la
// API del propio Windows (PowerShell); sin ella no se ejecuta.
func verificarFirmaMicrosoft(ruta string) error {
	if runtime.GOOS != "windows" {
		return errors.New("solo Windows")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	script := `$s = Get-AuthenticodeSignature -LiteralPath $args[0]; ` +
		`if ($s.Status -eq 'Valid' -and $s.SignerCertificate.Subject -like '*O=Microsoft Corporation*') { 'OK' } else { 'MAL ' + $s.Status }`
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script, ruta)
	ocultarVentana(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("comprobación de firma: %v: %s", err, cortar(strings.TrimSpace(string(out)), 200))
	}
	if r := strings.TrimSpace(string(out)); r != "OK" {
		return fmt.Errorf(tr("firma del instalador no válida (%s)", "installer signature not valid (%s)"), r)
	}
	return nil
}

// instalarVCRedist descarga, verifica e instala el redistributable.
func instalarVCRedist() error {
	logLinea("INFO", tr("Falta el componente «Visual C++ Redistributable» de Microsoft; lo instalo (Windows pedirá permiso de administrador: pulsa «Sí»).",
		"The Microsoft «Visual C++ Redistributable» is missing; installing it (Windows will ask for administrator permission: click «Yes»)."))
	dest := filepath.Join(downloadsDir, "vc_redist.x64.exe")
	os.Remove(dest)
	if err := descargar(urlVCRedist, dest, "vc_redist.x64.exe", ""); err != nil {
		return err
	}
	if err := verificarFirmaMicrosoft(dest); err != nil {
		os.Remove(dest)
		return err
	}
	logLinea("INFO", tr("Firma de Microsoft verificada; instalando…", "Microsoft signature verified; installing…"))
	codigo, err := ejecutarElevado(dest, "/install /quiet /norestart")
	if err != nil {
		return fmt.Errorf(tr("no se pudo lanzar el instalador: %w", "could not start the installer: %w"), err)
	}
	ok, detalle := interpretarInstalacionVC(codigo)
	if !ok {
		return errors.New(detalle)
	}
	if detalle != "" {
		logLinea("INFO", detalle)
	}
	os.Remove(dest)
	return nil
}

// asegurarRuntimeVC comprueba que el motor arranca (`--version`); si muere por
// 0xc0000135 y faltan las DLL de VC, las instala y vuelve a comprobar.
func asegurarRuntimeVC(exe string) error {
	comprobar := func() (uint32, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "--version")
		ocultarVentana(cmd)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return codigoSalida(err), fmt.Errorf("%v: %s", err, cortar(strings.TrimSpace(string(out)), 200))
		}
		return 0, nil
	}
	codigo, err := comprobar()
	if err == nil {
		return nil
	}
	if runtime.GOOS != "windows" || !necesitaVCRedist(codigo, faltanDLLsVC(system32())) {
		return fmt.Errorf(tr("el motor no arranca (código %#x): %w", "the engine does not start (code %#x): %w"), codigo, err)
	}
	if err := instalarVCRedist(); err != nil {
		return fmt.Errorf(tr("falta Visual C++ y no pude instalarlo: %w. Instálalo a mano desde %s", "Visual C++ is missing and I could not install it: %w. Install it by hand from %s"), err, urlVCRedist)
	}
	if codigo, err = comprobar(); err != nil {
		return fmt.Errorf(tr("instalado Visual C++ pero el motor sigue sin arrancar (código %#x): %w", "Visual C++ installed but the engine still does not start (code %#x): %w"), codigo, err)
	}
	logLinea("INFO", tr("Visual C++ instalado; el motor ya arranca.", "Visual C++ installed; the engine now starts."))
	return nil
}
