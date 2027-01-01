package main

import (
	"encoding/json"
	"io"
)

// This server preview version is independent of client and policy versions.
const serverVersion = "0.1.0-preview"

// CI sets the full checked-out commit with -ldflags=-X main.buildSourceSHA=...
// Ordinary local builds deliberately make no exact-source claim.
var buildSourceSHA = "unknown"

func writeVersion(w io.Writer) error {
	return json.NewEncoder(w).Encode(struct {
		Version   string `json:"version"`
		SourceSHA string `json:"sourceSha"`
	}{serverVersion, buildSourceSHA})
}
