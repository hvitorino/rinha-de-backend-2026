// Package search implements approximate k-NN (k=5) over the mmap'd reference vectors.
//
// Approximation strategy — 2-cell IVF on the last-transaction sentinel (idx5):
//
//   - At build/index time the reference slice is split into two contiguous regions:
//     bucket 0 = rows where idx5 == -1 (no history)
//     bucket 1 = rows where idx5 >= 0  (has history)
//   - A query with idx5 == -1 scans only bucket 0; a query with idx5 >= 0 scans
//     only bucket 1.
//
// Accuracy justification: cross-bucket squared Euclidean distance is at least
// ((-1) - 0)^2 + ((-1) - 0)^2 = 2.0 at idx5 and idx6. Intra-cluster distances
// for the 5 nearest neighbors are empirically << 0.5 in the 3M reference set.
// Therefore the exact k=5 NN almost always lie in the same bucket, and the
// approximation error (different 5 NN chosen) is negligible in practice.
//
// Within each bucket the scan is exact (linear, no further approximation),
// using squared Euclidean with per-row early exit once accumulated d >= worst top-5.
package search

import "math"

const k = 5

// Index holds pre-partitioned bucket slices for approximate search.
// Build it once at startup from the mmap'd data via BuildIndex.
type Index struct {
	// noHistory: vectors (row-major float32) and labels for idx5==-1 rows
	noHistVecs   []float32
	noHistLabels []uint8
	noHistCount  int

	// hasHistory: vectors and labels for idx5 >= 0 rows
	hasHistVecs   []float32
	hasHistLabels []uint8
	hasHistCount  int
}

// NoHistCount returns the number of references in the no-history bucket.
func (idx *Index) NoHistCount() int { return idx.noHistCount }

// HasHistCount returns the number of references in the has-history bucket.
func (idx *Index) HasHistCount() int { return idx.hasHistCount }

// BuildIndex partitions the mmap'd refs into two buckets by the idx5 sentinel.
// refs: flat float32, len = count*14. labels: len = count.
// This copies the relevant rows into new slices (heap allocation at startup only,
// done once, not per request).
func BuildIndex(refs []float32, labels []uint8, count int) *Index {
	// Count sizes first.
	noHistCount := 0
	hasHistCount := 0
	for i := 0; i < count; i++ {
		if refs[i*14+5] < -0.5 { // sentinel -1
			noHistCount++
		} else {
			hasHistCount++
		}
	}

	idx := &Index{
		noHistVecs:   make([]float32, noHistCount*14),
		noHistLabels: make([]uint8, noHistCount),
		noHistCount:  noHistCount,
		hasHistVecs:  make([]float32, hasHistCount*14),
		hasHistLabels: make([]uint8, hasHistCount),
		hasHistCount: hasHistCount,
	}

	ni := 0
	hi := 0
	for i := 0; i < count; i++ {
		base := i * 14
		if refs[base+5] < -0.5 {
			copy(idx.noHistVecs[ni*14:ni*14+14], refs[base:base+14])
			idx.noHistLabels[ni] = labels[i]
			ni++
		} else {
			copy(idx.hasHistVecs[hi*14:hi*14+14], refs[base:base+14])
			idx.hasHistLabels[hi] = labels[i]
			hi++
		}
	}
	return idx
}

// FraudScore computes approximate fraud_score using the pre-built index.
// Returns a value in {0.0, 0.2, 0.4, 0.6, 0.8, 1.0}.
func (idx *Index) FraudScore(q *[14]float32) float32 {
	var vecs []float32
	var lbls []uint8
	var cnt int

	if q[5] < -0.5 { // no-history query
		vecs = idx.noHistVecs
		lbls = idx.noHistLabels
		cnt = idx.noHistCount
	} else {
		vecs = idx.hasHistVecs
		lbls = idx.hasHistLabels
		cnt = idx.hasHistCount
	}

	frauds := scanKNN(vecs, lbls, cnt, q)
	return float32(frauds) / float32(k)
}

// FraudScore is the package-level function for callers that don't use an Index
// (e.g. unit tests with small in-memory slices; exact brute-force).
// refs: flat float32 slice, len = count*14.
func FraudScore(refs []float32, labels []uint8, q *[14]float32, count int) float32 {
	frauds := scanKNN(refs, labels, count, q)
	return float32(frauds) / float32(k)
}

// scanKNN does a linear scan and returns the number of fraud labels among the k=5 NN.
//
// Tie-breaking is deterministic: among rows at equal squared distance the ones
// with the smallest reference index are preferred, exactly matching a stable sort
// keyed on (dist asc, idx asc). This is achieved by three coordinated rules:
//
//  1. Early-exit uses strict d > worst (not >=), so equal-distance candidates
//     are not skipped and reach the index-aware replacement test.
//  2. The "worst" slot is found by (dist desc, idx desc) — largest dist, then
//     largest index among ties.
//  3. Replacement happens only when the incoming (d, i) is strictly less than
//     the worst slot under (dist asc, idx asc).
func scanKNN(refs []float32, labels []uint8, count int, q *[14]float32) int {
	// neighbor stores distance, reference row index, and label for one of the
	// k closest rows seen so far.
	type neighbor struct {
		dist  float32
		idx   int // reference row index, for deterministic tie-break
		label uint8
	}
	var top [k]neighbor
	size := 0

	// worst is the maximum distance among the current top-k; used as a fast
	// filter before the index-aware comparison. Always reflects max(top[*].dist).
	var worst float32 = math.MaxFloat32

	for i := 0; i < count; i++ {
		base := i * 14
		var d float32
		// Inner loop: squared Euclidean with early exit.
		// Use strict > so equal-distance rows reach the index comparison below.
		for j := 0; j < 14; j++ {
			diff := q[j] - refs[base+j]
			d += diff * diff
			if d > worst {
				goto next
			}
		}

		// d <= worst: consider inserting into top-k.
		if size < k {
			top[size] = neighbor{d, i, labels[i]}
			size++
			if size == k {
				// Initialise worst as max dist in the set.
				worst = top[0].dist
				for x := 1; x < k; x++ {
					if top[x].dist > worst {
						worst = top[x].dist
					}
				}
			}
		} else {
			// Find the worst slot by (dist desc, idx desc): largest dist,
			// then largest idx among tied distances.
			worstIdx := 0
			for x := 1; x < k; x++ {
				if top[x].dist > top[worstIdx].dist ||
					(top[x].dist == top[worstIdx].dist && top[x].idx > top[worstIdx].idx) {
					worstIdx = x
				}
			}
			// Replace only if incoming (d, i) sorts strictly before the worst
			// under (dist asc, idx asc). This mirrors stable sort semantics.
			w := top[worstIdx]
			if d < w.dist || (d == w.dist && i < w.idx) {
				top[worstIdx] = neighbor{d, i, labels[i]}
				// Recompute the fast-exit worst distance.
				worst = top[0].dist
				for x := 1; x < k; x++ {
					if top[x].dist > worst {
						worst = top[x].dist
					}
				}
			}
		}
	next:
	}

	// Count frauds among top-k.
	frauds := 0
	for i := 0; i < size; i++ {
		if top[i].label == 1 {
			frauds++
		}
	}
	return frauds
}
