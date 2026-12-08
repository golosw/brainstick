package main

// Autoactualización (mejora 6): al arrancar consulta la última release de
// BrainStick, descarga el exe nuevo, lo verifica contra SHA256SUMS.txt, lo pone
// en lugar del actual (el viejo queda como .old) y se relanza. El .old se borra
// cuando la versión nueva arranca el servidor en un arranque normal, para poder
// volver atrás si una release sale mala. Cualquier fallo avisa y sigue con la versión
// actual: nunca bloquea el chat.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// assetExe: nombre del ejecutable en la release según el sistema (el workflow publica ambos).
var assetExe = func() string {
	if runtime.GOOS == "windows" {
		return "BrainStick.exe"
	}
	return "BrainStick-linux-x64"
}()

const (
	assetSumas       = "SHA256SUMS.txt"
	envRelanzado     = "BRAINSTICK_RELANZADO"
	maxBytesExe      = 200 << 20
	tiempoConsultaUp = 10 * time.Second
)

// versionSemver convierte "v1.2.3" en [1 2 3]; ok=false si no es una versión de release.
func versionSemver(v string) ([3]int, bool) {
	var r [3]int
	partes := strings.Split(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".")
	if len(partes) != 3 {
		return r, false
	}
	for i, p := range partes {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return r, false
		}
		r[i] = n
	}
	return r, true
}

// esMasNueva: true solo si ambas son versiones válidas y nueva > actual.
func esMasNueva(nueva, actual string) bool {
	a, ok1 := versionSemver(nueva)
	b, ok2 := versionSemver(actual)
	if !ok1 || !ok2 {
		return false
	}
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

// rutaOld: BrainStick.exe -> BrainStick.old.exe; sin extensión, nombre.old.
func rutaOld(exe string) string {
	if ext := filepath.Ext(exe); ext != "" {
		return strings.TrimSuffix(exe, ext) + ".old" + ext
	}
	return exe + ".old"
}

// hashDeSumas busca el hash de nombre en un SHA256SUMS.txt (formato sha256sum).
func hashDeSumas(sumas, nombre string) (string, bool) {
	for _, linea := range strings.Split(sumas, "\n") {
		campos := strings.Fields(linea)
		if len(campos) == 2 && strings.TrimPrefix(campos[1], "*") == nombre && len(campos[0]) == 64 {
			return strings.ToLower(campos[0]), true
		}
	}
	return "", false
}

func buscarAsset(rel Release, nombre string) (Asset, bool) {
	for _, a := range rel.Assets {
		if a.Name == nombre {
			return a, true
		}
	}
	return Asset{}, false
}

func ultimaReleasePropia(cfg Config) (Release, error) {
	var rel Release
	req, err := nuevoRequerimiento(cfg.UpdateAPI)
	if err != nil {
		return rel, err
	}
	cli := &http.Client{Timeout: tiempoConsultaUp, Transport: cliente.Transport}
	resp, err := cli.Do(req)
	if err != nil {
		return rel, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return rel, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return rel, err
	}
	return rel, nil
}

func leerTextoURL(url string) (string, error) {
	req, err := nuevoRequerimiento(url)
	if err != nil {
		return "", err
	}
	cli := &http.Client{Timeout: 30 * time.Second, Transport: cliente.Transport}
	resp, err := cli.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return string(b), err
}

// limpiarOld borra el exe anterior; se llama cuando la versión actual ya ha
// demostrado que arranca el servidor. Tras un relanzamiento no: el proceso padre
// sigue en marcha desde el .old (Windows no deja borrarlo); se borra en el
// siguiente arranque normal.
func limpiarOld() {
	if os.Getenv(envRelanzado) != "" {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	old := rutaOld(exe)
	if _, err := os.Stat(old); err != nil {
		return
	}
	if err := os.Remove(old); err != nil {
		logLinea("AVISO", tr("No pude borrar la versión anterior ", "Could not delete the previous version ")+old+": "+err.Error())
		return
	}
	logLinea("INFO", tr("Actualización confirmada: borrada la versión anterior.", "Update confirmed: previous version deleted."))
}

// comprobarActualizacion devuelve true si se ha relanzado con la versión nueva
// (y por tanto el proceso actual debe terminar con el código devuelto).
func comprobarActualizacion(cfg Config, lector *bufio.Reader) (relanzado bool, codigo int) {
	modo := strings.ToLower(strings.TrimSpace(cfg.AutoUpdate))
	if modo == "off" || os.Getenv(envRelanzado) != "" {
		return false, 0
	}
	if _, ok := versionSemver(version); !ok {
		return false, 0 // compilación de desarrollo: no se actualiza
	}
	rel, err := ultimaReleasePropia(cfg)
	if err != nil {
		logLinea("AVISO", tr("No pude comprobar si hay versión nueva (", "Could not check for a new version (")+err.Error()+tr("); sigo con la actual.", "); continuing with the current one."))
		return false, 0
	}
	if !esMasNueva(rel.TagName, version) {
		return false, 0
	}
	if modo != "auto" {
		fmt.Printf(tr("Hay una versión nueva de BrainStick: %s (tienes %s). ¿Actualizar ahora? [S/n] ", "A new BrainStick version is available: %s (you have %s). Update now? [Y/n] "), rel.TagName, version)
		resp, err := lector.ReadString('\n')
		if err != nil && resp == "" {
			fmt.Println()
			return false, 0
		}
		switch strings.ToLower(strings.TrimSpace(resp)) {
		case "", "s", "si", "sí", "y", "yes":
		default:
			logLinea("INFO", tr("Actualización pospuesta; sigo con ", "Update postponed; continuing with ")+version)
			return false, 0
		}
	}
	nuevo, err := descargarYVerificar(rel)
	if err != nil {
		logLinea("AVISO", tr("Actualización a ", "Update to ")+rel.TagName+tr(" cancelada: ", " cancelled: ")+err.Error()+tr(". Sigo con ", ". Continuing with ")+version)
		return false, 0
	}
	exe, err := sustituirExe(nuevo)
	if err != nil {
		logLinea("AVISO", tr("No pude instalar ", "Could not install ")+rel.TagName+": "+err.Error()+tr(". Sigo con ", ". Continuing with ")+version)
		return false, 0
	}
	logLinea("INFO", fmt.Sprintf(tr("Actualizado a %s (la versión anterior queda en %s hasta que la nueva arranque). Relanzando...", "Updated to %s (the previous version stays in %s until the new one starts). Restarting..."), rel.TagName, filepath.Base(rutaOld(exe))))
	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), envRelanzado+"=1")
	if err := cmd.Run(); err != nil {
		var salida *exec.ExitError
		if errors.As(err, &salida) {
			return true, salida.ExitCode()
		}
		logLinea("ERROR", tr("No pude relanzar la versión nueva: ", "Could not restart the new version: ")+err.Error()+tr(". Para volver atrás, renombra ", ". To roll back, rename ")+filepath.Base(rutaOld(exe))+" -> "+filepath.Base(exe))
		return true, 1
	}
	return true, 0
}

