package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVersionCLIWithoutStorage(t *testing.T) {
	t.Setenv("OMANEST_LISTEN", "invalid-listen-address")
	for _, kind := range []string{"absent", "file"} {
		t.Run(kind, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "data")
			if kind == "file" {
				if err := os.WriteFile(dir, []byte("synthetic sentinel"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			out, stderr, err := parentInput(t, dir, "", "--version")
			if err != nil || stderr != "" {
				t.Fatalf("--version must succeed without storage or listener: %v, %s", err, stderr)
			}
			if want := "{\"version\":\"0.1.0-preview\",\"sourceSha\":\"unknown\"}\n"; out != want {
				t.Fatalf("version output = %q, want %q", out, want)
			}
			if kind == "absent" {
				if _, err := os.Stat(dir); !os.IsNotExist(err) {
					t.Fatal("--version created storage")
				}
			} else if data, err := os.ReadFile(dir); err != nil || string(data) != "synthetic sentinel" {
				t.Fatal("--version changed the storage sentinel")
			}
		})
	}
}

func TestVersionCLIRejectsExtraArguments(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "absent")
	out, stderr, err := parentInput(t, dir, "", "--version", "extra")
	if err == nil || out != "" || !strings.Contains(stderr, "usage: hub --version") {
		t.Fatalf("expected usage failure without stdout, got %v, %q, %q", err, out, stderr)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("invalid --version invocation created storage")
	}
}

func TestVersionLinkedSourceSHA(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	binary := filepath.Join(t.TempDir(), "hub")
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-X main.buildSourceSHA="+sha, "-o", binary, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build version fixture: %v\n%s", err, out)
	}
	cmd = exec.CommandContext(ctx, binary, "--version")
	cmd.Env = append(os.Environ(), "OMANEST_DATA="+filepath.Join(binary, "not-a-directory"), "OMANEST_LISTEN=invalid")
	out, err := cmd.CombinedOutput()
	want := "{\"version\":\"0.1.0-preview\",\"sourceSha\":\"" + sha + "\"}\n"
	if err != nil || string(out) != want {
		t.Fatalf("linked --version: %v, got %q, want %q", err, out, want)
	}
}
