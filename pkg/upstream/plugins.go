package upstream

import "sort"

// Plugin is the enable/disable unit of the channel catalog: one vendor site
// (vendor + region) represented by one canonical preset and its plan variants.
// Plugins are compiled into the binary as catalog data; only their enabled
// state is runtime configuration. There is no dynamic plugin loading.
//
// A plugin's ID is its canonical preset ID. Billing plans (Coding Plan, Token
// Plan, ...) and protocol surfaces (OpenAI-compatible, Anthropic Messages, ...)
// are never separate plugins: plans are PlanVariants of the preset and protocol
// surfaces are per-protocol Endpoints served by one channel with one key.
type Plugin struct {
	// ID is the canonical preset identifier of the plugin.
	ID string
	// Name is the short English display name.
	Name string
	// NameZh is the short Simplified Chinese display name ("" = use Name).
	NameZh string
	// Vendor is the stable vendor identity the plugin belongs to. A vendor can
	// operate several sites (Alibaba's China and international platforms, Zhipu's
	// BigModel and Z.ai), and every one of them reports the same vendor, so the
	// marketplace can group the catalog and a monogram tile stays stable across
	// the sites.
	Vendor string
	// VendorEn is the English vendor name.
	VendorEn string
	// VendorZh is the Simplified Chinese vendor name ("" = use VendorEn).
	VendorZh string
	// Icon is the slug the UI turns into a monogram tile. It is the vendor id by
	// design: two sites of one vendor must not render different letters.
	Icon string
	// Region distinguishes independent sites of one vendor ("cn", "intl", "").
	Region string
	// Description is the English description (the preset Notes).
	Description string
	// DescriptionZh is the Simplified Chinese description ("" = Description).
	DescriptionZh string
	// DocsURL links to the vendor's API documentation.
	DocsURL string
	// KeysURL links to the vendor's API-key management page.
	KeysURL string
	// PresetID is the canonical preset backing this plugin (equal to ID).
	PresetID string
}

// pluginVendor is the vendor behind one or more presets. The catalog stores the
// site (vendor + region) in the preset's own name; the company behind it is one
// level up and deliberately is not a Preset field, because adding one would
// restructure a catalog the channel and probe paths already compile against.
type pluginVendor struct {
	ID     string
	Name   string
	NameZh string
}

// pluginVendors maps a visible preset to its vendor identity. A preset missing
// from the table falls back to its own id and name, so a catalog addition shows
// a usable vendor line instead of an empty one; the test asserts every visible
// plugin has an explicit entry so the fallback never silently degrades the UI.
var pluginVendors = map[string]pluginVendor{
	"alibaba":      {ID: "alibaba", Name: "Alibaba Cloud", NameZh: "阿里云"},
	"alibaba_intl": {ID: "alibaba", Name: "Alibaba Cloud", NameZh: "阿里云"},
	"anthropic":    {ID: "anthropic", Name: "Anthropic", NameZh: "Anthropic"},
	"azure":        {ID: "microsoft", Name: "Microsoft", NameZh: "微软"},
	"cerebras":     {ID: "cerebras", Name: "Cerebras", NameZh: "Cerebras"},
	"deepseek":     {ID: "deepseek", Name: "DeepSeek", NameZh: "深度求索"},
	"fireworks":    {ID: "fireworks", Name: "Fireworks AI", NameZh: "Fireworks AI"},
	"google":       {ID: "google", Name: "Google", NameZh: "谷歌"},
	"groq":         {ID: "groq", Name: "Groq", NameZh: "Groq"},
	"minimax":      {ID: "minimax", Name: "MiniMax", NameZh: "MiniMax"},
	"mistral":      {ID: "mistral", Name: "Mistral AI", NameZh: "Mistral AI"},
	"moonshot":     {ID: "moonshot", Name: "Moonshot AI", NameZh: "月之暗面"},
	"ollama":       {ID: "ollama", Name: "Ollama", NameZh: "Ollama"},
	"openai":       {ID: "openai", Name: "OpenAI", NameZh: "OpenAI"},
	"openrouter":   {ID: "openrouter", Name: "OpenRouter", NameZh: "OpenRouter"},
	"together":     {ID: "together", Name: "Together AI", NameZh: "Together AI"},
	"vertex":       {ID: "google", Name: "Google", NameZh: "谷歌"},
	"vllm":         {ID: "vllm", Name: "vLLM", NameZh: "vLLM"},
	"xai":          {ID: "xai", Name: "xAI", NameZh: "xAI"},
	"zai":          {ID: "zhipu", Name: "Zhipu AI", NameZh: "智谱 AI"},
	"zhipu":        {ID: "zhipu", Name: "Zhipu AI", NameZh: "智谱 AI"},
}

