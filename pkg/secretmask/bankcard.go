package secretmask

// candidateLuhn is the CandidateCheck name used by RuleBankCard.
const candidateLuhn = "luhn"

// validBankCardCandidate answers whether tok is a plausible payment-card
// number: 13-19 ASCII digits, an IIN first digit in 3..6 (Amex/JCB, Visa,
// Mastercard/UnionPay/Discover, and the remaining common networks), not a
// constant run, and a valid Luhn check digit.
//
// It is deliberately a CandidateCheck rather than a Validator: a random 16
// digit run passes Luhn one time in ten, so passing this check narrows the
// candidate set but must not, by itself, mark the value as proven or trigger a
// rewrite. The context window decides that, as for mobile numbers.
func validBankCardCandidate(tok []byte) bool {
	if len(tok) < 13 || len(tok) > 19 {
		return false
	}
	first := tok[0]
	if first < '3' || first > '6' {
		return false
	}
	same := true
	for i, c := range tok {
		if c < '0' || c > '9' {
			return false
		}
		if i > 0 && c != first {
			same = false
		}
	}
	if same {
		return false
	}
	return luhnValid(tok)
}

// luhnValid reports whether digit bytes pass the Luhn (mod 10) check.
func luhnValid(digits []byte) bool {
	sum := 0
	double := false
	for i := len(digits) - 1; i >= 0; i-- {
		c := digits[i]
		if c < '0' || c > '9' {
			return false
		}
		d := int(c - '0')
		if double {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return sum%10 == 0
}

// luhnCheckDigit computes the check digit for prefix (all but the final digit)
// so that append(prefix, digit) passes luhnValid.
func luhnCheckDigit(prefix []byte) byte {
	sum := 0
	double := true
	for i := len(prefix) - 1; i >= 0; i-- {
		c := prefix[i]
		if c < '0' || c > '9' {
			return '0'
		}
		d := int(c - '0')
		if double {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return byte('0' + (10-sum%10)%10)
}

// renderBankCard builds a same-length, Luhn-valid stand-in that keeps the
// leading IIN digit and fills the remaining positions from the keystream. The
// last digit is recomputed as the Luhn check digit; a collision with the real
// value is resolved by retrying the caller with another attempt (the caller
// loops until the rendered value differs).
func renderBankCard(real, ks []byte) []byte {
	n := len(real)
	if n < 13 || n > 19 || len(ks) < n {
		return nil
	}
	out := make([]byte, n)
	// Keep the IIN first digit (Amex/JCB/Visa/Mastercard/UnionPay/Discover) so
	// the stand-in still looks like the same card network to a shape check.
	out[0] = real[0]
	for i := 1; i < n-1; i++ {
		out[i] = '0' + ks[i]%10
	}
	out[n-1] = luhnCheckDigit(out[:n-1])
	if !validBankCardCandidate(out) {
		return nil
	}
	return out
}
