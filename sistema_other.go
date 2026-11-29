//go:build !windows

package main

import (
	"bufio"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

func nombreCPU() string {
	f, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return "desconocida"
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		if k, v, ok := strings.Cut(s.Text(), ":"); ok && strings.TrimSpace(k) == "model name" {
			return limpiarNombreCPU(v)
		}
	}
	return "desconocida"
}

func memoriaTotalGB() float64 {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		campos := strings.Fields(s.Text())
		if len(campos) >= 2 && campos[0] == "MemTotal:" {
			kb, _ := strconv.ParseFloat(campos[1], 64)
			return kb * 1024 / 1e9
		}
	}
	return 0
}

// idiomaSistema usa las variables de locale (LC_ALL > LC_MESSAGES > LANG).
func idiomaSistema() string {
	for _, v := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if val := os.Getenv(v); val != "" && val != "C" && val != "POSIX" {
			if strings.HasPrefix(strings.ToLower(val), "es") {
				return "es"
			}
			return "en"
		}
	}
	return ""
}

func versionSistema() string {
	f, err := os.Open("/etc/os-release")
	if err != nil {
		return runtime.GOOS
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		if v, ok := strings.CutPrefix(s.Text(), "PRETTY_NAME="); ok {
			return strings.Trim(v, `"`)
		}
	}
	return runtime.GOOS
}

// sistemaArchivos: tipo del punto de montaje más largo que contiene ruta.
func sistemaArchivos(ruta string) string {
	abs, err := filepath.Abs(ruta)
	if err != nil {
		return "desconocido"
	}
	f, err := os.Open("/proc/self/mounts")
	if err != nil {
		return "desconocido"
	}
	defer f.Close()
	mejor, tipo := "", "desconocido"
	s := bufio.NewScanner(f)
	for s.Scan() {
		c := strings.Fields(s.Text())
		if len(c) < 3 {
			continue
		}
		punto := strings.ReplaceAll(c[1], `\040`, " ")
		if (abs == punto || strings.HasPrefix(abs, strings.TrimSuffix(punto, "/")+"/")) && len(punto) > len(mejor) {
			mejor, tipo = punto, c[2]
		}
	}
	return tipo
}
