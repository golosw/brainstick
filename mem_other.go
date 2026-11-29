//go:build !windows

package main

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

func memoriaDisponibleGB() float64 {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		linea := scanner.Text()
		if !strings.HasPrefix(linea, "MemAvailable:") {
			continue
		}
		campos := strings.Fields(linea)
		if len(campos) < 2 {
			return 0
		}
		kb, err := strconv.ParseFloat(campos[1], 64)
		if err != nil {
			return 0
		}
		return kb * 1024 / 1e9
	}
	return 0
}
