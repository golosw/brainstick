//go:build !windows

package main

import (
	"bufio"
	"os"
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
