package upstream

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/netproxy"
	"github.com/kingfs/Trajecta/pkg/llm"
	"github.com/kingfs/Trajecta/pkg/protocolconvert"
	pkgupstream "github.com/kingfs/Trajecta/pkg/upstream"
	"github.com/kingfs/Trajecta/pkg/xir"
)

const (
	ProtocolFamilyOpenAICompatible  = "openai_compatible"
	ProtocolFamilyAnthropicMessages = "anthropic_messages"
	ProtocolFamilyGoogleGenAI       = "google_genai"
	ProtocolFamilyVertexNative      = "vertex_native"

	APITypeChatCompletions = "chat_completions"
	APITypeResponses       = "responses"
	APITypeResponsesNative = "responses_native"
	APITypeMessages        = "messages"
	APITypeGemini          = "gemini_generate_content"
	APIModeProxy           = "proxy"
	APIModeRecordOnly      = "record_only"
	APIModeServer          = "server"
	APIModeResponsesServer = "responses_server"

	CapabilityResponses       = "responses"
	CapabilityChatCompletions = "chat_completions"
	CapabilityToolCalling     = "tool_calling"
	CapabilityEmbeddings      = "embeddings"
	CapabilityModels          = "models"
	CapabilityTokenize        = "tokenize"
	CapabilityMessages        = "messages"
	CapabilityGenerateContent = "gemini_generate_content"

	RoutingProfileOpenAIDefault     = "openai_default"
	RoutingProfileAzureOpenAIV1     = "azure_openai_v1"
	RoutingProfileAzureOpenAIDeploy = "azure_openai_deployment"
	RoutingProfileVLLMOpenAI        = "vllm_openai"
	RoutingProfileAnthropicDefault  = "anthropic_default"
	RoutingProfileGoogleAIStudio    = "google_ai_studio"
	RoutingProfileVertexExpress     = "vertex_express"
	RoutingProfileVertexProject     = "vertex_project_location"
	ConnectivityPathOpenAIModels    = "/models"
	ConnectivityPathAnthropicModels = "/v1/models"
	ConnectivityPathGoogleModels    = "/v1beta/models"
	DefaultAzureAPIVersion          = "preview"
	DefaultAnthropicAPIVersion      = "2023-06-01"
)

type ProviderPresetSpec struct {
	ProtocolFamily  string
	RoutingProfile  string
	SupportLevel    string
	AllowedProfiles []string
}

