package main

// Vulkan (mejora 1): en equipos sin NVIDIA utilizable, BrainStick prueba el motor
// Vulkan de llama.cpp (GPU AMD, Intel o integradas, sin drivers extra) antes de ir
// a CPU. La detección la hace el propio motor (`llama-server --list-devices`, que ya
// descarta los dispositivos de software como llvmpipe) y, si aun así el servidor no
// llega a arrancar con esa GPU (p. ej. "Unsupported device" en iGPU antiguas), se
// vuelve a arrancar con el motor CPU en la misma sesión.

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type dispositivoGPU struct {
	Nombre   string
	TotalMiB int
	LibreMiB int
}

// "  Vulkan0: Intel(R) HD Graphics 4400 (HSW GT2) (1536 MiB, 1536 MiB free)"
var reDispositivoVulkan = regexp.MustCompile(`^\s*Vulkan\d+:\s*(.+?)\s*\((\d+) MiB,\s*(\d+) MiB free\)\s*$`)

// analizarDispositivos extrae los dispositivos Vulkan de la salida de --list-devices.
func analizarDispositivos(salida string) []dispositivoGPU {
	var r []dispositivoGPU
	for _, linea := range strings.Split(strings.ReplaceAll(salida, "\r", ""), "\n") {
		m := reDispositivoVulkan.FindStringSubmatch(linea)
		if m == nil {
			continue
		}
		total, _ := strconv.Atoi(m[2])
		libre, _ := strconv.Atoi(m[3])
		r = append(r, dispositivoGPU{Nombre: m[1], TotalMiB: total, LibreMiB: libre})
	}
	return r
}

// dispositivosVulkan pregunta al motor Vulkan qué GPU ve.
func dispositivosVulkan(exe string) ([]dispositivoGPU, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--list-devices")
	ocultarVentana(cmd)
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("--list-devices: %w", ctx.Err())
	}
	if err != nil {
		return nil, fmt.Errorf("--list-devices: %v: %s", err, cortar(strings.TrimSpace(string(out)), 300))
	}
	return analizarDispositivos(string(out)), nil
}

// infoDeVulkan convierte el primer dispositivo en gpuInfo (para contexto e informe).
// En gráficas integradas la memoria es compartida: es la que el driver declara.
func infoDeVulkan(ds []dispositivoGPU) gpuInfo {
	d := ds[0]
	return gpuInfo{Disponible: true, Nombre: d.Nombre, Driver: "Vulkan", VRAMGB: float64(d.LibreMiB) / 1024}
}

// candidatosMotor: orden de motores a probar en este equipo. El último es siempre
// "cpu" (salvo que no haya otro), que es la red de seguridad.
func candidatosMotor(cfg Config, st *State) ([]string, gpuInfo) {
	nv := detectarNVIDIA()
	modo := strings.ToLower(strings.TrimSpace(cfg.ModoGPU))
	vulkanPosible := true // hay paquete Vulkan para Windows (win) y Linux (ubuntu)
	switch modo {
	case "cpu":
		return []string{"cpu"}, nv
	case "vulkan":
		return []string{"vulkan", "cpu"}, nv
	case "", "auto":
	default:
		nv.Razon = tr("modo_gpu desconocido; se usa CPU", "unknown modo_gpu; using CPU")
		return []string{"cpu"}, nv
	}
	if nv.Disponible && nv.DriverMayor >= minDriverCUDA(cfg) {
		return []string{"cuda12", "cpu"}, nv
	}
	if nv.Disponible {
		nv.Razon = fmt.Sprintf(tr("driver NVIDIA %s < %d", "NVIDIA driver %s < %d"), nv.Driver, minDriverCUDA(cfg))
	}
	if vulkanPosible {
		return []string{"vulkan", "cpu"}, nv
	}
	return []string{"cpu"}, nv
}

// variantDeseada: primer candidato (para diag y compatibilidad).
func variantDeseada(cfg Config) (string, gpuInfo) {
	c, gpu := candidatosMotor(cfg, &State{})
	return c[0], gpu
}

func motorInstaladoOK(st *State, variant string) bool {
	switch variant {
	case "cuda12":
		return st.CUDAEngineOK
	case "vulkan":
		return st.VulkanEngineOK
	}
	return st.CPUEngineOK
}

// prepararMotor instala (si hace falta) el motor v y, para Vulkan, comprueba que
// ve una GPU. Devuelve la ruta del servidor y la GPU que usará (para contexto e informe).
func prepararMotor(cfg Config, st *State, v string, nv gpuInfo) (string, gpuInfo, error) {
	exe, _, err := instalarEngine(cfg, st, v)
	if err != nil {
		return "", nv, err
	}
	if err := asegurarRuntimeVC(exe); err != nil {
		return "", nv, err
	}
	if v != "vulkan" {
		return exe, nv, nil
	}
	ds, err := dispositivosVulkan(exe)
	if err != nil {
		return "", nv, err
	}
	if len(ds) == 0 {
		return "", nv, errors.New(tr("no hay GPU compatible con Vulkan", "no Vulkan-capable GPU found"))
	}
	g := infoDeVulkan(ds)
	logLinea("INFO", fmt.Sprintf(tr("GPU Vulkan detectada: %s (%d MiB libres)", "Vulkan GPU detected: %s (%d MiB free)"), ds[0].Nombre, ds[0].LibreMiB))
	return exe, g, nil
}

// minDriverCUDA: 551 (CUDA 12.4, Windows) es el valor de config; en Linux el paquete es
// CUDA 12.8 y su driver mínimo es 570 (notas de CUDA 12.8). Si el usuario subió el umbral, se respeta.
func minDriverCUDA(cfg Config) int {
	if goosAsset != "windows" && cfg.CUDAMinDriver < 570 {
		return 570
	}
	return cfg.CUDAMinDriver
}
