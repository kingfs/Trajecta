package upstream

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/netproxy"
)

func TestResolveProviderPresets(t *testing.T) {
	tests := []struct {
		name        string
		cfg         config.UpstreamConfig
		wantProfile string
		wantFamily  string
		wantVersion string
		wantDeploy  string
	}{
		{
			name: "openai_preset_defaults",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://api.openai.com/v1",
				ProviderPreset: "openai",
			},
			wantFamily:  ProtocolFamilyOpenAICompatible,
			wantProfile: RoutingProfileOpenAIDefault,
		},
		{
			name: "openrouter_preset_defaults",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://openrouter.ai/api/v1",
				ProviderPreset: "openrouter",
			},
			wantFamily:  ProtocolFamilyOpenAICompatible,
			wantProfile: RoutingProfileOpenAIDefault,
		},
		{
			name: "fireworks_preset_defaults",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://api.fireworks.ai/inference/v1",
				ProviderPreset: "fireworks",
			},
			wantFamily:  ProtocolFamilyOpenAICompatible,
			wantProfile: RoutingProfileOpenAIDefault,
		},
		{
			name: "together_preset_defaults",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://api.together.ai/v1",
				ProviderPreset: "together",
			},
			wantFamily:  ProtocolFamilyOpenAICompatible,
			wantProfile: RoutingProfileOpenAIDefault,
		},
		{
			name: "groq_preset_defaults",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://api.groq.com/openai/v1",
				ProviderPreset: "groq",
			},
			wantFamily:  ProtocolFamilyOpenAICompatible,
			wantProfile: RoutingProfileOpenAIDefault,
		},
		{
			name: "xai_preset_defaults",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://api.x.ai/v1",
				ProviderPreset: "xai",
			},
			wantFamily:  ProtocolFamilyOpenAICompatible,
			wantProfile: RoutingProfileOpenAIDefault,
		},
		{
			name: "github_models_preset_defaults",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://models.inference.ai.azure.com/v1",
				ProviderPreset: "github_models",
			},
			wantFamily:  ProtocolFamilyOpenAICompatible,
			wantProfile: RoutingProfileOpenAIDefault,
		},
		{
			name: "azure_v1_preset_defaults",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://demo-resource.openai.azure.com/openai/v1",
				ProviderPreset: "azure",
			},
			wantFamily:  ProtocolFamilyOpenAICompatible,
			wantProfile: RoutingProfileAzureOpenAIV1,
			wantVersion: DefaultAzureAPIVersion,
		},
		{
			name: "azure_deployment_inferred",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://demo-resource.openai.azure.com/openai/deployments/gpt-4o-mini",
				ProviderPreset: "azure",
			},
			wantFamily:  ProtocolFamilyOpenAICompatible,
			wantProfile: RoutingProfileAzureOpenAIDeploy,
			wantVersion: DefaultAzureAPIVersion,
			wantDeploy:  "gpt-4o-mini",
		},
		{
			name: "vllm_preset_defaults",
			cfg: config.UpstreamConfig{
				BaseURL:        "http://vllm.local:8000/v1",
				ProviderPreset: "vllm",
			},
			wantFamily:  ProtocolFamilyOpenAICompatible,
			wantProfile: RoutingProfileVLLMOpenAI,
		},
		{
			name: "anthropic_preset_defaults",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://api.anthropic.com",
				ProviderPreset: "anthropic",
			},
			wantFamily:  ProtocolFamilyAnthropicMessages,
			wantProfile: RoutingProfileAnthropicDefault,
			wantVersion: DefaultAnthropicAPIVersion,
		},
		{
			name: "google_genai_preset_defaults",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://generativelanguage.googleapis.com",
				ProviderPreset: "google_genai",
			},
			wantFamily:  ProtocolFamilyGoogleGenAI,
			wantProfile: RoutingProfileGoogleAIStudio,
		},
		{
			name: "vertex_preset_express_defaults",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://aiplatform.googleapis.com",
				ProviderPreset: "vertex",
				ModelResource:  "publishers/google/models",
			},
			wantFamily:  ProtocolFamilyVertexNative,
			wantProfile: RoutingProfileVertexExpress,
		},
		{
			name: "vertex_preset_project_location_inferred",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://us-central1-aiplatform.googleapis.com",
				ProviderPreset: "vertex",
				Project:        "demo-project",
				Location:       "us-central1",
				ModelResource:  "publishers/google/models",
			},
			wantFamily:  ProtocolFamilyVertexNative,
			wantProfile: RoutingProfileVertexProject,
		},
		{
			name: "vertex_express_defaults",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://aiplatform.googleapis.com",
				ProtocolFamily: ProtocolFamilyVertexNative,
				RoutingProfile: RoutingProfileVertexExpress,
				ModelResource:  "publishers/google/models",
			},
			wantFamily:  ProtocolFamilyVertexNative,
			wantProfile: RoutingProfileVertexExpress,
		},
		{
			name: "vertex_project_location_inferred",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://us-central1-aiplatform.googleapis.com",
				ProtocolFamily: ProtocolFamilyVertexNative,
				Project:        "demo-project",
				Location:       "us-central1",
				ModelResource:  "publishers/google/models",
			},
			wantFamily:  ProtocolFamilyVertexNative,
			wantProfile: RoutingProfileVertexProject,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resolved, err := Resolve(tt.cfg)
			if err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}
			if resolved.ProtocolFamily != tt.wantFamily {
				t.Fatalf("ProtocolFamily = %q, want %q", resolved.ProtocolFamily, tt.wantFamily)
			}
			if resolved.RoutingProfile != tt.wantProfile {
				t.Fatalf("RoutingProfile = %q, want %q", resolved.RoutingProfile, tt.wantProfile)
			}
			if resolved.APIVersion != tt.wantVersion {
				t.Fatalf("APIVersion = %q, want %q", resolved.APIVersion, tt.wantVersion)
			}
			if resolved.Deployment != tt.wantDeploy {
				t.Fatalf("Deployment = %q, want %q", resolved.Deployment, tt.wantDeploy)
			}
		})
	}
}

