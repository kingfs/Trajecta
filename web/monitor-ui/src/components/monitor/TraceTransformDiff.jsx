import React, { useMemo } from "react";
import { EmptyState } from "../common/EmptyState";
import { useI18n } from "../../lib/i18n";

/*
 * The 转换 diff: the request the client sent, beside the request that was put
 * on the wire.
 *
 * The forwarding path keeps those as two different values - alias rewrite,
 * protocol conversion and masking all produce a `Body.Client` / `Body.Wire`
 * pair - but the trace detail hands this view a single `raw` payload, so the
 * upstream side is read from whichever recorded shape carries it and falls
 * back to the client body. That fallback is deliberate: a trace with no
 * recorded wire body is a trace where nothing was rewritten, and saying so is
 * more useful than an empty column.
 *
 * This is a side-by-side view, not a character diff. The reader's question is
 * "did the model name change, did the shape change, how much longer is it",
 * and the length line answers the third without a diff algorithm.
 */

function pick(...values) {
  for (const value of values) {
    if (typeof value === "string" && value.trim()) {
      return value;
    }
  }
  return "";
}

function readClientBody(raw) {
  return pick(
    raw?.request?.body,
    raw?.request?.raw,
    raw?.request?.text,
    raw?.client?.request?.body,
    raw?.client?.request?.raw,
    raw?.request_body,
    raw?.request_protocol,
  );
}

function readUpstreamBody(raw, clientBody) {
  return pick(
    raw?.upstream?.request?.body,
    raw?.upstream?.request?.raw,
    raw?.upstream_request?.body,
    raw?.upstream_request?.raw,
    raw?.wire?.request?.body,
    raw?.wire?.request?.raw,
    raw?.upstream?.request_body,
    raw?.upstream_request_body,
    // A recorded exchange that kept only one request body is a pass-through.
    clientBody,
  );
}

function byteLength(value) {
  return new TextEncoder().encode(value).length;
}

export function TraceTransformDiff({ raw = null, t }) {
  const i18n = useI18n();
  const translate = t || i18n.t;

  const model = useMemo(() => {
    const client = readClientBody(raw);
    const upstream = readUpstreamBody(raw, client);
    return {
      client,
      upstream,
      clientBytes: byteLength(client),
      upstreamBytes: byteLength(upstream),
      identical: client === upstream,
    };
  }, [raw]);

  if (!model.client && !model.upstream) {
    return <EmptyState title={translate("common.empty")} detail={translate("traceDetail.noTimelineEventsDetail")} compact />;
  }

  const delta = model.upstreamBytes - model.clientBytes;

  return (
    <section className="breakdown-card">
      <div className="breakdown-title">{translate("traceDetail.requestAndResponse")}</div>

      {model.identical ? (
        <div className="trace-subline">
          {translate("lineage.clientRequest")} {"->"} {translate("common.upstream")}: {translate("channelDetail.unchanged")}
        </div>
      ) : (
        <>
          <div className="trace-subline mono">
            {translate("masks.length", { length: model.clientBytes })} {"->"}{" "}
            {translate("masks.length", { length: model.upstreamBytes })}
            {delta === 0 ? "" : ` (${delta > 0 ? "+" : ""}${delta})`}
          </div>
          <div className="raw-grid">
            <section className="protocol-column">
              <div className="protocol-head">{translate("lineage.clientRequest")}</div>
              <pre className="code-block" style={{ whiteSpace: "pre", overflowX: "auto", margin: 0 }}>
                {model.client || "-"}
              </pre>
            </section>
            <section className="protocol-column">
              <div className="protocol-head">{translate("common.upstream")}</div>
              <pre className="code-block" style={{ whiteSpace: "pre", overflowX: "auto", margin: 0 }}>
                {model.upstream || "-"}
              </pre>
            </section>
          </div>
        </>
      )}
    </section>
  );
}