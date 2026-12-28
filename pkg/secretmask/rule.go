package secretmask

// RuleID identifies one credential shape recognized by the compiled DFA.
// RuleUnknown is the zero value and never matches.
type RuleID uint16

// Kind is the credential category a caller usually branches on. Vendor
// disambiguation happens outside this package, from surrounding context.
type Kind uint8

const (
	KindUnknown Kind = iota
	KindPrivateKey
	KindJSONWebToken
	KindAPIKey
	KindOAuthToken
	KindOAuthClientSecret
	KindAccessToken
	KindRefreshToken
	KindAccessKeyID
	KindWebhookSecret
	KindPersonalAccessToken
	KindServiceAccountKey
	KindSessionKey
	KindEphemeralKey
	KindGenericKey
	// KindNationalID is personal data rather than a credential: a value that
	// identifies a person and that a provider has no reason to hold. The
	// detection and rendering pipeline is the same, but an audit reads it
	// differently, and Kind.PII is what separates the two.
	KindNationalID
	// KindMobile is a mainland Chinese mobile number. It is personal data like
	// the national ID, but it has no check digit, so a match is rewritten only
	// when the surrounding text names a phone; see RuleCNMobile.
	KindMobile
	// KindLocalPath and KindURL are not credentials and not personal data.
	// They are access indicators: a local filesystem path or a URL that the
	// model saw in its input or produced in its output. Their rules are
	// ReportOnly - reported to an auditor, never rewritten - and they are
	// scanned by the separate machine in indicator.rl. They are appended here
	// for the same reason as every other late addition: the numeric values
	// already assigned never move.
	KindLocalPath
	KindURL
	// KindBankCard is a payment-card candidate. It has no fixed prefix: the
	// lexical shape is a digit run and the Luhn check narrows it, while the
	// surrounding card vocabulary decides whether it is rewritten.
	KindBankCard
)

// kindNames renders a Kind for logs, audit records and test failures.
var kindNames = [...]string{
	KindUnknown:             "unknown",
	KindPrivateKey:          "private_key",
	KindJSONWebToken:        "jwt",
	KindAPIKey:              "api_key",
	KindOAuthToken:          "oauth_token",
	KindOAuthClientSecret:   "oauth_client_secret",
	KindAccessToken:         "access_token",
	KindRefreshToken:        "refresh_token",
	KindAccessKeyID:         "access_key_id",
	KindWebhookSecret:       "webhook_secret",
	KindPersonalAccessToken: "personal_access_token",
	KindServiceAccountKey:   "service_account_key",
	KindSessionKey:          "session_key",
	KindEphemeralKey:        "ephemeral_key",
	KindGenericKey:          "generic_key",
	KindNationalID:          "national_id",
	KindMobile:              "mobile",
	KindLocalPath:           "local_path",
	KindURL:                 "url",
	KindBankCard:            "bank_card",
}

// String names the kind.
func (k Kind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return "unknown"
}

// PII reports whether the kind is personal data rather than a credential. The
// masking path treats the two the same: both leave the machine only as a
// stand-in. The distinction is for the audit side, where a credential finding
// and a personal-data finding are read differently.
func (k Kind) PII() bool { return k == KindNationalID || k == KindMobile || k == KindBankCard }

// Grade records how strong the format evidence is, following the grading used
// by the format reference: A means an official document states the shape, D
// means the shape rests on community observation. Where that reference grades
// a prefix and a length separately, this field carries the weaker of the two.
//
// Grade is evidence about how well the format is documented. Strength below is
// a different axis: how much a match proves on its own.
type Grade uint8

const (
	GradeUnknown Grade = iota
	GradeA
	GradeB
	GradeC
	GradeD
)

// Strength says how much a lexical match proves by itself, which is what
// decides whether a caller may act on the result automatically.
type Strength uint8

const (
	// StrengthGeneric means the anchor is a token that occurs in ordinary text
	// and code, so a match alone proves very little: the sk- and sk_ pools,
	// ek_, ak-, as-, st-, pa-, nk-, pk-, pl_, tl_, lf_, key-, AQ., 1//,
	// app-/dataset-, and similar. These are reported, but only acted on when
	// an offline validator proves them or the surrounding window names a
	// credential.
	StrengthGeneric Strength = iota
	// StrengthAnchored means the anchor is vendor-specific but the body is a
	// free-form run, so an accident is unlikely yet not impossible.
	StrengthAnchored
	// StrengthStrong means either the shape embeds a vendor watermark or its
	// exact length plus prefix is decisive, so a match is conclusive.
	StrengthStrong
)

