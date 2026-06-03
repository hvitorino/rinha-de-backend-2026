package vectorize

import (
	"math"
	"testing"
)

const eps = 0.0001

func approxEq(a, b float32) bool {
	return math.Abs(float64(a-b)) <= eps
}

func assertDim(t *testing.T, got, want [14]float32) {
	t.Helper()
	for i := 0; i < 14; i++ {
		if !approxEq(got[i], want[i]) {
			t.Errorf("dim %d: got %v, want %v", i, got[i], want[i])
		}
	}
}

// TestLegitimateAnchor validates the legitimate example from spec section 4.6.
func TestLegitimateAnchor(t *testing.T) {
	p := &Payload{}
	p.Transaction.Amount = 41.12
	p.Transaction.Installments = 2
	p.Transaction.RequestedAt = "2026-03-11T18:45:53Z"
	p.Customer.AvgAmount = 82.24
	p.Customer.TxCount24h = 3
	p.Customer.KnownMerchants = []string{"MERC-016", "MERC-001"}
	p.Merchant.ID = "MERC-016"
	p.Merchant.MCC = "5411"
	p.Merchant.AvgAmount = 60.25
	p.Terminal.IsOnline = false
	p.Terminal.CardPresent = true
	p.Terminal.KmFromHome = 29.23
	p.LastTransaction = nil

	var out [14]float32
	Vectorize(p, &out)

	want := [14]float32{
		0.0041,  // 41.12/10000
		0.1667,  // 2/12
		0.05,    // (41.12/82.24)/10
		0.7826,  // 18/23
		0.3333,  // Wednesday (2026-03-11) => (3+6)%7=2 => 2/6
		-1,      // no last_transaction
		-1,      // no last_transaction
		0.0292,  // 29.23/1000
		0.15,    // 3/20
		0,       // is_online=false
		1,       // card_present=true
		0,       // known merchant
		0.15,    // mcc 5411
		0.006025, // 60.25/10000
	}

	assertDim(t, out, want)
}

// TestFraudAnchor validates the fraudulent example from spec section 4.6.
func TestFraudAnchor(t *testing.T) {
	p := &Payload{}
	p.Transaction.Amount = 9505.97
	p.Transaction.Installments = 10
	p.Transaction.RequestedAt = "2026-03-14T05:15:12Z"
	p.Customer.AvgAmount = 81.28
	p.Customer.TxCount24h = 20
	p.Customer.KnownMerchants = []string{"MERC-001", "MERC-002"}
	p.Merchant.ID = "MERC-068"
	p.Merchant.MCC = "7802"
	p.Merchant.AvgAmount = 55.0 // 55/10000 = 0.0055
	p.Terminal.IsOnline = false
	p.Terminal.CardPresent = true
	p.Terminal.KmFromHome = 952.27
	p.LastTransaction = nil

	var out [14]float32
	Vectorize(p, &out)

	want := [14]float32{
		0.9506,  // 9505.97/10000
		0.8333,  // 10/12
		1.0,     // (9505.97/81.28)/10 = 11.69 => clamp 1.0
		0.2174,  // 5/23
		0.8333,  // Saturday (2026-03-14) => (7+6)%7=6 => wait: Saturday=6 in Go => (6+6)%7=5 => 5/6=0.8333
		-1,
		-1,
		0.9523,  // 952.27/1000 — clamp ~0.9523
		1.0,     // 20/20
		0,       // is_online=false
		1,       // card_present=true
		1,       // unknown merchant
		0.75,    // mcc 7802
		0.0055,  // 55/10000
	}

	assertDim(t, out, want)
}

