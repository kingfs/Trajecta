// Code generated from hidden.rl by ragel. DO NOT EDIT.
//
// Regenerate with:
//
//	go generate ./pkg/contentguard/...
//
// Source of truth: pkg/contentguard/hidden.rl
//
// Hidden text and terminal control sequences. The machine works on UTF-8 bytes
// directly so one pass covers non-ASCII format characters without decoding
// runes. Every alternative is a fixed byte sequence or a bounded regular shape,
// which is what makes the compile-time DFA both fast and free of backtracking.
//
// The machine emits one token per code point/sequence; grouping runs (for
// example a whole tag-payload run or an ASCII-smuggling chain), the flag-emoji
// allowlist and suppression of individual characters inside a smuggling chain
// are native post-processing in hidden.go. Keeping those out of the state
// table is why this machine stays small (a few hundred states instead of the
// six-figure line count a `+`-over-alternatives pattern produced).

package contentguard

var hidden_start int = 8
var _ = hidden_start
var hidden_first_final int = 8
var _ = hidden_first_final
var hidden_error int = -1
var _ = hidden_error
var hidden_en_main int = 8
var _ = hidden_en_main

// scanHiddenDFA runs the hidden-character and terminal-escape machine over
// data, appending raw candidates to sink. Grouping, allowlists and reporting
// checks live in hidden.go.
func scanHiddenDFA(data []byte, sink *collector) {
	cs, p, pe, eof := 0, 0, len(data), len(data)
	ts, te, act := 0, 0, 0
	_ = act
	_ = te
	{
		cs = int(hidden_start)
		ts = 0
		te = 0

	}

	{
		switch cs {
		case 8:
			goto st_case_8
		case 9:
			goto st_case_9
		case 0:
			goto st_case_0
		case 1:
			goto st_case_1
		case 10:
			goto st_case_10
		case 2:
			goto st_case_2
		case 11:
			goto st_case_11
		case 12:
			goto st_case_12
		case 13:
			goto st_case_13
		case 3:
			goto st_case_3
		case 4:
			goto st_case_4
		case 14:
			goto st_case_14
		case 5:
			goto st_case_5
		case 15:
			goto st_case_15
		case 6:
			goto st_case_6
		case 7:
			goto st_case_7

		}
	_ctr0:
		{
			{
				p = (te) - 1
				{
					sink.emit(RuleHiddenControlChar, ts, te)
				}

			}
		}
		goto _st8
	_ctr3:
		{
			{
				te = p + 1
				{
					sink.emit(RuleTerminalANSICSI, ts, te)
				}

			}
		}
		goto _st8
	_ctr4:
		{
			{
				p = (te) - 1
				{
					sink.emit(RuleTerminalANSIOSC, ts, te)
				}

			}
		}
		goto _st8
	_ctr5:
		{
			{
				te = p + 1
				{
					sink.emit(RuleTerminalANSIOSC, ts, te)
				}

			}
		}
		goto _st8
	_ctr6:
		{
			{
				p = (te) - 1

			}
		}
		goto _st8
	_ctr7:
		{
			{
				te = p + 1
				{
					sink.emit(RuleHiddenZeroWidth, ts, te)
				}

			}
		}
		goto _st8
	_ctr8:
		{
			{
				te = p + 1
				{
					sink.emit(RuleHiddenBidiControl, ts, te)
				}

			}
		}
		goto _st8
	_ctr10:
		{
			{
				te = p + 1
				{
					sink.emit(RuleHiddenUnicodeTag, ts, te)
				}

			}
		}
		goto _st8
	_ctr12:
		{
			{
				te = p + 1
				{
					sink.emit(RuleHiddenControlChar, ts, te)
				}

			}
		}
		goto _st8
	_ctr13:
		{
			{
				te = p + 1

			}
		}
		goto _st8
	_ctr20:
		{
			{
				te = p
				p = p - 1
				{
					sink.emit(RuleHiddenControlChar, ts, te)
				}

			}
		}
		goto _st8
	_ctr22:
		{
			{
				te = p
				p = p - 1
				{
					sink.emit(RuleTerminalANSIOSC, ts, te)
				}

			}
		}
		goto _st8
	_ctr24:
		{
			{
				te = p
				p = p - 1

			}
		}
		goto _st8
	_st8:
		if p == eof {
			goto _out8

		}
		{
			{
				ts = 0

			}
		}
		p += 1
	st_case_8:
		if p == pe && p != eof {
			goto _out8

		}
		{
			{
				ts = p

			}
		}
		if p == eof {
			goto _st8

		} else {
			switch data[p] {
			case 27:
				{
					goto _ctr14

				}
			case 127:
				{
					goto _ctr12

				}
			case 194:
				{
					goto _st11

				}
			case 216:
				{
					goto _st12

				}
			case 226:
				{
					goto _ctr17

				}
			case 239:
				{
					goto _ctr18

				}
			case 243:
				{
					goto _ctr19

				}

			}
			if (data[p]) < 11 {
				if (data[p]) <= 8 {
					goto _ctr12

				}

			} else if (data[p]) > 12 {
				if 14 <= (data[p]) && (data[p]) <= 31 {
					goto _ctr12

				}

			} else {
				goto _ctr12

			}
			goto _ctr13

		}
	_ctr14:
		{
			{
				te = p + 1

			}
		}
		goto _st9
	_st9:
		if p == eof {
			goto _out9

		}
		p += 1
	st_case_9:
		if p == pe && p != eof {
			goto _out9

		}
		if p == eof {
			goto _ctr20

		} else {
			switch data[p] {
			case 91:
				{
					goto _st0

				}
			case 93:
				{
					goto _ctr21

				}

			}
			goto _ctr20

		}
	_st0:
		if p == eof {
			goto _out0

		}
		p += 1
	st_case_0:
		if p == pe && p != eof {
			goto _out0

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) < 48 {
				if 32 <= (data[p]) {
					goto _st1

				}

			} else if (data[p]) > 63 {
				if (data[p]) <= 126 {
					goto _ctr3

				}

			} else {
				goto _st0

			}
			goto _ctr0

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
			goto _ctr0

		} else {
			if (data[p]) > 47 {
				if 64 <= (data[p]) && (data[p]) <= 126 {
					goto _ctr3

				}

			} else if (data[p]) >= 32 {
				goto _st1

			}
			goto _ctr0

		}
	_ctr21:
		{
			{
				te = p + 1

			}
		}
		goto _st10
	_st10:
		if p == eof {
			goto _out10

		}
		p += 1
	st_case_10:
		if p == pe && p != eof {
			goto _out10

		}
		if p == eof {
			goto _ctr22

		} else {
			switch data[p] {
			case 7:
				{
					goto _ctr5

				}
			case 27:
				{
					goto _st2

				}

			}
			goto _ctr21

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
			goto _ctr4

		} else {
			if (data[p]) == 92 {
				goto _ctr5

			}
			goto _ctr4

		}
	_st11:
		if p == eof {
			goto _out11

		}
		p += 1
	st_case_11:
		if p == pe && p != eof {
			goto _out11

		}
		if p == eof {
			goto _ctr24

		} else {
			if 128 <= (data[p]) && (data[p]) <= 159 {
				goto _ctr12

			}
			goto _ctr24

		}
	_st12:
		if p == eof {
			goto _out12

		}
		p += 1
	st_case_12:
		if p == pe && p != eof {
			goto _out12

		}
		if p == eof {
			goto _ctr24

		} else {
			if (data[p]) == 156 {
				goto _ctr8

			}
			goto _ctr24

		}
	_ctr17:
		{
			{
				te = p + 1

			}
		}
		goto _st13
	_st13:
		if p == eof {
			goto _out13

		}
		p += 1
	st_case_13:
		if p == pe && p != eof {
			goto _out13

		}
		if p == eof {
			goto _ctr24

		} else {
			switch data[p] {
			case 128:
				{
					goto _st3

				}
			case 129:
				{
					goto _st4

				}

			}
			goto _ctr24

		}
	_st3:
		if p == eof {
			goto _out3

		}
		p += 1
	st_case_3:
		if p == pe && p != eof {
			goto _out3

		}
		if p == eof {
			goto _ctr6

		} else {
			if (data[p]) < 142 {
				if 139 <= (data[p]) {
					goto _ctr7

				}

			} else if (data[p]) > 143 {
				if 170 <= (data[p]) && (data[p]) <= 174 {
					goto _ctr8

				}

			} else {
				goto _ctr8

			}
			goto _ctr6

		}
	_st4:
		if p == eof {
			goto _out4

		}
		p += 1
	st_case_4:
		if p == pe && p != eof {
			goto _out4

		}
		if p == eof {
			goto _ctr6

		} else {
			if (data[p]) == 160 {
				goto _ctr7

			}
			if 166 <= (data[p]) && (data[p]) <= 169 {
				goto _ctr8

			}
			goto _ctr6

		}
	_ctr18:
		{
			{
				te = p + 1

			}
		}
		goto _st14
	_st14:
		if p == eof {
			goto _out14

		}
		p += 1
	st_case_14:
		if p == pe && p != eof {
			goto _out14

		}
		if p == eof {
			goto _ctr24

		} else {
			if (data[p]) == 187 {
				goto _st5

			}
			goto _ctr24

		}
	_st5:
		if p == eof {
			goto _out5

		}
		p += 1
	st_case_5:
		if p == pe && p != eof {
			goto _out5

		}
		if p == eof {
			goto _ctr6

		} else {
			if (data[p]) == 191 {
				goto _ctr7

			}
			goto _ctr6

		}
	_ctr19:
		{
			{
				te = p + 1

			}
		}
		goto _st15
	_st15:
		if p == eof {
			goto _out15

		}
		p += 1
	st_case_15:
		if p == pe && p != eof {
			goto _out15

		}
		if p == eof {
			goto _ctr24

		} else {
			if (data[p]) == 160 {
				goto _st6

			}
			goto _ctr24

		}
	_st6:
		if p == eof {
			goto _out6

		}
		p += 1
	st_case_6:
		if p == pe && p != eof {
			goto _out6

		}
		if p == eof {
			goto _ctr6

		} else {
			if 128 <= (data[p]) && (data[p]) <= 129 {
				goto _st7

			}
			goto _ctr6

		}
	_st7:
		if p == eof {
			goto _out7

		}
		p += 1
	st_case_7:
		if p == pe && p != eof {
			goto _out7

		}
		if p == eof {
			goto _ctr6

		} else {
			if 128 <= (data[p]) && (data[p]) <= 191 {
				goto _ctr10

			}
			goto _ctr6

		}
	_out8:
		cs = 8
		goto _out
	_out9:
		cs = 9
		goto _out
	_out0:
		cs = 0
		goto _out
	_out1:
		cs = 1
		goto _out
	_out10:
		cs = 10
		goto _out
	_out2:
		cs = 2
		goto _out
	_out11:
		cs = 11
		goto _out
	_out12:
		cs = 12
		goto _out
	_out13:
		cs = 13
		goto _out
	_out3:
		cs = 3
		goto _out
	_out4:
		cs = 4
		goto _out
	_out14:
		cs = 14
		goto _out
	_out5:
		cs = 5
		goto _out
	_out15:
		cs = 15
		goto _out
	_out6:
		cs = 6
		goto _out
	_out7:
		cs = 7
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
