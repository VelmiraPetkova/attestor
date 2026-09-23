package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
)

type VerifyResponse struct {
	Verified bool   `json:"verified"`
	Version  string `json:"version"`
	Hash     string `json:"hash"`
	Reason   string `json:"reason,omitempty"`
}

func main() {
	h := sha256.Sum256([]byte("pii-access"))
	hash := hex.EncodeToString(h[:])

	http.HandleFunc("/verify", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(VerifyResponse{
			Verified: true,
			Version:  "v1",
			Hash:     hash,
		})
	})

	http.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	log.Println("policy-verifier listening on :8081")
	log.Fatal(http.ListenAndServe(":8081", nil))
}
