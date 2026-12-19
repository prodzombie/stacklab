package main

import (
	"log"
	"net/http"
	"os"
	"os/exec"
	"time"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "check" {
		response, err := http.Get("http://127.0.0.1:8080/")
		if err != nil {
			log.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			log.Fatal(response.Status)
		}
		return
	}
	server := http.Server{Addr: ":8080", Handler: http.HandlerFunc(total), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServe())
}

func total(w http.ResponseWriter, r *http.Request) {
	out, err := exec.CommandContext(r.Context(), "psql", "-h", "db", "-U", "postgres", "-Atc", query).Output()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Write(out)
}
