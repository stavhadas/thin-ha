// Command routes prints the core's HTTP routes as JSON for the CT-3 check
// (tools/ci/routes.mjs). It builds the router exactly as serve does.
package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/httpapi"
)

type route struct {
	Method string       `json:"method"`
	Path   string       `json:"path"`
	Role   httpapi.Role `json:"role"`
	API    bool         `json:"api"`
}

func main() {
	api := httpapi.New(httpapi.Options{Clock: clock.Real{}, Started: time.Time{}, UI: http.NotFoundHandler()})
	var out []route
	for _, r := range api.Routes() {
		out = append(out, route{Method: r.Method, Path: r.Path, Role: r.Role, API: r.API})
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
