// Package terminalweb serves the offline frontend for the embedded terminal.
package terminalweb

import (
	"embed"

	"github.com/vivaui/viva/app"
)

// The versioned files and accompanying MIT notices are unmodified npm distributions
// from registry.npmjs.org/@xterm/{xterm,addon-fit,addon-unicode11}.
//
//go:embed index.html terminal.css terminal.js vendor/xterm-6.0.0/xterm.js vendor/xterm-6.0.0/xterm.css vendor/addon-fit-0.11.0/addon-fit.js vendor/addon-unicode11-0.9.0/addon-unicode11.js vendor/*/LICENSE
var assets embed.FS

// xterm's DOM renderer creates inline style elements for its measured grid and theme.
const contentPolicy = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// Respond serves exactly the paths needed by the terminal page. Viva has already
// decoded the path and removed the leading slash; the host guards navigation.
func Respond(req app.WebRequest) (app.WebResponse, bool) {
	response := app.WebResponse{Headers: map[string]string{
		"Content-Security-Policy":      contentPolicy,
		"Cache-Control":                "no-store",
		"X-Content-Type-Options":       "nosniff",
		"Cross-Origin-Resource-Policy": "same-origin",
		"Access-Control-Allow-Origin":  "", // Remove Viva's default wildcard.
	}}
	switch req.Path {
	case "index.html":
		response.MIME = "text/html; charset=utf-8"
	case "terminal.css", "vendor/xterm-6.0.0/xterm.css":
		response.MIME = "text/css; charset=utf-8"
	case "terminal.js", "vendor/xterm-6.0.0/xterm.js", "vendor/addon-fit-0.11.0/addon-fit.js", "vendor/addon-unicode11-0.9.0/addon-unicode11.js":
		response.MIME = "text/javascript; charset=utf-8"
	default:
		return response, false
	}
	data, err := assets.ReadFile(req.Path)
	response.Data = data
	return response, err == nil
}
