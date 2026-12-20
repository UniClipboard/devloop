package main

import (
	"os"
	"path/filepath"
)

func (p rolePolicy) installed(path string, signer int, tools ...string) bool {
	if signer <= 0 || signer == p.Implementation.UID || signer == p.Review.UID || p.Implementation.UID == p.Review.UID {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	for _, file := range append(tools, path, exe, filepath.Join(filepath.Dir(exe), "devloop")) {
		if !filepath.IsAbs(file) || filepath.Clean(file) != file {
			return false
		}
		for dir := file; ; dir = filepath.Dir(dir) {
			info, err := os.Lstat(dir)
			if err != nil || info.Mode().Perm()&022 != 0 || !rootOwned(info) || (dir == file && !info.Mode().IsRegular()) || (dir != file && !info.IsDir()) {
				return false
			}
			if dir == "/" {
				break
			}
		}
	}
	return true
}