func descargarYVerificar(rel Release) (string, error) {
	aExe, ok1 := buscarAsset(rel, assetExe)
	aSum, ok2 := buscarAsset(rel, assetSumas)
	if !ok1 || !ok2 {
		return "", fmt.Errorf(tr("la release %s no trae %s y %s", "release %s lacks %s and %s"), rel.TagName, assetExe, assetSumas)
	}
	sumas, err := leerTextoURL(aSum.BrowserDownloadURL)
	if err != nil {
		return "", fmt.Errorf("%s: %w", assetSumas, err)
	}
	esperado, ok := hashDeSumas(sumas, assetExe)
	if !ok {
		return "", fmt.Errorf(tr("%s no contiene el hash de %s", "%s has no hash for %s"), assetSumas, assetExe)
	}
	destino := filepath.Join(downloadsDir, "BrainStick-"+rel.TagName+".exe")
	parte := destino + ".part"
	os.Remove(parte) // el exe es pequeño: siempre descarga completa, sin reanudar restos de otra versión
	if err := descargar(aExe.BrowserDownloadURL, destino, "BrainStick "+rel.TagName, parte); err != nil {
		return "", err
	}
	if fi, err := os.Stat(destino); err != nil || fi.Size() == 0 || fi.Size() > maxBytesExe {
		os.Remove(destino)
		return "", errors.New(tr("tamaño del exe descargado no válido", "invalid downloaded exe size"))
	}
	real, err := sha256Archivo(destino)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(real, esperado) {
		os.Remove(destino)
		return "", fmt.Errorf(tr("SHA-256 no coincide (esperado %s, obtenido %s); descartado", "SHA-256 mismatch (expected %s, got %s); discarded"), esperado, real)
	}
	logLinea("INFO", "SHA-256 OK: "+real)
	return destino, nil
}

// sustituirExe: exe actual -> .old, nuevo -> exe. Si el segundo paso falla,
// deshace el primero. Devuelve la ruta del exe.
func sustituirExe(nuevo string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	old := rutaOld(exe)
	if err := os.Remove(old); err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf(tr("no puedo borrar %s: %w", "cannot delete %s: %w"), old, err)
	}
	if err := os.Rename(exe, old); err != nil {
		return "", err
	}
	if err := moverArchivo(nuevo, exe); err != nil {
		if errDeshacer := os.Rename(old, exe); errDeshacer != nil {
			return "", fmt.Errorf(tr("%v; y no pude restaurar la versión anterior (%v): renombra %s a %s", "%v; and could not restore the previous version (%v): rename %s to %s"), err, errDeshacer, old, exe)
		}
		return "", err
	}
	if err := os.Chmod(exe, 0o755); err != nil {
		return "", err
	}
	return exe, nil
}

// moverArchivo renombra y, si el destino está en otro volumen, copia y borra.
func moverArchivo(origen, destino string) error {
	if err := os.Rename(origen, destino); err == nil {
		return nil
	}
	in, err := os.Open(origen)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(destino, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(destino)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(destino)
		return err
	}
	in.Close()
	return os.Remove(origen)
}
