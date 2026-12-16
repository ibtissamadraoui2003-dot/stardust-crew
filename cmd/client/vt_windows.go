//go:build windows

package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// enableVT active les séquences ANSI dans la console Windows (couleurs,
// déplacement du curseur), désactivées par défaut sur les anciennes consoles.
func enableVT() {
	h := windows.Handle(os.Stdout.Fd())
	var mode uint32
	if windows.GetConsoleMode(h, &mode) == nil {
		_ = windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)
	}
}
