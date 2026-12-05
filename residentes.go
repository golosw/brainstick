package main

import (
	"bufio"
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Motores de IA ya en marcha (llama.cpp u Ollama) que ocupan VRAM/RAM antes de arrancar el nuestro.

type procesoResidente struct {
	PID    int
	Nombre string
	Ruta   string
}

// esNombreResidente: llama-server, llama-cli, llama-*, ollama, "ollama app", ollama_llama_server...
func esNombreResidente(nombre string) bool {
	n := strings.ToLower(strings.TrimSuffix(strings.ToLower(nombre), ".exe"))
	return strings.HasPrefix(n, "llama-") || strings.HasPrefix(n, "llama_") || strings.HasPrefix(n, "ollama")
}

// esDeEstaUSB: el ejecutable está dentro de la carpeta de BrainStick (resto de una sesión anterior).
func esDeEstaUSB(ruta, base string) bool {
	if ruta == "" || base == "" {
		return false
	}
	r, err := filepath.Rel(strings.ToLower(filepath.Clean(base)), strings.ToLower(filepath.Clean(ruta)))
	return err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) && !filepath.IsAbs(r)
}

func parsearProcesosCSV(salida string) ([]procesoResidente, error) {
	filas, err := csv.NewReader(strings.NewReader(strings.TrimSpace(salida))).ReadAll()
	if err != nil {
		return nil, err
	}
	var res []procesoResidente
	for i, f := range filas {
		if i == 0 || len(f) < 3 { // cabecera ProcessId,Name,ExecutablePath
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(f[0]))
		if err != nil {
			continue
		}
		res = append(res, procesoResidente{PID: pid, Nombre: f[1], Ruta: f[2]})
	}
	return res, nil
}

func listarResidentes() ([]procesoResidente, error) {
	var todos []procesoResidente
	if runtime.GOOS == "windows" {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command",
			`Get-CimInstance Win32_Process | Where-Object { $_.Name -match '^(llama[-_]|ollama)' } | Select-Object ProcessId,Name,ExecutablePath | ConvertTo-Csv -NoTypeInformation`)
		ocultarVentana(cmd)
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("powershell: %w", err)
		}
		if strings.TrimSpace(string(out)) == "" {
			return nil, nil
		}
		if todos, err = parsearProcesosCSV(string(out)); err != nil {
			return nil, err
		}
	} else {
		dirs, err := filepath.Glob("/proc/[0-9]*")
		if err != nil {
			return nil, err
		}
		for _, d := range dirs {
			pid, err := strconv.Atoi(filepath.Base(d))
			if err != nil {
				continue
			}
			comm, err := os.ReadFile(filepath.Join(d, "comm"))
			if err != nil {
				continue // el proceso terminó mientras listábamos
			}
			ruta, _ := os.Readlink(filepath.Join(d, "exe"))
			todos = append(todos, procesoResidente{PID: pid, Nombre: strings.TrimSpace(string(comm)), Ruta: ruta})
		}
	}
	var res []procesoResidente
	for _, p := range todos {
		if p.PID != os.Getpid() && esNombreResidente(p.Nombre) {
			res = append(res, p)
		}
	}
	return res, nil
}

func cerrarProceso(pid int) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return p.Kill()
}

// cerrarResiduales: modo "preguntar" (por defecto), "auto" u "off". Lo que cuelga de esta USB se
// cierra siempre (salvo "off"); lo ajeno solo con confirmación (o en modo "auto").
func cerrarResiduales(modo string, lector *bufio.Reader, listar func() ([]procesoResidente, error), matar func(int) error) {
	modo = strings.ToLower(strings.TrimSpace(modo))
	if modo == "off" {
		return
	}
	procs, err := listar()
	if err != nil {
		logLinea("AVISO", tr("No pude listar los motores de IA ya en marcha: ", "Could not list AI engines already running: ")+err.Error())
		return
	}
	var propios, ajenos []procesoResidente
	for _, p := range procs {
		if esDeEstaUSB(p.Ruta, baseDir) {
			propios = append(propios, p)
		} else {
			ajenos = append(ajenos, p)
		}
	}
	cerrar := func(lista []procesoResidente, origen string) {
		for _, p := range lista {
			if err := matar(p.PID); err != nil {
				logLinea("AVISO", fmt.Sprintf(tr("No pude cerrar %s (PID %d): %v", "Could not close %s (PID %d): %v"), p.Nombre, p.PID, err))
				continue
			}
			logLinea("INFO", fmt.Sprintf(tr("Cerrado %s (PID %d, %s)", "Closed %s (PID %d, %s)"), p.Nombre, p.PID, origen))
		}
	}
	cerrar(propios, tr("resto de una sesión anterior de esta USB", "leftover from an earlier session on this USB"))
	if len(ajenos) == 0 {
		return
	}
	fmt.Println(tr("Hay motores de IA en marcha que pueden ocupar VRAM/RAM y hacer lenta la carga:", "AI engines are already running and may use VRAM/RAM, slowing the load:"))
	for _, p := range ajenos {
		fmt.Printf("  - %s (PID %d) %s\n", p.Nombre, p.PID, p.Ruta)
	}
	if modo != "auto" {
		fmt.Print(tr("¿Cerrarlos ahora? Perderán lo que tengan cargado. [s/N] ", "Close them now? They will lose whatever they have loaded. [y/N] "))
		resp, err := lector.ReadString('\n')
		if err != nil && resp == "" {
			fmt.Println()
			logLinea("AVISO", tr("Sin respuesta: dejo en marcha los motores de IA ajenos.", "No answer: leaving the other AI engines running."))
			return
		}
		switch strings.ToLower(strings.TrimSpace(resp)) {
		case "s", "si", "sí", "y", "yes":
		default:
			logLinea("INFO", tr("Motores de IA ajenos: se dejan en marcha.", "Other AI engines: left running."))
			return
		}
	}
	cerrar(ajenos, tr("ajeno a esta USB", "not from this USB"))
	time.Sleep(time.Second)
	if quedan, err := listar(); err == nil {
		for _, p := range quedan {
			logLinea("AVISO", fmt.Sprintf(tr("Sigue en marcha: %s (PID %d); puede volver a lanzarlo otro programa.", "Still running: %s (PID %d); another program may be relaunching it."), p.Nombre, p.PID))
		}
	}
}

// plazoCarga: tiempo máximo de espera del servidor. Un valor fijo no sirve para un modelo grande en
// una USB lenta, así que crece con el tamaño del modelo (60 s por GB, mínimo el de la config).
func plazoCarga(configS int, tam int64) time.Duration {
	plazo := time.Duration(configS) * time.Second
	if porTam := time.Duration(tam/(1<<30)+1) * 60 * time.Second; porTam > plazo {
		plazo = porTam
	}
	return plazo
}
