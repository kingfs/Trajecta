// Code generated from links.rl by ragel. DO NOT EDIT.
//
// Regenerate with:
//
//	go generate ./pkg/contentguard/...
//
// Source of truth: pkg/contentguard/links.rl
//
// Dangerous output links: active URL schemes and Markdown image syntax. The
// scheme patterns are case-insensitive because browsers accept any casing. The
// Markdown image pattern finds the syntactic candidate only; native code in
// links.go extracts the target and reports external http(s) images. A Markdown
// image whose target is javascript:/data: is already covered by the dangerous
// scheme rule.

package contentguard

%%{
machine links;

javascript = [jJ][aA][vV][aA][sS][cC][rR][iI][pP][tT] ':';
vbscript   = [vV][bB][sS][cC][rR][iI][pP][tT] ':';
data_html  = [dD][aA][tT][aA] ':' [tT][eE][xX][tT] '/' [hH][tT][mM][lL];
data_svg   = [dD][aA][tT][aA] ':' [iI][mM][aA][gG][eE] '/' [sS][vV][gG] '+' [xX][mM][lL];
scheme = javascript | vbscript | data_html | data_svg;

# ![alt](target): alt text cannot contain ']' or a newline; only an external
# http(s) destination is consumed by this pattern. Requiring the scheme here
# (rather than in native code) is what lets a Markdown image whose target is
# javascript:/data: leave the target for the dangerous-scheme rule: a scanner
# consumes what it matched, so an image rule that swallowed the whole span
# would hide the nested scheme from the second rule.
alt    = ((0x00..0xFF) - ']' - '\n' - '\r')*;
target = ((0x00..0xFF) - ')' - '\n' - '\r')*;
http   = [hH][tT][tT][pP][sS]? '://';
image  = '![' alt '](' (' ' | '\t')* '<'? http target ')';

main := |*
    image  => { sink.emit(RuleOutputMarkdownImage, ts, te) };
    scheme => { sink.emit(RuleOutputDangerousScheme, ts, te) };
    any;
*|;
}%%

%% write data;

// scanLinksDFA runs the dangerous-link machine over data.
func scanLinksDFA(data []byte, sink *collector) {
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
