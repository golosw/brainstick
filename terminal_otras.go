//go:build !linux

package main

import (
	"os"
	"os/exec"
)

func esTerminal(f *os.File) bool { return true }

func relanzarEnTerminal() bool { return false }

func separarProceso(cmd *exec.Cmd) {}
