//go:build !darwin

package main

import "os"

// flush does nothing: the command is for a Mac, and is built elsewhere only to
// be checked.
func flush(*os.File) {}
