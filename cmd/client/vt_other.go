//go:build !windows

package main

// enableVT ne fait rien sur Mac et Linux : leurs terminaux comprennent
// directement les séquences ANSI (couleurs, déplacement du curseur).
func enableVT() {}
