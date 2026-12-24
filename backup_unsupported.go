//go:build !linux && !darwin

package main

import "errors"

func backupHub(dir, destination string) error {
	return errors.New("backup requires Linux or macOS filesystem permissions")
}
