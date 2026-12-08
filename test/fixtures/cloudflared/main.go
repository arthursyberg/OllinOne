// Command cloudflared is a stand-in for Cloudflare's cloudflared in Seam 1
// tests, which cannot reach Cloudflare. It takes the arguments and token
// the Hub runs the real one with, and answers /ready on its metrics port
// as the real one does: 503 until "connected", then 200.
//
// A token whose secret is "refused" plays a token Cloudflare does not
// accept: it logs what cloudflared logs then, and never connects.
package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"time"
)

func main() {
	args := os.Args[1:]
	// The Hub must run it as a token-managed tunnel that never updates
	// itself, with metrics on a fixed address.
	if len(args) < 5 || args[0] != "tunnel" || !slices.Contains(args, "--no-autoupdate") || args[len(args)-1] != "run" {
		log.Fatalf("unexpected arguments %q", args)
	}
	i := slices.Index(args, "--metrics")
	if i < 0 || i+1 >= len(args) {
		log.Fatal("no --metrics address")
	}
	metrics := args[i+1]

	var tok struct {
		A, T, S string
	}
	raw, err := base64.StdEncoding.DecodeString(os.Getenv("TUNNEL_TOKEN"))
	if err == nil {
		err = json.Unmarshal(raw, &tok)
	}
	if err != nil || tok.T == "" {
		log.Fatal("Provided Tunnel token is not valid.")
	}
	secret, _ := base64.StdEncoding.DecodeString(tok.S)
	refused := string(secret) == "refused"
	fmt.Printf("INF Starting tunnel tunnelID=%s\n", tok.T)

	start := time.Now()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if refused || time.Since(start) < time.Second {
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprint(w, `{"status":503,"readyConnections":0}`)
			return
		}
		fmt.Fprint(w, `{"status":200,"readyConnections":4}`)
	})
	if refused {
		go func() {
			for {
				fmt.Println(`ERR Register tunnel error from server side error="Unauthorized: Invalid tunnel secret"`)
				time.Sleep(500 * time.Millisecond)
			}
		}()
	} else {
		go func() {
			time.Sleep(time.Second)
			fmt.Println("INF Registered tunnel connection connIndex=0 location=test")
		}()
	}
	log.Fatal(http.ListenAndServe(metrics, mux))
}
