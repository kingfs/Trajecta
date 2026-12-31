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

import about from "./zh-CN/about.ts";
import access from "./zh-CN/access.ts";
import channels from "./zh-CN/channels.ts";
import common from "./zh-CN/common.ts";
import events from "./zh-CN/events.ts";
import live from "./zh-CN/live.ts";
import models from "./zh-CN/models.ts";
import playground from "./zh-CN/playground.ts";
import plugins from "./zh-CN/plugins.ts";
import quality from "./zh-CN/quality.ts";
import sessions from "./zh-CN/sessions.ts";
import shell from "./zh-CN/shell.ts";
import system from "./zh-CN/system.ts";
import trace from "./zh-CN/trace.ts";
import traffic from "./zh-CN/traffic.ts";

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
