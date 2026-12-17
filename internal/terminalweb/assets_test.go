package terminalweb

import (
	"testing"

	"github.com/vivaui/viva/app"
)

func TestRespondOnlyServesTerminalPageAssets(t *testing.T) {
	for path, mime := range map[string]string{
		"index.html":                                      "text/html; charset=utf-8",
		"terminal.css":                                    "text/css; charset=utf-8",
		"terminal.js":                                     "text/javascript; charset=utf-8",
		"vendor/xterm-6.0.0/xterm.js":                     "text/javascript; charset=utf-8",
		"vendor/xterm-6.0.0/xterm.css":                    "text/css; charset=utf-8",
		"vendor/addon-fit-0.11.0/addon-fit.js":            "text/javascript; charset=utf-8",
		"vendor/addon-unicode11-0.9.0/addon-unicode11.js": "text/javascript; charset=utf-8",
	} {
		response, ok := Respond(app.WebRequest{Path: path})
		if !ok || len(response.Data) == 0 || response.MIME != mime {
			t.Errorf("GET %q: found = %t, MIME = %q, body length = %d", path, ok, response.MIME, len(response.Data))
		}
	}

	for _, path := range []string{
		"", "/index.html", "./index.html", "vendor/../index.html", "vendor/xterm-6.0.0/LICENSE", "vendor/xterm-6.0.0/xterm.js.map",
	} {
		response, ok := Respond(app.WebRequest{Path: path})
		if ok || len(response.Data) != 0 {
			t.Errorf("GET %q leaked an unlisted resource", path)
		}
	}
}
