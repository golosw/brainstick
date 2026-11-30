//go:build !windows

package main

import "errors"

func ejecutarElevado(exe, args string) (uint32, error) {
	return 0, errors.New("elevación solo disponible en Windows")
}
