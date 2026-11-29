//go:build !windows

package main

import "os/exec"

func ocultarVentana(cmd *exec.Cmd) {}