func TestResolveKeepsAPISurface(t *testing.T) {
	responsesEnabled := true
	chatDisabled := false
	toolCallingDisabled := false

	resolved, err := Resolve(config.UpstreamConfig{
		BaseURL: "https://api.openai.com/v1",
		APIType: "Responses",
		Mode:    "Server",
		Capabilities: config.UpstreamCapabilitiesConfig{
			Responses:       &responsesEnabled,
			ChatCompletions: &chatDisabled,
			ToolCalling:     &toolCallingDisabled,
		},
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if resolved.APIType != APITypeResponses {
		t.Fatalf("APIType = %q, want %q", resolved.APIType, APITypeResponses)
	}
	if resolved.Mode != APIModeServer {
		t.Fatalf("Mode = %q, want %q", resolved.Mode, APIModeServer)
	}
	if enabled, configured := resolved.Capability(CapabilityResponses); !configured || !enabled {
		t.Fatalf("Capability(responses) = enabled:%v configured:%v, want true/true", enabled, configured)
	}
	if enabled, configured := resolved.Capability(CapabilityChatCompletions); !configured || enabled {
		t.Fatalf("Capability(chat_completions) = enabled:%v configured:%v, want false/true", enabled, configured)
	}
	if enabled, configured := resolved.Capability(CapabilityToolCalling); !configured || enabled {
		t.Fatalf("Capability(tool_calling) = enabled:%v configured:%v, want false/true", enabled, configured)
	}
	if resolved.SupportsToolCalling() {
		t.Fatalf("SupportsToolCalling() = true, want false")
	}
	if !resolved.SupportsResponsesAPIForModel("gpt-5") {
		t.Fatalf("SupportsResponsesAPIForModel() = false, want true")
	}
	if resolved.SupportsChatCompletionsAPIForModel("gpt-5") {
		t.Fatalf("SupportsChatCompletionsAPIForModel() = true, want false")
	}
}

func TestResolveDefaultsAPISurface(t *testing.T) {
	resolved, err := Resolve(config.UpstreamConfig{
		BaseURL: "https://api.openai.com/v1",
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if resolved.APIType != APITypeChatCompletions {
		t.Fatalf("APIType = %q, want %q", resolved.APIType, APITypeChatCompletions)
	}
	if resolved.Mode != "" {
		t.Fatalf("Mode = %q, want empty", resolved.Mode)
	}
	if enabled, configured := resolved.Capability(CapabilityResponses); configured || enabled {
		t.Fatalf("Capability(responses) = enabled:%v configured:%v, want false/false", enabled, configured)
	}
	if !resolved.SupportsToolCalling() {
		t.Fatalf("SupportsToolCalling() = false, want default true")
	}
}

func TestResolveDefaultsAPISurfaceByProtocolFamily(t *testing.T) {
	tests := []struct {
		name    string
		cfg     config.UpstreamConfig
		wantAPI string
	}{
		{
			name: "anthropic_messages",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://api.anthropic.com",
				ProviderPreset: "anthropic",
			},
			wantAPI: APITypeMessages,
		},
		{
			name: "google_generate_content",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://generativelanguage.googleapis.com",
				ProviderPreset: "google_genai",
			},
			wantAPI: APITypeGemini,
		},
		{
			name: "vertex_generate_content",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://aiplatform.googleapis.com",
				ProviderPreset: "vertex",
				ModelResource:  "publishers/google/models",
			},
			wantAPI: APITypeGemini,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resolved, err := Resolve(tt.cfg)
			if err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}
			if resolved.APIType != tt.wantAPI {
				t.Fatalf("APIType = %q, want %q", resolved.APIType, tt.wantAPI)
			}
		})
	}
}

