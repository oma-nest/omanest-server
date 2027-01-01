package main

import (
	"embed"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"
)

//go:embed web/*
var web embed.FS

func servePage(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != "GET" {
		return false
	}
	path := r.URL.Path
	switch path {
	case "/healthz":
		reply(w, 200, map[string]string{"status": "ok"})
		return true
	case "/":
		path = "/index.html"
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	case "/app.js":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case "/style.css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case "/omanest.svg":
		w.Header().Set("Content-Type", "image/svg+xml")
	default:
		return false
	}
	b, err := web.ReadFile("web" + path)
	if err != nil {
		http.NotFound(w, r)
		return true
	}
	_, _ = w.Write(b)
	return true
}
func main() {
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		if len(os.Args) != 2 {
			log.Fatal("usage: hub --version")
		}
		if err := writeVersion(os.Stdout); err != nil {
			log.Fatal("cannot write server version")
		}
		return
	}
	dir := os.Getenv("OMANEST_DATA")
	if dir == "" {
		dir = "data"
	}
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "bindings-approve", "bindings-inspect", "bindings-revoke":
			if err := runBindingCLI(dir, os.Args[1:], os.Stdin, os.Stdout); err != nil {
				log.Fatal("Local binding command failed; check command, parent key, claim, enrollment and current revisions")
			}
			return
		case "setup-code", "claim", "login", "logout":
			if err := runParentCLI(dir, os.Args[1:], os.Stdin, os.Stdout); err != nil {
				log.Fatal("Local parent command failed; check command, credentials, claim status and time zone")
			}
			return
		}
	}
	if len(os.Args) > 1 && os.Args[1] == "backup" {
		if len(os.Args) != 3 {
			log.Fatal("usage: hub backup <destination>")
		}
		if err := backupHub(dir, os.Args[2]); err != nil {
			log.Fatal("backup failed; destination may exist with uncertain durability; check the existing database and private destination directory")
		}
		return
	}
	h, err := openHub(dir)
	if err != nil {
		log.Fatal(err)
	}
	defer h.db.Close()
	if len(os.Args) == 2 && os.Args[1] == "key" {
		fmt.Println(h.key)
		return
	}
	if len(os.Args) != 1 {
		log.Fatal("usage: hub [--version | key | setup-code | claim <time-zone> | login | logout | backup <destination>]")
	}
	addr := os.Getenv("OMANEST_LISTEN")
	if addr == "" {
		addr = "127.0.0.1:8787"
	}
	server := http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}
	log.Printf("OmaNest Hub listening on %s", addr)
	log.Fatal(server.ListenAndServe())
}
