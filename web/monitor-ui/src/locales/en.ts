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

import about from "./en/about.ts";
import access from "./en/access.ts";
import channels from "./en/channels.ts";
import common from "./en/common.ts";
import events from "./en/events.ts";
import live from "./en/live.ts";
import models from "./en/models.ts";
import playground from "./en/playground.ts";
import plugins from "./en/plugins.ts";
import quality from "./en/quality.ts";
import sessions from "./en/sessions.ts";
import shell from "./en/shell.ts";
import system from "./en/system.ts";
import trace from "./en/trace.ts";
import traffic from "./en/traffic.ts";

export default Object.assign(
  {},
  shell,
  common,
  live,
  traffic,
  sessions,
  trace,
  channels,
  models,
  quality,
  plugins,
  access,
  events,
  about,
  system,
  playground,
);