func pluginVendorFor(preset Preset) pluginVendor {
	if vendor, ok := pluginVendors[preset.ID]; ok {
		return vendor
	}
	return pluginVendor{ID: preset.ID, Name: preset.Name, NameZh: preset.NameZh}
}

// pluginFromPreset projects a visible preset onto its plugin view.
func pluginFromPreset(preset Preset) Plugin {
	vendor := pluginVendorFor(preset)
	return Plugin{
		ID:            preset.ID,
		Name:          preset.Name,
		NameZh:        preset.NameZh,
		Vendor:        vendor.ID,
		VendorEn:      vendor.Name,
		VendorZh:      vendor.NameZh,
		Icon:          vendor.ID,
		Region:        preset.Region,
		Description:   preset.Notes,
		DescriptionZh: preset.NotesZh,
		DocsURL:       preset.DocsURL,
		KeysURL:       preset.KeysURL,
		PresetID:      preset.ID,
	}
}

// Plugins returns one plugin per visible (non-hidden) preset, sorted by ID.
// The returned values are copies; callers cannot mutate the catalog.
func Plugins() []Plugin {
	out := make([]Plugin, 0, len(builtinPresets))
	for _, preset := range builtinPresets {
		if preset.Hidden {
			continue
		}
		out = append(out, pluginFromPreset(preset))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// LookupPlugin returns the plugin with the given canonical ID or alias. The
// lookup is case-insensitive and treats '-' and ' ' as '_'.
func LookupPlugin(id string) (Plugin, bool) {
	preset, ok := LookupPreset(id)
	if !ok || preset.Hidden {
		return Plugin{}, false
	}
	return pluginFromPreset(preset), true
}

// PluginForPreset resolves any preset ID — including aliases and hidden legacy
// presets — to the plugin that owns it. A hidden preset resolves through its
// Replacement mapping; a hidden preset without a replacement has no plugin.
func PluginForPreset(presetID string) (Plugin, bool) {
	preset, ok := LookupPreset(presetID)
	if !ok {
		return Plugin{}, false
	}
	if preset.Hidden {
		if preset.Replacement == nil {
			return Plugin{}, false
		}
		preset, ok = LookupPreset(preset.Replacement.PresetID)
		if !ok || preset.Hidden {
			return Plugin{}, false
		}
	}
	return pluginFromPreset(preset), true
}

// PresetIDsForPlugin returns every preset ID that belongs to the plugin: the
// canonical preset ID first, then each hidden legacy preset whose Replacement
// points at it, in sorted order. Channel ownership queries use this set so a
// channel created from a legacy preset still counts toward its plugin.
func PresetIDsForPlugin(pluginID string) []string {
	plugin, ok := LookupPlugin(pluginID)
	if !ok {
		return nil
	}
	ids := []string{plugin.PresetID}
	for _, preset := range builtinPresets {
		if !preset.Hidden || preset.Replacement == nil {
			continue
		}
		if normalizeKey(preset.Replacement.PresetID) == normalizeKey(plugin.PresetID) {
			ids = append(ids, preset.ID)
		}
	}
	sort.Strings(ids[1:])
	return ids
}

// VisiblePresets returns a deep copy of the non-hidden catalog entries, sorted
// by ID. The catalog API serves these; hidden legacy presets stay resolvable
// through LookupPreset but are never offered to new channels.
func VisiblePresets() []Preset {
	out := make([]Preset, 0, len(builtinPresets))
	for _, preset := range builtinPresets {
		if preset.Hidden {
			continue
		}
		out = append(out, clonePreset(preset))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
