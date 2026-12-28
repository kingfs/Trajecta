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

var base64_start int = 0
var _ = base64_start
var base64_first_final int = 0
var _ = base64_first_final
var base64_error int = -1
var _ = base64_error
var base64_en_main int = 0
var _ = base64_en_main

// scanBase64DFA runs the Base64 candidate machine over data.
func scanBase64DFA(data []byte, sink *collector) {
	cs, p, pe, eof := 0, 0, len(data), len(data)
	ts, te, act := 0, 0, 0
	_ = act
	_ = te
	{
		cs = int(base64_start)
		ts = 0
		te = 0

	}

	{
		switch cs {
		case 0:
			goto st_case_0
		case 1:
			goto st_case_1
		case 2:
			goto st_case_2

		}
	_ctr1:
		{
			{
				te = p + 1

			}
		}
		goto _st0
	_ctr3:
		{
			{
				te = p
				p = p - 1
				{
					sink.emit(RuleEncodingBase64, ts, te)
				}

			}
		}
		goto _st0
	_ctr5:
		{
			{
				te = p + 1
				{
					sink.emit(RuleEncodingBase64, ts, te)
				}

			}
		}
		goto _st0
	_st0:
		if p == eof {
			goto _out0

		}
		{
			{
				ts = 0

			}
		}
		p += 1
	st_case_0:
		if p == pe && p != eof {
			goto _out0

		}
		{
			{
				ts = p

			}
		}
		if p == eof {
			goto _st0

		} else {
			if (data[p]) == 43 {
				goto _st1

			}
			if (data[p]) < 65 {
				if 47 <= (data[p]) && (data[p]) <= 57 {
					goto _st1

				}

			} else if (data[p]) > 90 {
				if 97 <= (data[p]) && (data[p]) <= 122 {
					goto _st1

				}

			} else {
				goto _st1

			}
			goto _ctr1

		}
	_st1:
		if p == eof {
			goto _out1

		}
		p += 1
	st_case_1:
		if p == pe && p != eof {
			goto _out1

		}
		if p == eof {
			goto _ctr3

		} else {
			switch data[p] {
			case 43:
				{
					goto _st1

				}
			case 61:
				{
					goto _st2

				}

			}
			if (data[p]) < 65 {
				if 47 <= (data[p]) && (data[p]) <= 57 {
					goto _st1

				}

			} else if (data[p]) > 90 {
				if 97 <= (data[p]) && (data[p]) <= 122 {
					goto _st1

				}

			} else {
				goto _st1

			}
			goto _ctr3

		}
	_st2:
		if p == eof {
			goto _out2

		}
		p += 1
	st_case_2:
		if p == pe && p != eof {
			goto _out2

		}
		if p == eof {
			goto _ctr3

		} else {
			if (data[p]) == 61 {
				goto _ctr5

			}
			goto _ctr3

		}
	_out0:
		cs = 0
		goto _out
	_out1:
		cs = 1
		goto _out
	_out2:
		cs = 2
		goto _out
	_out:
		{

		}

	}

	_ = cs
	_ = p
	_ = pe
	_ = eof
	_ = ts
}
