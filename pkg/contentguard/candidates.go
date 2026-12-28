package contentguard

// ipClassification is the result of validating and classifying one IPv4
// literal. Internal addresses (metadata, loopback, link-local, private, CGNAT,
// unspecified) become network.internal_endpoint; everything else is a
// low-confidence public PII candidate.
type ipClassification struct {
	name       string
	internal   bool
	severity   string
	confidence float64
}

func classifyIPv4(ip [4]byte) ipClassification {
	switch ip {
	case [4]byte{169, 254, 169, 254}, [4]byte{169, 254, 170, 2}, [4]byte{100, 100, 100, 200}:
		return ipClassification{name: "cloud_metadata", internal: true, severity: "high", confidence: 0.95}
	}
	switch {
	case ip[0] == 127:
		return ipClassification{name: "loopback", internal: true, severity: "medium", confidence: 0.75}
	case ip[0] == 169 && ip[1] == 254:
		return ipClassification{name: "link_local", internal: true, severity: "high", confidence: 0.85}
	case ip[0] == 10,
		ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31,
		ip[0] == 192 && ip[1] == 168:
		return ipClassification{name: "private", internal: true, severity: "medium", confidence: 0.75}
	case ip[0] == 100 && ip[1] >= 64 && ip[1] <= 127:
		return ipClassification{name: "cgnat", internal: true, severity: "medium", confidence: 0.7}
	case ip[0] == 0:
		return ipClassification{name: "unspecified", internal: true, severity: "medium", confidence: 0.6}
	default:
		return ipClassification{name: "public", internal: false, severity: "low", confidence: 0.4}
	}
}

// finishCandidates validates email and IPv4 candidates and routes them to the
// plugin family that owns the resulting rule.
func (c *collector) finishCandidates(family Family) []Match {
	for _, raw := range c.raw {
		switch raw.id {
		case RulePIIEmail:
			if family != FamilyPIICandidates {
				continue
			}
			if !c.emailBoundaryOK(raw.start, raw.end) || !validEmail(c.src[raw.start:raw.end]) {
				continue
			}
			c.appendRaw(RulePIIEmail, raw.start, raw.end, nil)
		case RulePIIPublicIPv4:
			if !c.ipv4BoundaryOK(raw.start, raw.end) {
				continue
			}
			ip, ok := parseIPv4(c.src[raw.start:raw.end])
			if !ok {
				continue
			}
			class := classifyIPv4(ip)
			meta := map[string]string{"ip_class": class.name}
			if class.internal {
				if family != FamilyNetworkEndpoints {
					continue
				}
				c.appendMatch(RuleNetworkInternalEndpoint, raw.start, raw.end, class.confidence, class.severity, meta)
				continue
			}
			if family != FamilyPIICandidates {
				continue
			}
			c.appendMatch(RulePIIPublicIPv4, raw.start, raw.end, class.confidence, class.severity, meta)
		}
	}
	return c.out
}

// emailBoundaryOK rejects an email-shaped run that is embedded in a larger
// token on either side (preventing the DFA from reporting a fragment of an
// identifier or a component of a quoted string without its prefix).
func (c *collector) emailBoundaryOK(start, end int) bool {
	if start > 0 && isEmailLocalByte(c.src[start-1]) {
		return false
	}
	if end < len(c.src) {
		b := c.src[end]
		if isASCIIAlnum(b) || b == '.' || b == '-' || b == '_' {
			return false
		}
	}
	return true
}

func isEmailLocalByte(b byte) bool {
	return isASCIIAlnum(b) || b == '.' || b == '_' || b == '%' || b == '+' || b == '-' || b == '@'
}

// validEmail applies the native checks the DFA cannot: size limits, label
// shapes and TLD length. The pattern already constrains the character set.
func validEmail(tok []byte) bool {
	if len(tok) == 0 || len(tok) > 254 {
		return false
	}
	at := -1
	for i, b := range tok {
		if b == '@' {
			if at >= 0 {
				return false
			}
			at = i
		}
	}
	if at <= 0 || at == len(tok)-1 {
		return false
	}
	local := tok[:at]
	domain := tok[at+1:]
	if len(local) > 64 || local[0] == '.' || local[len(local)-1] == '.' {
		return false
	}
	for i := 0; i < len(local); i++ {
		if local[i] == '.' && i+1 < len(local) && local[i+1] == '.' {
			return false
		}
	}
	labels := splitLabels(domain)
	if len(labels) < 2 {
		return false
	}
	for i, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, b := range label {
			if !isASCIIAlnum(b) && b != '-' {
				return false
			}
		}
		if i == len(labels)-1 {
			// The TLD is alphabetic and 2..24 characters; the DFA accepts
			// two-or-more letters, so only the upper bound is enforced here.
			if len(label) < 2 || len(label) > 24 {
				return false
			}
			for _, b := range label {
				if !isASCIILetter(b) {
					return false
				}
			}
		}
	}
	return true
}

func isASCIILetter(b byte) bool {
	return b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z'
}

func splitLabels(domain []byte) [][]byte {
	var labels [][]byte
	start := 0
	for i := 0; i <= len(domain); i++ {
		if i == len(domain) || domain[i] == '.' {
			labels = append(labels, domain[start:i])
			start = i + 1
		}
	}
	return labels
}

func (c *collector) ipv4BoundaryOK(start, end int) bool {
	if start > 0 {
		prev := c.src[start-1]
		if isASCIIAlnum(prev) || prev == '.' || prev == '_' || prev == '@' {
			return false
		}
	}
	if end < len(c.src) {
		next := c.src[end]
		if isASCIIAlnum(next) || next == '.' || next == '_' || next == '-' {
			return false
		}
	}
	return true
}

// parseIPv4 parses a dotted decimal literal without allocation and rejects
// octets above 255, leading zeros (ambiguous with octal notation) and empty
// octets.
func parseIPv4(tok []byte) ([4]byte, bool) {
	var out [4]byte
	part := 0
	value := 0
	digits := 0
	for i := 0; i <= len(tok); i++ {
		if i == len(tok) || tok[i] == '.' {
			if part >= 4 || digits == 0 || digits > 3 {
				return out, false
			}
			if digits > 1 && tok[i-digits] == '0' {
				return out, false
			}
			if value > 255 {
				return out, false
			}
			out[part] = byte(value)
			part++
			value = 0
			digits = 0
			continue
		}
		b := tok[i]
		if b < '0' || b > '9' {
			return out, false
		}
		value = value*10 + int(b-'0')
		digits++
	}
	if part != 4 {
		return out, false
	}
	return out, true
}
