package main

import (
	_ "embed"
	"net/http"
)

//go:embed static/index.html
var indexHTMLContent string

//go:embed static/inter.woff2
var interFontBytes []byte

func handleIndexHTML(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/fonts/inter.woff2" {
		w.Header().Set("Content-Type", "font/woff2")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Write(interFontBytes)
		return
	}
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte(indexHTMLContent))
}
