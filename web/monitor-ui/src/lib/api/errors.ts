import type { JSONPayload } from "../api";

/*
 * One error type for every API failure.
 *
 * Monitor handlers answer `{error: "message", code}` today; the shared apierr
 * monitor envelope is `{error: {code, message, details}}`. Both normalise here
 * so a caller can branch on `code` without parsing prose, and keeps
 * `payload`/`status` for the screens that already rendered them.
 */

export interface ApiErrorInit {
  code?: string;
  status: number;
  details?: JSONPayload;
  payload?: JSONPayload;
}

export class ApiError extends Error {
  readonly code: string;
  readonly status: number;
  readonly details: JSONPayload;
  readonly payload: JSONPayload;

  constructor(message: string, init: ApiErrorInit) {
    super(message);
    this.name = "ApiError";
    this.code = init.code || "unknown";
    this.status = init.status;
    this.details = init.details || {};
    this.payload = init.payload || {};
  }
}

function messageFromPayload(payload: JSONPayload): string {
  const error = payload?.error;
  if (typeof error === "string" && error) return error;
  if (error && typeof error === "object") {
    const message = (error as JSONPayload).message;
    if (typeof message === "string" && message) return message;
  }
  if (typeof payload?.error_text === "string" && payload.error_text) return payload.error_text;
  return "";
}

export function apiErrorFromResponse(status: number, payload: JSONPayload): ApiError {
  const error = payload?.error;
  const structured = error && typeof error === "object" ? (error as JSONPayload) : null;
  // New envelopes nest the code; the transitional Monitor envelope appends it
  // beside the legacy `error` string.
  const code = typeof structured?.code === "string" ? structured.code : typeof payload?.code === "string" ? payload.code : "";
  const details = structured?.details && typeof structured.details === "object" ? structured.details : {};
  const message = messageFromPayload(payload) || `request failed: ${status}`;
  return new ApiError(message, { code, status, details, payload });
}
