//go:build !darwin && !linux

package main

import (
	"errors"
	"os"
)

func peerUID(int) (int, error)   { return -1, errors.New("unsupported peer credentials") }
func rootOwned(os.FileInfo) bool { return false }