func TestResolveRejectsInvalidPresetSelections(t *testing.T) {
	tests := []struct {
		name    string
		cfg     config.UpstreamConfig
		wantErr string
	}{
		{
			name: "unknown_preset",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://api.openai.com/v1",
				ProviderPreset: "unknown_vendor",
			},
			wantErr: `unsupported upstream.provider_preset "unknown_vendor"`,
		},
		{
			name: "preset_family_mismatch",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://api.anthropic.com",
				ProviderPreset: "anthropic",
				ProtocolFamily: ProtocolFamilyGoogleGenAI,
			},
			wantErr: `upstream.provider_preset="anthropic" requires protocol_family="anthropic_messages", got "google_genai"`,
		},
		{
			name: "preset_profile_mismatch",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://openrouter.ai/api/v1",
				ProviderPreset: "openrouter",
				RoutingProfile: RoutingProfileAzureOpenAIV1,
			},
			wantErr: `upstream.provider_preset="openrouter" does not support routing_profile="azure_openai_v1"`,
		},
		{
			name: "vertex_missing_model_resource",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://aiplatform.googleapis.com",
				ProtocolFamily: ProtocolFamilyVertexNative,
				RoutingProfile: RoutingProfileVertexExpress,
			},
			wantErr: `upstream.model_resource is required for routing_profile="vertex_express"`,
		},
		{
			name: "vertex_preset_profile_mismatch",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://aiplatform.googleapis.com",
				ProviderPreset: "vertex",
				RoutingProfile: RoutingProfileGoogleAIStudio,
				ModelResource:  "publishers/google/models",
			},
			wantErr: `upstream.provider_preset="vertex" does not support routing_profile="google_ai_studio"`,
		},
		{
			name: "vertex_project_missing_location",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://us-central1-aiplatform.googleapis.com",
				ProtocolFamily: ProtocolFamilyVertexNative,
				RoutingProfile: RoutingProfileVertexProject,
				Project:        "demo-project",
				ModelResource:  "publishers/google/models",
			},
			wantErr: `upstream.location is required for routing_profile="vertex_project_location"`,
		},
		{
			name: "openai_root_base_url_requires_api_prefix",
			cfg: config.UpstreamConfig{
				BaseURL: "https://api.openai.com",
			},
			wantErr: `upstream.base_url must include the upstream API path prefix for protocol_family="openai_compatible" (examples: /v1, /api/v1, /openai, /openai/v1)`,
		},
		{
			name: "unknown_api_type",
			cfg: config.UpstreamConfig{
				BaseURL: "https://api.openai.com/v1",
				APIType: "not_real",
			},
			wantErr: `unsupported upstream.api_type "not_real"`,
		},
		{
			name: "unknown_mode",
			cfg: config.UpstreamConfig{
				BaseURL: "https://api.openai.com/v1",
				Mode:    "sidecar",
			},
			wantErr: `unsupported upstream.mode "sidecar"`,
		},
		{
			name: "anthropic_api_type_mismatch",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://api.anthropic.com",
				ProviderPreset: "anthropic",
				APIType:        APITypeChatCompletions,
			},
			wantErr: `upstream.api_type="chat_completions" is incompatible with protocol_family="anthropic_messages"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Resolve(tt.cfg)
			if err == nil {
				t.Fatalf("Resolve() error = nil, want non-nil")
			}
			if err.Error() != tt.wantErr {
				t.Fatalf("Resolve() error = %q, want %q", err.Error(), tt.wantErr)
			}
		})
	}
}

func TestResolveAllowsDeepSeekRootBaseURL(t *testing.T) {
	tests := []struct {
		name       string
		cfg        config.UpstreamConfig
		wantPreset string
	}{
		{
			name: "explicit_deepseek_preset",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://api.deepseek.com",
				ProviderPreset: "deepseek",
			},
			wantPreset: "deepseek",
		},
		{
			name: "infer_deepseek_from_official_host",
			cfg: config.UpstreamConfig{
				BaseURL: "https://api.deepseek.com",
			},
			wantPreset: "deepseek",
		},
		{
			name: "coerce_openai_preset_on_official_host",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://api.deepseek.com",
				ProviderPreset: "openai",
			},
			wantPreset: "deepseek",
		},
		{
			name: "infer_deepseek_from_official_host_with_port",
			cfg: config.UpstreamConfig{
				BaseURL: "https://api.deepseek.com:443",
			},
			wantPreset: "deepseek",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resolved, err := Resolve(tt.cfg)
			if err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}

			if resolved.ProviderPreset != tt.wantPreset {
				t.Fatalf("ProviderPreset = %q, want %q", resolved.ProviderPreset, tt.wantPreset)
			}
			wantBaseURL := strings.TrimRight(tt.cfg.BaseURL, "/")
			if resolved.BaseURL != wantBaseURL {
				t.Fatalf("BaseURL = %q, want %q", resolved.BaseURL, wantBaseURL)
			}
			if got, err := resolved.BuildURL("/v1/responses"); err != nil {
				t.Fatalf("BuildURL() error = %v", err)
			} else if want := wantBaseURL + "/responses"; got != want {
				t.Fatalf("BuildURL() = %q, want %q", got, want)
			}
			if got, err := resolved.ConnectivityCheckURL(); err != nil {
				t.Fatalf("ConnectivityCheckURL() error = %v", err)
			} else if want := wantBaseURL + "/models"; got != want {
				t.Fatalf("ConnectivityCheckURL() = %q, want %q", got, want)
			}
		})
	}
}

func TestResolvedUpstreamBuildURL(t *testing.T) {
	tests := []struct {
		name    string
		cfg     config.UpstreamConfig
		path    string
		wantURL string
	}{
		{
			name: "openai_default_with_v1_base_path",
			cfg: config.UpstreamConfig{
				BaseURL: "https://api.openai.com/v1",
			},
			path:    "/v1/responses",
			wantURL: "https://api.openai.com/v1/responses",
		},
		{
			name: "openai_default_with_openai_base_path",
			cfg: config.UpstreamConfig{
				BaseURL: "https://compat.example.com/openai",
			},
			path:    "/v1/models",
			wantURL: "https://compat.example.com/openai/models",
		},
		{
			name: "base_url_with_v1_prefix",
			cfg: config.UpstreamConfig{
				BaseURL: "https://openrouter.example.com/v1",
			},
			path:    "/v1/chat/completions",
			wantURL: "https://openrouter.example.com/v1/chat/completions",
		},
		{
			name: "chat_completions_tokenize_uses_top_level_route",
			cfg: config.UpstreamConfig{
				BaseURL: "http://10.2.69.245:38080/v1",
			},
			path:    "/v1/tokenize",
			wantURL: "http://10.2.69.245:38080/tokenize",
		},
		{
			name: "vllm_tokenize_uses_top_level_route",
			cfg: config.UpstreamConfig{
				BaseURL:        "http://vllm.local:8000/v1",
				ProviderPreset: "vllm",
			},
			path:    "/v1/tokenize",
			wantURL: "http://vllm.local:8000/tokenize",
		},
		{
			name: "vllm_detokenize_uses_top_level_route",
			cfg: config.UpstreamConfig{
				BaseURL:        "http://vllm.local:8000/v1",
				ProviderPreset: "vllm",
			},
			path:    "/detokenize",
			wantURL: "http://vllm.local:8000/detokenize",
		},
		{
			name: "azure_v1_adds_api_version",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://demo-resource.openai.azure.com/openai/v1",
				ProviderPreset: "azure",
				APIVersion:     "2025-03-01-preview",
			},
			path:    "/v1/responses",
			wantURL: "https://demo-resource.openai.azure.com/openai/v1/responses?api-version=2025-03-01-preview",
		},
		{
			name: "azure_deployment_rewrites_path",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://demo-resource.openai.azure.com",
				ProviderPreset: "azure",
				RoutingProfile: RoutingProfileAzureOpenAIDeploy,
				Deployment:     "gpt-4o-mini",
				APIVersion:     "2025-03-01-preview",
			},
			path:    "/v1/chat/completions",
			wantURL: "https://demo-resource.openai.azure.com/openai/deployments/gpt-4o-mini/chat/completions?api-version=2025-03-01-preview",
		},
		{
			name: "anthropic_messages",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://api.anthropic.com",
				ProviderPreset: "anthropic",
			},
			path:    "/v1/messages",
			wantURL: "https://api.anthropic.com/v1/messages",
		},
		{
			name: "anthropic_messages_preserves_query",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://api.anthropic.com",
				ProviderPreset: "anthropic",
			},
			path:    "/v1/messages?beta=true",
			wantURL: "https://api.anthropic.com/v1/messages?beta=true",
		},
		{
			name: "google_generate_content",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://generativelanguage.googleapis.com",
				ProviderPreset: "google_genai",
			},
			path:    "/v1beta/models/gemini-2.5-flash:generateContent",
			wantURL: "https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-flash:generateContent",
		},
		{
			name: "google_stream_generate_content_adds_alt_sse",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://generativelanguage.googleapis.com",
				ProviderPreset: "google_genai",
			},
			path:    "/v1beta/models/gemini-2.5-flash:streamGenerateContent",
			wantURL: "https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-flash:streamGenerateContent?alt=sse",
		},
		{
			name: "vertex_express_generate_content",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://aiplatform.googleapis.com",
				ProviderPreset: "vertex",
				ModelResource:  "publishers/google/models",
			},
			path:    "/v1/publishers/google/models/gemini-2.5-flash:generateContent",
			wantURL: "https://aiplatform.googleapis.com/v1/publishers/google/models/gemini-2.5-flash:generateContent",
		},
		{
			name: "vertex_project_location_stream_adds_alt_sse",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://us-central1-aiplatform.googleapis.com",
				ProviderPreset: "vertex",
				Project:        "demo-project",
				Location:       "us-central1",
				ModelResource:  "publishers/google/models",
			},
			path:    "/v1/projects/demo-project/locations/us-central1/publishers/google/models/gemini-2.5-flash:streamGenerateContent",
			wantURL: "https://us-central1-aiplatform.googleapis.com/v1/projects/demo-project/locations/us-central1/publishers/google/models/gemini-2.5-flash:streamGenerateContent?alt=sse",
		},
		{
			// Protocol conversion builds the compact surface path; the resolver
			// must expand it to the real publisher resource.
			name: "vertex_express_conversion_short_path",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://aiplatform.googleapis.com",
				ProviderPreset: "vertex",
				ModelResource:  "publishers/google/models",
			},
			path:    "/v1/publishers/models/gemini-2.5-flash:generateContent",
			wantURL: "https://aiplatform.googleapis.com/v1/publishers/google/models/gemini-2.5-flash:generateContent",
		},
		{
			// The project profile must not repeat the trailing "/models" when it
			// expands the same compact path.
			name: "vertex_project_conversion_short_path",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://us-central1-aiplatform.googleapis.com",
				ProviderPreset: "vertex",
				Project:        "demo-project",
				Location:       "us-central1",
				ModelResource:  "publishers/google/models",
			},
			path:    "/v1/publishers/models/gemini-2.5-flash:generateContent",
			wantURL: "https://us-central1-aiplatform.googleapis.com/v1/projects/demo-project/locations/us-central1/publishers/google/models/gemini-2.5-flash:generateContent",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resolved, err := Resolve(tt.cfg)
			if err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}
			got, err := resolved.BuildURL(tt.path)
			if err != nil {
				t.Fatalf("BuildURL() error = %v", err)
			}
			if got != tt.wantURL {
				t.Fatalf("BuildURL() = %q, want %q", got, tt.wantURL)
			}
		})
	}
}

func TestResolvedUpstreamApplyAuthHeaders(t *testing.T) {
	resolved, err := Resolve(config.UpstreamConfig{
		BaseURL:        "https://demo-resource.openai.azure.com/openai/v1",
		ProviderPreset: "azure",
		ApiKey:         "azure-secret",
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	headers := http.Header{}
	resolved.ApplyAuthHeaders(headers)
	if got := headers.Get("api-key"); got != "azure-secret" {
		t.Fatalf("api-key = %q, want azure-secret", got)
	}

	resolved, err = Resolve(config.UpstreamConfig{
		BaseURL: "https://api.openai.com/v1",
		ApiKey:  "sk-test",
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	headers = http.Header{}
	resolved.ApplyAuthHeaders(headers)
	if got := headers.Get("Authorization"); got != "Bearer sk-test" {
		t.Fatalf("Authorization = %q, want Bearer sk-test", got)
	}

	resolved, err = Resolve(config.UpstreamConfig{
		BaseURL:        "https://api.anthropic.com",
		ProviderPreset: "anthropic",
		ApiKey:         "anth-secret",
		Headers: map[string]string{
			"anthropic-beta": "tools-2024-04-04",
		},
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	headers = http.Header{}
	resolved.ApplyAuthHeaders(headers)
	if got := headers.Get("x-api-key"); got != "anth-secret" {
		t.Fatalf("x-api-key = %q, want anth-secret", got)
	}
	if got := headers.Get("anthropic-version"); got != DefaultAnthropicAPIVersion {
		t.Fatalf("anthropic-version = %q, want %q", got, DefaultAnthropicAPIVersion)
	}
	if got := headers.Get("anthropic-beta"); got != "tools-2024-04-04" {
		t.Fatalf("anthropic-beta = %q, want tools-2024-04-04", got)
	}

	resolved, err = Resolve(config.UpstreamConfig{
		BaseURL:        "https://generativelanguage.googleapis.com",
		ProviderPreset: "google_genai",
		ApiKey:         "goog-secret",
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	headers = http.Header{}
	resolved.ApplyAuthHeaders(headers)
	if got := headers.Get("x-goog-api-key"); got != "goog-secret" {
		t.Fatalf("x-goog-api-key = %q, want goog-secret", got)
	}

	resolved, err = Resolve(config.UpstreamConfig{
		BaseURL:        "https://aiplatform.googleapis.com",
		ProviderPreset: "vertex",
		ModelResource:  "publishers/google/models",
		ApiKey:         "vertex-secret",
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	headers = http.Header{}
	resolved.ApplyAuthHeaders(headers)
	if got := headers.Get("x-goog-api-key"); got != "vertex-secret" {
		t.Fatalf("x-goog-api-key = %q, want vertex-secret", got)
	}
}

func TestResolvedUpstreamStartupDiagnostics(t *testing.T) {
	tests := []struct {
		name                    string
		cfg                     config.UpstreamConfig
		wantConnectivityURL     string
		wantConnectivityPath    string
		wantModelRoutingContain string
	}{
		{
			name: "openai_default",
			cfg: config.UpstreamConfig{
				BaseURL: "https://api.openai.com/v1",
			},
			wantConnectivityURL:     "https://api.openai.com/v1/models",
			wantConnectivityPath:    ConnectivityPathOpenAIModels,
			wantModelRoutingContain: "request body",
		},
		{
			name: "azure_deployment",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://demo-resource.openai.azure.com",
				ProviderPreset: "azure",
				RoutingProfile: RoutingProfileAzureOpenAIDeploy,
				Deployment:     "gpt-4o-mini",
			},
			wantConnectivityURL:     "https://demo-resource.openai.azure.com/openai/deployments/gpt-4o-mini/models?api-version=preview",
			wantConnectivityPath:    ConnectivityPathOpenAIModels,
			wantModelRoutingContain: "deployment",
		},
		{
			name: "anthropic",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://api.anthropic.com",
				ProviderPreset: "anthropic",
			},
			wantConnectivityURL:     "https://api.anthropic.com/v1/models",
			wantConnectivityPath:    ConnectivityPathAnthropicModels,
			wantModelRoutingContain: "messages.model",
		},
		{
			name: "google",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://generativelanguage.googleapis.com",
				ProviderPreset: "google_genai",
			},
			wantConnectivityURL:     "https://generativelanguage.googleapis.com/v1beta/models",
			wantConnectivityPath:    ConnectivityPathGoogleModels,
			wantModelRoutingContain: "request path",
		},
		{
			name: "vertex_project",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://us-central1-aiplatform.googleapis.com",
				ProviderPreset: "vertex",
				Project:        "demo-project",
				Location:       "us-central1",
				ModelResource:  "publishers/google/models",
			},
			wantConnectivityURL:     "https://us-central1-aiplatform.googleapis.com/v1/projects/demo-project/locations/us-central1/publishers/google/models",
			wantConnectivityPath:    "/v1/projects/demo-project/locations/us-central1/publishers/google/models",
			wantModelRoutingContain: "/v1/projects/{project}/locations/{location}",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resolved, err := Resolve(tt.cfg)
			if err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}
			diagnostics, err := resolved.StartupDiagnostics()
			if err != nil {
				t.Fatalf("StartupDiagnostics() error = %v", err)
			}
			if diagnostics.ConnectivityURL != tt.wantConnectivityURL {
				t.Fatalf("ConnectivityURL = %q, want %q", diagnostics.ConnectivityURL, tt.wantConnectivityURL)
			}
			if diagnostics.ConnectivityEndpoint != tt.wantConnectivityPath {
				t.Fatalf("ConnectivityEndpoint = %q, want %q", diagnostics.ConnectivityEndpoint, tt.wantConnectivityPath)
			}
			if !strings.Contains(diagnostics.ModelRoutingHint, tt.wantModelRoutingContain) {
				t.Fatalf("ModelRoutingHint = %q, want contain %q", diagnostics.ModelRoutingHint, tt.wantModelRoutingContain)
			}
		})
	}
}

func perModelBoolPtr(v bool) *bool { return &v }

func TestResolvedUpstreamPerModelCapabilities(t *testing.T) {
	resolved, err := Resolve(config.UpstreamConfig{
		BaseURL:        "https://api.example.com/v1",
		ProviderPreset: "openai",
		APIType:        "responses_native",
		Capabilities: config.UpstreamCapabilitiesConfig{
			Responses:       perModelBoolPtr(true),
			ChatCompletions: perModelBoolPtr(false),
		},
		ModelCapabilities: map[string]config.UpstreamCapabilitiesConfig{
			"native-only":  {Responses: perModelBoolPtr(true), ChatCompletions: perModelBoolPtr(false)},
			"CHAT-ONLY":    {Responses: perModelBoolPtr(false), ChatCompletions: perModelBoolPtr(true)},
			"tools-off":    {ToolCalling: perModelBoolPtr(false)},
			"tokenize-off": {Tokenize: perModelBoolPtr(false)},
		},
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}

	tests := []struct {
		name              string
		model             string
		wantResponses     bool
		wantChat          bool
		wantResponsesPath bool
		wantChatPath      bool
		wantToolCalling   bool
		wantTokenize      bool
	}{
		{name: "explicit native", model: "native-only", wantResponses: true, wantChat: false, wantResponsesPath: true, wantChatPath: false, wantToolCalling: true, wantTokenize: true},
		{name: "explicit chat overrides target", model: "chat-only", wantResponses: false, wantChat: true, wantResponsesPath: true, wantChatPath: true, wantToolCalling: true, wantTokenize: true},
		{name: "unlisted model falls back to target", model: "some-other-model", wantResponses: true, wantChat: false, wantResponsesPath: true, wantChatPath: false, wantToolCalling: true, wantTokenize: true},
		{name: "tool override only", model: "tools-off", wantResponses: true, wantChat: false, wantResponsesPath: true, wantChatPath: false, wantToolCalling: false, wantTokenize: true},
		{name: "tokenize override only", model: "tokenize-off", wantResponses: true, wantChat: false, wantResponsesPath: true, wantChatPath: false, wantToolCalling: true, wantTokenize: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolved.SupportsResponsesAPIForModel(tt.model); got != tt.wantResponses {
				t.Fatalf("SupportsResponsesAPIForModel(%q) = %v, want %v", tt.model, got, tt.wantResponses)
			}
			if got := resolved.SupportsChatCompletionsAPIForModel(tt.model); got != tt.wantChat {
				t.Fatalf("SupportsChatCompletionsAPIForModel(%q) = %v, want %v", tt.model, got, tt.wantChat)
			}
			if got := resolved.SupportsEndpointForModel("/v1/responses", tt.model); got != tt.wantResponsesPath {
				t.Fatalf("SupportsEndpointForModel(/v1/responses, %q) = %v, want %v", tt.model, got, tt.wantResponsesPath)
			}
			if got := resolved.SupportsEndpointForModel("/v1/chat/completions", tt.model); got != tt.wantChatPath {
				t.Fatalf("SupportsEndpointForModel(/v1/chat/completions, %q) = %v, want %v", tt.model, got, tt.wantChatPath)
			}
			if got := resolved.SupportsToolCallingForModel(tt.model); got != tt.wantToolCalling {
				t.Fatalf("SupportsToolCallingForModel(%q) = %v, want %v", tt.model, got, tt.wantToolCalling)
			}
			if got := resolved.SupportsEndpointForModel("/tokenize", tt.model); got != tt.wantTokenize {
				t.Fatalf("SupportsEndpointForModel(/tokenize, %q) = %v, want %v", tt.model, got, tt.wantTokenize)
			}
			if got := resolved.SupportsEndpointForModel("/v1/detokenize", tt.model); got != tt.wantTokenize {
				t.Fatalf("SupportsEndpointForModel(/v1/detokenize, %q) = %v, want %v", tt.model, got, tt.wantTokenize)
			}
		})
	}

	// Model keys are normalized, so a differently-cased lookup still matches.
	if !resolved.SupportsChatCompletionsAPIForModel("chat-only") {
		t.Fatalf("SupportsChatCompletionsAPIForModel(chat-only) = false, want true")
	}

	// Without per-model entries the target-level behaviour is unchanged.
	plain, err := Resolve(config.UpstreamConfig{
		BaseURL:        "https://api.example.com/v1",
		ProviderPreset: "openai",
		APIType:        "chat_completions",
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if !plain.SupportsChatCompletionsAPIForModel("anything") {
		t.Fatalf("plain chat target should support Chat Completions")
	}
	if plain.SupportsResponsesAPIForModel("anything") {
		t.Fatalf("plain chat target should not report native Responses support")
	}
	if !plain.SupportsEndpointForModel("/v1/responses", "anything") {
		t.Fatalf("plain chat target should still be eligible as a local Responses backend")
	}
}

// TestResponsesNativeRequiresExplicitDeclaration pins the routing contract for
// `/v1/responses`: a channel-level `capabilities.responses: true` is not on its
// own a declaration of the native Responses API. This is the NVIDIA NIM incident
// regression - channel `nvidia-nim` had api_type=chat_completions,
// capabilities.responses=true and a model with supports_responses NULL, and the
// proxy forwarded the raw Responses request to an upstream whose
// /v1/responses 404s.
func TestResponsesNativeRequiresExplicitDeclaration(t *testing.T) {
	incidentModel := "deepseek-ai/deepseek-v4.1-flash"

	tests := []struct {
		name                  string
		cfg                   config.UpstreamConfig
		model                 string
		wantChannelNative     bool
		wantNative            bool
		wantNativePath        bool
		wantResponsesEndpoint bool
	}{
		{
			// The incident combination: chat-completions channel advertising the
			// responses capability, no per-model override. It must stay a local
			// runtime backend and must never be a native pass-through candidate.
			name: "incident chat channel with responses capability is not native",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://integrate.api.nvidia.com/v1",
				ProviderPreset: "nvidia_nim",
				APIType:        APITypeChatCompletions,
				Capabilities: config.UpstreamCapabilitiesConfig{
					Responses:       perModelBoolPtr(true),
					ChatCompletions: perModelBoolPtr(true),
				},
			},
			model:                 incidentModel,
			wantChannelNative:     false,
			wantNative:            false,
			wantNativePath:        false,
			wantResponsesEndpoint: true,
		},
		{
			// The same channel without an explicit chat_completions capability is
			// still chat-capable through api_type, so it must not become native
			// either (the "bare flag" case).
			name: "chat api_type with responses flag and no chat capability is not native",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://integrate.api.nvidia.com/v1",
				ProviderPreset: "nvidia_nim",
				APIType:        APITypeChatCompletions,
				Capabilities: config.UpstreamCapabilitiesConfig{
					Responses: perModelBoolPtr(true),
				},
			},
			model:                 incidentModel,
			wantChannelNative:     false,
			wantNative:            false,
			wantNativePath:        false,
			wantResponsesEndpoint: true,
		},
		{
			// The tri-state model override is the operator's explicit opt-in for a
			// model that really does serve the native Responses API on this channel.
			name: "model override opts a chat channel model into native",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://integrate.api.nvidia.com/v1",
				ProviderPreset: "nvidia_nim",
				APIType:        APITypeChatCompletions,
				Capabilities: config.UpstreamCapabilitiesConfig{
					Responses:       perModelBoolPtr(true),
					ChatCompletions: perModelBoolPtr(true),
				},
				ModelCapabilities: map[string]config.UpstreamCapabilitiesConfig{
					incidentModel: {Responses: perModelBoolPtr(true)},
				},
			},
			model:                 incidentModel,
			wantChannelNative:     false,
			wantNative:            true,
			wantNativePath:        true,
			wantResponsesEndpoint: true,
		},
		{
			// api_type=responses names the native surface and keeps working.
			name: "api_type responses is native",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://api.example.com/v1",
				ProviderPreset: "openai",
				APIType:        APITypeResponses,
				Capabilities: config.UpstreamCapabilitiesConfig{
					Responses:       perModelBoolPtr(true),
					ChatCompletions: perModelBoolPtr(false),
				},
			},
			model:                 "gpt-native",
			wantChannelNative:     true,
			wantNative:            true,
			wantNativePath:        true,
			wantResponsesEndpoint: true,
		},
		{
			// responses_native is the other explicit native api_type.
			name: "api_type responses_native is native",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://api.example.com/v1",
				ProviderPreset: "openai",
				APIType:        APITypeResponsesNative,
			},
			model:                 "gpt-native",
			wantChannelNative:     true,
			wantNative:            true,
			wantNativePath:        true,
			wantResponsesEndpoint: true,
		},
		{
			// An explicit false is the operator saying "no Responses API here",
			// and it overrides the api_type.
			name: "explicit responses false wins over responses api_type",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://api.example.com/v1",
				ProviderPreset: "openai",
				APIType:        APITypeResponses,
				Capabilities: config.UpstreamCapabilitiesConfig{
					Responses: perModelBoolPtr(false),
				},
			},
			model:                 "gpt-native",
			wantChannelNative:     false,
			wantNative:            false,
			wantNativePath:        false,
			wantResponsesEndpoint: false,
		},
		{
			// A Responses-only channel that cannot serve Chat Completions keeps
			// its native routing: the local runtime has no backend here, so the
			// declared responses capability has to mean the native API.
			name: "responses-only chat-typed channel is native",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://api.example.com/v1",
				ProviderPreset: "openai",
				APIType:        APITypeChatCompletions,
				Capabilities: config.UpstreamCapabilitiesConfig{
					Responses:       perModelBoolPtr(true),
					ChatCompletions: perModelBoolPtr(false),
				},
			},
			model:                 "responses-only",
			wantChannelNative:     true,
			wantNative:            true,
			wantNativePath:        true,
			wantResponsesEndpoint: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resolved, err := Resolve(tt.cfg)
			if err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}
			if got := resolved.SupportsResponsesAPI(); got != tt.wantChannelNative {
				t.Fatalf("SupportsResponsesAPI() = %v, want %v", got, tt.wantChannelNative)
			}
			if got := resolved.SupportsResponsesAPIForModel(tt.model); got != tt.wantNative {
				t.Fatalf("SupportsResponsesAPIForModel(%q) = %v, want %v", tt.model, got, tt.wantNative)
			}
			if got := resolved.SupportsNativeResponsesPath(tt.model); got != tt.wantNativePath {
				t.Fatalf("SupportsNativeResponsesPath(%q) = %v, want %v", tt.model, got, tt.wantNativePath)
			}
			// The endpoint predicate stays "can serve responses somehow": native
			// or the local runtime's Chat Completions translation.
			if got := resolved.SupportsEndpointForModel("/v1/responses", tt.model); got != tt.wantResponsesEndpoint {
				t.Fatalf("SupportsEndpointForModel(/v1/responses, %q) = %v, want %v", tt.model, got, tt.wantResponsesEndpoint)
			}
		})
	}
}

// A per-model supports_responses=false keeps a Responses-channel model on the
// local runtime even though the channel declares the native surface.
func TestResponsesModelOverrideFalseBeatsNativeChannel(t *testing.T) {
	resolved, err := Resolve(config.UpstreamConfig{
		BaseURL:        "https://api.example.com/v1",
		ProviderPreset: "openai",
		APIType:        APITypeResponses,
		Capabilities: config.UpstreamCapabilitiesConfig{
			Responses:       perModelBoolPtr(true),
			ChatCompletions: perModelBoolPtr(true),
		},
		ModelCapabilities: map[string]config.UpstreamCapabilitiesConfig{
			"local-only": {Responses: perModelBoolPtr(false), ChatCompletions: perModelBoolPtr(true)},
		},
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if !resolved.SupportsResponsesAPI() {
		t.Fatalf("SupportsResponsesAPI() = false, want the responses api_type channel to be native")
	}
	if resolved.SupportsResponsesAPIForModel("local-only") {
		t.Fatalf("SupportsResponsesAPIForModel(local-only) = true, want false from the model override")
	}
	if got := resolved.SupportsEndpointForModel("/v1/responses", "local-only"); !got {
		t.Fatalf("SupportsEndpointForModel(/v1/responses, local-only) = false, want the local fallback to stay available")
	}
}

func TestResolveCompilesChannelProxy(t *testing.T) {
	t.Parallel()

	resolved, err := Resolve(config.UpstreamConfig{
		BaseURL: "https://api.openai.com/v1",
		Proxy:   netproxy.Settings{Enabled: true, HTTPProxy: "127.0.0.1:7890"},
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if resolved.Proxy == nil || !resolved.Proxy.Enabled() {
		t.Fatalf("resolved.Proxy = %+v, want an enabled resolver", resolved.Proxy)
	}
	if got := resolved.Proxy.Settings().HTTPProxy; got != "http://127.0.0.1:7890" {
		t.Fatalf("HTTPProxy = %q, want canonical http://127.0.0.1:7890", got)
	}

	_, err = Resolve(config.UpstreamConfig{
		BaseURL: "https://api.openai.com/v1",
		Proxy:   netproxy.Settings{Enabled: true, HTTPSProxy: "ftp://proxy.internal:21"},
	})
	if err == nil || !strings.Contains(err.Error(), "upstream.proxy") {
		t.Fatalf("Resolve(invalid proxy) error = %v, want an upstream.proxy error", err)
	}
}

func TestResolveOpenCodePresetMergesStaticHeaders(t *testing.T) {
	t.Parallel()

	resolved, err := Resolve(config.UpstreamConfig{
		BaseURL:        "https://opencode.ai/inference/go/openai/v1",
		ProviderPreset: "opencode_go",
		ApiKey:         "oc_sk_test",
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if got := resolved.Headers["User-Agent"]; got != "opencode/latest/2.4.4/cli" {
		t.Fatalf("User-Agent = %q, want the preset's client identity", got)
	}
	if got := resolved.Headers["x-opencode-client"]; got != "cli" {
		t.Fatalf("x-opencode-client = %q, want cli", got)
	}

	// A channel-level header wins over the preset default.
	resolved, err = Resolve(config.UpstreamConfig{
		BaseURL:        "https://opencode.ai/inference/go/openai/v1",
		ProviderPreset: "opencode_go",
		ApiKey:         "oc_sk_test",
		Headers:        map[string]string{"User-Agent": "my-agent/1.0"},
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if got := resolved.Headers["User-Agent"]; got != "my-agent/1.0" {
		t.Fatalf("User-Agent = %q, want the channel override", got)
	}
}

func TestResolvedUpstreamApplyOpenCodeHeaders(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		cfg  config.UpstreamConfig
		want bool
	}{
		{
			name: "preset_go",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://opencode.ai/inference/go/openai/v1",
				ProviderPreset: "opencode_go",
				ApiKey:         "oc_sk_test",
			},
			want: true,
		},
		{
			name: "custom_channel_by_host",
			cfg: config.UpstreamConfig{
				BaseURL: "https://opencode.ai/inference/openai/v1",
				ApiKey:  "oc_sk_test",
			},
			want: true,
		},
		{
			name: "other_upstream",
			cfg: config.UpstreamConfig{
				BaseURL:        "https://api.openai.com/v1",
				ProviderPreset: "openai",
				ApiKey:         "sk-test",
			},
			want: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resolved, err := Resolve(tc.cfg)
			if err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}
			header := http.Header{}
			resolved.ApplyOpenCodeHeaders(header, []byte(`{"model":"glm-5.3"}`))
			sessionID := header.Get("x-opencode-session")
			if tc.want {
				if sessionID == "" {
					t.Fatal("x-opencode-session is empty, want a derived session")
				}
				for _, name := range []string{"x-opencode-session-id", "x-session-id", "x-session-affinity"} {
					if got := header.Get(name); got != sessionID {
						t.Errorf("%s = %q, want %q", name, got, sessionID)
					}
				}
				if got := header.Get("x-opencode-client"); got != "cli" {
					t.Errorf("x-opencode-client = %q, want cli", got)
				}
				return
			}
			if sessionID != "" {
				t.Fatalf("x-opencode-session = %q, want none for a non-OpenCode upstream", sessionID)
			}
		})
	}
}
