package vectorize

import (
	"time"

	"rinha-fraud/internal/config"
)

// Payload mirrors the JSON structure of POST /fraud-score.
type Payload struct {
	ID          string `json:"id"`
	Transaction struct {
		Amount       float64 `json:"amount"`
		Installments int     `json:"installments"`
		RequestedAt  string  `json:"requested_at"`
	} `json:"transaction"`
	Customer struct {
		AvgAmount      float64  `json:"avg_amount"`
		TxCount24h     int      `json:"tx_count_24h"`
		KnownMerchants []string `json:"known_merchants"`
	} `json:"customer"`
	Merchant struct {
		ID        string  `json:"id"`
		MCC       string  `json:"mcc"`
		AvgAmount float64 `json:"avg_amount"`
	} `json:"merchant"`
	Terminal struct {
		IsOnline    bool    `json:"is_online"`
		CardPresent bool    `json:"card_present"`
		KmFromHome  float64 `json:"km_from_home"`
	} `json:"terminal"`
	LastTransaction *struct {
		Timestamp     string  `json:"timestamp"`
		KmFromCurrent float64 `json:"km_from_current"`
	} `json:"last_transaction"`
}

func clamp(x float32) float32 {
	if x < 0 {
		return 0
	}
	if x > 1 {
		return 1
	}
	return x
}

// Vectorize fills out with 14 normalized dimensions.
// out must have len 14.
// Edge cases:
//   - customer.avg_amount == 0 → idx2 = 1.0 (maximally anomalous, avoids div-by-zero)
//   - last_transaction == nil → idx5 and idx6 = -1 (sentinel, never clamped)
//   - malformed last_transaction.timestamp → idx5 = -1 AND idx6 = -1 (same as nil)
//   - unknown MCC → 0.5
//   - malformed requested_at timestamp → fallback: hour=0, dow=0 / idx5=-1
func Vectorize(p *Payload, out *[14]float32) {
	// Parse requested_at; fallback on error per spec section 4.7.
	var reqTime time.Time
	var reqErr error
	reqTime, reqErr = time.Parse(time.RFC3339, p.Transaction.RequestedAt)
	if reqErr != nil {
		reqTime = time.Time{} // zero time: hour=0, weekday=Monday? No, Jan 1 year 1 is Monday.
	}

	// idx0: amount / 10000
	out[0] = clamp(float32(p.Transaction.Amount / config.MaxAmount))

	// idx1: installments / 12
	out[1] = clamp(float32(p.Transaction.Installments) / float32(config.MaxInstallments))

	// idx2: (amount / avg_amount) / 10 — guard zero avg
	if p.Customer.AvgAmount <= 0 {
		out[2] = 1.0
	} else {
		out[2] = clamp(float32((p.Transaction.Amount/p.Customer.AvgAmount)/config.AmountVsAvgRatio))
	}

	// idx3: hour(requested_at) / 23
	var hour int
	if reqErr == nil {
		hour = reqTime.UTC().Hour()
	}
	out[3] = float32(hour) / 23.0

	// idx4: day of week (Mon=0..Sun=6) / 6
	// Go: Sunday=0..Saturday=6 => convert: (weekday+6)%7
	var dow int
	if reqErr == nil {
		dow = (int(reqTime.Weekday()) + 6) % 7
	}
	out[4] = float32(dow) / 6.0

	// idx5 & idx6: last_transaction
	if p.LastTransaction == nil {
		out[5] = -1
		out[6] = -1
	} else {
		lastTime, lastErr := time.Parse(time.RFC3339, p.LastTransaction.Timestamp)
		if lastErr != nil {
			// Malformed timestamp: treat as no-history; both sentinels set to -1
			// so the vector lands in the same bucket as last_transaction == nil.
			out[5] = -1
			out[6] = -1
		} else {
			minutes := float32(reqTime.Sub(lastTime).Minutes())
			out[5] = clamp(minutes / float32(config.MaxMinutes))
			out[6] = clamp(float32(p.LastTransaction.KmFromCurrent / config.MaxKm))
		}
	}

	// idx7: km_from_home / 1000
	out[7] = clamp(float32(p.Terminal.KmFromHome / config.MaxKm))

	// idx8: tx_count_24h / 20
	out[8] = clamp(float32(p.Customer.TxCount24h) / float32(config.MaxTxCount24h))

	// idx9: is_online
	if p.Terminal.IsOnline {
		out[9] = 1.0
	} else {
		out[9] = 0.0
	}

	// idx10: card_present
	if p.Terminal.CardPresent {
		out[10] = 1.0
	} else {
		out[10] = 0.0
	}

	// idx11: unknown_merchant (0 = known, 1 = unknown)
	out[11] = 1.0
	for _, m := range p.Customer.KnownMerchants {
		if m == p.Merchant.ID {
			out[11] = 0.0
			break
		}
	}

	// idx12: mcc risk
	if risk, ok := config.MccRisk[p.Merchant.MCC]; ok {
		out[12] = risk
	} else {
		out[12] = config.MccRiskDefault
	}

	// idx13: merchant avg_amount / 10000
	out[13] = clamp(float32(p.Merchant.AvgAmount / config.MaxMerchantAvgAmount))
}
