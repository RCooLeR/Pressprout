//go:build !windows

package app

import "os"

func restrictedSyndicationKeyFile(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o077 == 0
}

func createSyndicationKeyFile(path string, seed []byte) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	return writeSyndicationKeyFile(file, path, seed)
}
