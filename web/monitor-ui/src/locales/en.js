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
import shell from "./en/shell.js";
import common from "./en/common.js";
import live from "./en/live.js";
import traffic from "./en/traffic.js";
import sessions from "./en/sessions.js";
import trace from "./en/trace.js";
import traceviz from "./en/traceviz.js";
import channels from "./en/channels.js";
import models from "./en/models.js";
import quality from "./en/quality.js";
import plugins from "./en/plugins.js";
import access from "./en/access.js";
import events from "./en/events.js";
import about from "./en/about.js";
import system from "./en/system.js";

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
