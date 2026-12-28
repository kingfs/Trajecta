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

%%{
machine markers;

marker =
    '<|im_start|>' | '<|im_end|>' | '<|im_sep|>' |
    '<|system|>' | '<|user|>' | '<|assistant|>' | '<|tool|>' | '<|model|>' |
    '<|observation|>' | '<|endoftext|>' |
    '<|fim_prefix|>' | '<|fim_middle|>' | '<|fim_suffix|>' | '<|fim_pad|>' |
    '<|endofprompt|>' | '<|python_tag|>' | '<|eom_id|>' | '<|eot_id|>' |
    '<|begin_of_text|>' | '<|start_header_id|>' | '<|end_header_id|>' |
    '<|start|>' | '<|end|>' | '<|channel|>' | '<|message|>' |
    '<|constrain|>' | '<|return|>' | '<|call|>' |
    '<|tool_call|>' | '<|tool_response|>' |
    '[INST]' | '[/INST]' | '<<SYS>>' | '<</SYS>>' |
    '<start_of_turn>' | '<end_of_turn>';

main := |*
    marker => { sink.emit(RulePromptRoleDelimiter, ts, te) };
    any;
*|;
}%%

%% write data;

// scanMarkersDFA runs the model-delimiter machine over data.
func scanMarkersDFA(data []byte, sink *collector) {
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