// Rule is the static metadata attached to a RuleID.
type Rule struct {
	// Name is a stable identifier such as "anthropic.api_key". It is part of
	// the package API: callers persist and match on it.
	Name string
	// Vendor is the issuing organization, empty for vendor-neutral shapes.
	Vendor string
	Kind   Kind
	Grade  Grade
	// Strength is how conclusive this rule's lexical shape is on its own.
	Strength Strength
	// MinLen and MaxLen bound the total match length in bytes, inclusive.
	// MaxLen 0 means unbounded.
	MinLen int
	MaxLen int
	// Validator names an offline structural check applied to the matched
	// bytes. A rule with a validator only reports matches that pass it, and a
	// pass is by itself enough to treat the match as conclusive.
	Validator string
	// CandidateCheck names a cheap structural filter applied to a match without
	// granting it the confidence of a proof. A rule uses it when its format is
	// checkable but not decisive: every mainland mobile number begins with an
	// allocated 1[3-9]x head, yet millions of unrelated eleven-digit values do
	// too, so a pass narrows the candidates while the score still depends on
	// the surrounding text. Unlike Validator, a pass never raises the score.
	CandidateCheck string
	// WordBounded rejects a match that touches an ASCII alphanumeric byte on
	// either side, so a run inside a longer identifier is not a candidate. It
	// matters for the shapes that are defined by a length rather than by a
	// prefix: an eighteen-digit identity number inside a twenty-digit order
	// number is not an identity number.
	WordBounded bool
	// ContextWindow narrows the L3 window to this many bytes on each side of
	// the match. Zero means the shared 96-byte default. A rule whose evidence
	// is always adjacent - a phone label sits next to its number, never ninety
	// bytes away - narrows it so an unrelated mention of a phone elsewhere in
	// the payload cannot anchor an order number, and every byte removed also
	// cuts the most expensive step of a hit.
	ContextWindow int
	// SkipContext keeps the rule out of the L3 context scan. A passing
	// validator already raises the score to the maskable band, so the window
	// scan cannot change the decision; skipping it matters because the window
	// search is the most expensive part of emit, and a body can carry thousands
	// of matches.
	SkipContext bool
	// ReportOnly marks a match that is reported to an auditor and never
	// rewritten or restored. It is a property of the value's role, not of how
	// conclusive the match is: a path or a URL must reach the audit unchanged
	// because the audit is about what the agent read and where it went, and a
	// stand-in would hide exactly the fact being audited. Such a rule is
	// matched by the indicator machine in indicator.rl, not by the credential
	// machine, and Finding.Maskable always returns false for it.
	ReportOnly bool
	// TrimRight lists the bytes stripped from the end of a ReportOnly match
	// before the length, boundary and candidate checks run. Sentence
	// punctuation and markdown closers are part of the URL/path character set
	// (a ')' is legal in a URL path), so the machine cannot exclude them; the
	// trailing '.' of "see https://example.com/x." belongs to the sentence.
	// A closing bracket is stripped only when it is unbalanced inside the
	// match, so a URL that legitimately contains parentheses keeps them.
	// Empty for every credential rule: removing a byte from a credential would
	// change its length and break the stand-in contract.
	TrimRight string
	// ArmoredBlock marks a rule whose match spans a whole RFC 7468 armor block.
	// The header and footer lines are format constants - the BEGIN and END
	// labels have to agree for the block to be well formed - so rendering copies
	// them verbatim and rewrites only the body between them, instead of
	// substituting every alphanumeric run in the value. It also tells render to
	// leave the body's line breaks and indentation exactly where they are.
	ArmoredBlock bool
	// Keywords are vendor-specific strings whose presence near the match
	// counts as context evidence. The global credential vocabulary in
	// context.go applies to every rule as well.
	Keywords []string

	// Prefixes are the literal heads this rule can match, used when rendering
	// a fake: the longest one the value actually starts with is kept verbatim
	// so the stand-in still looks like the vendor's credential to a tool that
	// only matches on shape. A rule that matches no literal head leaves this
	// empty and is rendered from its first byte.
	Prefixes []string
	// PrefixSkip keeps this many bytes verbatim immediately after the matched
	// prefix, for heads a plain literal cannot spell out, such as the two
	// version digits in sk-ant-api03-.
	PrefixSkip int
	// Literals are vendor watermarks inside a match that a fake must preserve,
	// because the shape check downstream looks for them.
	Literals []string
}

