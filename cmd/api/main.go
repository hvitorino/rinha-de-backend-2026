// API server for Rinha de Backend 2026 fraud detection.
// Routes:
//
//	GET  /ready        — 200 once refs are loaded
//	POST /fraud-score  — vectorize + approximate k-NN search, return fraud_score + approved
package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"sync"
	"time"

	"rinha-fraud/internal/refs"
	"rinha-fraud/internal/search"
	"rinha-fraud/internal/vectorize"
)

var (
	// refData holds the mmap'd reference data. The mmap pages are file-backed
	// and reclaimable; no heap copy is made. Keep alive for process lifetime.
	refData *refs.Refs

	// Pools to reduce GC pressure under load.
	payloadPool = sync.Pool{New: func() any { return new(vectorize.Payload) }}
	vecPool     = sync.Pool{New: func() any { return new([14]float32) }}
)

type fraudResponse struct {
	Approved   bool    `json:"approved"`
	FraudScore float32 `json:"fraud_score"`
}

func main() {
	// Respect GOMAXPROCS env (set to 1 in compose for 0.425 CPU containers).
	if gmp := os.Getenv("GOMAXPROCS"); gmp != "" {
		if n, err := strconv.Atoi(gmp); err == nil && n > 0 {
			runtime.GOMAXPROCS(n)
		}
	}

	refsPath := os.Getenv("REFS_PATH")
	if refsPath == "" {
		refsPath = "/data/refs.bin"
	}

	log.Printf("loading refs from %s", refsPath)
	r, err := refs.Load(refsPath)
	if err != nil {
		log.Fatalf("failed to load refs: %v", err)
	}
	log.Printf("refs loaded: count=%d", r.Count)
	refData = r

	mux := http.NewServeMux()
	mux.HandleFunc("/ready", handleReady)
	mux.HandleFunc("/fraud-score", handleFraudScore)

	srv := &http.Server{
		Addr:         ":8080",
		Handler:      mux,
		ReadTimeout:  2 * time.Second,
		WriteTimeout: 2 * time.Second,
	}

	log.Printf("listening on :8080")
	if err := srv.ListenAndServe(); err != nil {
		log.Fatalf("server: %v", err)
	}
}

func handleReady(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

func handleFraudScore(w http.ResponseWriter, r *http.Request) {
	// Recover from any panic — return safe default rather than 5xx.
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("panic in handler: %v", rec)
			writeDefault(w)
		}
	}()

	if r.Method != http.MethodPost {
		// Still return 200 + default to avoid error penalty per spec 7.3.
		writeDefault(w)
		return
	}

	p := payloadPool.Get().(*vectorize.Payload)
	defer payloadPool.Put(p)
	*p = vectorize.Payload{} // reset

	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(p); err != nil {
		// Best-effort: return approved=true, score=0 per spec 7.3.
		writeDefault(w)
		return
	}

	q := vecPool.Get().(*[14]float32)
	defer vecPool.Put(q)

	vectorize.Vectorize(p, q)
	score := search.FraudScore(refData.Vecs, refData.Labels, q, refData.Count)
	approved := score < 0.6

	resp := fraudResponse{
		Approved:   approved,
		FraudScore: score,
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		log.Printf("encode response: %v", err)
	}
}

func writeDefault(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"approved":true,"fraud_score":0.0}` + "\n"))
}
