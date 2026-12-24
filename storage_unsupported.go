//go:build !linux && !darwin

package main

import "errors"

func prepareHubStorage(dir string) (string, error) {
	return "", errors.New("Hub storage requires Linux or macOS filesystem permissions")
}
