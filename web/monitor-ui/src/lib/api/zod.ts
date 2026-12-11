import { z } from "zod";

// The Monitor is served under `script-src 'self'`. Zod's JIT capability probe
// calls `new Function("")` and is counted as a CSP violation even though the
// throw is swallowed. Configure it once at the single runtime import point so
// every consumer - read contracts, write contracts and the live page - shares
// the same jitless setting before any schema is parsed. Importing zod directly
// can load a chunk that parses before a contract module has run this line.
z.config({ jitless: true });

export { z };
