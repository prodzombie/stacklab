package main

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "check" {
		conn, err := net.DialTimeout("tcp", "127.0.0.1:8080", 2*time.Second)
		if err != nil {
			log.Fatal(err)
		}
		conn.Close()
		return
	}
	server := http.Server{Addr: ":8080", Handler: http.HandlerFunc(total), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServe())
}

func total(w http.ResponseWriter, r *http.Request) {
	out, err := exec.CommandContext(r.Context(), "psql", "-h", "db", "-U", "postgres", "-Atc", query).Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			err = fmt.Errorf("query db: %w: %s", err, strings.TrimSpace(string(exit.Stderr)))
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Write(out)
}