const (
	RuleUnknown RuleID = iota

	// Structural, vendor-neutral shapes.
	RulePEMPrivateKey
	RuleJWT
	RuleWebhookSecret

	// OpenAI.
	RuleOpenAILegacy
	RuleOpenAIProject
	RuleOpenAIServiceAccount
	RuleOpenAIAdmin
	RuleOpenAIEphemeralKey

	// Anthropic.
	RuleAnthropicAPIKey
	RuleAnthropicAdminKey
	RuleAnthropicOAuthToken
	RuleAnthropicSessionKey
	RuleAnthropicAWSKey

	// Google.
	RuleGoogleAPIKey
	RuleGoogleAPIKeyAQ
	RuleGoogleOAuthClientSecret
	RuleGoogleAccessToken
	RuleGoogleRefreshToken

	// AWS Bedrock.
	RuleBedrockLongTermKey
	RuleBedrockShortTermKey

	// xAI.
	RuleXAIAPIToken
	RuleXAIClientSecret
	RuleXAIAPIKey

	// Other overseas model vendors.
	RuleOpenRouterAPIKey
	RuleDatabricksPAT
	RuleLangfusePublicKey
	RuleLangfuseSecretKey
	RuleLangSmithPersonalToken
	RuleLangSmithServiceKey
	RuleBasetenAPIKey
	RuleHeliconeAPIKey
	RuleWeightsAndBiasesKey
	RuleTogetherAPIKey
	RuleGroqAPIKey
	RuleReplicateToken
	RulePerplexityAPIKey
	RuleJinaAPIKey
	RuleHuggingFaceToken
	RuleHuggingFaceOrgToken
	RuleVoyageAPIKey
	RuleCerebrasAPIKey
	RuleAnyscaleAPIKey
	RuleFireworksAPIKey
	RuleFireworksProjectKey
	RuleModalTokenID
	RuleModalTokenSecret
	RuleRunPodAPIKey
	RuleCartesiaAPIKey
	RuleOpenPipeAPIKey
	RulePromptLayerAPIKey
	RuleNomicAPIKey
	RuleRunwayAPIKey
	RuleTraceloopAPIKey
	RuleFriendliAPIKey
	RuleLobeHubAPIKey
	RuleLangflowAPIKey
	RuleDifyAPIKey
	RulePortkeyAPIKey

	// Domestic model vendors.
	RuleZhipuAPIKey
	RuleDashScopeCodingKey
	RuleDashScopeTemporaryKey
	RuleAliyunAccessKeyID
	RuleBaiduQianfanAPIKey
	RuleMiniMaxAPIKey
	RuleMiniMaxCodingKey

	// Cloud, VCS and tooling credentials. These are appended rather than
	// grouped with the vendor families above so that the numeric values
	// already assigned to the earlier rules never move.
	//
	// They are the formats the format reference lists as decidable offline
	// (section 8.1): each carries a published checksum, a self-describing
	// field, or a literal that ordinary text does not produce. That is what
	// separates them from the weak forms in section 8.4 - a bare 32- or 64-hex
	// run, a UUID, or an unanchored base64 blob - which are deliberately absent
	// here, because a finding that passes a validator is rewritten
	// automatically and a weak form would rewrite hashes and object ids.
	RuleAWSAccessKeyID
	RuleGitHubPAT
	RuleGitHubFineGrainedPAT
	RulePyPIToken
	RuleAgePrivateKey
	RulePowerShellSecureString
	RuleJWE
	RuleBearerToken

	// Generic pools. These match a prefix shared by many vendors plus a
	// charset run; the owning vendor can only be resolved from context.
	RuleSkDashGeneric
	RuleSkUnderscoreGeneric

	// Personal data. These are not credentials and are appended for the same
	// reason as the cloud shapes above: the numbers already assigned never
	// move.
	RuleChineseID
	RuleCNMobile

	// The armored half of the PEM pair. structural.pem_private_key matches the
	// header line alone, which carries no key material and is never rewritten;
	// this rule covers the whole block that pemBlockAt recognises once that
	// header anchored the scan. Appended for the same reason as the rules
	// above: the ids already assigned never move.
	RulePEMPrivateKeyBlock

	// Access indicators. These are not credentials at all; see KindLocalPath
	// and KindURL. They are reported by the separate indicator machine and are
	// never rewritten. Appended for the same reason as every rule above.
	RuleURL
	RuleLocalPath

	// Name-anchored environment assignments. These are not matched by the
	// Ragel machine: the evidence is the variable name before '=' or ':', and
	// the value after it may have no lexical credential shape at all. They are
	// found by the native walk in assignment.go and appended here for the same
	// reason as every rule above: the ids already assigned never move.
	RuleEnvSecretAssignment
	RuleEnvURLCredential
	// RuleDSNPassword is a connection-string password found from the scheme
	// alone (dsn.go), with no variable name involved. It is the format-specific
	// half of the native pass: `postgres://user:password@host` is a DSN in
	// prose, in a tool result and in a .env value alike. Appended after the
	// env rules for the same reason as every rule above.
	RuleDSNPassword

	// Slack tokens. Not one of the original 81 maskable rules; appended so
	// the numeric ids already assigned never move.
	RuleSlackToken

	// Payment-card candidates. They use the coarse digit_run and a native
	// Luhn CandidateCheck, exactly like the mobile-number class; appended for
	// the same reason as every rule above.
	RuleBankCard

	ruleIDCount
)

