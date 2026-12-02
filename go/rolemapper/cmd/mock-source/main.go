// SPDX-FileCopyrightText: 2026 Univention GmbH
// SPDX-License-Identifier: AGPL-3.0-only

// Command mock-source serves a guardianRoles mapping over HTTP, standing in for the HTTP source of the mapping.
// It reads the file on every request, so editing it changes the answer.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"log"
	"net/http"
	"os"
)

func main() {
	listen := flag.String("listen", "localhost:8099", "address to listen on")
	file := flag.String("file", "mapping.json", "mapping file to serve")
	flag.Parse()

	http.HandleFunc("GET /guardian-roles", func(w http.ResponseWriter, r *http.Request) {
		data, err := os.ReadFile(*file)
		if err != nil {
			log.Printf("500: %v", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		sum := sha256.Sum256(data)
		etag := `"` + hex.EncodeToString(sum[:8]) + `"`
		w.Header().Set("ETag", etag)
		if r.Header.Get("If-None-Match") == etag {
			log.Printf("304 %s", etag)
			w.WriteHeader(http.StatusNotModified)
			return
		}

		log.Printf("200 %s", etag)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
	})

	log.Printf("serving %s on http://%s/guardian-roles", *file, *listen)
	log.Fatal(http.ListenAndServe(*listen, nil))
}
