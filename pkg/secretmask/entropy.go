package secretmask

import "math"

// ShannonEntropy returns the Shannon entropy of src in bits per byte.
//
// It is a candidate filter, not proof: a high-entropy string can still be a
// random identifier, a hash, or an encrypted blob rather than a credential.
// Callers that act on an unprefixed candidate should therefore use an
// EntropyCheck callback to narrow the candidate set and leave the final
// decision to context or an offline validator.
func ShannonEntropy(src []byte) float64 {
	if len(src) == 0 {
		return 0
	}
	var counts [256]int
	for _, b := range src {
		counts[b]++
	}
	n := float64(len(src))
	var entropy float64
	for _, c := range counts {
		if c == 0 {
			continue
		}
		p := float64(c) / n
		entropy -= p * math.Log2(p)
	}
	return entropy
}

// EntropyCheck is the hook a detector calls on an unprefixed candidate (a
// Base64-looking token, an opaque key body, a shapeless assignment value)
// before it reports the candidate.
//
// The default policy is AtLeastEntropy. A caller may supply a stricter or
// domain-aware callback through the detector Options; a false result drops the
// candidate. The hook is deliberately separate from Rule.Validator: passing it
// never marks a value as a proven credential and must never make a value
// auto-maskable on its own.
type EntropyCheck func(candidate []byte) bool

// AtLeastEntropy returns an EntropyCheck that accepts candidates whose Shannon
// entropy is at least minBits bits per byte. Values at or below zero accept any
// non-empty candidate; an empty candidate is always rejected.
func AtLeastEntropy(minBits float64) EntropyCheck {
	return func(candidate []byte) bool {
		if len(candidate) == 0 {
			return false
		}
		return ShannonEntropy(candidate) >= minBits
	}
}
