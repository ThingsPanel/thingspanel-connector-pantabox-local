// Synthetic, read-only local legacy Pantabox API. No real device calls.
package main

import (
	"fmt"
	"log"
	"net/http"
)

func serve(port, state, enabled, power string, diagnostic bool) {
	mux := http.NewServeMux()
	fields := map[string]string{"/api/charger/state": fmt.Sprintf(`{"state":%q}`, state), "/api/charger/enabled": fmt.Sprintf(`{"enabled":%q}`, enabled), "/api/meter/power": fmt.Sprintf(`{"power":%q}`, power)}
	if diagnostic {
		fields["/api/charger/maxcurrent"] = `{"maxcurrent":"16"}`
	}
	for path, body := range fields {
		b := body
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" {
				w.WriteHeader(405)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, b)
		})
	}
	log.Fatal(http.ListenAndServe(":"+port, mux))
}
func main() { go serve("8080", "C", "1", "-125.5", true); serve("8081", "A", "0", "0", false) }