// ruleTable is indexed by RuleID.
var ruleTable = [ruleIDCount]Rule{
	RulePEMPrivateKey: {Name: "structural.pem_private_key", Kind: KindPrivateKey, Grade: GradeA, Strength: StrengthStrong, MinLen: 27, Prefixes: []string{"-----BEGIN "}},
	RuleJWT:           {Name: "structural.jwt", Kind: KindJSONWebToken, Grade: GradeA, Strength: StrengthAnchored, MinLen: 40, Validator: validatorJWT},

	RuleWebhookSecret: {Name: "webhook.signing_secret", Kind: KindWebhookSecret, Grade: GradeD, Strength: StrengthAnchored, MinLen: 40, Prefixes: []string{"whsec_"}},

	RuleOpenAILegacy:         {Name: "openai.legacy_key", Vendor: "OpenAI", Kind: KindAPIKey, Grade: GradeA, Strength: StrengthStrong, MinLen: 51, MaxLen: 51, Prefixes: []string{"sk-"}, Literals: []string{"T3BlbkFJ"}},
	RuleOpenAIProject:        {Name: "openai.project_key", Vendor: "OpenAI", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 132, MaxLen: 164, Prefixes: []string{"sk-proj-"}, Literals: []string{"T3BlbkFJ"}},
	RuleOpenAIServiceAccount: {Name: "openai.service_account_key", Vendor: "OpenAI", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 135, MaxLen: 167, Prefixes: []string{"sk-svcacct-", "sk-service-"}, Literals: []string{"T3BlbkFJ"}},
	RuleOpenAIAdmin:          {Name: "openai.admin_key", Vendor: "OpenAI", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 133, MaxLen: 133, Prefixes: []string{"sk-admin-"}, Literals: []string{"T3BlbkFJ"}},
	// ek_ values are opaque and unpublished, and the two-letter anchor collides
	// with ordinary identifiers such as ek_from_official_host, so the floor
	// stays well above anything that is not a credential.
	RuleOpenAIEphemeralKey: {Name: "openai.ephemeral_key", Vendor: "OpenAI", Kind: KindEphemeralKey, Grade: GradeD, Strength: StrengthGeneric, MinLen: 30, Prefixes: []string{"ek_"}},

	RuleAnthropicAPIKey:     {Name: "anthropic.api_key", Vendor: "Anthropic", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 108, MaxLen: 108, Validator: validatorAnthropicKey, Keywords: []string{"anthropic", "claude"}, Prefixes: []string{"sk-ant-api"}, PrefixSkip: 3},
	RuleAnthropicAdminKey:   {Name: "anthropic.admin_key", Vendor: "Anthropic", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 110, MaxLen: 110, Validator: validatorAnthropicKey, Keywords: []string{"anthropic", "claude"}, Prefixes: []string{"sk-ant-admin"}, PrefixSkip: 3},
	RuleAnthropicOAuthToken: {Name: "anthropic.oauth_token", Vendor: "Anthropic", Kind: KindOAuthToken, Grade: GradeD, Strength: StrengthAnchored, MinLen: 40, Keywords: []string{"anthropic", "claude", "oauth"}, Prefixes: []string{"sk-ant-oat"}, PrefixSkip: 3},
	RuleAnthropicSessionKey: {Name: "anthropic.session_key", Vendor: "Anthropic", Kind: KindSessionKey, Grade: GradeD, Strength: StrengthAnchored, MinLen: 60, Keywords: []string{"anthropic", "claude", "sessionkey"}, Prefixes: []string{"sk-ant-sid"}, PrefixSkip: 3},
	RuleAnthropicAWSKey:     {Name: "anthropic.aws_platform_key", Vendor: "Anthropic", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 100, Keywords: []string{"anthropic", "claude", "bedrock"}, Prefixes: []string{"aws-external-anthropic-api-key-"}},

	RuleGoogleAPIKey:            {Name: "google.api_key", Vendor: "Google", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 39, MaxLen: 39, Keywords: []string{"google", "gemini", "generativelanguage"}, Prefixes: []string{"AIza"}},
	RuleGoogleAPIKeyAQ:          {Name: "google.api_key_aq", Vendor: "Google", Kind: KindAPIKey, Grade: GradeD, Strength: StrengthGeneric, MinLen: 30, Keywords: []string{"google", "gemini"}, Prefixes: []string{"AQ."}},
	RuleGoogleOAuthClientSecret: {Name: "google.oauth_client_secret", Vendor: "Google", Kind: KindOAuthClientSecret, Grade: GradeC, Strength: StrengthStrong, MinLen: 35, MaxLen: 35, Keywords: []string{"google", "oauth"}, Prefixes: []string{"GOCSPX-"}},
	RuleGoogleAccessToken:       {Name: "google.access_token", Vendor: "Google", Kind: KindAccessToken, Grade: GradeC, Strength: StrengthAnchored, MinLen: 50, Keywords: []string{"google", "oauth"}, Prefixes: []string{"ya29."}},
	RuleGoogleRefreshToken:      {Name: "google.refresh_token", Vendor: "Google", Kind: KindRefreshToken, Grade: GradeC, Strength: StrengthGeneric, MinLen: 40, Keywords: []string{"google", "oauth"}, Prefixes: []string{"1//"}},

	RuleBedrockLongTermKey:  {Name: "bedrock.long_term_key", Vendor: "AWS", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 113, MaxLen: 273, Keywords: []string{"bedrock"}, Prefixes: []string{"ABSK"}},
	RuleBedrockShortTermKey: {Name: "bedrock.short_term_key", Vendor: "AWS", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 100, Keywords: []string{"bedrock"}, Prefixes: []string{"bedrock-api-key-YmVkcm9jay5hbWF6b25hd3MuY29t"}},

	RuleXAIAPIToken:     {Name: "xai.api_token", Vendor: "xAI", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 40, Keywords: []string{"xai", "grok"}, Prefixes: []string{"xai-token-"}},
	RuleXAIClientSecret: {Name: "xai.client_secret", Vendor: "xAI", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 38, Keywords: []string{"xai", "grok"}, Prefixes: []string{"xai-client-secret."}},
	RuleXAIAPIKey:       {Name: "xai.api_key", Vendor: "xAI", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthAnchored, MinLen: 44, MaxLen: 104, Keywords: []string{"xai", "grok"}, Prefixes: []string{"xai-"}},

	RuleOpenRouterAPIKey:       {Name: "openrouter.api_key", Vendor: "OpenRouter", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 73, MaxLen: 73, Keywords: []string{"openrouter"}, Prefixes: []string{"sk-or-v1-"}},
	RuleDatabricksPAT:          {Name: "databricks.pat", Vendor: "Databricks", Kind: KindPersonalAccessToken, Grade: GradeC, Strength: StrengthAnchored, MinLen: 36, MaxLen: 45, Keywords: []string{"databricks"}, Prefixes: []string{"dapi"}},
	RuleLangfusePublicKey:      {Name: "langfuse.public_key", Vendor: "Langfuse", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 42, MaxLen: 42, Keywords: []string{"langfuse"}, Prefixes: []string{"pk-lf-"}},
	RuleLangfuseSecretKey:      {Name: "langfuse.secret_key", Vendor: "Langfuse", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 42, MaxLen: 42, Keywords: []string{"langfuse"}, Prefixes: []string{"sk-lf-"}},
	RuleLangSmithPersonalToken: {Name: "langsmith.personal_token", Vendor: "LangSmith", Kind: KindPersonalAccessToken, Grade: GradeC, Strength: StrengthAnchored, MinLen: 30, MaxLen: 120, Keywords: []string{"langsmith", "langchain"}, Prefixes: []string{"lsv2_pt_"}},
	RuleLangSmithServiceKey:    {Name: "langsmith.service_key", Vendor: "LangSmith", Kind: KindServiceAccountKey, Grade: GradeC, Strength: StrengthAnchored, MinLen: 30, MaxLen: 120, Keywords: []string{"langsmith", "langchain"}, Prefixes: []string{"lsv2_sk_"}},
	RuleBasetenAPIKey:          {Name: "baseten.api_key", Vendor: "Baseten", Kind: KindAPIKey, Grade: GradeB, Strength: StrengthStrong, MinLen: 45, MaxLen: 45, Keywords: []string{"baseten"}, Prefixes: []string{"b10_"}},
	RuleHeliconeAPIKey:         {Name: "helicone.api_key", Vendor: "Helicone", Kind: KindAPIKey, Grade: GradeD, Strength: StrengthStrong, MinLen: 43, MaxLen: 43, Keywords: []string{"helicone"}, Prefixes: []string{"sk-helicone-"}},
	RuleWeightsAndBiasesKey:    {Name: "wandb.api_key", Vendor: "Weights & Biases", Kind: KindAPIKey, Grade: GradeD, Strength: StrengthStrong, MinLen: 40, Keywords: []string{"wandb"}, Prefixes: []string{"wandb_v1_"}},
	RuleTogetherAPIKey:         {Name: "together.api_key", Vendor: "Together AI", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 40, MaxLen: 80, Keywords: []string{"together"}, Prefixes: []string{"tgp_v1_"}},

	RuleGroqAPIKey:          {Name: "groq.api_key", Vendor: "Groq", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthAnchored, MinLen: 50, MaxLen: 60, Keywords: []string{"groq"}, Prefixes: []string{"gsk_"}},
	RuleReplicateToken:      {Name: "replicate.api_token", Vendor: "Replicate", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 40, MaxLen: 40, Keywords: []string{"replicate"}, Prefixes: []string{"r8_"}},
	RulePerplexityAPIKey:    {Name: "perplexity.api_key", Vendor: "Perplexity", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 53, MaxLen: 53, Keywords: []string{"perplexity"}, Prefixes: []string{"pplx-"}},
	RuleJinaAPIKey:          {Name: "jina.api_key", Vendor: "Jina AI", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 65, MaxLen: 65, Keywords: []string{"jina"}, Prefixes: []string{"jina_"}},
	RuleHuggingFaceToken:    {Name: "huggingface.token", Vendor: "HuggingFace", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 37, MaxLen: 37, Keywords: []string{"huggingface", "hf_token", "hf_hub"}, Prefixes: []string{"hf_"}},
	RuleHuggingFaceOrgToken: {Name: "huggingface.org_token", Vendor: "HuggingFace", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 42, MaxLen: 42, Keywords: []string{"huggingface", "api_org"}, Prefixes: []string{"api_org_"}},
	RuleVoyageAPIKey:        {Name: "voyage.api_key", Vendor: "Voyage AI", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthGeneric, MinLen: 27, Keywords: []string{"voyage"}, Prefixes: []string{"pa-"}},

	RuleCerebrasAPIKey:      {Name: "cerebras.api_key", Vendor: "Cerebras", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthAnchored, MinLen: 27, Keywords: []string{"cerebras"}, Prefixes: []string{"csk-"}},
	RuleAnyscaleAPIKey:      {Name: "anyscale.api_key", Vendor: "Anyscale", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthAnchored, MinLen: 23, Keywords: []string{"anyscale"}, Prefixes: []string{"esct_"}},
	RuleFireworksAPIKey:     {Name: "fireworks.api_key", Vendor: "Fireworks AI", Kind: KindAPIKey, Grade: GradeD, Strength: StrengthAnchored, MinLen: 23, Keywords: []string{"fireworks"}, Prefixes: []string{"fw_"}},
	RuleFireworksProjectKey: {Name: "fireworks.project_key", Vendor: "Fireworks AI", Kind: KindAPIKey, Grade: GradeD, Strength: StrengthAnchored, MinLen: 23, Keywords: []string{"fireworks"}, Prefixes: []string{"fpk_"}},
	RuleModalTokenID:        {Name: "modal.token_id", Vendor: "Modal", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthGeneric, MinLen: 23, Keywords: []string{"modal"}, Prefixes: []string{"ak-"}},
	RuleModalTokenSecret:    {Name: "modal.token_secret", Vendor: "Modal", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthGeneric, MinLen: 23, Keywords: []string{"modal"}, Prefixes: []string{"as-"}},
	RuleRunPodAPIKey:        {Name: "runpod.api_key", Vendor: "RunPod", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthAnchored, MinLen: 20, Keywords: []string{"runpod"}, Prefixes: []string{"rpa_"}},
	RuleCartesiaAPIKey:      {Name: "cartesia.api_key", Vendor: "Cartesia", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthAnchored, MinLen: 20, Keywords: []string{"cartesia"}, Prefixes: []string{"sk_car_"}},
	RuleOpenPipeAPIKey:      {Name: "openpipe.api_key", Vendor: "OpenPipe", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthAnchored, MinLen: 35, Keywords: []string{"openpipe"}, Prefixes: []string{"opk_"}},
	RulePromptLayerAPIKey:   {Name: "promptlayer.api_key", Vendor: "PromptLayer", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthGeneric, MinLen: 35, Keywords: []string{"promptlayer"}, Prefixes: []string{"pl_"}},
	RuleNomicAPIKey:         {Name: "nomic.api_key", Vendor: "Nomic", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthGeneric, MinLen: 43, Keywords: []string{"nomic"}, Prefixes: []string{"nk-"}},
	RuleRunwayAPIKey:        {Name: "runway.api_key", Vendor: "Runway ML", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthGeneric, MinLen: 51, Keywords: []string{"runway"}, Prefixes: []string{"key_"}},
	RuleTraceloopAPIKey:     {Name: "traceloop.api_key", Vendor: "Traceloop", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthGeneric, MinLen: 35, Keywords: []string{"traceloop"}, Prefixes: []string{"tl_"}},
	RuleFriendliAPIKey:      {Name: "friendliai.api_key", Vendor: "FriendliAI", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthAnchored, MinLen: 35, Keywords: []string{"friendli"}, Prefixes: []string{"flp_"}},
	RuleLobeHubAPIKey:       {Name: "lobehub.api_key", Vendor: "LobeHub", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 40, Keywords: []string{"lobehub"}, Prefixes: []string{"lobehub-"}},
	RuleLangflowAPIKey:      {Name: "langflow.api_key", Vendor: "Langflow", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthGeneric, MinLen: 35, Keywords: []string{"langflow"}, Prefixes: []string{"lf_"}},
	RuleDifyAPIKey:          {Name: "dify.api_key", Vendor: "Dify", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthGeneric, MinLen: 36, MaxLen: 40, Keywords: []string{"dify"}, Prefixes: []string{"dataset-", "app-"}},
	RulePortkeyAPIKey:       {Name: "portkey.api_key", Vendor: "Portkey", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthGeneric, MinLen: 35, Keywords: []string{"portkey"}, Prefixes: []string{"pk-"}},

	RuleZhipuAPIKey:           {Name: "zhipu.api_key", Vendor: "Zhipu AI", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthAnchored, MinLen: 49, Keywords: []string{"zhipu", "bigmodel", "glm", "open.bigmodel.cn", "api.z.ai"}},
	RuleDashScopeCodingKey:    {Name: "dashscope.coding_key", Vendor: "Alibaba Cloud", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthAnchored, MinLen: 20, Keywords: []string{"dashscope", "qwen", "bailian", "aliyuncs"}, Prefixes: []string{"sk-sp-"}},
	RuleDashScopeTemporaryKey: {Name: "dashscope.temporary_key", Vendor: "Alibaba Cloud", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthGeneric, MinLen: 20, Keywords: []string{"dashscope", "qwen", "bailian", "aliyuncs"}, Prefixes: []string{"st-"}},
	RuleAliyunAccessKeyID:     {Name: "aliyun.access_key_id", Vendor: "Alibaba Cloud", Kind: KindAccessKeyID, Grade: GradeC, Strength: StrengthAnchored, MinLen: 20, MaxLen: 28, Keywords: []string{"aliyun", "alibaba", "accesskeyid", "ram"}, Prefixes: []string{"LTAI"}},
	RuleBaiduQianfanAPIKey:    {Name: "baidu.qianfan_api_key", Vendor: "Baidu", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 35, Keywords: []string{"qianfan", "baidu", "bce"}, Prefixes: []string{"bce-v3/ALTAK-"}},
	RuleMiniMaxAPIKey:         {Name: "minimax.api_key", Vendor: "MiniMax", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthAnchored, MinLen: 20, Keywords: []string{"minimax", "minimaxi"}, Prefixes: []string{"sk-api-"}},
	RuleMiniMaxCodingKey:      {Name: "minimax.coding_key", Vendor: "MiniMax", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthAnchored, MinLen: 20, Keywords: []string{"minimax", "minimaxi"}, Prefixes: []string{"sk-cp-"}},

	// The access key id is the public half of an AWS credential pair. It has no
	// checksum, but AKIA or ASIA followed by exactly sixteen uppercase
	// alphanumerics is not a shape ordinary text produces.
	RuleAWSAccessKeyID: {Name: "aws.access_key_id", Vendor: "AWS", Kind: KindAccessKeyID, Grade: GradeA, Strength: StrengthStrong, MinLen: 20, MaxLen: 20, Keywords: []string{"aws", "amazon", "accesskeyid", "s3", "bedrock", "iam"}, Prefixes: []string{"AKIA", "ASIA"}},
	// The CRC32 suffix is what makes this rule conclusive; see validateGitHubPAT.
	RuleGitHubPAT: {Name: "github.pat", Vendor: "GitHub", Kind: KindPersonalAccessToken, Grade: GradeA, Strength: StrengthStrong, MinLen: 40, MaxLen: 40, Validator: validatorGitHubPAT, Keywords: []string{"github", "gh_token", "gh_pat"}, Prefixes: []string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_"}},
	// Fine-grained tokens carry no checksum, so the exact length is all the
	// evidence there is. It is 11 + 82, not 4 + 82: the separator counted in
	// the format reference's 22 + 1 + 59 is the underscore already inside
	// "github_pat_".
	RuleGitHubFineGrainedPAT:   {Name: "github.fine_grained_pat", Vendor: "GitHub", Kind: KindPersonalAccessToken, Grade: GradeC, Strength: StrengthStrong, MinLen: 93, MaxLen: 93, Keywords: []string{"github", "gh_token", "gh_pat"}, Prefixes: []string{"github_pat_"}},
	RulePyPIToken:              {Name: "package.pypi_token", Vendor: "PyPI", Kind: KindAPIKey, Grade: GradeB, Strength: StrengthStrong, MinLen: 30, Keywords: []string{"pypi", "twine", "pip"}, Prefixes: []string{"pypi-AgEIcHlwaS5vcmc"}},
	RuleAgePrivateKey:          {Name: "age.private_key", Vendor: "age", Kind: KindPrivateKey, Grade: GradeA, Strength: StrengthStrong, MinLen: 74, MaxLen: 74, Validator: validatorBech32, Keywords: []string{"age", "sops"}, Prefixes: []string{"AGE-SECRET-KEY-1"}},
	RulePowerShellSecureString: {Name: "powershell.secure_string", Vendor: "Microsoft", Kind: KindGenericKey, Grade: GradeB, Strength: StrengthStrong, MinLen: 48, Keywords: []string{"securestring", "convertto-securestring", "powershell"}, Prefixes: []string{"01000000d08c9ddf0115d1118c7a00c04fc297eb"}},
	RuleJWE:                    {Name: "structural.jwe", Kind: KindJSONWebToken, Grade: GradeA, Strength: StrengthStrong, MinLen: 40, Validator: validatorJWE, Keywords: []string{"jwe", "encrypted"}, Prefixes: []string{"eyJ"}},
	// A bearer token has no shape of its own, so the anchor is the scheme name
	// from RFC 6750 and the evidence is that name appearing in the window.
	// "bearer " is already global credential vocabulary, and the window spans
	// the match itself, so the anchored score plus the context score is what
	// makes this maskable. The scheme name is protected in the stand-in, so the
	// rewritten header still reads as a bearer header.
	RuleBearerToken: {Name: "structural.bearer_token", Kind: KindAccessToken, Grade: GradeB, Strength: StrengthAnchored, MinLen: 27, Keywords: []string{"oauth"}, Prefixes: []string{"Bearer ", "bearer "}},

	RuleSkDashGeneric:       {Name: "generic.sk_dash", Kind: KindGenericKey, Grade: GradeD, Strength: StrengthGeneric, MinLen: 35, Keywords: []string{"deepseek", "dashscope", "moonshot", "kimi", "siliconflow"}, Prefixes: []string{"sk-"}},
	RuleSkUnderscoreGeneric: {Name: "generic.sk_underscore", Kind: KindGenericKey, Grade: GradeD, Strength: StrengthGeneric, MinLen: 35, Keywords: []string{"novita", "elevenlabs"}, Prefixes: []string{"sk_"}},

	// The resident identity number is 6-digit region code + 8-digit birthdate +
	// 3-digit sequence + 1 ISO 7064 MOD 11-2 check character (GB 11643). The
	// lexical shape alone is a bare digit run, which is why Strength is Generic:
	// only the validator makes this conclusive, and a rule with a validator
	// reports nothing that failed it. The coarse digit run and the fine rule are
	// kept apart on purpose - see digitClasses in scan.go.
	RuleChineseID: {Name: "pii.chinese_id", Kind: KindNationalID, Grade: GradeA, Strength: StrengthGeneric, MinLen: 18, MaxLen: 18, Validator: validatorChineseID, WordBounded: true, SkipContext: true},

	// The mainland mobile number is a 1, an allocated 1[3-9]x three-digit head
	// and eight subscriber digits. There is no check character: the head only
	// narrows the candidate space, so it is a CandidateCheck rather than a
	// Validator. What makes the value rewriteable is the surrounding text
	// naming a phone ("手机号", "phone", "mobile"), which lifts the generic
	// shape to the medium band; a bare eleven-digit run is reported but left
	// alone, because an order number, an epoch and a phone are the same bytes.
	// The head is kept in the stand-in, so the fake still looks like a mobile
	// number to a shape check.
	//
	// The word "tel" is deliberately not a keyword - it is a substring of
	// "hotel" and "intel", and one travel record would anchor every number
	// beside it. The quoted JSON key ('"tel"', and its escaped form in a
	// string-embedded JSON object) is a keyword instead: a quote cannot
	// precede the "tel" in those words, so it only matches a field named tel.
	RuleCNMobile: {Name: "pii.cn_mobile", Kind: KindMobile, Grade: GradeA, Strength: StrengthGeneric, MinLen: 11, MaxLen: 11, CandidateCheck: candidateCNMobilePrefix, WordBounded: true, ContextWindow: 24, Keywords: []string{"手机", "手机号", "手机号码", "电话", "联系电话", "联系方式", "致电", "拨打", "phone", "mobile", "cellphone", `"tel"`, `\"tel\"`}},

	// The armored half of the PEM pair, and the one that carries key material.
	// structural.pem_private_key matches the header line alone; rewriting that
	// line would break the file without protecting anything, which is why
	// policySkipMask leaves it alone. pemBlockAt (pem.go) extends that header
	// match to the matching footer, and the label has to repeat exactly - a
	// back-reference a DFA cannot express, and the reason this half is native
	// rather than another pattern in rules.rl.
	//
	// The score is Strong because a complete armor pair with a matching
	// "PRIVATE KEY" label is conclusive: the body is base64 of key material and
	// ordinary prose does not produce one. SkipContext keeps the 96-byte window
	// off a match that can be kilobytes long; the header is the evidence.
	RulePEMPrivateKeyBlock: {Name: "structural.pem_private_key_block", Kind: KindPrivateKey, Grade: GradeA, Strength: StrengthStrong, MinLen: 64, Prefixes: []string{"-----BEGIN "}, SkipContext: true, ArmoredBlock: true},

	// Access indicators, reported to the audit and never rewritten. Strength is
	// Generic because the shape proves nothing about sensitivity - a URL is not
	// more or less secret than another URL - and ReportOnly is what keeps the
	// rule out of the rewriting path. Grade is deliberately left zero: it
	// grades how well a credential format is documented, which does not apply.
	//
	// The candidate checks carry the real decision. The machine finds the
	// longest run of URL/path bytes; candidateURLShape rejects an authority with
	// no host, and candidateLocalPathShape separates a local path from an API
	// route (/v1/chat/completions), a MIME type (application/vnd.api+json) and a
	// bare domain (example.com/path). TrimRight removes the sentence or markdown
	// punctuation that is legally part of a URL.
	RuleURL:       {Name: "access.url", Kind: KindURL, Strength: StrengthGeneric, MinLen: 10, ReportOnly: true, WordBounded: true, SkipContext: true, CandidateCheck: candidateURLShape, TrimRight: accessTrimRight},
	RuleLocalPath: {Name: "access.local_path", Kind: KindLocalPath, Strength: StrengthGeneric, MinLen: 3, ReportOnly: true, WordBounded: true, SkipContext: true, CandidateCheck: candidateLocalPathShape, TrimRight: accessTrimRight},

	// Name-anchored environment assignments, matched by assignment.go rather
	// than by rules.rl. The anchor is the variable name, and only the
	// env-variable spelling is accepted: UPPERCASE, with a non-empty prefix
	// before `_KEY` or `_PASSWORD` (OPENAI_API_KEY, POSTGRES_PASSWORD,
	// AWS_SECRET_ACCESS_KEY). The value is whatever follows '=' or ':' and has
	// no shape of its own to match. Strength is Strong because the name is the
	// evidence: an OPENAI_API_KEY=... assignment is how env dumps, .env files
	// and docker-compose config spell a secret, and a source fragment that
	// happens to contain a `clientSecret:` or `token:` member is not one - which
	// is why the lowercase/camelCase/token/secret vocabulary is deliberately
	// rejected. MinLen is the shortest value the native walk accepts for the
	// rule's weaker name class; the walk applies the class-specific gate itself
	// (password >= 6, key >= 16, URL userinfo password >= 3).
	RuleEnvSecretAssignment: {Name: "env.secret_assignment", Kind: KindGenericKey, Strength: StrengthStrong, MinLen: 6},
	// env.url_credential masks only the userinfo password of a URL-class
	// assignment (uppercase *_URL, *_URI, *_DSN, *_CONNECTION_STRING). The DSN as
	// a whole is the address of a service, not a credential, and masking it
	// would hide the host an operator needs to see; the password inside it is
	// the secret. A DSN that is not attached to such a name is found by
	// dsn.password instead.
	RuleEnvURLCredential: {Name: "env.url_credential", Kind: KindGenericKey, Strength: StrengthStrong, MinLen: 3},
	// dsn.password is the userinfo password of a connection string whose scheme
	// is one of the services in dsn.go (PostgreSQL, Redis, MySQL, MongoDB,
	// RabbitMQ, SQL Server, ClickHouse, ...). The scheme is the evidence that the
	// middle field is a password, so the rule needs no surrounding name and no
	// context; it is Strong for that reason. The rule never matches the whole
	// DSN: user, host, port and database stay readable.
	RuleDSNPassword: {Name: "dsn.password", Kind: KindGenericKey, Strength: StrengthStrong, MinLen: 3},

	// Slack tokens are a long, vendor-specific anchor with a free-form body.
	// The prefix family is decisive enough (xoxb-/xoxp-/xapp- do not occur in
	// ordinary text) that a match at or above the length floor is masked
	// without context. The body is b62d so a hyphenated token is matched whole.
	RuleSlackToken: {Name: "slack.token", Vendor: "Slack", Kind: KindAPIKey, Grade: GradeC, Strength: StrengthStrong, MinLen: 30, Keywords: []string{"slack", "xoxb", "xoxp", "xapp"}, Prefixes: []string{"xoxb-", "xoxp-", "xoxa-", "xoxr-", "xoxs-", "xoxe-", "xapp-"}, PrefixSkip: 0},

	// Payment cards are 13-19 digit runs (ISO/IEC 7812). Luhn alone is not
	// proof: roughly one in ten arbitrary digit runs of the right length passes
	// it, so Luhn is a CandidateCheck rather than a Validator and the rule
	// stays Generic. The IIN first digit (3-6) narrows the candidate set, and
	// the surrounding card vocabulary lifts a match to the maskable band;
	// without context the candidate is reported but left untouched, exactly
	// like the mobile-number class. The stand-in keeps the first digit and
	// recomputes a valid Luhn check digit so a downstream shape check accepts
	// the value the provider receives.
	RuleBankCard: {Name: "pii.bank_card", Kind: KindBankCard, Grade: GradeA, Strength: StrengthGeneric, MinLen: 13, MaxLen: 19, CandidateCheck: candidateLuhn, WordBounded: true, ContextWindow: 32, Keywords: []string{"银行卡", "卡号", "信用卡", "借记卡", "储蓄卡", "credit card", "debit card", "card number", "card no", "unionpay", "银联", "visa", "mastercard", "amex"}},
}

// RuleFor returns the metadata for id. It reports false for RuleUnknown and
// for out-of-range ids.
func RuleFor(id RuleID) (Rule, bool) {
	if id == RuleUnknown || id >= ruleIDCount {
		return Rule{}, false
	}
	return ruleTable[id], true
}

// Rules returns the metadata of every rule known to the package, in RuleID
// order. Callers use it to build documentation, coverage reports and
// vendor-level filters.
func Rules() []Rule {
	out := make([]Rule, 0, ruleIDCount-1)
	for id := RuleUnknown + 1; id < ruleIDCount; id++ {
		out = append(out, ruleTable[id])
	}
	return out
}

// RuleByName returns the metadata for a stable rule name. The lookup is linear
// because rule names are only resolved on administrative writes and listings,
// never on the mask path.
func RuleByName(name string) (Rule, bool) {
	for _, rule := range ruleTable[RuleUnknown+1:] {
		if rule.Name == name {
			return rule, true
		}
	}
	return Rule{}, false
}
