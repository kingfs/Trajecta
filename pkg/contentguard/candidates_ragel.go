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

var candidates_start int = 12
var _ = candidates_start
var candidates_first_final int = 12
var _ = candidates_first_final
var candidates_error int = -1
var _ = candidates_error
var candidates_en_main int = 12
var _ = candidates_en_main

// scanCandidatesDFA runs the email/IPv4 candidate machine over data.
func scanCandidatesDFA(data []byte, sink *collector) {
	cs, p, pe, eof := 0, 0, len(data), len(data)
	ts, te, act := 0, 0, 0
	_ = act
	_ = te
	{
		cs = int(candidates_start)
		ts = 0
		te = 0
		act = 0

	}

	{
		switch cs {
		case 12:
			goto st_case_12
		case 13:
			goto st_case_13
		case 0:
			goto st_case_0
		case 1:
			goto st_case_1
		case 2:
			goto st_case_2
		case 3:
			goto st_case_3
		case 4:
			goto st_case_4
		case 5:
			goto st_case_5
		case 14:
			goto st_case_14
		case 15:
			goto st_case_15
		case 6:
			goto st_case_6
		case 7:
			goto st_case_7
		case 8:
			goto st_case_8
		case 9:
			goto st_case_9
		case 10:
			goto st_case_10
		case 16:
			goto st_case_16
		case 11:
			goto st_case_11

		}
	_ctr0:
		{
			{
				switch act {
				case 1:
					p = (te) - 1
					{
						sink.emit(RulePIIEmail, ts, te)
					}

				case 2:
					p = (te) - 1
					{
						sink.emit(RulePIIPublicIPv4, ts, te)
					}

				default:
					p = (te) - 1

				}

			}

		}
		goto _st12
	_ctr8:
		{
			{
				p = (te) - 1

			}
		}
		goto _st12
	_ctr17:
		{
			{
				te = p + 1

			}
		}
		goto _st12
	_ctr20:
		{
			{
				te = p
				p = p - 1

			}
		}
		goto _st12
	_ctr21:
		{
			{
				te = p
				p = p - 1
				{
					sink.emit(RulePIIEmail, ts, te)
				}

			}
		}
		goto _st12
	_ctr22:
		{
			{
				te = p
				p = p - 1
				{
					sink.emit(RulePIIPublicIPv4, ts, te)
				}

			}
		}
		goto _st12
	_st12:
		if p == eof {
			goto _out12

		}
		{
			{
				ts = 0

			}
		}
		p += 1
	st_case_12:
		if p == pe && p != eof {
			goto _out12

		}
		{
			{
				ts = p

			}
		}
		if p == eof {
			goto _st12

		} else {
			switch data[p] {
			case 37:
				{
					goto _ctr18

				}
			case 43:
				{
					goto _ctr18

				}
			case 95:
				{
					goto _ctr18

				}

			}
			if (data[p]) < 48 {
				if 45 <= (data[p]) && (data[p]) <= 46 {
					goto _ctr18

				}

			} else if (data[p]) > 57 {
				if (data[p]) > 90 {
					if 97 <= (data[p]) && (data[p]) <= 122 {
						goto _ctr18

					}

				} else if (data[p]) >= 65 {
					goto _ctr18

				}

			} else {
				goto _ctr19

			}
			goto _ctr17

		}
	_ctr18:
		{
			{
				te = p + 1

			}
		}
		{
			{
				act = 3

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
			goto _ctr20

		} else {
			switch data[p] {
			case 37:
				{
					goto _st0

				}
			case 43:
				{
					goto _st0

				}
			case 64:
				{
					goto _st1

				}
			case 95:
				{
					goto _st0

				}

			}
			if (data[p]) < 48 {
				if 45 <= (data[p]) && (data[p]) <= 46 {
					goto _st0

				}

			} else if (data[p]) > 57 {
				if (data[p]) > 90 {
					if 97 <= (data[p]) && (data[p]) <= 122 {
						goto _st0

					}

				} else if (data[p]) >= 65 {
					goto _st0

				}

			} else {
				goto _st0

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
			switch data[p] {
			case 37:
				{
					goto _st0

				}
			case 43:
				{
					goto _st0

				}
			case 64:
				{
					goto _st1

				}
			case 95:
				{
					goto _st0

				}

			}
			if (data[p]) < 48 {
				if 45 <= (data[p]) && (data[p]) <= 46 {
					goto _st0

				}

			} else if (data[p]) > 57 {
				if (data[p]) > 90 {
					if 97 <= (data[p]) && (data[p]) <= 122 {
						goto _st0

					}

				} else if (data[p]) >= 65 {
					goto _st0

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
			if (data[p]) < 65 {
				if 48 <= (data[p]) && (data[p]) <= 57 {
					goto _st2

				}

			} else if (data[p]) > 90 {
				if 97 <= (data[p]) && (data[p]) <= 122 {
					goto _st2

				}

			} else {
				goto _st2

			}
			goto _ctr0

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
			goto _ctr0

		} else {
			switch data[p] {
			case 45:
				{
					goto _st3

				}
			case 46:
				{
					goto _st4

				}

			}
			if (data[p]) < 65 {
				if 48 <= (data[p]) && (data[p]) <= 57 {
					goto _st2

				}

			} else if (data[p]) > 90 {
				if 97 <= (data[p]) && (data[p]) <= 122 {
					goto _st2

				}

			} else {
				goto _st2

			}
			goto _ctr0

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
			goto _ctr0

		} else {
			if (data[p]) == 45 {
				goto _st3

			}
			if (data[p]) < 65 {
				if 48 <= (data[p]) && (data[p]) <= 57 {
					goto _st2

				}

			} else if (data[p]) > 90 {
				if 97 <= (data[p]) && (data[p]) <= 122 {
					goto _st2

				}

			} else {
				goto _st2

			}
			goto _ctr0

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
			goto _ctr0

		} else {
			if (data[p]) < 65 {
				if 48 <= (data[p]) && (data[p]) <= 57 {
					goto _st2

				}

			} else if (data[p]) > 90 {
				if 97 <= (data[p]) && (data[p]) <= 122 {
					goto _st5

				}

			} else {
				goto _st5

			}
			goto _ctr0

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
			goto _ctr0

		} else {
			switch data[p] {
			case 45:
				{
					goto _st3

				}
			case 46:
				{
					goto _st4

				}

			}
			if (data[p]) < 65 {
				if 48 <= (data[p]) && (data[p]) <= 57 {
					goto _st2

				}

			} else if (data[p]) > 90 {
				if 97 <= (data[p]) && (data[p]) <= 122 {
					goto _ctr7

				}

			} else {
				goto _ctr7

			}
			goto _ctr0

		}
	_ctr7:
		{
			{
				te = p + 1

			}
		}
		{
			{
				act = 1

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
			goto _ctr21

		} else {
			switch data[p] {
			case 45:
				{
					goto _st3

				}
			case 46:
				{
					goto _st4

				}

			}
			if (data[p]) < 65 {
				if 48 <= (data[p]) && (data[p]) <= 57 {
					goto _st2

				}

			} else if (data[p]) > 90 {
				if 97 <= (data[p]) && (data[p]) <= 122 {
					goto _ctr7

				}

			} else {
				goto _ctr7

			}
			goto _ctr21

		}
	_ctr19:
		{
			{
				te = p + 1

			}
		}
		{
			{
				act = 3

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
			goto _ctr20

		} else {
			switch data[p] {
			case 37:
				{
					goto _st0

				}
			case 43:
				{
					goto _st0

				}
			case 45:
				{
					goto _st0

				}
			case 46:
				{
					goto _st6

				}
			case 64:
				{
					goto _st1

				}
			case 95:
				{
					goto _st0

				}

			}
			if (data[p]) < 65 {
				if 48 <= (data[p]) && (data[p]) <= 57 {
					goto _st11

				}

			} else if (data[p]) > 90 {
				if 97 <= (data[p]) && (data[p]) <= 122 {
					goto _st0

				}

			} else {
				goto _st0

			}
			goto _ctr20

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
			goto _ctr8

		} else {
			switch data[p] {
			case 37:
				{
					goto _st0

				}
			case 43:
				{
					goto _st0

				}
			case 64:
				{
					goto _st1

				}
			case 95:
				{
					goto _st0

				}

			}
			if (data[p]) < 48 {
				if 45 <= (data[p]) && (data[p]) <= 46 {
					goto _st0

				}

			} else if (data[p]) > 57 {
				if (data[p]) > 90 {
					if 97 <= (data[p]) && (data[p]) <= 122 {
						goto _st0

					}

				} else if (data[p]) >= 65 {
					goto _st0

				}

			} else {
				goto _st7

			}
			goto _ctr8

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
			goto _ctr8

		} else {
			switch data[p] {
			case 37:
				{
					goto _st0

				}
			case 43:
				{
					goto _st0

				}
			case 45:
				{
					goto _st0

				}
			case 46:
				{
					goto _st8

				}
			case 64:
				{
					goto _st1

				}
			case 95:
				{
					goto _st0

				}

			}
			if (data[p]) < 65 {
				if 48 <= (data[p]) && (data[p]) <= 57 {
					goto _st7

				}

			} else if (data[p]) > 90 {
				if 97 <= (data[p]) && (data[p]) <= 122 {
					goto _st0

				}

			} else {
				goto _st0

			}
			goto _ctr8

		}
	_st8:
		if p == eof {
			goto _out8

		}
		p += 1
	st_case_8:
		if p == pe && p != eof {
			goto _out8

		}
		if p == eof {
			goto _ctr8

		} else {
			switch data[p] {
			case 37:
				{
					goto _st0

				}
			case 43:
				{
					goto _st0

				}
			case 64:
				{
					goto _st1

				}
			case 95:
				{
					goto _st0

				}

			}
			if (data[p]) < 48 {
				if 45 <= (data[p]) && (data[p]) <= 46 {
					goto _st0

				}

			} else if (data[p]) > 57 {
				if (data[p]) > 90 {
					if 97 <= (data[p]) && (data[p]) <= 122 {
						goto _st0

					}

				} else if (data[p]) >= 65 {
					goto _st0

				}

			} else {
				goto _st9

			}
			goto _ctr8

		}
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
			goto _ctr8

		} else {
			switch data[p] {
			case 37:
				{
					goto _st0

				}
			case 43:
				{
					goto _st0

				}
			case 45:
				{
					goto _st0

				}
			case 46:
				{
					goto _st10

				}
			case 64:
				{
					goto _st1

				}
			case 95:
				{
					goto _st0

				}

			}
			if (data[p]) < 65 {
				if 48 <= (data[p]) && (data[p]) <= 57 {
					goto _st9

				}

			} else if (data[p]) > 90 {
				if 97 <= (data[p]) && (data[p]) <= 122 {
					goto _st0

				}

			} else {
				goto _st0

			}
			goto _ctr8

		}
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
			goto _ctr8

		} else {
			switch data[p] {
			case 37:
				{
					goto _st0

				}
			case 43:
				{
					goto _st0

				}
			case 64:
				{
					goto _st1

				}
			case 95:
				{
					goto _st0

				}

			}
			if (data[p]) < 48 {
				if 45 <= (data[p]) && (data[p]) <= 46 {
					goto _st0

				}

			} else if (data[p]) > 57 {
				if (data[p]) > 90 {
					if 97 <= (data[p]) && (data[p]) <= 122 {
						goto _st0

					}

				} else if (data[p]) >= 65 {
					goto _st0

				}

			} else {
				goto _ctr13

			}
			goto _ctr8

		}
	_ctr13:
		{
			{
				te = p + 1

			}
		}
		{
			{
				act = 2

			}
		}
		goto _st16
	_st16:
		if p == eof {
			goto _out16

		}
		p += 1
	st_case_16:
		if p == pe && p != eof {
			goto _out16

		}
		if p == eof {
			goto _ctr22

		} else {
			switch data[p] {
			case 37:
				{
					goto _st0

				}
			case 43:
				{
					goto _st0

				}
			case 64:
				{
					goto _st1

				}
			case 95:
				{
					goto _st0

				}

			}
			if (data[p]) < 48 {
				if 45 <= (data[p]) && (data[p]) <= 46 {
					goto _st0

				}

			} else if (data[p]) > 57 {
				if (data[p]) > 90 {
					if 97 <= (data[p]) && (data[p]) <= 122 {
						goto _st0

					}

				} else if (data[p]) >= 65 {
					goto _st0

				}

			} else {
				goto _ctr13

			}
			goto _ctr22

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
			goto _ctr8

		} else {
			switch data[p] {
			case 37:
				{
					goto _st0

				}
			case 43:
				{
					goto _st0

				}
			case 45:
				{
					goto _st0

				}
			case 46:
				{
					goto _st6

				}
			case 64:
				{
					goto _st1

				}
			case 95:
				{
					goto _st0

				}

			}
			if (data[p]) < 65 {
				if 48 <= (data[p]) && (data[p]) <= 57 {
					goto _st11

				}

			} else if (data[p]) > 90 {
				if 97 <= (data[p]) && (data[p]) <= 122 {
					goto _st0

				}

			} else {
				goto _st0

			}
			goto _ctr8

		}
	_out12:
		cs = 12
		goto _out
	_out13:
		cs = 13
		goto _out
	_out0:
		cs = 0
		goto _out
	_out1:
		cs = 1
		goto _out
	_out2:
		cs = 2
		goto _out
	_out3:
		cs = 3
		goto _out
	_out4:
		cs = 4
		goto _out
	_out5:
		cs = 5
		goto _out
	_out14:
		cs = 14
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
	_out8:
		cs = 8
		goto _out
	_out9:
		cs = 9
		goto _out
	_out10:
		cs = 10
		goto _out
	_out16:
		cs = 16
		goto _out
	_out11:
		cs = 11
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