var providerPresetRegistry = map[string]ProviderPresetSpec{
	"alibaba":                    {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "compatible", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"alibaba_intl":               {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"anthropic":                  {ProtocolFamily: ProtocolFamilyAnthropicMessages, RoutingProfile: RoutingProfileAnthropicDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileAnthropicDefault}},
	"azure":                      {ProtocolFamily: ProtocolFamilyOpenAICompatible, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileAzureOpenAIV1, RoutingProfileAzureOpenAIDeploy}},
	"azure_openai":               {ProtocolFamily: ProtocolFamilyOpenAICompatible, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileAzureOpenAIV1, RoutingProfileAzureOpenAIDeploy}},
	"baseten":                    {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "compatible", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"cerebras":                   {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "compatible", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"deepseek":                   {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "compatible", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"fireworks":                  {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"github":                     {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"github_models":              {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"groq":                       {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"google":                     {ProtocolFamily: ProtocolFamilyGoogleGenAI, RoutingProfile: RoutingProfileGoogleAIStudio, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileGoogleAIStudio}},
	"google_ai_studio":           {ProtocolFamily: ProtocolFamilyGoogleGenAI, RoutingProfile: RoutingProfileGoogleAIStudio, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileGoogleAIStudio}},
	"google_genai":               {ProtocolFamily: ProtocolFamilyGoogleGenAI, RoutingProfile: RoutingProfileGoogleAIStudio, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileGoogleAIStudio}},
	"gemini":                     {ProtocolFamily: ProtocolFamilyGoogleGenAI, RoutingProfile: RoutingProfileGoogleAIStudio, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileGoogleAIStudio}},
	"hugging_face":               {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "compatible", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"kimi_coding":                {ProtocolFamily: ProtocolFamilyAnthropicMessages, RoutingProfile: RoutingProfileAnthropicDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileAnthropicDefault}},
	"minimax":                    {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "compatible", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"mistral":                    {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "compatible", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"moonshot":                   {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "compatible", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"ollama":                     {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "compatible", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"nvidia_nim":                 {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "compatible", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"openai":                     {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"openrouter":                 {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"perplexity":                 {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "compatible", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"qwen_coding":                {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"qwen_coding_intl":           {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"qwen_coding_anthropic":      {ProtocolFamily: ProtocolFamilyAnthropicMessages, RoutingProfile: RoutingProfileAnthropicDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileAnthropicDefault}},
	"qwen_coding_intl_anthropic": {ProtocolFamily: ProtocolFamilyAnthropicMessages, RoutingProfile: RoutingProfileAnthropicDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileAnthropicDefault}},
	"qwen_token_plan":            {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"qwen_token_plan_intl":       {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"together":                   {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"vllm":                       {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileVLLMOpenAI, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileVLLMOpenAI}},
	"vertex":                     {ProtocolFamily: ProtocolFamilyVertexNative, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileVertexExpress, RoutingProfileVertexProject}},
	"xai":                        {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"zai":                        {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"zhipu":                      {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"zai_coding":                 {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
	"zai_coding_anthropic":       {ProtocolFamily: ProtocolFamilyAnthropicMessages, RoutingProfile: RoutingProfileAnthropicDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileAnthropicDefault}},
	"zhipu_coding":               {ProtocolFamily: ProtocolFamilyOpenAICompatible, RoutingProfile: RoutingProfileOpenAIDefault, SupportLevel: "verified", AllowedProfiles: []string{RoutingProfileOpenAIDefault}},
}

// catalogSpec derives the runtime default for a catalog preset that the
// explicit registry does not name. It keeps new pkg/upstream presets usable
// without a second hand-maintained table; explicit entries still win.
func catalogSpec(preset pkgupstream.Preset) ProviderPresetSpec {
	hasChat := preset.Endpoints[xir.ProtocolChatCompletions] != ""
	hasResponses := preset.Endpoints[xir.ProtocolResponses] != ""
	hasMessages := preset.Endpoints[xir.ProtocolMessages] != ""
	hasGemini := preset.Endpoints[xir.ProtocolGemini] != ""
	switch {
	case hasMessages && !hasChat && !hasResponses:
		return ProviderPresetSpec{
			ProtocolFamily:  ProtocolFamilyAnthropicMessages,
			RoutingProfile:  RoutingProfileAnthropicDefault,
			SupportLevel:    "compatible",
			AllowedProfiles: []string{RoutingProfileAnthropicDefault},
		}
	case hasGemini && !hasChat && !hasResponses:
		return ProviderPresetSpec{
			ProtocolFamily:  ProtocolFamilyGoogleGenAI,
			RoutingProfile:  RoutingProfileGoogleAIStudio,
			SupportLevel:    "compatible",
			AllowedProfiles: []string{RoutingProfileGoogleAIStudio},
		}
	default:
		return ProviderPresetSpec{
			ProtocolFamily:  ProtocolFamilyOpenAICompatible,
			RoutingProfile:  RoutingProfileOpenAIDefault,
			SupportLevel:    "compatible",
			AllowedProfiles: []string{RoutingProfileOpenAIDefault},
		}
	}
}

func init() {
	for _, preset := range pkgupstream.Presets() {
		if _, ok := providerPresetRegistry[preset.ID]; ok {
			continue
		}
		providerPresetRegistry[preset.ID] = catalogSpec(preset)
	}
}

type ResolvedUpstream struct {
	BaseURL           string
	APIKey            string
	ProviderPreset    string
	Plan              string
	APIType           string
	Mode              string
	Capabilities      config.UpstreamCapabilitiesConfig
	ModelCapabilities map[string]config.UpstreamCapabilitiesConfig
	// Endpoints are the normalized per-protocol base URL overrides. An empty
	// or missing entry means BaseURL.
	Endpoints      map[string]string
	ProtocolFamily string
	RoutingProfile string
	APIVersion     string
	Deployment     string
	Project        string
	Location       string
	ModelResource  string
	Headers        map[string]string
	// Proxy is the channel-level outbound proxy policy, compiled once at
	// resolution time. A nil or disabled resolver means the process-wide system
	// policy applies.
	Proxy *netproxy.Resolver
}

type StartupDiagnostics struct {
	ConnectivityEndpoint string
	ConnectivityURL      string
	ModelRoutingHint     string
}

func Resolve(cfg config.UpstreamConfig) (ResolvedUpstream, error) {
	baseURL := strings.TrimSpace(cfg.BaseURL)
	if baseURL == "" {
		return ResolvedUpstream{}, errors.New("upstream.base_url is required")
	}
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return ResolvedUpstream{}, fmt.Errorf("invalid upstream.base_url: %w", err)
	}

	resolved := ResolvedUpstream{
		BaseURL:           strings.TrimRight(parsed.String(), "/"),
		APIKey:            cfg.ApiKey,
		ProviderPreset:    normalizeSlug(cfg.ProviderPreset),
		Plan:              normalizeSlug(cfg.Plan),
		APIType:           normalizeSlug(cfg.APIType),
		Mode:              normalizeSlug(cfg.Mode),
		Capabilities:      cfg.Capabilities,
		ModelCapabilities: normalizeModelCapabilities(cfg.ModelCapabilities),
		Endpoints:         normalizeEndpoints(cfg.Capabilities.Endpoints),
		ProtocolFamily:    normalizeSlug(cfg.ProtocolFamily),
		RoutingProfile:    normalizeSlug(cfg.RoutingProfile),
		APIVersion:        strings.TrimSpace(cfg.APIVersion),
		Deployment:        strings.TrimSpace(cfg.Deployment),
		Project:           strings.TrimSpace(cfg.Project),
		Location:          strings.TrimSpace(cfg.Location),
		ModelResource:     strings.Trim(strings.TrimSpace(cfg.ModelResource), "/"),
		Headers:           cloneStringMap(cfg.Headers),
	}
	proxyResolver, err := netproxy.Compile(cfg.Proxy)
	if err != nil {
		return ResolvedUpstream{}, fmt.Errorf("upstream.proxy: %w", err)
	}
	resolved.Proxy = proxyResolver
	applyHostProviderDefaults(&resolved, parsed)
	if err := validatePresetSelection(resolved.ProviderPreset, resolved.ProtocolFamily); err != nil {
		return ResolvedUpstream{}, err
	}

	applyPresetDefaults(&resolved, parsed)
	inferDefaults(&resolved, parsed)

	if resolved.ProtocolFamily == "" {
		resolved.ProtocolFamily = ProtocolFamilyOpenAICompatible
	}
	if resolved.APIType == "" {
		resolved.APIType = defaultAPITypeForProtocolFamily(resolved.ProtocolFamily)
	}
	if err := validateAPISurface(resolved); err != nil {
		return ResolvedUpstream{}, err
	}
	if err := validateResolvedPreset(resolved); err != nil {
		return ResolvedUpstream{}, err
	}
	switch resolved.ProtocolFamily {
	case ProtocolFamilyOpenAICompatible:
		if resolved.RoutingProfile == "" {
			resolved.RoutingProfile = RoutingProfileOpenAIDefault
		}
		switch resolved.RoutingProfile {
		case RoutingProfileOpenAIDefault, RoutingProfileVLLMOpenAI:
			if err := validateOpenAIBasePath(resolved); err != nil {
				return ResolvedUpstream{}, err
			}
			if err := validateResolvedPreset(resolved); err != nil {
				return ResolvedUpstream{}, err
			}
			return resolved, nil
		case RoutingProfileAzureOpenAIV1:
			if resolved.APIVersion == "" {
				resolved.APIVersion = DefaultAzureAPIVersion
			}
			if err := validateOpenAIBasePath(resolved); err != nil {
				return ResolvedUpstream{}, err
			}
			if err := validateResolvedPreset(resolved); err != nil {
				return ResolvedUpstream{}, err
			}
			return resolved, nil
		case RoutingProfileAzureOpenAIDeploy:
			if resolved.APIVersion == "" {
				resolved.APIVersion = DefaultAzureAPIVersion
			}
			if resolved.Deployment == "" {
				resolved.Deployment = deploymentFromBasePath(parsed.Path)
			}
			if resolved.Deployment == "" {
				return ResolvedUpstream{}, fmt.Errorf("upstream.deployment is required for routing_profile=%q", resolved.RoutingProfile)
			}
			if err := validateResolvedPreset(resolved); err != nil {
				return ResolvedUpstream{}, err
			}
			return resolved, nil
		default:
			return ResolvedUpstream{}, fmt.Errorf("unsupported upstream.routing_profile %q", resolved.RoutingProfile)
		}
	case ProtocolFamilyAnthropicMessages:
		if resolved.RoutingProfile == "" {
			resolved.RoutingProfile = RoutingProfileAnthropicDefault
		}
		if resolved.RoutingProfile != RoutingProfileAnthropicDefault {
			return ResolvedUpstream{}, fmt.Errorf("unsupported upstream.routing_profile %q for protocol_family=%q", resolved.RoutingProfile, resolved.ProtocolFamily)
		}
		if resolved.APIVersion == "" {
			resolved.APIVersion = DefaultAnthropicAPIVersion
		}
		if err := validateResolvedPreset(resolved); err != nil {
			return ResolvedUpstream{}, err
		}
		return resolved, nil
	case ProtocolFamilyGoogleGenAI:
		if resolved.RoutingProfile == "" {
			resolved.RoutingProfile = RoutingProfileGoogleAIStudio
		}
		if resolved.RoutingProfile != RoutingProfileGoogleAIStudio {
			return ResolvedUpstream{}, fmt.Errorf("unsupported upstream.routing_profile %q for protocol_family=%q", resolved.RoutingProfile, resolved.ProtocolFamily)
		}
		if err := validateResolvedPreset(resolved); err != nil {
			return ResolvedUpstream{}, err
		}
		return resolved, nil
	case ProtocolFamilyVertexNative:
		if resolved.RoutingProfile == "" {
			resolved.RoutingProfile = RoutingProfileVertexExpress
		}
		switch resolved.RoutingProfile {
		case RoutingProfileVertexExpress:
			if resolved.ModelResource == "" {
				return ResolvedUpstream{}, fmt.Errorf("upstream.model_resource is required for routing_profile=%q", resolved.RoutingProfile)
			}
			if err := validateResolvedPreset(resolved); err != nil {
				return ResolvedUpstream{}, err
			}
			return resolved, nil
		case RoutingProfileVertexProject:
			if resolved.Project == "" {
				return ResolvedUpstream{}, fmt.Errorf("upstream.project is required for routing_profile=%q", resolved.RoutingProfile)
			}
			if resolved.Location == "" {
				return ResolvedUpstream{}, fmt.Errorf("upstream.location is required for routing_profile=%q", resolved.RoutingProfile)
			}
			if resolved.ModelResource == "" {
				return ResolvedUpstream{}, fmt.Errorf("upstream.model_resource is required for routing_profile=%q", resolved.RoutingProfile)
			}
			if err := validateResolvedPreset(resolved); err != nil {
				return ResolvedUpstream{}, err
			}
			return resolved, nil
		default:
			return ResolvedUpstream{}, fmt.Errorf("unsupported upstream.routing_profile %q for protocol_family=%q", resolved.RoutingProfile, resolved.ProtocolFamily)
		}
	default:
		return ResolvedUpstream{}, fmt.Errorf("unsupported upstream.protocol_family %q", resolved.ProtocolFamily)
	}
}

func validatePresetSelection(providerPreset string, protocolFamily string) error {
	if providerPreset == "" {
		return nil
	}
	spec, ok := providerPresetRegistry[providerPreset]
	if !ok {
		return fmt.Errorf("unsupported upstream.provider_preset %q", providerPreset)
	}
	if protocolFamily != "" && spec.ProtocolFamily != "" && protocolFamily != spec.ProtocolFamily {
		return fmt.Errorf("upstream.provider_preset=%q requires protocol_family=%q, got %q", providerPreset, spec.ProtocolFamily, protocolFamily)
	}
	return nil
}

func validateResolvedPreset(resolved ResolvedUpstream) error {
	if resolved.ProviderPreset == "" {
		return nil
	}
	spec, ok := providerPresetRegistry[resolved.ProviderPreset]
	if !ok {
		return fmt.Errorf("unsupported upstream.provider_preset %q", resolved.ProviderPreset)
	}
	if spec.ProtocolFamily != "" && resolved.ProtocolFamily != spec.ProtocolFamily {
		return fmt.Errorf("upstream.provider_preset=%q resolved to protocol_family=%q, got %q", resolved.ProviderPreset, spec.ProtocolFamily, resolved.ProtocolFamily)
	}
	if len(spec.AllowedProfiles) == 0 || resolved.RoutingProfile == "" {
		return nil
	}
	for _, profile := range spec.AllowedProfiles {
		if resolved.RoutingProfile == profile {
			return nil
		}
	}
	return fmt.Errorf("upstream.provider_preset=%q does not support routing_profile=%q", resolved.ProviderPreset, resolved.RoutingProfile)
}

func PresetSupportMatrix() map[string]ProviderPresetSpec {
	out := make(map[string]ProviderPresetSpec, len(providerPresetRegistry))
	for key, value := range providerPresetRegistry {
		out[key] = value
	}
	return out
}

// HTTPClient returns base (or a default client when base is nil) carrying this
// upstream's channel-level proxy policy. A disabled channel policy returns base
// unchanged, so the process-wide system policy still applies.
func (u ResolvedUpstream) HTTPClient(base *http.Client) *http.Client {
	return netproxy.ClientWith(base, u.Proxy)
}

func (u ResolvedUpstream) BuildURL(clientPath string) (string, error) {
	baseURL := u.BaseURL
	family := u.ProtocolFamily
	if protocol, err := protocolconvert.DetectFromPath(clientPath); err == nil {
		if endpoint := u.Endpoints[string(protocol)]; endpoint != "" {
			baseURL = endpoint
			family = protocolFamilyFor(string(protocol), u.ProtocolFamily)
		}
	}
	return u.buildURL(baseURL, clientPath, family)
}

// BuildURLForProtocol is BuildURL with an explicit upstream protocol. The
// forwarding path uses it after conversion, where the client path no longer
// names the target protocol.
func (u ResolvedUpstream) BuildURLForProtocol(protocol string, clientPath string) (string, error) {
	protocol = strings.TrimSpace(protocol)
	if u.delegateURLToCatalog(protocol, clientPath) {
		baseURL := u.BaseURL
		if endpoint := u.Endpoints[protocol]; endpoint != "" {
			baseURL = endpoint
		}
		resolved := pkgupstream.Resolved{
			Endpoints: map[xir.Protocol]string{xir.Protocol(protocol): baseURL},
		}
		return resolved.BuildURL(xir.Protocol(protocol), clientPath)
	}
	baseURL := u.BaseURL
	if endpoint := u.Endpoints[protocol]; endpoint != "" {
		baseURL = endpoint
	}
	return u.buildURL(baseURL, clientPath, protocolFamilyFor(protocol, u.ProtocolFamily))
}

func (u ResolvedUpstream) delegateURLToCatalog(protocol, clientPath string) bool {
	if u.ProtocolFamily != ProtocolFamilyOpenAICompatible {
		return false
	}
	switch u.RoutingProfile {
	case RoutingProfileAzureOpenAIV1, RoutingProfileAzureOpenAIDeploy,
		RoutingProfileVertexExpress, RoutingProfileVertexProject:
		return false
	}
	parsed := xir.Protocol(protocol)
	if !parsed.Valid() {
		return false
	}
	switch llm.NormalizeEndpoint(clientPath) {
	case "/tokenize", "/detokenize":
		return false
	}
	return true
}

func protocolFamilyFor(protocol, fallback string) string {
	switch protocol {
	case "messages":
		return ProtocolFamilyAnthropicMessages
	case "gemini", "generate_content":
		return ProtocolFamilyGoogleGenAI
	default:
		return fallback
	}
}

func (u ResolvedUpstream) buildURL(baseURL, clientPath, family string) (string, error) {
	target, err := url.Parse(baseURL)
	if err != nil {
		return "", err
	}
	clientURL, err := url.Parse(clientPath)
	if err != nil {
		return "", err
	}
	joinResolved := u
	joinResolved.ProtocolFamily = family
	target.Path = joinRequestPath(target, clientURL.Path, joinResolved)
	target.RawPath = target.Path
	if clientURL.RawQuery != "" {
		target.RawQuery = clientURL.RawQuery
	}
	if u.RoutingProfile == RoutingProfileAzureOpenAIV1 || u.RoutingProfile == RoutingProfileAzureOpenAIDeploy {
		q := target.Query()
		if u.APIVersion != "" && q.Get("api-version") == "" {
			q.Set("api-version", u.APIVersion)
		}
		target.RawQuery = q.Encode()
	}
	if u.RoutingProfile == RoutingProfileGoogleAIStudio && strings.Contains(target.Path, ":streamGenerateContent") {
		q := target.Query()
		if q.Get("alt") == "" {
			q.Set("alt", "sse")
		}
		target.RawQuery = q.Encode()
	}
	if (u.RoutingProfile == RoutingProfileVertexExpress || u.RoutingProfile == RoutingProfileVertexProject) && strings.Contains(target.Path, ":streamGenerateContent") {
		q := target.Query()
		if q.Get("alt") == "" {
			q.Set("alt", "sse")
		}
		target.RawQuery = q.Encode()
	}
	return target.String(), nil
}

func (u ResolvedUpstream) ApplyAuthHeaders(header http.Header) {
	if header == nil {
		return
	}
	spec := pkgupstream.AuthSpec{Mode: pkgupstream.AuthModeAPIKey}
	switch u.RoutingProfile {
	case RoutingProfileAzureOpenAIV1, RoutingProfileAzureOpenAIDeploy:
		spec.Header = "api-key"
	case RoutingProfileAnthropicDefault:
		spec.Header = "x-api-key"
	case RoutingProfileGoogleAIStudio, RoutingProfileVertexExpress:
		// Vertex Express is Google's API-key surface; project/location Vertex
		// keeps the default Bearer for an OAuth access token.
		spec.Header = "x-goog-api-key"
	default:
		spec.Header = "Authorization"
		spec.Scheme = "Bearer"
	}
	if u.APIKey == "" {
		spec.Mode = pkgupstream.AuthModeNone
	}
	resolved := pkgupstream.Resolved{Auth: spec, Headers: u.Headers}
	req := &http.Request{Header: header}
	_ = resolved.ApplyAuth(pkgupstream.Credential{APIKey: u.APIKey}, req)
	if u.RoutingProfile == RoutingProfileAnthropicDefault && u.APIVersion != "" && header.Get("anthropic-version") == "" {
		header.Set("anthropic-version", u.APIVersion)
	}
}

// ApplyOpenCodeHeaders applies OpenCode's client identity headers when this
// upstream is OpenCode's gateway. OpenCode's gateway refuses a chat, Responses
// or Messages request without x-opencode-session, and it routes and prompt
// caches by that id, so the header has to be derived per request rather than
// stored on the channel. The base URL and every per-protocol endpoint are
// checked, so a channel that overrides only some endpoints still gets them.
func (u ResolvedUpstream) ApplyOpenCodeHeaders(header http.Header, body []byte) {
	if header == nil {
		return
	}
	if pkgupstream.IsOpenCodeGateway(u.BaseURL) {
		pkgupstream.ApplyOpenCodeHeaders(header, u.BaseURL, body)
		return
	}
	for _, endpoint := range u.Endpoints {
		if pkgupstream.IsOpenCodeGateway(endpoint) {
			pkgupstream.ApplyOpenCodeHeaders(header, endpoint, body)
			return
		}
	}
}

// ApplyOpenCodeHeaders applies OpenCode's client identity headers when
// gatewayURL is one of OpenCode's gateway hosts. It is the package-level form
// for callers that hold a bare base URL (the provider probe) rather than a
// resolved upstream.
func ApplyOpenCodeHeaders(header http.Header, gatewayURL string, body []byte) {
	pkgupstream.ApplyOpenCodeHeaders(header, gatewayURL, body)
}

func (u ResolvedUpstream) ConnectivityCheckURL() (string, error) {
	switch u.ProtocolFamily {
	case ProtocolFamilyAnthropicMessages:
		return u.BuildURL(ConnectivityPathAnthropicModels)
	case ProtocolFamilyGoogleGenAI:
		return u.BuildURL(ConnectivityPathGoogleModels)
	case ProtocolFamilyVertexNative:
		return u.BuildURL(u.vertexConnectivityPath())
	default:
		return u.BuildURL(ConnectivityPathOpenAIModels)
	}
}

func (u ResolvedUpstream) ConnectivityCheckEndpoint() string {
	switch u.ProtocolFamily {
	case ProtocolFamilyAnthropicMessages:
		return ConnectivityPathAnthropicModels
	case ProtocolFamilyGoogleGenAI:
		return ConnectivityPathGoogleModels
	case ProtocolFamilyVertexNative:
		return u.vertexConnectivityPath()
	default:
		return ConnectivityPathOpenAIModels
	}
}

func (u ResolvedUpstream) vertexConnectivityPath() string {
	resourceBase := strings.Trim(u.ModelResource, "/")
	if resourceBase == "" {
		resourceBase = "publishers/google/models"
	}
	if u.RoutingProfile == RoutingProfileVertexProject {
		return "/v1/projects/" + u.Project + "/locations/" + u.Location + "/" + resourceBase
	}
	return "/v1/" + resourceBase
}

func (u ResolvedUpstream) ModelRoutingHint() string {
	switch u.ProtocolFamily {
	case ProtocolFamilyGoogleGenAI:
		return "model is selected in the request path; normalized endpoint /v1beta/models:generateContent maps to concrete /v1beta/models/{model}:generateContent"
	case ProtocolFamilyVertexNative:
		switch u.RoutingProfile {
		case RoutingProfileVertexExpress:
			return "model is selected in the request path under /v1/{model_resource}/{model}:generateContent"
		case RoutingProfileVertexProject:
			return "model is selected in the request path under /v1/projects/{project}/locations/{location}/{model_resource}/{model}:generateContent"
		default:
			return "model is selected in the request path for vertex-native requests"
		}
	case ProtocolFamilyAnthropicMessages:
		return "model stays in the request body as messages.model"
	default:
		switch u.RoutingProfile {
		case RoutingProfileAzureOpenAIDeploy:
			return "model is selected by deployment in the request path; client body model is not used for upstream routing"
		default:
			return "model stays in the request body"
		}
	}
}

func (u ResolvedUpstream) StartupDiagnostics() (StartupDiagnostics, error) {
	connectivityURL, err := u.ConnectivityCheckURL()
	if err != nil {
		return StartupDiagnostics{}, err
	}
	return StartupDiagnostics{
		ConnectivityEndpoint: u.ConnectivityCheckEndpoint(),
		ConnectivityURL:      connectivityURL,
		ModelRoutingHint:     u.ModelRoutingHint(),
	}, nil
}

func (u ResolvedUpstream) Capability(name string) (bool, bool) {
	switch normalizeSlug(name) {
	case CapabilityResponses:
		return capabilityValue(u.Capabilities.Responses)
	case CapabilityChatCompletions:
		return capabilityValue(u.Capabilities.ChatCompletions)
	case CapabilityToolCalling:
		return capabilityValue(u.Capabilities.ToolCalling)
	case CapabilityEmbeddings:
		return capabilityValue(u.Capabilities.Embeddings)
	case CapabilityModels:
		return capabilityValue(u.Capabilities.Models)
	case CapabilityTokenize:
		return capabilityValue(u.Capabilities.Tokenize)
	case CapabilityMessages:
		return capabilityValue(u.Capabilities.Messages)
	case CapabilityGenerateContent:
		return capabilityValue(u.Capabilities.GenerateContent)
	default:
		return false, false
	}
}

func (u ResolvedUpstream) SupportsChatCompletionsAPI() bool {
	enabled, configured := u.Capability(CapabilityChatCompletions)
	if configured && !enabled {
		return false
	}
	if u.APIType == APITypeChatCompletions {
		return true
	}
	return configured && enabled
}

// SupportsResponsesAPI reports whether the target serves the Responses API
// natively (its own `/v1/responses`), without the local Responses runtime's Chat
// Completions translation.
//
// Native support has to be declared explicitly. Three declarations count:
//
//  1. `capabilities.responses: false` always wins: the operator has said the
//     channel does not serve Responses at all.
//  2. an `api_type` of `responses` / `responses_native` names the Responses API
//     as the channel's own surface.
//  3. `capabilities.responses: true` on a channel that cannot serve Chat
//     Completions at all. Such a channel has no Chat Completions backend, so the
//     local Responses runtime cannot translate for it; the declared Responses
//     capability is the only way it can answer `/v1/responses`, so it must mean
//     the native API.
//
// A bare channel-level `capabilities.responses: true` on a channel that still
// serves Chat Completions is NOT proof of native support. Chat Completions
// channels commonly advertise both flags so that the Responses entrypoint can be
// answered through the local runtime, and treating that flag as native made the
// proxy forward a raw Responses request to an upstream whose `/v1/responses` is
// either absent or not mounted for the requested model (the NVIDIA NIM
// incident). Such a channel serves `/v1/responses` only through the local
// runtime, unless the operator opts in per model with the tri-state
// `channel_models.supports_responses` override - which
// SupportsResponsesAPIForModel honours - or the channel's api_type is
// responses/responses_native. Raw pass-through eligibility uses
// SupportsNativeResponsesPath, so this predicate is what keeps a chat-completions
// channel from being selected for a pass-through it cannot honour.
func (u ResolvedUpstream) SupportsResponsesAPI() bool {
	enabled, configured := u.Capability(CapabilityResponses)
	if configured && !enabled {
		return false
	}
	if isResponsesAPIType(u.APIType) {
		return true
	}
	return configured && enabled && !u.SupportsChatCompletionsAPI()
}

func (u ResolvedUpstream) SupportsToolCalling() bool {
	enabled, configured := u.Capability(CapabilityToolCalling)
	if configured {
		return enabled
	}
	return true
}

// ModelCapability reports the per-model override declared for the named
// capability. The second return value is false when the model has no override,
// in which case callers must fall back to the target-level capability.
func (u ResolvedUpstream) ModelCapability(model string, name string) (bool, bool) {
	if len(u.ModelCapabilities) == 0 {
		return false, false
	}
	caps, ok := u.ModelCapabilities[strings.ToLower(strings.TrimSpace(model))]
	if !ok {
		return false, false
	}
	switch normalizeSlug(name) {
	case CapabilityResponses:
		return capabilityValue(caps.Responses)
	case CapabilityChatCompletions:
		return capabilityValue(caps.ChatCompletions)
	case CapabilityToolCalling:
		return capabilityValue(caps.ToolCalling)
	case CapabilityEmbeddings:
		return capabilityValue(caps.Embeddings)
	case CapabilityModels:
		return capabilityValue(caps.Models)
	case CapabilityTokenize:
		return capabilityValue(caps.Tokenize)
	case CapabilityMessages:
		return capabilityValue(caps.Messages)
	case CapabilityGenerateContent:
		return capabilityValue(caps.GenerateContent)
	default:
		return false, false
	}
}

// SupportsResponsesAPIForModel resolves native Responses support for one model,
// preferring the per-model override over the target-level capability.
//
// The tri-state `channel_models.supports_responses` value is the operator's
// explicit per-model declaration: true opts a model into native pass-through even
// on a Chat Completions channel, false keeps it on the local runtime even on a
// Responses channel. A model with no declared value falls back to
// SupportsResponsesAPI, which never infers native support from a channel-level
// capability alone.
func (u ResolvedUpstream) SupportsResponsesAPIForModel(model string) bool {
	if enabled, configured := u.ModelCapability(model, CapabilityResponses); configured {
		return enabled
	}
	return u.SupportsResponsesAPI()
}

// SupportsChatCompletionsAPIForModel resolves Chat Completions support for one
// model, preferring the per-model override over the target-level capability.
func (u ResolvedUpstream) SupportsChatCompletionsAPIForModel(model string) bool {
	if enabled, configured := u.ModelCapability(model, CapabilityChatCompletions); configured {
		return enabled
	}
	return u.SupportsChatCompletionsAPI()
}

// SupportsToolCallingForModel resolves tool-calling support for one model,
// preferring the per-model override over the target-level capability.
func (u ResolvedUpstream) SupportsToolCallingForModel(model string) bool {
	if enabled, configured := u.ModelCapability(model, CapabilityToolCalling); configured {
		return enabled
	}
	return u.SupportsToolCalling()
}

// SupportsTokenize reports whether the target serves the tokenize/detokenize surface.
//
// `/tokenize` and `/v1/detokenize` are extras an OpenAI-compatible upstream may or may not
// expose, and unlike Chat Completions there is no `api_type` that implies them, so an
// undeclared capability keeps the historical behaviour of forwarding them: only an explicit
// `false` takes the target out of the candidate set. The capability was declared, probed,
// stored and shown in the monitor without ever reaching the routing decision, so
// `capabilities.tokenize: false` was silently ignored and the request landed on an upstream
// the operator had said does not have the endpoint.
func (u ResolvedUpstream) SupportsTokenize() bool {
	enabled, configured := u.Capability(CapabilityTokenize)
	return !configured || enabled
}

// SupportsTokenizeForModel resolves tokenize support for one model, preferring the
// per-model override over the target-level capability.
func (u ResolvedUpstream) SupportsTokenizeForModel(model string) bool {
	if enabled, configured := u.ModelCapability(model, CapabilityTokenize); configured {
		return enabled
	}
	return u.SupportsTokenize()
}

// SupportsEndpointForModel reports whether the target can serve one API surface
// for a specific model.
//
// The Responses path is served either natively or, when the target is a Chat
// Completions backend, through the local Responses execution mode. Which of the
// two applies for a given model is decided by the per-request routing decision,
// not here; this method only answers whether the model can be served at all.
func (u ResolvedUpstream) SupportsEndpointForModel(endpoint string, model string) bool {
	switch llm.NormalizeEndpoint(endpoint) {
	case "/v1/chat/completions":
		return u.SupportsChatCompletionsAPIForModel(model)
	case "/v1/responses":
		return u.SupportsResponsesAPIForModel(model) || u.SupportsChatCompletionsAPIForModel(model)
	case "/tokenize", "/detokenize":
		return u.SupportsTokenizeForModel(model)
	default:
		return true
	}
}

// SupportsMessagesAPI reports whether this upstream serves the Anthropic
// Messages surface. The protocol family is the channel default; an explicit
// capability can add or remove it for a per-model multi-protocol channel.
func (u ResolvedUpstream) SupportsMessagesAPI() bool {
	if u.ProtocolFamily == ProtocolFamilyAnthropicMessages {
		enabled, configured := u.Capability(CapabilityMessages)
		return !configured || enabled
	}
	enabled, configured := u.Capability(CapabilityMessages)
	return configured && enabled
}

// SupportsMessagesAPIForModel resolves Messages support for one model.
func (u ResolvedUpstream) SupportsMessagesAPIForModel(model string) bool {
	if enabled, configured := u.ModelCapability(model, CapabilityMessages); configured {
		return enabled
	}
	return u.SupportsMessagesAPI()
}

// SupportsGenerateContentAPI reports whether this upstream serves the Gemini
// generateContent surface.
func (u ResolvedUpstream) SupportsGenerateContentAPI() bool {
	if u.ProtocolFamily == ProtocolFamilyGoogleGenAI || u.ProtocolFamily == ProtocolFamilyVertexNative {
		enabled, configured := u.Capability(CapabilityGenerateContent)
		return !configured || enabled
	}
	enabled, configured := u.Capability(CapabilityGenerateContent)
	return configured && enabled
}

// SupportsGenerateContentAPIForModel resolves Gemini support for one model.
func (u ResolvedUpstream) SupportsGenerateContentAPIForModel(model string) bool {
	if enabled, configured := u.ModelCapability(model, CapabilityGenerateContent); configured {
		return enabled
	}
	return u.SupportsGenerateContentAPI()
}

// ProtocolCapabilitiesForModel derives the native wire protocols this
// upstream serves for one model, in the vocabulary pkg/protocolconvert's
// Plan consumes. Anthropic channels serve Messages, Google/Vertex channels
// serve Gemini, and OpenAI-compatible channels serve Chat Completions
// and/or Responses exactly as SupportsChatCompletionsAPIForModel /
// SupportsResponsesAPIForModel declare (per-model supports_* overrides win
// over the channel api_type/capabilities). Serving /v1/responses through the
// local Responses runtime is deliberately not reported here: it is a
// translation already, owned by internal/responses, and reporting it as a
// native Responses capability would make Plan pass a raw Responses request
// to an upstream that cannot honour it.
func (u ResolvedUpstream) ProtocolCapabilitiesForModel(model string) protocolconvert.Capabilities {
	switch u.ProtocolFamily {
	case ProtocolFamilyAnthropicMessages:
		return protocolconvert.Capabilities{Messages: true}
	case ProtocolFamilyGoogleGenAI, ProtocolFamilyVertexNative:
		return protocolconvert.Capabilities{Gemini: true}
	default:
		return protocolconvert.Capabilities{
			ChatCompletions: u.SupportsChatCompletionsAPIForModel(model),
			Responses:       u.SupportsResponsesAPIForModel(model),
			Messages:        u.SupportsMessagesAPIForModel(model),
			Gemini:          u.SupportsGenerateContentAPIForModel(model),
		}
	}
}

func applyPresetDefaults(resolved *ResolvedUpstream, parsed *url.URL) {
	spec, ok := providerPresetRegistry[resolved.ProviderPreset]
	if !ok {
		return
	}
	// The catalog's static headers (OpenCode's client identity, for example)
	// apply to every request; the channel's own headers win on a conflict.
	if preset, ok := pkgupstream.LookupPreset(resolved.ProviderPreset); ok && len(preset.Headers) > 0 {
		if resolved.Headers == nil {
			resolved.Headers = make(map[string]string, len(preset.Headers))
		}
		for name, value := range preset.Headers {
			if _, exists := resolved.Headers[name]; !exists {
				resolved.Headers[name] = value
			}
		}
	}
	if resolved.ProtocolFamily == "" {
		resolved.ProtocolFamily = spec.ProtocolFamily
	}
	if resolved.RoutingProfile != "" {
		return
	}
	switch resolved.ProviderPreset {
	case "azure", "azure_openai":
		if resolved.Deployment != "" || strings.Contains(strings.ToLower(parsed.Path), "/deployments/") {
			resolved.RoutingProfile = RoutingProfileAzureOpenAIDeploy
		} else {
			resolved.RoutingProfile = RoutingProfileAzureOpenAIV1
		}
	case "vertex":
		if strings.EqualFold(parsed.Host, "aiplatform.googleapis.com") {
			resolved.RoutingProfile = RoutingProfileVertexExpress
		} else {
			resolved.RoutingProfile = RoutingProfileVertexProject
		}
	default:
		resolved.RoutingProfile = spec.RoutingProfile
	}
}

func applyHostProviderDefaults(resolved *ResolvedUpstream, parsed *url.URL) {
	if resolved == nil || parsed == nil {
		return
	}
	if !isDeepSeekAPIHost(parsed.Host) {
		return
	}
	switch resolved.ProviderPreset {
	case "", "openai":
		resolved.ProviderPreset = "deepseek"
	}
}

func inferDefaults(resolved *ResolvedUpstream, parsed *url.URL) {
	host := strings.ToLower(parsed.Host)
	basePath := strings.ToLower(parsed.Path)
	if resolved.RoutingProfile != "" {
		return
	}
	if resolved.ProtocolFamily == "" {
		switch {
		case strings.Contains(host, "anthropic.com"), strings.Contains(host, "claude"):
			resolved.ProtocolFamily = ProtocolFamilyAnthropicMessages
		case strings.Contains(host, "aiplatform.googleapis.com"):
			resolved.ProtocolFamily = ProtocolFamilyVertexNative
		case strings.Contains(host, "generativelanguage.googleapis.com"), strings.Contains(host, "googleapis.com"):
			resolved.ProtocolFamily = ProtocolFamilyGoogleGenAI
		default:
			resolved.ProtocolFamily = ProtocolFamilyOpenAICompatible
		}
	}
	if resolved.ProtocolFamily == ProtocolFamilyAnthropicMessages {
		resolved.RoutingProfile = RoutingProfileAnthropicDefault
		return
	}
	if resolved.ProtocolFamily == ProtocolFamilyGoogleGenAI {
		resolved.RoutingProfile = RoutingProfileGoogleAIStudio
		return
	}
	if resolved.ProtocolFamily == ProtocolFamilyVertexNative {
		if host == "aiplatform.googleapis.com" {
			resolved.RoutingProfile = RoutingProfileVertexExpress
		} else {
			resolved.RoutingProfile = RoutingProfileVertexProject
		}
		return
	}
	switch {
	case strings.Contains(host, "azure.com"), strings.Contains(host, "azure.net"), strings.Contains(basePath, "/openai/"):
		if resolved.Deployment != "" || strings.Contains(basePath, "/deployments/") {
			resolved.RoutingProfile = RoutingProfileAzureOpenAIDeploy
		} else {
			resolved.RoutingProfile = RoutingProfileAzureOpenAIV1
		}
	case strings.Contains(host, "vllm"):
		resolved.RoutingProfile = RoutingProfileVLLMOpenAI
	default:
		resolved.RoutingProfile = RoutingProfileOpenAIDefault
	}
}

func cloneStringMap(input map[string]string) map[string]string {
	if len(input) == 0 {
		return nil
	}
	out := make(map[string]string, len(input))
	for key, value := range input {
		out[key] = value
	}
	return out
}

// normalizeModelCapabilities lowercases and trims the per-model capability keys
// so lookups by client-facing model name or alias are case-insensitive.
func normalizeEndpoints(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for key, value := range in {
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		if key != "" && value != "" {
			out[key] = value
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeModelCapabilities(input map[string]config.UpstreamCapabilitiesConfig) map[string]config.UpstreamCapabilitiesConfig {
	if len(input) == 0 {
		return nil
	}
	out := make(map[string]config.UpstreamCapabilitiesConfig, len(input))
	for key, value := range input {
		normalized := strings.ToLower(strings.TrimSpace(key))
		if normalized == "" {
			continue
		}
		out[normalized] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func capabilityValue(value *bool) (bool, bool) {
	if value == nil {
		return false, false
	}
	return *value, true
}

// SupportsProtocolFamily reports whether an upstream of this protocol family can serve an
// endpoint that belongs to the endpoint's provider.
//
// It is the family half of the routing rule, and it is deliberately shared: the forwarding hot
// path and the Monitor's routing inspector must agree on which surfaces a channel can serve, or
// the inspector answers a different question than the one the proxy acts on. The family is
// authoritative because the proxy does not translate between protocol families, with the two
// documented exceptions the endpoint check keeps: `/v1/models` is answered for every family,
// and `/v1/responses` may be served by an OpenAI-compatible Chat Completions backend through
// the local runtime.
func SupportsProtocolFamily(protocolFamily string, provider string, endpoint string) bool {
	switch protocolFamily {
	case ProtocolFamilyAnthropicMessages:
		return provider == llm.ProviderAnthropic || endpoint == "/v1/models"
	case ProtocolFamilyGoogleGenAI:
		return provider == llm.ProviderGoogleGenAI
	case ProtocolFamilyVertexNative:
		return provider == llm.ProviderVertexNative
	case ProtocolFamilyOpenAICompatible, "":
		return llm.IsOpenAICompatibleProvider(provider)
	default:
		return false
	}
}

// SupportsRawPath reports whether this upstream can serve rawPath for the named model: the
// protocol family has to match the endpoint, the API surface has to be able to serve it (per
// model, so a model that declares one surface is not selected for the other) and an adapter has
// to exist for the endpoint.
//
// It is the whole structural half of the forwarding path's eligibility rule, kept here so that
// the inspector and the hot path cannot drift apart.
// SupportsNativeResponsesPath reports whether the upstream serves `/v1/responses` with its own
// Responses API, without the local Responses runtime's Chat Completions translation.
//
// SupportsRawPath cannot answer this on its own: `/v1/responses` is the one endpoint an
// OpenAI-compatible Chat Completions channel can also serve, through the local runtime, so
// SupportsEndpointForModel accepts it for chat-only channels. The router's dry-run Explain
// derives that local candidate (`responses_server`) from the Chat Completions capability, which
// means a channel-level "can serve Responses" flag has to report the native surface only, or
// every Chat Completions channel is offered a `proxy_pass` candidate it cannot honour.
func (u ResolvedUpstream) SupportsNativeResponsesPath(model string) bool {
	return u.SupportsResponsesAPIForModel(model) && u.SupportsRawPath("/v1/responses", model)
}

func (u ResolvedUpstream) SupportsRawPath(rawPath string, model string) bool {
	semantics := llm.ClassifyPath(rawPath, "")
	if !SupportsProtocolFamily(u.ProtocolFamily, semantics.Provider, semantics.Endpoint) &&
		!u.supportsProtocolFamilyForModel(semantics.Provider, semantics.Endpoint, model) {
		return false
	}
	if !u.SupportsEndpointForModel(semantics.Endpoint, model) {
		return false
	}
	_, err := llm.AdapterFor(semantics.Provider, semantics.Endpoint)
	return err == nil
}

func (u ResolvedUpstream) supportsProtocolFamilyForModel(provider, endpoint, model string) bool {
	switch endpoint {
	case "/v1/messages":
		return u.SupportsMessagesAPIForModel(model) && provider == llm.ProviderAnthropic
	case "/v1beta/models:generateContent", "/v1beta/models:streamGenerateContent",
		"/v1/publishers/models:generateContent", "/v1/publishers/models:streamGenerateContent":
		return u.SupportsGenerateContentAPIForModel(model)
	default:
		return false
	}
}

func defaultAPITypeForProtocolFamily(protocolFamily string) string {
	switch protocolFamily {
	case ProtocolFamilyAnthropicMessages:
		return APITypeMessages
	case ProtocolFamilyGoogleGenAI, ProtocolFamilyVertexNative:
		return APITypeGemini
	default:
		return APITypeChatCompletions
	}
}

func validateAPISurface(resolved ResolvedUpstream) error {
	switch resolved.APIType {
	case APITypeChatCompletions, APITypeResponses, APITypeResponsesNative, APITypeMessages, APITypeGemini:
	default:
		return fmt.Errorf("unsupported upstream.api_type %q", resolved.APIType)
	}
	switch resolved.Mode {
	case "", APIModeProxy, APIModeRecordOnly, APIModeServer, APIModeResponsesServer:
	default:
		return fmt.Errorf("unsupported upstream.mode %q", resolved.Mode)
	}
	switch resolved.ProtocolFamily {
	case ProtocolFamilyAnthropicMessages:
		if resolved.APIType != APITypeMessages {
			return fmt.Errorf("upstream.api_type=%q is incompatible with protocol_family=%q", resolved.APIType, resolved.ProtocolFamily)
		}
	case ProtocolFamilyGoogleGenAI, ProtocolFamilyVertexNative:
		if resolved.APIType != APITypeGemini {
			return fmt.Errorf("upstream.api_type=%q is incompatible with protocol_family=%q", resolved.APIType, resolved.ProtocolFamily)
		}
	}
	return nil
}

func isResponsesAPIType(apiType string) bool {
	return apiType == APITypeResponses || apiType == APITypeResponsesNative
}

func validateOpenAIBasePath(resolved ResolvedUpstream) error {
	parsed, err := url.Parse(resolved.BaseURL)
	if err != nil {
		return fmt.Errorf("invalid upstream.base_url: %w", err)
	}
	// DeepSeek documents its OpenAI-compatible Responses API with the origin as
	// the base URL. Its endpoints live at /responses and /models rather than
	// requiring a /v1 prefix, so the normal OpenAI base-path guard does not
	// apply to the explicit DeepSeek preset.
	if cleanURLPath(parsed.Path) == "/" && resolved.ProviderPreset != "deepseek" {
		return fmt.Errorf("upstream.base_url must include the upstream API path prefix for protocol_family=%q (examples: /v1, /api/v1, /openai, /openai/v1)", resolved.ProtocolFamily)
	}
	return nil
}

func isDeepSeekAPIHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return false
	}
	if withoutPort, _, found := strings.Cut(host, ":"); found {
		host = withoutPort
	}
	return host == "api.deepseek.com"
}

func joinRequestPath(target *url.URL, clientPath string, resolved ResolvedUpstream) string {
	basePath := cleanURLPath("/")
	if target != nil {
		basePath = cleanURLPath(target.Path)
	}
	reqPath := cleanURLPath(clientPath)
	if reqPath == "/" {
		return basePath
	}
	if resolved.RoutingProfile == RoutingProfileVertexExpress || resolved.RoutingProfile == RoutingProfileVertexProject {
		return joinVertexRequestPath(reqPath, resolved)
	}
	if resolved.ProtocolFamily == ProtocolFamilyOpenAICompatible {
		switch llm.NormalizeEndpoint(reqPath) {
		case "/tokenize", "/detokenize":
			return llm.NormalizeEndpoint(reqPath)
		}
	}
	if resolved.RoutingProfile == RoutingProfileAzureOpenAIDeploy {
		if resolved.Deployment != "" {
			return "/openai/deployments/" + resolved.Deployment + stripOpenAIVersionPrefix(reqPath)
		}
		if strings.Contains(basePath, "/deployments/") {
			return basePath + stripOpenAIVersionPrefix(reqPath)
		}
	}
	if resolved.ProtocolFamily == ProtocolFamilyGoogleGenAI {
		return joinGoogleRequestPath(basePath, reqPath)
	}
	if resolved.ProtocolFamily == ProtocolFamilyOpenAICompatible {
		trimmedReqPath := stripOpenAIVersionPrefix(reqPath)
		if resolved.RoutingProfile == RoutingProfileVLLMOpenAI {
			switch llm.NormalizeEndpoint(trimmedReqPath) {
			case "/tokenize", "/detokenize":
				return llm.NormalizeEndpoint(trimmedReqPath)
			}
		}
		if llm.NormalizeEndpoint(basePath) == llm.NormalizeEndpoint(reqPath) {
			return basePath
		}
		joined := path.Join(basePath, trimmedReqPath)
		if !strings.HasPrefix(joined, "/") {
			joined = "/" + joined
		}
		return joined
	}

	trimmedReqPath := reqPath
	switch {
	case strings.HasSuffix(basePath, "/v1") && strings.HasPrefix(reqPath, "/v1/"):
		trimmedReqPath = strings.TrimPrefix(reqPath, "/v1")
	case llm.NormalizeEndpoint(basePath) == llm.NormalizeEndpoint(reqPath):
		return basePath
	}

	joined := path.Join(basePath, trimmedReqPath)
	if !strings.HasPrefix(joined, "/") {
		joined = "/" + joined
	}
	return joined
}

func joinVertexRequestPath(reqPath string, resolved ResolvedUpstream) string {
	resourceBase := resolved.ModelResource
	if resourceBase == "" {
		resourceBase = "publishers/google/models"
	}
	resourceBase = strings.Trim(resourceBase, "/")
	resourceRoot := "/" + resourceBase
	if resolved.RoutingProfile == RoutingProfileVertexProject {
		resourceRoot = "/projects/" + resolved.Project + "/locations/" + resolved.Location + resourceRoot
	}
	if strings.HasPrefix(reqPath, "/v1"+resourceRoot) {
		return reqPath
	}
	// A protocol-converted request uses the compact surface
	// /v1/publishers/models/{model}:{action}; the real resource root (publisher,
	// project and location) is supplied here. Joining the model suffix onto
	// resourceRoot must not repeat its trailing "/models".
	switch llm.NormalizeEndpoint(reqPath) {
	case "/v1/publishers/models:generateContent", "/v1/publishers/models:streamGenerateContent",
		"/v1beta/models:generateContent", "/v1beta/models:streamGenerateContent":
		action := "generateContent"
		if strings.HasSuffix(reqPath, ":streamGenerateContent") {
			action = "streamGenerateContent"
		}
		model := vertexModelFromShortPath(reqPath)
		if model == "" {
			return reqPath
		}
		return "/v1" + resourceRoot + "/" + model + ":" + action
	case "/v1/publishers/models", "/v1beta/models":
		return "/v1" + resourceRoot
	default:
		return path.Join("/v1", resourceRoot, strings.TrimPrefix(reqPath, "/v1/"))
	}
}

// vertexModelFromShortPath extracts the model from
// /v1/publishers/models/{model}:{action}. The model name is validated before it
// is placed in a path, so the last colon always starts the action suffix.
func vertexModelFromShortPath(reqPath string) string {
	const marker = "/models/"
	idx := strings.Index(reqPath, marker)
	if idx < 0 {
		return ""
	}
	rest := reqPath[idx+len(marker):]
	if colon := strings.LastIndex(rest, ":"); colon >= 0 {
		rest = rest[:colon]
	}
	return strings.TrimSpace(rest)
}

// joinGoogleRequestPath folds a version segment that is already part of the
// endpoint base. The Google preset endpoint is .../v1beta while clients call
// /v1beta/models/..., so a plain path.Join produced /v1beta/v1beta/models/....
// The rule mirrors pkg/upstream's catalog join: drop the client's leading
// version only when the base ends with it or already carries a version.
func joinGoogleRequestPath(basePath, reqPath string) string {
	clientSegments := splitVersionPath(reqPath)
	baseSegments := splitVersionPath(basePath)
	if len(clientSegments) > 1 && isVersionPathSegment(clientSegments[0]) {
		baseLast := ""
		if len(baseSegments) > 0 {
			baseLast = baseSegments[len(baseSegments)-1]
		}
		if baseLast == clientSegments[0] || hasVersionPathSegment(baseSegments) {
			reqPath = "/" + strings.Join(clientSegments[1:], "/")
		}
	}
	return path.Join(basePath, reqPath)
}

func splitVersionPath(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, "/")
	out := parts[:0]
	for _, part := range parts {
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func hasVersionPathSegment(segments []string) bool {
	for _, segment := range segments {
		if isVersionPathSegment(segment) {
			return true
		}
	}
	return false
}

func isVersionPathSegment(segment string) bool {
	if len(segment) < 2 || segment[0] != 'v' {
		return false
	}
	i := 1
	for i < len(segment) && segment[i] >= '0' && segment[i] <= '9' {
		i++
	}
	if i == 1 {
		return false
	}
	rest := segment[i:]
	switch {
	case rest == "":
		return true
	case strings.HasPrefix(rest, "alpha"):
		rest = rest[len("alpha"):]
	case strings.HasPrefix(rest, "beta"):
		rest = rest[len("beta"):]
	}
	if rest == "" {
		return true
	}
	for _, ch := range rest {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

func deploymentFromBasePath(basePath string) string {
	parts := strings.Split(cleanURLPath(basePath), "/")
	for idx := range parts {
		if parts[idx] == "deployments" && idx+1 < len(parts) {
			return parts[idx+1]
		}
	}
	return ""
}

func stripOpenAIVersionPrefix(reqPath string) string {
	if strings.HasPrefix(reqPath, "/v1/") {
		return strings.TrimPrefix(reqPath, "/v1")
	}
	return reqPath
}

func normalizeSlug(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	value = strings.ReplaceAll(value, "-", "_")
	value = strings.ReplaceAll(value, " ", "_")
	return value
}

func cleanURLPath(raw string) string {
	if raw == "" {
		return "/"
	}
	clean := path.Clean(raw)
	if clean == "." {
		return "/"
	}
	if !strings.HasPrefix(clean, "/") {
		return "/" + clean
	}
	return clean
}
