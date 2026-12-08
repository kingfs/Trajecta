// Catalog localization and plan projection, shared by the plugins page and the
// channel creation dialog. The catalog API ships bilingual facts (name/name_zh,
// notes/notes_zh, plan descriptions); these helpers pick the active language
// with a fallback so a missing translation never renders an empty card.

const text = (value) => String(value ?? "").trim();

export function localizedName(item, language) {
  if (!item) return "";
  if (language === "en") return item.name || item.id || "";
  return item.name_zh || item.name || item.id || "";
}

// The vendor behind a plugin site, which is not the same fact as the plugin's
// own name: Alibaba ships two regional plugins (cn/intl) and Zhipu used to ship
// a coding and a general one, and the vendor line is what tells them apart when
// the names look alike. `vendor` is the shared brand spelling and is the
// fallback for both languages.
export function localizedVendor(item, language) {
  if (!item) return "";
  const zh = text(item.vendor_zh) || text(item.vendor);
  const en = text(item.vendor_en) || text(item.vendor);
  if (language === "en") return en || zh;
  return zh || en;
}

// The plugin families are a view switch over one page, and `tab` is the same
// query parameter the rest of the console uses for a page's sections. Keeping
// the spelling means existing deep links (`/plugins?tab=detection` from the XIR
// structure rail) keep landing on the detection catalog.
export const PLUGIN_FAMILIES = ["channels", "detection"];

export function pluginFamilyFromTab(value) {
  return value === "detection" ? "detection" : "channels";
}

/*
 * The monogram tile: the plugin's `icon` is a stable vendor slug, so the tile
 * says the same thing in both languages even when the card's name is translated.
 * A payload without an icon (an older server, a detection plugin, a browser
 * mock) still gets a tile rather than an empty square, so the fallback walks the
 * vendor and then the name.
 */
export function pluginMonogram(item) {
  const source =
    text(item?.icon) ||
    text(item?.vendor) ||
    text(item?.name) ||
    text(item?.name_zh) ||
    text(item?.id);
  if (!source) return "?";
  const latin = source.match(/[A-Za-z0-9]/);
  return latin ? latin[0].toUpperCase() : source.slice(0, 1);
}

// The monogram tint is a category colour, so it comes from the chart series
// tokens (`data-1..4`) and never from a status hue: a vendor is not a verdict,
// and the same tile must not read as "bad" on one page and "good" on another.
export const MONOGRAM_TONES = ["data-1", "data-2", "data-3", "data-4"];

export function pluginTone(item) {
  // A tiny deterministic hash over the identity: the same plugin keeps its tint
  // across renders and languages without a stored colour.
  const seed = text(item?.icon) || text(item?.id) || text(item?.vendor) || text(item?.name);
  let hash = 0;
  for (let index = 0; index < seed.length; index += 1) {
    hash = (hash * 31 + seed.charCodeAt(index)) % 1000003;
  }
  return MONOGRAM_TONES[hash % MONOGRAM_TONES.length];
}

export function localizedDescription(item, language) {
  if (!item) return "";
  if (language === "en") return item.notes || item.description || "";
  return item.notes_zh || item.description_zh || item.notes || item.description || "";
}

export function planDisplayName(plan, language) {
  if (!plan) return "";
  if (language === "en") return plan.name || plan.id || "";
  return plan.name_zh || plan.name || plan.id || "";
}

export function planDisplayDescription(plan, language) {
  if (!plan) return "";
  if (language === "en") return plan.description || "";
  return plan.description_zh || plan.description || "";
}

// projectPlan merges the selected plan's endpoints over the preset defaults and
// reports the protocols the channel will serve. planId "" keeps the preset
// defaults (pay-as-you-go). The result feeds the same form fields a catalog
// card click fills, so plan switching and card selection share one code path.
export function projectPlan(preset, planId) {
  const endpoints = { ...(preset?.endpoints || {}) };
  let plan = null;
  if (planId) {
    plan = (preset?.plans || []).find((entry) => entry.id === planId) || null;
    if (plan) Object.assign(endpoints, plan.endpoints || {});
  }
  const protocols = Object.keys(endpoints).filter((protocol) => endpoints[protocol]);
  const noList = plan ? Boolean(plan.no_list) : Boolean(preset?.models?.no_list);
  return { endpoints, protocols, plan, noList };
}

