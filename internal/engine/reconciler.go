package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/Chebrolupavanapranavi/upi-reconciler/internal/domain"
)

const (
	// DefaultHighDebitThresholdPaise is ₹10,000.00 in paise.
	DefaultHighDebitThresholdPaise int64 = 1_000_000
	// DefaultRapidRepeatWindow is the rolling window for rapid repeat debit detection.
	DefaultRapidRepeatWindow time.Duration = 1 * time.Hour
	// DefaultRapidRepeatMinCount is the minimum number of same-merchant debits required to flag a spike.
	DefaultRapidRepeatMinCount int = 3
	// DefaultRapidRepeatTotalThresholdPaise is ₹5,000.00 in paise combined spend across rapid repeats.
	DefaultRapidRepeatTotalThresholdPaise int64 = 500_000
)

// AnomalyConfig configures thresholds for reconciliation anomaly detection.
type AnomalyConfig struct {
	HighDebitThresholdPaise        int64
	RapidRepeatWindow              time.Duration
	RapidRepeatMinCount            int
	RapidRepeatTotalThresholdPaise int64
}

// DefaultAnomalyConfig returns the standard thresholds for anomaly detection.
func DefaultAnomalyConfig() AnomalyConfig {
	return AnomalyConfig{
		HighDebitThresholdPaise:        DefaultHighDebitThresholdPaise,
		RapidRepeatWindow:              DefaultRapidRepeatWindow,
		RapidRepeatMinCount:            DefaultRapidRepeatMinCount,
		RapidRepeatTotalThresholdPaise: DefaultRapidRepeatTotalThresholdPaise,
	}
}

// NormalizeMerchant turns messy UPI/bank strings into a clean merchant name.
func NormalizeMerchant(rawDesc string) string {
	upper := strings.ToUpper(strings.TrimSpace(rawDesc))
	if upper == "" {
		return "Unknown"
	}

	// Common known brands in Indian UPI/card statements
	known := []struct {
		needle string
		clean  string
	}{
		{"SWIGGY", "Swiggy"},
		{"ZOMATO", "Zomato"},
		{"BLINKIT", "Blinkit"},
		{"ZEPTO", "Zepto"},
		{"UBER", "Uber"},
		{"OLA", "Ola"},
		{"RAPIDO", "Rapido"},
		{"AMAZON", "Amazon"},
		{"FLIPKART", "Flipkart"},
		{"AIRTEL", "Airtel"},
		{"JIO", "Jio"},
		{"BESCOM", "BESCOM"},
		{"TSSPDCL", "TSSPDCL"},
		{"IRCTC", "IRCTC"},
		{"NETFLIX", "Netflix"},
		{"SPOTIFY", "Spotify"},
	}

	for _, item := range known {
		if strings.Contains(upper, item.needle) {
			return item.clean
		}
	}

	// Fallback: if UPI/slash-delimited like UPI/123456/MERCHANT/id@bank, grab the merchant-like part
	parts := strings.Split(upper, "/")
	if len(parts) >= 3 && strings.TrimSpace(parts[2]) != "" {
		candidate := strings.TrimSpace(parts[2])
		if atIdx := strings.Index(candidate, "@"); atIdx > 0 {
			candidate = candidate[:atIdx]
		}
		return strings.Title(strings.ToLower(candidate))
	}

	return strings.Title(strings.ToLower(upper))
}

// Categorize assigns a clean category based on merchant, description, and transaction type.
func Categorize(merchant, rawDesc string, txnType domain.TxnType) string {
	if txnType == domain.TypeCredit {
		combined := strings.ToUpper(merchant + " " + rawDesc)
		if strings.Contains(combined, "SALARY") || strings.Contains(combined, "PAYROLL") {
			return "Salary & Income"
		}
		if strings.Contains(combined, "REFUND") || strings.Contains(combined, "CASHBACK") {
			return "Refunds & Cashback"
		}
		return "Incoming Transfer"
	}

	combined := strings.ToUpper(merchant + " " + rawDesc)

	switch {
	case containsAny(combined, "SWIGGY", "ZOMATO", "RESTAURANT", "CAFE", "COFFEE", "FOOD", "BAKERY", "PIZZA", "BURGER"):
		return "Food & Dining"
	case containsAny(combined, "BLINKIT", "ZEPTO", "GROCERY", "SUPERMARKET", "MART", "BIGBASKET", "DMART"):
		return "Groceries"
	case containsAny(combined, "UBER", "OLA", "RAPIDO", "IRCTC", "METRO", "FUEL", "PETROL", "DIESEL", "PARKING", "TOLL"):
		return "Transport & Fuel"
	case containsAny(combined, "AIRTEL", "JIO", "ELECTRICITY", "POWER", "BESCOM", "TSSPDCL", "BROADBAND", "WATER", "GAS", "BILL") ||
		hasToken(combined, "VI"):
		return "Bills & Utilities"
	case containsAny(combined, "AMAZON", "FLIPKART", "MYNTRA", "AJIO", "MALL", "STORE"):
		return "Shopping"
	case containsAny(combined, "NETFLIX", "SPOTIFY", "PRIME", "HOTSTAR", "MOVIE", "BOOKMYSHOW", "CINEMA"):
		return "Entertainment"
	case containsAny(combined, "UPI/", "NEFT", "IMPS", "RTGS", "TRANSFER", "@"):
		return "Transfers"
	default:
		return "Uncategorized"
	}
}