func TestClamp(t *testing.T) {
	p := &Payload{}
	p.Transaction.Amount = 12500
	p.Transaction.Installments = 24
	p.Transaction.RequestedAt = "2026-01-01T00:00:00Z"
	p.Customer.AvgAmount = 100
	p.Customer.TxCount24h = 25
	p.Terminal.KmFromHome = 2000
	p.Merchant.MCC = "5411"

	var out [14]float32
	Vectorize(p, &out)

	if out[0] != 1.0 {
		t.Errorf("idx0 clamp: got %v, want 1.0", out[0])
	}
	if out[1] != 1.0 {
		t.Errorf("idx1 clamp: got %v, want 1.0", out[1])
	}
	if out[7] != 1.0 {
		t.Errorf("idx7 clamp: got %v, want 1.0", out[7])
	}
	if out[8] != 1.0 {
		t.Errorf("idx8 clamp: got %v, want 1.0", out[8])
	}
}

func TestAvgAmountZero(t *testing.T) {
	p := &Payload{}
	p.Transaction.Amount = 100
	p.Transaction.RequestedAt = "2026-01-01T00:00:00Z"
	p.Customer.AvgAmount = 0 // zero => idx2 = 1.0
	p.Merchant.MCC = "5411"

	var out [14]float32
	Vectorize(p, &out) // must not panic

	if out[2] != 1.0 {
		t.Errorf("idx2 zero avg: got %v, want 1.0", out[2])
	}
}

func TestMCCFallback(t *testing.T) {
	p := &Payload{}
	p.Transaction.RequestedAt = "2026-01-01T00:00:00Z"
	p.Merchant.MCC = "9999"

	var out [14]float32
	Vectorize(p, &out)
	if out[12] != 0.5 {
		t.Errorf("mcc fallback: got %v, want 0.5", out[12])
	}

	p.Merchant.MCC = "7995"
	Vectorize(p, &out)
	if out[12] != 0.85 {
		t.Errorf("mcc 7995: got %v, want 0.85", out[12])
	}
}

// TestVectorizeMalformedLastTxTimestamp verifies Issue 4 fix: when last_transaction
// is non-nil but its timestamp is unparseable, both idx5 and idx6 must be -1.
func TestVectorizeMalformedLastTxTimestamp(t *testing.T) {
	p := &Payload{}
	p.Transaction.RequestedAt = "2026-01-01T00:00:00Z"
	p.Merchant.MCC = "5411"
	p.LastTransaction = &struct {
		Timestamp     string  `json:"timestamp"`
		KmFromCurrent float64 `json:"km_from_current"`
	}{
		Timestamp:     "not-a-date",
		KmFromCurrent: 500,
	}

	var out [14]float32
	Vectorize(p, &out)

	if out[5] != -1 {
		t.Errorf("malformed timestamp idx5: got %v, want -1", out[5])
	}
	if out[6] != -1 {
		t.Errorf("malformed timestamp idx6: got %v, want -1 (was incorrectly using KmFromCurrent)", out[6])
	}

	// Regression: nil last_transaction also yields both -1.
	p2 := &Payload{}
	p2.Transaction.RequestedAt = "2026-01-01T00:00:00Z"
	p2.Merchant.MCC = "5411"
	p2.LastTransaction = nil

	var out2 [14]float32
	Vectorize(p2, &out2)

	if out2[5] != -1 || out2[6] != -1 {
		t.Errorf("nil last_transaction: idx5=%v idx6=%v, both want -1", out2[5], out2[6])
	}
}

func TestKnownMerchants(t *testing.T) {
	p := &Payload{}
	p.Transaction.RequestedAt = "2026-01-01T00:00:00Z"
	p.Merchant.ID = "MERC-001"
	p.Merchant.MCC = "5411"
	p.Customer.KnownMerchants = []string{"MERC-001", "MERC-001"} // duplicate ok

	var out [14]float32
	Vectorize(p, &out)
	if out[11] != 0.0 {
		t.Errorf("known merchant: got %v, want 0.0", out[11])
	}

	p.Merchant.ID = "MERC-999"
	Vectorize(p, &out)
	if out[11] != 1.0 {
		t.Errorf("unknown merchant: got %v, want 1.0", out[11])
	}
}
