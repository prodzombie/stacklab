package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"
)

var client = http.Client{Timeout: 5 * time.Second}

func main() {
	if len(os.Args) == 1 {
		server := http.Server{Addr: ":8081", Handler: http.HandlerFunc(process), ReadHeaderTimeout: 5 * time.Second}
		log.Fatal(server.ListenAndServe())
	}
	url := "http://worker:8081/"
	if os.Args[1] == "check" {
		url = "http://127.0.0.1:8081/"
	}
	start := time.Now()
	total, err := readTotal(url)
	if err != nil {
		log.Fatal(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"total": total, "latency_ms": float64(time.Since(start)) / float64(time.Millisecond)}); err != nil {
		log.Fatal(err)
	}
}

func process(w http.ResponseWriter, r *http.Request) {
	total, err := readTotal("http://api:8080/")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	fmt.Fprintln(w, total)
}

func readTotal(url string) (int, error) {
	response, err := client.Get(url)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("%s: %s", url, response.Status)
	}
	var n int
	_, err = fmt.Fscan(response.Body, &n)
	return n, err
}
