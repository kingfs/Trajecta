/** Set a query parameter, or delete it when the value is blank. */
export function setUrlParam(params: URLSearchParams, key: string, value: unknown) {
  if (value && String(value).trim()) {
    params.set(key, String(value).trim());
    return;
  }
  params.delete(key);
}
