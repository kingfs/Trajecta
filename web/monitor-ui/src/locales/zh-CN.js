/*
 * Flat key/value messages. The dots in a key are part of the name, not a path:
 * i18next is initialised with keySeparator and nsSeparator disabled, so
 * "metric.totalDuration" is looked up literally. Loaded on demand - only the
 * active language is ever fetched - which is why this lives in its own module
 * instead of being inlined in lib/i18n.jsx.
 *
 * The messages themselves are split one file per namespace so a page can add
 * its own copy without editing a file another page also owns. The imports are
 * static on purpose: Vite still emits one chunk per language for the dynamic
 * import in lib/i18nOptions.ts.
 */
import shell from "./zh-CN/shell.js";
import common from "./zh-CN/common.js";
import live from "./zh-CN/live.js";
import traffic from "./zh-CN/traffic.js";
import sessions from "./zh-CN/sessions.js";
import trace from "./zh-CN/trace.js";
import traceviz from "./zh-CN/traceviz.js";
import channels from "./zh-CN/channels.js";
import models from "./zh-CN/models.js";
import quality from "./zh-CN/quality.js";
import plugins from "./zh-CN/plugins.js";
import access from "./zh-CN/access.js";
import events from "./zh-CN/events.js";
import about from "./zh-CN/about.js";
import system from "./zh-CN/system.js";

export default Object.assign(
  {},
  shell,
  common,
  live,
  traffic,
  sessions,
  trace,
  traceviz,
  channels,
  models,
  quality,
  plugins,
  access,
  events,
  about,
  system,
);