// Fingerprint creates a deterministic SHA-256 hash so duplicate rows can be spotted reliably.
func Fingerprint(date time.Time, amountPaise int64, txnType domain.TxnType, merchant string) string {
	day := date.UTC().Format("2006-01-02")
	payload := fmt.Sprintf("%s|%d|%s|%s", day, amountPaise, txnType, strings.ToLower(strings.TrimSpace(merchant)))
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

// DetectAnomaly flags unusually large debit transactions so they stand out during reconciliation.
func DetectAnomaly(txnType domain.TxnType, amountPaise int64, thresholdPaise int64) (bool, string) {
	if thresholdPaise <= 0 {
		thresholdPaise = DefaultHighDebitThresholdPaise
	}
	if txnType == domain.TypeDebit && amountPaise >= thresholdPaise {
		return true, fmt.Sprintf("high debit of %d paise (>= %d paise threshold)", amountPaise, thresholdPaise)
	}
	return false, ""
}

// DetectTransactionAnomaly checks a candidate transaction against both single-transaction
// high-value debit thresholds and rapid repeat debit spikes to the same merchant (on the
// same UTC day or within cfg.RapidRepeatWindow).
func DetectTransactionAnomaly(candidate domain.Transaction, existing []domain.Transaction, cfg AnomalyConfig) (bool, string) {
	if candidate.Type != domain.TypeDebit {
		return false, ""
	}

	if cfg.HighDebitThresholdPaise <= 0 {
		cfg.HighDebitThresholdPaise = DefaultHighDebitThresholdPaise
	}
	if cfg.RapidRepeatWindow <= 0 {
		cfg.RapidRepeatWindow = DefaultRapidRepeatWindow
	}
	if cfg.RapidRepeatMinCount <= 0 {
		cfg.RapidRepeatMinCount = DefaultRapidRepeatMinCount
	}
	if cfg.RapidRepeatTotalThresholdPaise <= 0 {
		cfg.RapidRepeatTotalThresholdPaise = DefaultRapidRepeatTotalThresholdPaise
	}

	var reasons []string

	if highDebit, note := DetectAnomaly(candidate.Type, candidate.AmountPaise, cfg.HighDebitThresholdPaise); highDebit {
		reasons = append(reasons, note)
	}

	merchant := strings.TrimSpace(candidate.Merchant)
	if merchant != "" {
		candUTC := candidate.Date.UTC()
		candDay := candUTC.Format("2006-01-02")

		repeatCount := 1
		totalSpendPaise := candidate.AmountPaise

		for _, txn := range existing {
			if txn.Type != domain.TypeDebit {
				continue
			}
			if candidate.Fingerprint != "" && txn.Fingerprint == candidate.Fingerprint {
				continue
			}
			if !strings.EqualFold(strings.TrimSpace(txn.Merchant), merchant) {
				continue
			}

			txnUTC := txn.Date.UTC()
			sameDay := txnUTC.Format("2006-01-02") == candDay
			diff := candUTC.Sub(txnUTC)
			if diff < 0 {
				diff = -diff
			}
			withinWindow := diff <= cfg.RapidRepeatWindow

			if sameDay || withinWindow {
				repeatCount++
				totalSpendPaise += txn.AmountPaise
			}
		}

		if repeatCount >= cfg.RapidRepeatMinCount && totalSpendPaise >= cfg.RapidRepeatTotalThresholdPaise {
			reasons = append(reasons, fmt.Sprintf(
				"rapid repeat debit to %s (%d debits totaling %d paise >= %d paise threshold)",
				merchant, repeatCount, totalSpendPaise, cfg.RapidRepeatTotalThresholdPaise,
			))
		}
	}

	if len(reasons) == 0 {
		return false, ""
	}
	return true, strings.Join(reasons, "; ")
}

func containsAny(haystack string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(haystack, n) {
			return true
		}
	}
	return false
}

// hasToken checks if needle appears as a standalone word/segment rather than inside another word.
func hasToken(haystack, needle string) bool {
	fields := strings.FieldsFunc(haystack, func(r rune) bool {
		return (r < 'A' || r > 'Z') && (r < '0' || r > '9')
	})
	for _, f := range fields {
		if f == needle {
			return true
		}
	}
	return false
}
