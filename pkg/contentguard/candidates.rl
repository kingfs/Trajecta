// Code generated from candidates.rl by ragel. DO NOT EDIT.
//
// Regenerate with:
//
//	go generate ./pkg/contentguard/...
//
// Source of truth: pkg/contentguard/candidates.rl
//
// Passive network and personal-data candidates: email addresses and dotted
// IPv4 literals. The machine finds maximal lexical candidates; native code
// validates boundaries, label/octet ranges and classifies an IPv4 address into
// metadata / loopback / link-local / private / public before choosing the rule.

package contentguard

%%{
machine candidates;

c_alnum = [A-Za-z0-9];
atel    = [A-Za-z0-9._%+\-];
label   = c_alnum ([A-Za-z0-9\-]* c_alnum)?;
tld     = [A-Za-z][A-Za-z]+;
email   = atel+ '@' label ('.' label)* '.' tld;

octet   = [0-9]+;
ipv4    = octet '.' octet '.' octet '.' octet;

main := |*
    email => { sink.emit(RulePIIEmail, ts, te) };
    ipv4  => { sink.emit(RulePIIPublicIPv4, ts, te) };
    any;
*|;
}%%

%% write data;

// scanCandidatesDFA runs the email/IPv4 candidate machine over data.
func scanCandidatesDFA(data []byte, sink *collector) {
	cs, p, pe, eof := 0, 0, len(data), len(data)
	ts, te, act := 0, 0, 0
	_ = act
	_ = te
	%% write init;
	%% write exec;
	_ = cs
	_ = p
	_ = pe
	_ = eof
	_ = ts
}
