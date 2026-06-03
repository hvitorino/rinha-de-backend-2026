// Preprocess converts resources/references.json.gz -> refs.bin.
// Run at Docker build time: go run ./cmd/preprocess -in <path> -out <path>
//
// refs.bin layout (little-endian):
//
//	[0]   uint32  magic = 0x52494E48
//	[4]   uint32  count
//	[8..] float32 vectors[count*14]
//	[end] uint8   labels[count]
package main

import (
	"bufio"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"os"
)

const magic uint32 = 0x52494E48

type refRecord struct {
	Vector []float64 `json:"vector"`
	Label  string    `json:"label"`
}

func main() {
	inPath := flag.String("in", "resources/references.json.gz", "input gzipped JSON")
	outPath := flag.String("out", "/out/refs.bin", "output binary file")
	flag.Parse()

	if err := run(*inPath, *outPath); err != nil {
		log.Fatalf("preprocess: %v", err)
	}
}

func run(inPath, outPath string) error {
	// Open input.
	inf, err := os.Open(inPath)
	if err != nil {
		return fmt.Errorf("open input: %w", err)
	}
	defer inf.Close()

	gz, err := gzip.NewReader(bufio.NewReaderSize(inf, 1<<20))
	if err != nil {
		return fmt.Errorf("gzip reader: %w", err)
	}
	defer gz.Close()

	// We'll write vectors to a temp file and accumulate labels in memory (3MB).
	tmpVec, err := os.CreateTemp("", "refs-vec-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp: %w", err)
	}
	defer os.Remove(tmpVec.Name())
	defer tmpVec.Close()

	vecBuf := bufio.NewWriterSize(tmpVec, 1<<20)

	var labels []uint8
	var count uint32

	dec := json.NewDecoder(gz)

	// Read opening '['.
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("read opening token: %w", err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return fmt.Errorf("expected '[', got %v", tok)
	}

	var rec refRecord
	var vecBuf32 [14]byte // 14 float32 = 56 bytes, reuse per row
	_ = vecBuf32

	floatBuf := make([]byte, 4)

	for dec.More() {
		rec.Vector = rec.Vector[:0]
		if err := dec.Decode(&rec); err != nil {
			return fmt.Errorf("decode record %d: %w", count, err)
		}
		if len(rec.Vector) != 14 {
			return fmt.Errorf("record %d: expected 14 dims, got %d", count, len(rec.Vector))
		}

		for _, v := range rec.Vector {
			bits := math.Float32bits(float32(v))
			binary.LittleEndian.PutUint32(floatBuf, bits)
			if _, err := vecBuf.Write(floatBuf); err != nil {
				return fmt.Errorf("write vector: %w", err)
			}
		}

		var lbl uint8
		if rec.Label == "fraud" {
			lbl = 1
		}
		labels = append(labels, lbl)
		count++

		if count%100000 == 0 {
			log.Printf("processed %d records...", count)
		}
	}

	// Read closing ']'.
	if _, err := dec.Token(); err != nil && err != io.EOF {
		log.Printf("warning: closing token: %v", err)
	}

	if err := vecBuf.Flush(); err != nil {
		return fmt.Errorf("flush vectors: %w", err)
	}

	log.Printf("total records: %d", count)

	// Assemble final output file.
	if err := os.MkdirAll(dirOf(outPath), 0755); err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}
	out, err := os.Create(outPath)
	if err != nil {
		return fmt.Errorf("create output: %w", err)
	}
	defer out.Close()

	outBuf := bufio.NewWriterSize(out, 1<<20)

	// Write header.
	hdr := make([]byte, 8)
	binary.LittleEndian.PutUint32(hdr[0:4], magic)
	binary.LittleEndian.PutUint32(hdr[4:8], count)
	if _, err := outBuf.Write(hdr); err != nil {
		return fmt.Errorf("write header: %w", err)
	}

	// Copy vectors from temp file.
	if _, err := tmpVec.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("seek temp: %w", err)
	}
	if _, err := io.Copy(outBuf, tmpVec); err != nil {
		return fmt.Errorf("copy vectors: %w", err)
	}

	// Write labels.
	if _, err := outBuf.Write(labels); err != nil {
		return fmt.Errorf("write labels: %w", err)
	}

	if err := outBuf.Flush(); err != nil {
		return fmt.Errorf("flush output: %w", err)
	}

	log.Printf("wrote %s (header=8 vectors=%d labels=%d bytes)",
		outPath, int(count)*14*4, int(count))
	return nil
}

func dirOf(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			return p[:i]
		}
	}
	return "."
}
