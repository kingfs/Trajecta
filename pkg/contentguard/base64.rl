// Code generated from base64.rl by ragel. DO NOT EDIT.
//
// Regenerate with:
//
//	go generate ./pkg/contentguard/...
//
// Source of truth: pkg/contentguard/base64.rl
//
// Base64-shaped candidate runs. The machine finds maximal runs of the standard
// Base64 alphabet (with up to two trailing '=' padding bytes). Native code in
// base64.go applies the length floor, mixed-class and Shannon entropy checks,
// decodes the candidate with a size bound, and performs a bounded depth-1
// rescan of readable decoded text. Candidates that cannot be decoded or do not
// look like text become unprefixed high-entropy candidates instead.

package contentguard

%%{
machine base64;

b64run = [A-Za-z0-9+/]+ [=]? [=]?;

main := |*
    b64run => { sink.emit(RuleEncodingBase64, ts, te) };
    any;
*|;
}%%

%% write data;

// scanBase64DFA runs the Base64 candidate machine over data.
func scanBase64DFA(data []byte, sink *collector) {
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
