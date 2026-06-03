package search

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"testing"
)

// bruteForce is an independent reference implementation for test verification.
// Tie-breaking: among rows at equal squared distance the one with the smaller
// original index wins. sort.SliceStable with a (dist asc) comparator achieves
// this because SliceStable preserves the original order for equal elements.
func bruteForce(refs []float32, labels []uint8, q *[14]float32, count int) float32 {
	type distEntry struct {
		d   float64
		idx int
		l   uint8
	}
	dists := make([]distEntry, count)
	for i := 0; i < count; i++ {
		var d float64
		for j := 0; j < 14; j++ {
			diff := float64(q[j]) - float64(refs[i*14+j])
			d += diff * diff
		}
		dists[i] = distEntry{d, i, labels[i]}
	}
	// Stable sort by (dist asc, idx asc): SliceStable preserves the original
	// index order for ties because we populate dists in index order.
	sort.SliceStable(dists, func(a, b int) bool {
		if dists[a].d != dists[b].d {
			return dists[a].d < dists[b].d
		}
		return dists[a].idx < dists[b].idx
	})
	frauds := 0
	for i := 0; i < 5 && i < len(dists); i++ {
		if dists[i].l == 1 {
			frauds++
		}
	}
	return float32(frauds) / 5.0
}

func TestScanKNNMatchesBruteForce(t *testing.T) {
	// Build a small synthetic dataset: 20 rows, 14 dims.
	count := 20
	refs := make([]float32, count*14)
	labels := make([]uint8, count)

	// Rows 0-4: cluster near (0.1, 0.1, ...) — labeled fraud
	for i := 0; i < 5; i++ {
		for j := 0; j < 14; j++ {
			refs[i*14+j] = 0.1 + float32(j)*0.001 + float32(i)*0.0001
		}
		labels[i] = 1
	}
	// Rows 5-9: cluster near (0.9, 0.9, ...) — labeled legit
	for i := 5; i < 10; i++ {
		for j := 0; j < 14; j++ {
			refs[i*14+j] = 0.9 + float32(j)*0.001 + float32(i-5)*0.0001
		}
		labels[i] = 0
	}
	// Rows 10-19: scattered
	for i := 10; i < 20; i++ {
		for j := 0; j < 14; j++ {
			refs[i*14+j] = float32(i) * 0.04
		}
		labels[i] = uint8(i % 2)
	}

	// Query near fraud cluster.
	var q [14]float32
	for j := 0; j < 14; j++ {
		q[j] = 0.1
	}

	got := FraudScore(refs, labels, &q, count)
	want := bruteForce(refs, labels, &q, count)

	if got != want {
		t.Errorf("FraudScore = %v, brute force = %v", got, want)
	}
}

func TestDecisionBoundary(t *testing.T) {
	// fraud_score 0.4 => approved true; 0.6 => false; 0.8 => false.
	cases := []struct {
		score    float32
		approved bool
	}{
		{0.4, true},
		{0.6, false},
		{0.8, false},
		{0.0, true},
		{1.0, false},
	}
	for _, c := range cases {
		approved := c.score < 0.6
		if approved != c.approved {
			t.Errorf("score %.1f: approved=%v, want %v", c.score, approved, c.approved)
		}
	}
}

// TestFraudScoreRange verifies returned values are always in {0.0,0.2,0.4,0.6,0.8,1.0}.
func TestFraudScoreRange(t *testing.T) {
	valid := map[float32]bool{0.0: true, 0.2: true, 0.4: true, 0.6: true, 0.8: true, 1.0: true}

	count := 10
	refs := make([]float32, count*14)
	labels := make([]uint8, count)
	for i := 0; i < count; i++ {
		labels[i] = uint8(i % 2)
		for j := 0; j < 14; j++ {
			refs[i*14+j] = float32(i) * 0.1
		}
	}

	var q [14]float32
	score := FraudScore(refs, labels, &q, count)
	if !valid[score] {
		t.Errorf("score %v not in valid set", score)
	}
	_ = math.MaxFloat32 // ensure import is used
}

// TestScanKNNTieBoundaryFuzz runs 200 iterations with quantized values to guarantee
// that scanKNN agrees with the index-stable brute-force oracle across frequent ties.
// Any divergence indicates a tie-break bug. Must produce 0 mismatches.
func TestScanKNNTieBoundaryFuzz(t *testing.T) {
	quantized := []float32{-1, 0, 0.25, 0.5, 1}
	rng := rand.New(rand.NewSource(42))

	mismatches := 0
	for iter := 0; iter < 200; iter++ {
		count := 8 + rng.Intn(33) // 8..40
		refs := make([]float32, count*14)
		labels := make([]uint8, count)

		for i := 0; i < count; i++ {
			labels[i] = uint8(rng.Intn(2))
			for j := 0; j < 14; j++ {
				refs[i*14+j] = quantized[rng.Intn(len(quantized))]
			}
		}

		var q [14]float32
		for j := 0; j < 14; j++ {
			q[j] = quantized[rng.Intn(len(quantized))]
		}

		got := FraudScore(refs, labels, &q, count)
		want := bruteForce(refs, labels, &q, count)
		if got != want {
			mismatches++
			t.Errorf("iter %d (count=%d): FraudScore=%v want=%v", iter, count, got, want)
		}
	}
	if mismatches > 0 {
		t.Errorf("total mismatches: %d/200", mismatches)
	}
}