// planKeyPlaceholder hints the documented key shape of the selected plan
// (sk-sp- for the Alibaba coding/token plans) without validating it client-side;
// the server remains the authority.
export function planKeyPlaceholder(plan) {
  if (plan?.key_prefix) return `${plan.key_prefix}...`;
  return "sk-...";
}

// The canonical protocol display order, shared by the drawer's endpoint lists.
export const PROTOCOL_ORDER = ["chat_completions", "responses", "messages", "gemini"];

// orderedEndpoints projects an endpoint map onto [protocol, url] pairs in the
// canonical order, dropping empty entries.
export function orderedEndpoints(endpoints) {
  return PROTOCOL_ORDER.filter((protocol) => endpoints?.[protocol]).map((protocol) => [protocol, endpoints[protocol]]);
}

// pluginDrawerFacts normalizes the two shapes that open the detail drawer — a
// plugins-page item (meta + nested preset) and a catalog card (the preset
// itself) — into one fact set the drawer renders.
export function pluginDrawerFacts(item, { fromCatalog = false } = {}) {
  if (!item) return null;
  const preset = fromCatalog ? item : (item.preset || {});
  return {
    id: item.id,
    name: item.name,
    name_zh: item.name_zh,
    region: item.region || preset.region || "",
    description: fromCatalog ? item.notes : item.description,
    description_zh: fromCatalog ? item.notes_zh : item.description_zh,
    docs_url: item.docs_url || preset.docs_url || "",
    keys_url: item.keys_url || preset.keys_url || "",
    endpoints: preset.endpoints || {},
    protocols: preset.protocols || [],
    plans: preset.plans || [],
    models: preset.models || {},
  };
}

// filterPlugins matches the plugins-page search box against both language
// names, the vendor identity and the canonical id, so a reader can type
// "百炼", "Bailian", "Alibaba" or "alibaba" regardless of the active language.
// An empty query keeps everything. Detection-plugin items carry the same
// name/name_zh/id fields, so the detection tab reuses it unchanged.
export function filterPlugins(items, query) {
  const needle = String(query || "").trim().toLowerCase();
  if (!needle) return items || [];
  return (items || []).filter((item) => {
    const haystack = [
      item?.name,
      item?.name_zh,
      item?.id,
      item?.icon,
      item?.vendor,
      item?.vendor_zh,
      item?.vendor_en,
    ].filter(Boolean).join(" ").toLowerCase();
    return haystack.includes(needle);
  });
}

// The canonical lane display order of a detection plugin: the forwarding hot
// path first, then the asynchronous audit path. Unknown lanes keep their
// relative order after the known ones so a newer server still renders.
export const DETECTOR_LANE_ORDER = ["hot", "audit"];

export function orderedDetectorLanes(lanes) {
  const list = Array.isArray(lanes) ? lanes : [];
  const known = DETECTOR_LANE_ORDER.filter((lane) => list.includes(lane));
  const extra = list.filter((lane) => !DETECTOR_LANE_ORDER.includes(lane));
  return [...known, ...extra];
}

// detectorPIIEnabled reads the secretmask plugin's personal-data switch. The
// stored setting is inverted (disable_pii) and a missing settings object means
// the builtin default: PII masking on.
export function detectorPIIEnabled(item) {
  return !item?.settings?.disable_pii;
}

// detectorPIISettings merges the PII switch over the plugin's opaque settings,
// keeping every other key (disabled_rules, ...) the server may hold. The PATCH
// replaces the whole settings object, so the spread is what preserves them.
export function detectorPIISettings(item, enabled) {
  return { ...(item?.settings || {}), disable_pii: !enabled };
}