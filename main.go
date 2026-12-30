// Pixelflut client with a local web UI.
package main

import (
	_ "embed"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
)

//go:embed index.html
var indexHTML []byte

//go:embed app.js
var appJS []byte

// maxUpload bounds the raw RGBA data of all animation frames together.
const maxUpload = 64 << 20

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// guard keeps foreign websites from controlling the sender: a custom header
// cannot be sent cross-origin without a preflight, which we never allow.
func guard(h http.HandlerFunc) http.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Pixelflut") == "" {
			http.Error(rw, "missing header", http.StatusForbidden)
			return
		}
		h(rw, r)
	}
}

func main() {
	s := newSender(env("PIXELFLUT", "pxl.z-labor.space:1234"))

	http.HandleFunc("GET /{$}", func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		rw.Write(indexHTML)
	})

	http.HandleFunc("GET /app.js", func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		rw.Write(appJS)
	})

	http.HandleFunc("GET /api/size", func(rw http.ResponseWriter, _ *http.Request) {
		w, h, err := s.screenSize()
		if err != nil {
			http.Error(rw, err.Error(), http.StatusBadGateway)
			return
		}
		json.NewEncoder(rw).Encode(map[string]any{"w": w, "h": h, "target": *s.target.Load()})
	})

	http.HandleFunc("GET /api/status", func(rw http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(rw).Encode(s.status())
	})

	// Current content of the wall as raw RGB, every step-th pixel.
	http.HandleFunc("GET /api/snapshot", func(rw http.ResponseWriter, r *http.Request) {
		step, _ := strconv.Atoi(r.URL.Query().Get("step"))
		rgb, w, h, err := s.snapshot(max(1, min(step, 8)))
		if err != nil {
			http.Error(rw, err.Error(), http.StatusBadGateway)
			return
		}
		rw.Header().Set("X-Width", strconv.Itoa(w))
		rw.Header().Set("X-Height", strconv.Itoa(h))
		rw.Write(rgb)
	})

	// Body: all frames as raw RGBA, one after another.
	http.HandleFunc("POST /api/image", guard(func(rw http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w, _ := strconv.Atoi(q.Get("w"))
		h, _ := strconv.Atoi(q.Get("h"))
		var delays []int
		for _, d := range strings.Split(q.Get("delays"), ",") {
			ms, _ := strconv.Atoi(d)
			delays = append(delays, max(ms, 20))
		}
		data, err := io.ReadAll(http.MaxBytesReader(rw, r.Body, maxUpload))
		if err != nil || w <= 0 || h <= 0 || w > 4096 || h > 4096 || len(data) != w*h*4*len(delays) {
			http.Error(rw, "bad image", http.StatusBadRequest)
			return
		}
		s.setImage(&picture{rgba: data, w: w, h: h, delays: delays, order: q.Get("order")})
	}))

	http.HandleFunc("POST /api/target", guard(func(rw http.ResponseWriter, r *http.Request) {
		target, err := io.ReadAll(http.MaxBytesReader(rw, r.Body, 256))
		if err == nil {
			err = s.setTarget(strings.TrimSpace(string(target)))
		}
		if err != nil {
			http.Error(rw, err.Error(), http.StatusBadRequest)
		}
	}))

	http.HandleFunc("POST /api/config", guard(func(rw http.ResponseWriter, r *http.Request) {
		var c config
		if err := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 4096)).Decode(&c); err != nil {
			http.Error(rw, err.Error(), http.StatusBadRequest)
			return
		}
		s.configure(c)
	}))

	// Local only unless told otherwise: nobody else in the network gets the UI.
	listen := env("LISTEN", "127.0.0.1:8080")
	log.Printf("UI on http://%s, target %s", listen, *s.target.Load())
	log.Fatal(http.ListenAndServe(listen, nil))
}
