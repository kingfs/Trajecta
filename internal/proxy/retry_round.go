package proxy

// candidateRound tracks one retry round's candidate budget. The router reports
// CandidateCount against the exclusion list it was given, so asking it again
// after each attempt would shrink the count and make a loop stop before trying
// every candidate that was available when the round began. The limit is fixed
// when the first selection of the round succeeds.
type candidateRound struct {
	limit            int
	tried            []string
	transientFailure bool
}

func (r *candidateRound) startWithCount(count int) {
	if r.limit == 0 && count > 0 {
		r.limit = count
	}
}

func (r *candidateRound) record(targetID string) {
	if targetID == "" {
		return
	}
	r.tried = append(r.tried, targetID)
}

func (r *candidateRound) exhausted() bool {
	return r.limit > 0 && len(r.tried) >= r.limit
}

func (r *candidateRound) markTransientFailure() {
	r.transientFailure = true
}

func (r *candidateRound) hadTransientFailure() bool {
	return r.transientFailure
}

func (r *candidateRound) reset() {
	r.limit = 0
	r.tried = nil
	r.transientFailure = false
}