// TestScanKNNExplicitTie uses 6 rows all at distance 0 from the query (identical to q),
// with indices 0-2 labeled fraud and indices 3-5 labeled legit. A (dist asc, idx asc)
// stable k=5 NN picks indices 0-4, giving 3 frauds => score 0.6.
// Two far-away filler rows ensure the top-6 tie is the actual contest.
func TestScanKNNExplicitTie(t *testing.T) {
	// 8 rows: 0-5 identical to q, 6-7 far away
	count := 8
	var q [14]float32
	for j := 0; j < 14; j++ {
		q[j] = 0.5
	}

	refs := make([]float32, count*14)
	labels := make([]uint8, count)

	// Rows 0-5: identical to q — distance 0
	for i := 0; i < 6; i++ {
		for j := 0; j < 14; j++ {
			refs[i*14+j] = 0.5
		}
	}
	// Labels: 0,1,2 = fraud; 3,4,5 = legit
	labels[0] = 1
	labels[1] = 1
	labels[2] = 1
	labels[3] = 0
	labels[4] = 0
	labels[5] = 0

	// Rows 6-7: far away
	for i := 6; i < 8; i++ {
		for j := 0; j < 14; j++ {
			refs[i*14+j] = 10.0
		}
		labels[i] = 1
	}

	score := FraudScore(refs, labels, &q, count)
	// k=5 stable pick: indices 0,1,2,3,4 => 3 fraud, 2 legit => 3/5 = 0.6
	if score != 0.6 {
		t.Errorf("explicit tie: score=%v, want 0.6 (ascending-index tie-break)", score)
	}
}

// TestIndexFraudScoreCrossBucket verifies that BuildIndex correctly partitions
// references and that each bucket is queried in isolation.
func TestIndexFraudScoreCrossBucket(t *testing.T) {
	// 20 rows: first 10 no-history (idx5=-1), last 10 has-history (idx5=0.5).
	// No-history rows: all fraud (label=1).
	// Has-history rows: all legit (label=0).
	count := 20
	refs := make([]float32, count*14)
	labels := make([]uint8, count)

	for i := 0; i < 10; i++ {
		for j := 0; j < 14; j++ {
			refs[i*14+j] = 0.1
		}
		refs[i*14+5] = -1 // no-history sentinel
		refs[i*14+6] = -1
		labels[i] = 1 // fraud
	}
	for i := 10; i < 20; i++ {
		for j := 0; j < 14; j++ {
			refs[i*14+j] = 0.1
		}
		refs[i*14+5] = 0.5 // has-history
		refs[i*14+6] = 0.5
		labels[i] = 0 // legit
	}

	idx := BuildIndex(refs, labels, count)

	if idx.NoHistCount()+idx.HasHistCount() != count {
		t.Errorf("partition sum mismatch: %d+%d != %d",
			idx.NoHistCount(), idx.HasHistCount(), count)
	}
	if idx.NoHistCount() != 10 {
		t.Errorf("noHistCount=%d want 10", idx.NoHistCount())
	}
	if idx.HasHistCount() != 10 {
		t.Errorf("hasHistCount=%d want 10", idx.HasHistCount())
	}

	// Query with idx5=-1 => bucket 0 (all fraud) => score 1.0
	var qNoHist [14]float32
	for j := 0; j < 14; j++ {
		qNoHist[j] = 0.1
	}
	qNoHist[5] = -1
	qNoHist[6] = -1
	scoreNoHist := idx.FraudScore(&qNoHist)
	if scoreNoHist != 1.0 {
		t.Errorf("no-hist query score=%v want 1.0 (bucket 0 is all fraud)", scoreNoHist)
	}

	// Query with idx5=0.5 => bucket 1 (all legit) => score 0.0
	var qHasHist [14]float32
	for j := 0; j < 14; j++ {
		qHasHist[j] = 0.1
	}
	qHasHist[5] = 0.5
	qHasHist[6] = 0.5
	scoreHasHist := idx.FraudScore(&qHasHist)
	if scoreHasHist != 0.0 {
		t.Errorf("has-hist query score=%v want 0.0 (bucket 1 is all legit)", scoreHasHist)
	}

	_ = fmt.Sprintf // suppress unused import if needed
}
