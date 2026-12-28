// Code generated from markers.rl by ragel. DO NOT EDIT.
//
// Regenerate with:
//
//	go generate ./pkg/contentguard/...
//
// Source of truth: pkg/contentguard/markers.rl
//
// Model-specific role and control delimiters. These are fixed literals from
// public chat templates (ChatML/Qwen, Llama 2/3, Gemma, Mistral). The machine
// is a literal matcher because the vocabulary is small and bounded; longest
// match wins, so a longer delimiter is never split into a shorter one. The
// innocent HTML lookalikes <s> and </s> are deliberately excluded.

package contentguard

var markers_start int = 155
var _ = markers_start
var markers_first_final int = 155
var _ = markers_first_final
var markers_error int = -1
var _ = markers_error
var markers_en_main int = 155
var _ = markers_en_main

// scanMarkersDFA runs the model-delimiter machine over data.
func scanMarkersDFA(data []byte, sink *collector) {
	cs, p, pe, eof := 0, 0, len(data), len(data)
	ts, te, act := 0, 0, 0
	_ = act
	_ = te
	{
		cs = int(markers_start)
		ts = 0
		te = 0

	}

	{
		switch cs {
		case 155:
			goto st_case_155
		case 156:
			goto st_case_156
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
		case 11:
			goto st_case_11
		case 12:
			goto st_case_12
		case 13:
			goto st_case_13
		case 14:
			goto st_case_14
		case 15:
			goto st_case_15
		case 16:
			goto st_case_16
		case 17:
			goto st_case_17
		case 18:
			goto st_case_18
		case 19:
			goto st_case_19
		case 20:
			goto st_case_20
		case 21:
			goto st_case_21
		case 22:
			goto st_case_22
		case 23:
			goto st_case_23
		case 24:
			goto st_case_24
		case 25:
			goto st_case_25
		case 26:
			goto st_case_26
		case 27:
			goto st_case_27
		case 28:
			goto st_case_28
		case 29:
			goto st_case_29
		case 30:
			goto st_case_30
		case 31:
			goto st_case_31
		case 32:
			goto st_case_32
		case 33:
			goto st_case_33
		case 34:
			goto st_case_34
		case 35:
			goto st_case_35
		case 36:
			goto st_case_36
		case 37:
			goto st_case_37
		case 38:
			goto st_case_38
		case 39:
			goto st_case_39
		case 40:
			goto st_case_40
		case 41:
			goto st_case_41
		case 42:
			goto st_case_42
		case 43:
			goto st_case_43
		case 44:
			goto st_case_44
		case 45:
			goto st_case_45
		case 46:
			goto st_case_46
		case 47:
			goto st_case_47
		case 48:
			goto st_case_48
		case 49:
			goto st_case_49
		case 50:
			goto st_case_50
		case 51:
			goto st_case_51
		case 52:
			goto st_case_52
		case 53:
			goto st_case_53
		case 54:
			goto st_case_54
		case 55:
			goto st_case_55
		case 56:
			goto st_case_56
		case 57:
			goto st_case_57
		case 58:
			goto st_case_58
		case 59:
			goto st_case_59
		case 60:
			goto st_case_60
		case 61:
			goto st_case_61
		case 62:
			goto st_case_62
		case 63:
			goto st_case_63
		case 64:
			goto st_case_64
		case 65:
			goto st_case_65
		case 66:
			goto st_case_66
		case 67:
			goto st_case_67
		case 68:
			goto st_case_68
		case 69:
			goto st_case_69
		case 70:
			goto st_case_70
		case 71:
			goto st_case_71
		case 72:
			goto st_case_72
		case 73:
			goto st_case_73
		case 74:
			goto st_case_74
		case 75:
			goto st_case_75
		case 76:
			goto st_case_76
		case 77:
			goto st_case_77
		case 78:
			goto st_case_78
		case 79:
			goto st_case_79
		case 80:
			goto st_case_80
		case 81:
			goto st_case_81
		case 82:
			goto st_case_82
		case 83:
			goto st_case_83
		case 84:
			goto st_case_84
		case 85:
			goto st_case_85
		case 86:
			goto st_case_86
		case 87:
			goto st_case_87
		case 88:
			goto st_case_88
		case 89:
			goto st_case_89
		case 90:
			goto st_case_90
		case 91:
			goto st_case_91
		case 92:
			goto st_case_92
		case 93:
			goto st_case_93
		case 94:
			goto st_case_94
		case 95:
			goto st_case_95
		case 96:
			goto st_case_96
		case 97:
			goto st_case_97
		case 98:
			goto st_case_98
		case 99:
			goto st_case_99
		case 100:
			goto st_case_100
		case 101:
			goto st_case_101
		case 102:
			goto st_case_102
		case 103:
			goto st_case_103
		case 104:
			goto st_case_104
		case 105:
			goto st_case_105
		case 106:
			goto st_case_106
		case 107:
			goto st_case_107
		case 108:
			goto st_case_108
		case 109:
			goto st_case_109
		case 110:
			goto st_case_110
		case 111:
			goto st_case_111
		case 112:
			goto st_case_112
		case 113:
			goto st_case_113
		case 114:
			goto st_case_114
		case 115:
			goto st_case_115
		case 116:
			goto st_case_116
		case 117:
			goto st_case_117
		case 118:
			goto st_case_118
		case 119:
			goto st_case_119
		case 120:
			goto st_case_120
		case 121:
			goto st_case_121
		case 122:
			goto st_case_122
		case 123:
			goto st_case_123
		case 124:
			goto st_case_124
		case 125:
			goto st_case_125
		case 126:
			goto st_case_126
		case 127:
			goto st_case_127
		case 128:
			goto st_case_128
		case 129:
			goto st_case_129
		case 130:
			goto st_case_130
		case 131:
			goto st_case_131
		case 132:
			goto st_case_132
		case 133:
			goto st_case_133
		case 134:
			goto st_case_134
		case 135:
			goto st_case_135
		case 136:
			goto st_case_136
		case 137:
			goto st_case_137
		case 138:
			goto st_case_138
		case 139:
			goto st_case_139
		case 140:
			goto st_case_140
		case 141:
			goto st_case_141
		case 142:
			goto st_case_142
		case 143:
			goto st_case_143
		case 144:
			goto st_case_144
		case 145:
			goto st_case_145
		case 146:
			goto st_case_146
		case 147:
			goto st_case_147
		case 148:
			goto st_case_148
		case 149:
			goto st_case_149
		case 157:
			goto st_case_157
		case 150:
			goto st_case_150
		case 151:
			goto st_case_151
		case 152:
			goto st_case_152
		case 153:
			goto st_case_153
		case 154:
			goto st_case_154

		}
	_ctr0:
		{
			{
				p = (te) - 1

			}
		}
		goto _st155
	_ctr6:
		{
			{
				te = p + 1
				{
					sink.emit(RulePromptRoleDelimiter, ts, te)
				}

			}
		}
		goto _st155
	_ctr153:
		{
			{
				te = p + 1

			}
		}
		goto _st155
	_ctr156:
		{
			{
				te = p
				p = p - 1

			}
		}
		goto _st155
	_st155:
		if p == eof {
			goto _out155

		}
		{
			{
				ts = 0

			}
		}
		p += 1
	st_case_155:
		if p == pe && p != eof {
			goto _out155

		}
		{
			{
				ts = p

			}
		}
		if p == eof {
			goto _st155

		} else {
			switch data[p] {
			case 60:
				{
					goto _ctr154

				}
			case 91:
				{
					goto _ctr155

				}

			}
			goto _ctr153

		}
	_ctr154:
		{
			{
				te = p + 1

			}
		}
		goto _st156
	_st156:
		if p == eof {
			goto _out156

		}
		p += 1
	st_case_156:
		if p == pe && p != eof {
			goto _out156

		}
		if p == eof {
			goto _ctr156

		} else {
			switch data[p] {
			case 60:
				{
					goto _st0

				}
			case 101:
				{
					goto _st6

				}
			case 115:
				{
					goto _st16

				}
			case 124:
				{
					goto _st20

				}

			}
			goto _ctr156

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
			case 47:
				{
					goto _st1

				}
			case 83:
				{
					goto _st2

				}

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
			if (data[p]) == 83 {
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
			if (data[p]) == 89 {
				goto _st3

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
			if (data[p]) == 83 {
				goto _st4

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
			if (data[p]) == 62 {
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
			if (data[p]) == 62 {
				goto _ctr6

			}
			goto _ctr0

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
			goto _ctr0

		} else {
			if (data[p]) == 110 {
				goto _st7

			}
			goto _ctr0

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
			goto _ctr0

		} else {
			if (data[p]) == 100 {
				goto _st8

			}
			goto _ctr0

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
			goto _ctr0

		} else {
			if (data[p]) == 95 {
				goto _st9

			}
			goto _ctr0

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
			goto _ctr0

		} else {
			if (data[p]) == 111 {
				goto _st10

			}
			goto _ctr0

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
			goto _ctr0

		} else {
			if (data[p]) == 102 {
				goto _st11

			}
			goto _ctr0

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
			goto _ctr0

		} else {
			if (data[p]) == 95 {
				goto _st12

			}
			goto _ctr0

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
			goto _ctr0

		} else {
			if (data[p]) == 116 {
				goto _st13

			}
			goto _ctr0

		}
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
			goto _ctr0

		} else {
			if (data[p]) == 117 {
				goto _st14

			}
			goto _ctr0

		}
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
			goto _ctr0

		} else {
			if (data[p]) == 114 {
				goto _st15

			}
			goto _ctr0

		}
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
			goto _ctr0

		} else {
			if (data[p]) == 110 {
				goto _st5

			}
			goto _ctr0

		}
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
			goto _ctr0

		} else {
			if (data[p]) == 116 {
				goto _st17

			}
			goto _ctr0

		}
	_st17:
		if p == eof {
			goto _out17

		}
		p += 1
	st_case_17:
		if p == pe && p != eof {
			goto _out17

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 97 {
				goto _st18

			}
			goto _ctr0

		}
	_st18:
		if p == eof {
			goto _out18

		}
		p += 1
	st_case_18:
		if p == pe && p != eof {
			goto _out18

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 114 {
				goto _st19

			}
			goto _ctr0

		}
	_st19:
		if p == eof {
			goto _out19

		}
		p += 1
	st_case_19:
		if p == pe && p != eof {
			goto _out19

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 116 {
				goto _st8

			}
			goto _ctr0

		}
	_st20:
		if p == eof {
			goto _out20

		}
		p += 1
	st_case_20:
		if p == pe && p != eof {
			goto _out20

		}
		if p == eof {
			goto _ctr0

		} else {
			switch data[p] {
			case 97:
				{
					goto _st21

				}
			case 98:
				{
					goto _st30

				}
			case 99:
				{
					goto _st41

				}
			case 101:
				{
					goto _st55

				}
			case 102:
				{
					goto _st74

				}
			case 105:
				{
					goto _st90

				}
			case 109:
				{
					goto _st98

				}
			case 111:
				{
					goto _st104

				}
			case 112:
				{
					goto _st113

				}
			case 114:
				{
					goto _st122

				}
			case 115:
				{
					goto _st126

				}
			case 116:
				{
					goto _st135

				}
			case 117:
				{
					goto _st147

				}

			}
			goto _ctr0

		}
	_st21:
		if p == eof {
			goto _out21

		}
		p += 1
	st_case_21:
		if p == pe && p != eof {
			goto _out21

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 115 {
				goto _st22

			}
			goto _ctr0

		}
	_st22:
		if p == eof {
			goto _out22

		}
		p += 1
	st_case_22:
		if p == pe && p != eof {
			goto _out22

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 115 {
				goto _st23

			}
			goto _ctr0

		}
	_st23:
		if p == eof {
			goto _out23

		}
		p += 1
	st_case_23:
		if p == pe && p != eof {
			goto _out23

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 105 {
				goto _st24

			}
			goto _ctr0

		}
	_st24:
		if p == eof {
			goto _out24

		}
		p += 1
	st_case_24:
		if p == pe && p != eof {
			goto _out24

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 115 {
				goto _st25

			}
			goto _ctr0

		}
	_st25:
		if p == eof {
			goto _out25

		}
		p += 1
	st_case_25:
		if p == pe && p != eof {
			goto _out25

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 116 {
				goto _st26

			}
			goto _ctr0

		}
	_st26:
		if p == eof {
			goto _out26

		}
		p += 1
	st_case_26:
		if p == pe && p != eof {
			goto _out26

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 97 {
				goto _st27

			}
			goto _ctr0

		}
	_st27:
		if p == eof {
			goto _out27

		}
		p += 1
	st_case_27:
		if p == pe && p != eof {
			goto _out27

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 110 {
				goto _st28

			}
			goto _ctr0

		}
	_st28:
		if p == eof {
			goto _out28

		}
		p += 1
	st_case_28:
		if p == pe && p != eof {
			goto _out28

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 116 {
				goto _st29

			}
			goto _ctr0

		}
	_st29:
		if p == eof {
			goto _out29

		}
		p += 1
	st_case_29:
		if p == pe && p != eof {
			goto _out29

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 124 {
				goto _st5

			}
			goto _ctr0

		}
	_st30:
		if p == eof {
			goto _out30

		}
		p += 1
	st_case_30:
		if p == pe && p != eof {
			goto _out30

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 101 {
				goto _st31

			}
			goto _ctr0

		}
	_st31:
		if p == eof {
			goto _out31

		}
		p += 1
	st_case_31:
		if p == pe && p != eof {
			goto _out31

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 103 {
				goto _st32

			}
			goto _ctr0

		}
	_st32:
		if p == eof {
			goto _out32

		}
		p += 1
	st_case_32:
		if p == pe && p != eof {
			goto _out32

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 105 {
				goto _st33

			}
			goto _ctr0

		}
	_st33:
		if p == eof {
			goto _out33

		}
		p += 1
	st_case_33:
		if p == pe && p != eof {
			goto _out33

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 110 {
				goto _st34

			}
			goto _ctr0

		}
	_st34:
		if p == eof {
			goto _out34

		}
		p += 1
	st_case_34:
		if p == pe && p != eof {
			goto _out34

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 95 {
				goto _st35

			}
			goto _ctr0

		}
	_st35:
		if p == eof {
			goto _out35

		}
		p += 1
	st_case_35:
		if p == pe && p != eof {
			goto _out35

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 111 {
				goto _st36

			}
			goto _ctr0

		}
	_st36:
		if p == eof {
			goto _out36

		}
		p += 1
	st_case_36:
		if p == pe && p != eof {
			goto _out36

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 102 {
				goto _st37

			}
			goto _ctr0

		}
	_st37:
		if p == eof {
			goto _out37

		}
		p += 1
	st_case_37:
		if p == pe && p != eof {
			goto _out37

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 95 {
				goto _st38

			}
			goto _ctr0

		}
	_st38:
		if p == eof {
			goto _out38

		}
		p += 1
	st_case_38:
		if p == pe && p != eof {
			goto _out38

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 116 {
				goto _st39

			}
			goto _ctr0

		}
	_st39:
		if p == eof {
			goto _out39

		}
		p += 1
	st_case_39:
		if p == pe && p != eof {
			goto _out39

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 101 {
				goto _st40

			}
			goto _ctr0

		}
	_st40:
		if p == eof {
			goto _out40

		}
		p += 1
	st_case_40:
		if p == pe && p != eof {
			goto _out40

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 120 {
				goto _st28

			}
			goto _ctr0

		}
	_st41:
		if p == eof {
			goto _out41

		}
		p += 1
	st_case_41:
		if p == pe && p != eof {
			goto _out41

		}
		if p == eof {
			goto _ctr0

		} else {
			switch data[p] {
			case 97:
				{
					goto _st42

				}
			case 104:
				{
					goto _st44

				}
			case 111:
				{
					goto _st48

				}

			}
			goto _ctr0

		}
	_st42:
		if p == eof {
			goto _out42

		}
		p += 1
	st_case_42:
		if p == pe && p != eof {
			goto _out42

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 108 {
				goto _st43

			}
			goto _ctr0

		}
	_st43:
		if p == eof {
			goto _out43

		}
		p += 1
	st_case_43:
		if p == pe && p != eof {
			goto _out43

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 108 {
				goto _st29

			}
			goto _ctr0

		}
	_st44:
		if p == eof {
			goto _out44

		}
		p += 1
	st_case_44:
		if p == pe && p != eof {
			goto _out44

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 97 {
				goto _st45

			}
			goto _ctr0

		}
	_st45:
		if p == eof {
			goto _out45

		}
		p += 1
	st_case_45:
		if p == pe && p != eof {
			goto _out45

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 110 {
				goto _st46

			}
			goto _ctr0

		}
	_st46:
		if p == eof {
			goto _out46

		}
		p += 1
	st_case_46:
		if p == pe && p != eof {
			goto _out46

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 110 {
				goto _st47

			}
			goto _ctr0

		}
	_st47:
		if p == eof {
			goto _out47

		}
		p += 1
	st_case_47:
		if p == pe && p != eof {
			goto _out47

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 101 {
				goto _st43

			}
			goto _ctr0

		}
	_st48:
		if p == eof {
			goto _out48

		}
		p += 1
	st_case_48:
		if p == pe && p != eof {
			goto _out48

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 110 {
				goto _st49

			}
			goto _ctr0

		}
	_st49:
		if p == eof {
			goto _out49

		}
		p += 1
	st_case_49:
		if p == pe && p != eof {
			goto _out49

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 115 {
				goto _st50

			}
			goto _ctr0

		}
	_st50:
		if p == eof {
			goto _out50

		}
		p += 1
	st_case_50:
		if p == pe && p != eof {
			goto _out50

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 116 {
				goto _st51

			}
			goto _ctr0

		}
	_st51:
		if p == eof {
			goto _out51

		}
		p += 1
	st_case_51:
		if p == pe && p != eof {
			goto _out51

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 114 {
				goto _st52

			}
			goto _ctr0

		}
	_st52:
		if p == eof {
			goto _out52

		}
		p += 1
	st_case_52:
		if p == pe && p != eof {
			goto _out52

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 97 {
				goto _st53

			}
			goto _ctr0

		}
	_st53:
		if p == eof {
			goto _out53

		}
		p += 1
	st_case_53:
		if p == pe && p != eof {
			goto _out53

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 105 {
				goto _st54

			}
			goto _ctr0

		}
	_st54:
		if p == eof {
			goto _out54

		}
		p += 1
	st_case_54:
		if p == pe && p != eof {
			goto _out54

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 110 {
				goto _st29

			}
			goto _ctr0

		}
	_st55:
		if p == eof {
			goto _out55

		}
		p += 1
	st_case_55:
		if p == pe && p != eof {
			goto _out55

		}
		if p == eof {
			goto _ctr0

		} else {
			switch data[p] {
			case 110:
				{
					goto _st56

				}
			case 111:
				{
					goto _st73

				}

			}
			goto _ctr0

		}
	_st56:
		if p == eof {
			goto _out56

		}
		p += 1
	st_case_56:
		if p == pe && p != eof {
			goto _out56

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 100 {
				goto _st57

			}
			goto _ctr0

		}
	_st57:
		if p == eof {
			goto _out57

		}
		p += 1
	st_case_57:
		if p == pe && p != eof {
			goto _out57

		}
		if p == eof {
			goto _ctr0

		} else {
			switch data[p] {
			case 95:
				{
					goto _st58

				}
			case 111:
				{
					goto _st67

				}
			case 124:
				{
					goto _st5

				}

			}
			goto _ctr0

		}
	_st58:
		if p == eof {
			goto _out58

		}
		p += 1
	st_case_58:
		if p == pe && p != eof {
			goto _out58

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 104 {
				goto _st59

			}
			goto _ctr0

		}
	_st59:
		if p == eof {
			goto _out59

		}
		p += 1
	st_case_59:
		if p == pe && p != eof {
			goto _out59

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 101 {
				goto _st60

			}
			goto _ctr0

		}
	_st60:
		if p == eof {
			goto _out60

		}
		p += 1
	st_case_60:
		if p == pe && p != eof {
			goto _out60

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 97 {
				goto _st61

			}
			goto _ctr0

		}
	_st61:
		if p == eof {
			goto _out61

		}
		p += 1
	st_case_61:
		if p == pe && p != eof {
			goto _out61

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 100 {
				goto _st62

			}
			goto _ctr0

		}
	_st62:
		if p == eof {
			goto _out62

		}
		p += 1
	st_case_62:
		if p == pe && p != eof {
			goto _out62

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 101 {
				goto _st63

			}
			goto _ctr0

		}
	_st63:
		if p == eof {
			goto _out63

		}
		p += 1
	st_case_63:
		if p == pe && p != eof {
			goto _out63

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 114 {
				goto _st64

			}
			goto _ctr0

		}
	_st64:
		if p == eof {
			goto _out64

		}
		p += 1
	st_case_64:
		if p == pe && p != eof {
			goto _out64

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 95 {
				goto _st65

			}
			goto _ctr0

		}
	_st65:
		if p == eof {
			goto _out65

		}
		p += 1
	st_case_65:
		if p == pe && p != eof {
			goto _out65

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 105 {
				goto _st66

			}
			goto _ctr0

		}
	_st66:
		if p == eof {
			goto _out66

		}
		p += 1
	st_case_66:
		if p == pe && p != eof {
			goto _out66

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 100 {
				goto _st29

			}
			goto _ctr0

		}
	_st67:
		if p == eof {
			goto _out67

		}
		p += 1
	st_case_67:
		if p == pe && p != eof {
			goto _out67

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 102 {
				goto _st68

			}
			goto _ctr0

		}
	_st68:
		if p == eof {
			goto _out68

		}
		p += 1
	st_case_68:
		if p == pe && p != eof {
			goto _out68

		}
		if p == eof {
			goto _ctr0

		} else {
			switch data[p] {
			case 112:
				{
					goto _st69

				}
			case 116:
				{
					goto _st39

				}

			}
			goto _ctr0

		}
	_st69:
		if p == eof {
			goto _out69

		}
		p += 1
	st_case_69:
		if p == pe && p != eof {
			goto _out69

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 114 {
				goto _st70

			}
			goto _ctr0

		}
	_st70:
		if p == eof {
			goto _out70

		}
		p += 1
	st_case_70:
		if p == pe && p != eof {
			goto _out70

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 111 {
				goto _st71

			}
			goto _ctr0

		}
	_st71:
		if p == eof {
			goto _out71

		}
		p += 1
	st_case_71:
		if p == pe && p != eof {
			goto _out71

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 109 {
				goto _st72

			}
			goto _ctr0

		}
	_st72:
		if p == eof {
			goto _out72

		}
		p += 1
	st_case_72:
		if p == pe && p != eof {
			goto _out72

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 112 {
				goto _st28

			}
			goto _ctr0

		}
	_st73:
		if p == eof {
			goto _out73

		}
		p += 1
	st_case_73:
		if p == pe && p != eof {
			goto _out73

		}
		if p == eof {
			goto _ctr0

		} else {
			switch data[p] {
			case 109:
				{
					goto _st64

				}
			case 116:
				{
					goto _st64

				}

			}
			goto _ctr0

		}
	_st74:
		if p == eof {
			goto _out74

		}
		p += 1
	st_case_74:
		if p == pe && p != eof {
			goto _out74

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 105 {
				goto _st75

			}
			goto _ctr0

		}
	_st75:
		if p == eof {
			goto _out75

		}
		p += 1
	st_case_75:
		if p == pe && p != eof {
			goto _out75

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 109 {
				goto _st76

			}
			goto _ctr0

		}
	_st76:
		if p == eof {
			goto _out76

		}
		p += 1
	st_case_76:
		if p == pe && p != eof {
			goto _out76

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 95 {
				goto _st77

			}
			goto _ctr0

		}
	_st77:
		if p == eof {
			goto _out77

		}
		p += 1
	st_case_77:
		if p == pe && p != eof {
			goto _out77

		}
		if p == eof {
			goto _ctr0

		} else {
			switch data[p] {
			case 109:
				{
					goto _st78

				}
			case 112:
				{
					goto _st83

				}
			case 115:
				{
					goto _st88

				}

			}
			goto _ctr0

		}
	_st78:
		if p == eof {
			goto _out78

		}
		p += 1
	st_case_78:
		if p == pe && p != eof {
			goto _out78

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 105 {
				goto _st79

			}
			goto _ctr0

		}
	_st79:
		if p == eof {
			goto _out79

		}
		p += 1
	st_case_79:
		if p == pe && p != eof {
			goto _out79

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 100 {
				goto _st80

			}
			goto _ctr0

		}
	_st80:
		if p == eof {
			goto _out80

		}
		p += 1
	st_case_80:
		if p == pe && p != eof {
			goto _out80

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 100 {
				goto _st81

			}
			goto _ctr0

		}
	_st81:
		if p == eof {
			goto _out81

		}
		p += 1
	st_case_81:
		if p == pe && p != eof {
			goto _out81

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 108 {
				goto _st82

			}
			goto _ctr0

		}
	_st82:
		if p == eof {
			goto _out82

		}
		p += 1
	st_case_82:
		if p == pe && p != eof {
			goto _out82

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 101 {
				goto _st29

			}
			goto _ctr0

		}
	_st83:
		if p == eof {
			goto _out83

		}
		p += 1
	st_case_83:
		if p == pe && p != eof {
			goto _out83

		}
		if p == eof {
			goto _ctr0

		} else {
			switch data[p] {
			case 97:
				{
					goto _st66

				}
			case 114:
				{
					goto _st84

				}

			}
			goto _ctr0

		}
	_st84:
		if p == eof {
			goto _out84

		}
		p += 1
	st_case_84:
		if p == pe && p != eof {
			goto _out84

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 101 {
				goto _st85

			}
			goto _ctr0

		}
	_st85:
		if p == eof {
			goto _out85

		}
		p += 1
	st_case_85:
		if p == pe && p != eof {
			goto _out85

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 102 {
				goto _st86

			}
			goto _ctr0

		}
	_st86:
		if p == eof {
			goto _out86

		}
		p += 1
	st_case_86:
		if p == pe && p != eof {
			goto _out86

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 105 {
				goto _st87

			}
			goto _ctr0

		}
	_st87:
		if p == eof {
			goto _out87

		}
		p += 1
	st_case_87:
		if p == pe && p != eof {
			goto _out87

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 120 {
				goto _st29

			}
			goto _ctr0

		}
	_st88:
		if p == eof {
			goto _out88

		}
		p += 1
	st_case_88:
		if p == pe && p != eof {
			goto _out88

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 117 {
				goto _st89

			}
			goto _ctr0

		}
	_st89:
		if p == eof {
			goto _out89

		}
		p += 1
	st_case_89:
		if p == pe && p != eof {
			goto _out89

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 102 {
				goto _st85

			}
			goto _ctr0

		}
	_st90:
		if p == eof {
			goto _out90

		}
		p += 1
	st_case_90:
		if p == pe && p != eof {
			goto _out90

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 109 {
				goto _st91

			}
			goto _ctr0

		}
	_st91:
		if p == eof {
			goto _out91

		}
		p += 1
	st_case_91:
		if p == pe && p != eof {
			goto _out91

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 95 {
				goto _st92

			}
			goto _ctr0

		}
	_st92:
		if p == eof {
			goto _out92

		}
		p += 1
	st_case_92:
		if p == pe && p != eof {
			goto _out92

		}
		if p == eof {
			goto _ctr0

		} else {
			switch data[p] {
			case 101:
				{
					goto _st93

				}
			case 115:
				{
					goto _st94

				}

			}
			goto _ctr0

		}
	_st93:
		if p == eof {
			goto _out93

		}
		p += 1
	st_case_93:
		if p == pe && p != eof {
			goto _out93

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 110 {
				goto _st66

			}
			goto _ctr0

		}
	_st94:
		if p == eof {
			goto _out94

		}
		p += 1
	st_case_94:
		if p == pe && p != eof {
			goto _out94

		}
		if p == eof {
			goto _ctr0

		} else {
			switch data[p] {
			case 101:
				{
					goto _st95

				}
			case 116:
				{
					goto _st96

				}

			}
			goto _ctr0

		}
	_st95:
		if p == eof {
			goto _out95

		}
		p += 1
	st_case_95:
		if p == pe && p != eof {
			goto _out95

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 112 {
				goto _st29

			}
			goto _ctr0

		}
	_st96:
		if p == eof {
			goto _out96

		}
		p += 1
	st_case_96:
		if p == pe && p != eof {
			goto _out96

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 97 {
				goto _st97

			}
			goto _ctr0

		}
	_st97:
		if p == eof {
			goto _out97

		}
		p += 1
	st_case_97:
		if p == pe && p != eof {
			goto _out97

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 114 {
				goto _st28

			}
			goto _ctr0

		}
	_st98:
		if p == eof {
			goto _out98

		}
		p += 1
	st_case_98:
		if p == pe && p != eof {
			goto _out98

		}
		if p == eof {
			goto _ctr0

		} else {
			switch data[p] {
			case 101:
				{
					goto _st99

				}
			case 111:
				{
					goto _st103

				}

			}
			goto _ctr0

		}
	_st99:
		if p == eof {
			goto _out99

		}
		p += 1
	st_case_99:
		if p == pe && p != eof {
			goto _out99

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 115 {
				goto _st100

			}
			goto _ctr0

		}
	_st100:
		if p == eof {
			goto _out100

		}
		p += 1
	st_case_100:
		if p == pe && p != eof {
			goto _out100

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 115 {
				goto _st101

			}
			goto _ctr0

		}
	_st101:
		if p == eof {
			goto _out101

		}
		p += 1
	st_case_101:
		if p == pe && p != eof {
			goto _out101

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 97 {
				goto _st102

			}
			goto _ctr0

		}
	_st102:
		if p == eof {
			goto _out102

		}
		p += 1
	st_case_102:
		if p == pe && p != eof {
			goto _out102

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 103 {
				goto _st82

			}
			goto _ctr0

		}
	_st103:
		if p == eof {
			goto _out103

		}
		p += 1
	st_case_103:
		if p == pe && p != eof {
			goto _out103

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 100 {
				goto _st47

			}
			goto _ctr0

		}
	_st104:
		if p == eof {
			goto _out104

		}
		p += 1
	st_case_104:
		if p == pe && p != eof {
			goto _out104

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 98 {
				goto _st105

			}
			goto _ctr0

		}
	_st105:
		if p == eof {
			goto _out105

		}
		p += 1
	st_case_105:
		if p == pe && p != eof {
			goto _out105

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 115 {
				goto _st106

			}
			goto _ctr0

		}
	_st106:
		if p == eof {
			goto _out106

		}
		p += 1
	st_case_106:
		if p == pe && p != eof {
			goto _out106

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 101 {
				goto _st107

			}
			goto _ctr0

		}
	_st107:
		if p == eof {
			goto _out107

		}
		p += 1
	st_case_107:
		if p == pe && p != eof {
			goto _out107

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 114 {
				goto _st108

			}
			goto _ctr0

		}
	_st108:
		if p == eof {
			goto _out108

		}
		p += 1
	st_case_108:
		if p == pe && p != eof {
			goto _out108

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 118 {
				goto _st109

			}
			goto _ctr0

		}
	_st109:
		if p == eof {
			goto _out109

		}
		p += 1
	st_case_109:
		if p == pe && p != eof {
			goto _out109

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 97 {
				goto _st110

			}
			goto _ctr0

		}
	_st110:
		if p == eof {
			goto _out110

		}
		p += 1
	st_case_110:
		if p == pe && p != eof {
			goto _out110

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 116 {
				goto _st111

			}
			goto _ctr0

		}
	_st111:
		if p == eof {
			goto _out111

		}
		p += 1
	st_case_111:
		if p == pe && p != eof {
			goto _out111

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 105 {
				goto _st112

			}
			goto _ctr0

		}
	_st112:
		if p == eof {
			goto _out112

		}
		p += 1
	st_case_112:
		if p == pe && p != eof {
			goto _out112

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 111 {
				goto _st54

			}
			goto _ctr0

		}
	_st113:
		if p == eof {
			goto _out113

		}
		p += 1
	st_case_113:
		if p == pe && p != eof {
			goto _out113

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 121 {
				goto _st114

			}
			goto _ctr0

		}
	_st114:
		if p == eof {
			goto _out114

		}
		p += 1
	st_case_114:
		if p == pe && p != eof {
			goto _out114

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 116 {
				goto _st115

			}
			goto _ctr0

		}
	_st115:
		if p == eof {
			goto _out115

		}
		p += 1
	st_case_115:
		if p == pe && p != eof {
			goto _out115

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 104 {
				goto _st116

			}
			goto _ctr0

		}
	_st116:
		if p == eof {
			goto _out116

		}
		p += 1
	st_case_116:
		if p == pe && p != eof {
			goto _out116

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 111 {
				goto _st117

			}
			goto _ctr0

		}
	_st117:
		if p == eof {
			goto _out117

		}
		p += 1
	st_case_117:
		if p == pe && p != eof {
			goto _out117

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 110 {
				goto _st118

			}
			goto _ctr0

		}
	_st118:
		if p == eof {
			goto _out118

		}
		p += 1
	st_case_118:
		if p == pe && p != eof {
			goto _out118

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 95 {
				goto _st119

			}
			goto _ctr0

		}
	_st119:
		if p == eof {
			goto _out119

		}
		p += 1
	st_case_119:
		if p == pe && p != eof {
			goto _out119

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 116 {
				goto _st120

			}
			goto _ctr0

		}
	_st120:
		if p == eof {
			goto _out120

		}
		p += 1
	st_case_120:
		if p == pe && p != eof {
			goto _out120

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 97 {
				goto _st121

			}
			goto _ctr0

		}
	_st121:
		if p == eof {
			goto _out121

		}
		p += 1
	st_case_121:
		if p == pe && p != eof {
			goto _out121

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 103 {
				goto _st29

			}
			goto _ctr0

		}
	_st122:
		if p == eof {
			goto _out122

		}
		p += 1
	st_case_122:
		if p == pe && p != eof {
			goto _out122

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 101 {
				goto _st123

			}
			goto _ctr0

		}
	_st123:
		if p == eof {
			goto _out123

		}
		p += 1
	st_case_123:
		if p == pe && p != eof {
			goto _out123

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 116 {
				goto _st124

			}
			goto _ctr0

		}
	_st124:
		if p == eof {
			goto _out124

		}
		p += 1
	st_case_124:
		if p == pe && p != eof {
			goto _out124

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 117 {
				goto _st125

			}
			goto _ctr0

		}
	_st125:
		if p == eof {
			goto _out125

		}
		p += 1
	st_case_125:
		if p == pe && p != eof {
			goto _out125

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 114 {
				goto _st54

			}
			goto _ctr0

		}
	_st126:
		if p == eof {
			goto _out126

		}
		p += 1
	st_case_126:
		if p == pe && p != eof {
			goto _out126

		}
		if p == eof {
			goto _ctr0

		} else {
			switch data[p] {
			case 116:
				{
					goto _st127

				}
			case 121:
				{
					goto _st131

				}

			}
			goto _ctr0

		}
	_st127:
		if p == eof {
			goto _out127

		}
		p += 1
	st_case_127:
		if p == pe && p != eof {
			goto _out127

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 97 {
				goto _st128

			}
			goto _ctr0

		}
	_st128:
		if p == eof {
			goto _out128

		}
		p += 1
	st_case_128:
		if p == pe && p != eof {
			goto _out128

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 114 {
				goto _st129

			}
			goto _ctr0

		}
	_st129:
		if p == eof {
			goto _out129

		}
		p += 1
	st_case_129:
		if p == pe && p != eof {
			goto _out129

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 116 {
				goto _st130

			}
			goto _ctr0

		}
	_st130:
		if p == eof {
			goto _out130

		}
		p += 1
	st_case_130:
		if p == pe && p != eof {
			goto _out130

		}
		if p == eof {
			goto _ctr0

		} else {
			switch data[p] {
			case 95:
				{
					goto _st58

				}
			case 124:
				{
					goto _st5

				}

			}
			goto _ctr0

		}
	_st131:
		if p == eof {
			goto _out131

		}
		p += 1
	st_case_131:
		if p == pe && p != eof {
			goto _out131

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 115 {
				goto _st132

			}
			goto _ctr0

		}
	_st132:
		if p == eof {
			goto _out132

		}
		p += 1
	st_case_132:
		if p == pe && p != eof {
			goto _out132

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 116 {
				goto _st133

			}
			goto _ctr0

		}
	_st133:
		if p == eof {
			goto _out133

		}
		p += 1
	st_case_133:
		if p == pe && p != eof {
			goto _out133

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 101 {
				goto _st134

			}
			goto _ctr0

		}
	_st134:
		if p == eof {
			goto _out134

		}
		p += 1
	st_case_134:
		if p == pe && p != eof {
			goto _out134

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 109 {
				goto _st29

			}
			goto _ctr0

		}
	_st135:
		if p == eof {
			goto _out135

		}
		p += 1
	st_case_135:
		if p == pe && p != eof {
			goto _out135

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 111 {
				goto _st136

			}
			goto _ctr0

		}
	_st136:
		if p == eof {
			goto _out136

		}
		p += 1
	st_case_136:
		if p == pe && p != eof {
			goto _out136

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 111 {
				goto _st137

			}
			goto _ctr0

		}
	_st137:
		if p == eof {
			goto _out137

		}
		p += 1
	st_case_137:
		if p == pe && p != eof {
			goto _out137

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 108 {
				goto _st138

			}
			goto _ctr0

		}
	_st138:
		if p == eof {
			goto _out138

		}
		p += 1
	st_case_138:
		if p == pe && p != eof {
			goto _out138

		}
		if p == eof {
			goto _ctr0

		} else {
			switch data[p] {
			case 95:
				{
					goto _st139

				}
			case 124:
				{
					goto _st5

				}

			}
			goto _ctr0

		}
	_st139:
		if p == eof {
			goto _out139

		}
		p += 1
	st_case_139:
		if p == pe && p != eof {
			goto _out139

		}
		if p == eof {
			goto _ctr0

		} else {
			switch data[p] {
			case 99:
				{
					goto _st140

				}
			case 114:
				{
					goto _st141

				}

			}
			goto _ctr0

		}
	_st140:
		if p == eof {
			goto _out140

		}
		p += 1
	st_case_140:
		if p == pe && p != eof {
			goto _out140

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 97 {
				goto _st42

			}
			goto _ctr0

		}
	_st141:
		if p == eof {
			goto _out141

		}
		p += 1
	st_case_141:
		if p == pe && p != eof {
			goto _out141

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 101 {
				goto _st142

			}
			goto _ctr0

		}
	_st142:
		if p == eof {
			goto _out142

		}
		p += 1
	st_case_142:
		if p == pe && p != eof {
			goto _out142

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 115 {
				goto _st143

			}
			goto _ctr0

		}
	_st143:
		if p == eof {
			goto _out143

		}
		p += 1
	st_case_143:
		if p == pe && p != eof {
			goto _out143

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 112 {
				goto _st144

			}
			goto _ctr0

		}
	_st144:
		if p == eof {
			goto _out144

		}
		p += 1
	st_case_144:
		if p == pe && p != eof {
			goto _out144

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 111 {
				goto _st145

			}
			goto _ctr0

		}
	_st145:
		if p == eof {
			goto _out145

		}
		p += 1
	st_case_145:
		if p == pe && p != eof {
			goto _out145

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 110 {
				goto _st146

			}
			goto _ctr0

		}
	_st146:
		if p == eof {
			goto _out146

		}
		p += 1
	st_case_146:
		if p == pe && p != eof {
			goto _out146

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 115 {
				goto _st82

			}
			goto _ctr0

		}
	_st147:
		if p == eof {
			goto _out147

		}
		p += 1
	st_case_147:
		if p == pe && p != eof {
			goto _out147

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 115 {
				goto _st148

			}
			goto _ctr0

		}
	_st148:
		if p == eof {
			goto _out148

		}
		p += 1
	st_case_148:
		if p == pe && p != eof {
			goto _out148

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 101 {
				goto _st149

			}
			goto _ctr0

		}
	_st149:
		if p == eof {
			goto _out149

		}
		p += 1
	st_case_149:
		if p == pe && p != eof {
			goto _out149

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 114 {
				goto _st29

			}
			goto _ctr0

		}
	_ctr155:
		{
			{
				te = p + 1

			}
		}
		goto _st157
	_st157:
		if p == eof {
			goto _out157

		}
		p += 1
	st_case_157:
		if p == pe && p != eof {
			goto _out157

		}
		if p == eof {
			goto _ctr156

		} else {
			switch data[p] {
			case 47:
				{
					goto _st150

				}
			case 73:
				{
					goto _st151

				}

			}
			goto _ctr156

		}
	_st150:
		if p == eof {
			goto _out150

		}
		p += 1
	st_case_150:
		if p == pe && p != eof {
			goto _out150

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 73 {
				goto _st151

			}
			goto _ctr0

		}
	_st151:
		if p == eof {
			goto _out151

		}
		p += 1
	st_case_151:
		if p == pe && p != eof {
			goto _out151

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 78 {
				goto _st152

			}
			goto _ctr0

		}
	_st152:
		if p == eof {
			goto _out152

		}
		p += 1
	st_case_152:
		if p == pe && p != eof {
			goto _out152

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 83 {
				goto _st153

			}
			goto _ctr0

		}
	_st153:
		if p == eof {
			goto _out153

		}
		p += 1
	st_case_153:
		if p == pe && p != eof {
			goto _out153

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 84 {
				goto _st154

			}
			goto _ctr0

		}
	_st154:
		if p == eof {
			goto _out154

		}
		p += 1
	st_case_154:
		if p == pe && p != eof {
			goto _out154

		}
		if p == eof {
			goto _ctr0

		} else {
			if (data[p]) == 93 {
				goto _ctr6

			}
			goto _ctr0

		}
	_out155:
		cs = 155
		goto _out
	_out156:
		cs = 156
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
	_out11:
		cs = 11
		goto _out
	_out12:
		cs = 12
		goto _out
	_out13:
		cs = 13
		goto _out
	_out14:
		cs = 14
		goto _out
	_out15:
		cs = 15
		goto _out
	_out16:
		cs = 16
		goto _out
	_out17:
		cs = 17
		goto _out
	_out18:
		cs = 18
		goto _out
	_out19:
		cs = 19
		goto _out
	_out20:
		cs = 20
		goto _out
	_out21:
		cs = 21
		goto _out
	_out22:
		cs = 22
		goto _out
	_out23:
		cs = 23
		goto _out
	_out24:
		cs = 24
		goto _out
	_out25:
		cs = 25
		goto _out
	_out26:
		cs = 26
		goto _out
	_out27:
		cs = 27
		goto _out
	_out28:
		cs = 28
		goto _out
	_out29:
		cs = 29
		goto _out
	_out30:
		cs = 30
		goto _out
	_out31:
		cs = 31
		goto _out
	_out32:
		cs = 32
		goto _out
	_out33:
		cs = 33
		goto _out
	_out34:
		cs = 34
		goto _out
	_out35:
		cs = 35
		goto _out
	_out36:
		cs = 36
		goto _out
	_out37:
		cs = 37
		goto _out
	_out38:
		cs = 38
		goto _out
	_out39:
		cs = 39
		goto _out
	_out40:
		cs = 40
		goto _out
	_out41:
		cs = 41
		goto _out
	_out42:
		cs = 42
		goto _out
	_out43:
		cs = 43
		goto _out
	_out44:
		cs = 44
		goto _out
	_out45:
		cs = 45
		goto _out
	_out46:
		cs = 46
		goto _out
	_out47:
		cs = 47
		goto _out
	_out48:
		cs = 48
		goto _out
	_out49:
		cs = 49
		goto _out
	_out50:
		cs = 50
		goto _out
	_out51:
		cs = 51
		goto _out
	_out52:
		cs = 52
		goto _out
	_out53:
		cs = 53
		goto _out
	_out54:
		cs = 54
		goto _out
	_out55:
		cs = 55
		goto _out
	_out56:
		cs = 56
		goto _out
	_out57:
		cs = 57
		goto _out
	_out58:
		cs = 58
		goto _out
	_out59:
		cs = 59
		goto _out
	_out60:
		cs = 60
		goto _out
	_out61:
		cs = 61
		goto _out
	_out62:
		cs = 62
		goto _out
	_out63:
		cs = 63
		goto _out
	_out64:
		cs = 64
		goto _out
	_out65:
		cs = 65
		goto _out
	_out66:
		cs = 66
		goto _out
	_out67:
		cs = 67
		goto _out
	_out68:
		cs = 68
		goto _out
	_out69:
		cs = 69
		goto _out
	_out70:
		cs = 70
		goto _out
	_out71:
		cs = 71
		goto _out
	_out72:
		cs = 72
		goto _out
	_out73:
		cs = 73
		goto _out
	_out74:
		cs = 74
		goto _out
	_out75:
		cs = 75
		goto _out
	_out76:
		cs = 76
		goto _out
	_out77:
		cs = 77
		goto _out
	_out78:
		cs = 78
		goto _out
	_out79:
		cs = 79
		goto _out
	_out80:
		cs = 80
		goto _out
	_out81:
		cs = 81
		goto _out
	_out82:
		cs = 82
		goto _out
	_out83:
		cs = 83
		goto _out
	_out84:
		cs = 84
		goto _out
	_out85:
		cs = 85
		goto _out
	_out86:
		cs = 86
		goto _out
	_out87:
		cs = 87
		goto _out
	_out88:
		cs = 88
		goto _out
	_out89:
		cs = 89
		goto _out
	_out90:
		cs = 90
		goto _out
	_out91:
		cs = 91
		goto _out
	_out92:
		cs = 92
		goto _out
	_out93:
		cs = 93
		goto _out
	_out94:
		cs = 94
		goto _out
	_out95:
		cs = 95
		goto _out
	_out96:
		cs = 96
		goto _out
	_out97:
		cs = 97
		goto _out
	_out98:
		cs = 98
		goto _out
	_out99:
		cs = 99
		goto _out
	_out100:
		cs = 100
		goto _out
	_out101:
		cs = 101
		goto _out
	_out102:
		cs = 102
		goto _out
	_out103:
		cs = 103
		goto _out
	_out104:
		cs = 104
		goto _out
	_out105:
		cs = 105
		goto _out
	_out106:
		cs = 106
		goto _out
	_out107:
		cs = 107
		goto _out
	_out108:
		cs = 108
		goto _out
	_out109:
		cs = 109
		goto _out
	_out110:
		cs = 110
		goto _out
	_out111:
		cs = 111
		goto _out
	_out112:
		cs = 112
		goto _out
	_out113:
		cs = 113
		goto _out
	_out114:
		cs = 114
		goto _out
	_out115:
		cs = 115
		goto _out
	_out116:
		cs = 116
		goto _out
	_out117:
		cs = 117
		goto _out
	_out118:
		cs = 118
		goto _out
	_out119:
		cs = 119
		goto _out
	_out120:
		cs = 120
		goto _out
	_out121:
		cs = 121
		goto _out
	_out122:
		cs = 122
		goto _out
	_out123:
		cs = 123
		goto _out
	_out124:
		cs = 124
		goto _out
	_out125:
		cs = 125
		goto _out
	_out126:
		cs = 126
		goto _out
	_out127:
		cs = 127
		goto _out
	_out128:
		cs = 128
		goto _out
	_out129:
		cs = 129
		goto _out
	_out130:
		cs = 130
		goto _out
	_out131:
		cs = 131
		goto _out
	_out132:
		cs = 132
		goto _out
	_out133:
		cs = 133
		goto _out
	_out134:
		cs = 134
		goto _out
	_out135:
		cs = 135
		goto _out
	_out136:
		cs = 136
		goto _out
	_out137:
		cs = 137
		goto _out
	_out138:
		cs = 138
		goto _out
	_out139:
		cs = 139
		goto _out
	_out140:
		cs = 140
		goto _out
	_out141:
		cs = 141
		goto _out
	_out142:
		cs = 142
		goto _out
	_out143:
		cs = 143
		goto _out
	_out144:
		cs = 144
		goto _out
	_out145:
		cs = 145
		goto _out
	_out146:
		cs = 146
		goto _out
	_out147:
		cs = 147
		goto _out
	_out148:
		cs = 148
		goto _out
	_out149:
		cs = 149
		goto _out
	_out157:
		cs = 157
		goto _out
	_out150:
		cs = 150
		goto _out
	_out151:
		cs = 151
		goto _out
	_out152:
		cs = 152
		goto _out
	_out153:
		cs = 153
		goto _out
	_out154:
		cs = 154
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
