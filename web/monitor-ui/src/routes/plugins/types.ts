/**
 * The two shapes the plugin pages share: one catalog row, and the 409 payload
 * the server returns when a disable would hide a channel that is still in use.
 *
 * The panel that opens the detail drawer reads `preset` (the vendor facts), and
 * the detection panel adds `kind`/`contract`/`lanes`/`settings`. They are one
 * type here because both pages filter and render the same card.
 */
export type PluginItem = {
  id: string;
  name?: string;
  name_zh?: string;
  description?: string;
  description_zh?: string;
  notes?: string;
  notes_zh?: string;
  region?: string;
  docs_url?: string;
  keys_url?: string;
  enabled?: boolean;
  kind?: string;
  contract?: string;
  lanes?: string[];
  settings?: Record<string, unknown>;
  preset?: Record<string, unknown>;
};

export type PluginList = {
  items: PluginItem[] | null;
};

export type PluginConflictChannel = {
  id: string;
  name?: string;
  enabled_model_count?: number;
};

export type PluginConflict = {
  plugin: PluginItem;
  channels: PluginConflictChannel[];
  enabledChannelCount: number;
  enabledModelCount: number;
};

export type DetectorCapability = {
  id: string;
  name: string;
  name_zh?: string;
  description: string;
  description_zh?: string;
  report_only?: boolean;
  rules?: unknown[];
};

export type DetectorPluginList = PluginList & {
  capabilities?: DetectorCapability[];
};
