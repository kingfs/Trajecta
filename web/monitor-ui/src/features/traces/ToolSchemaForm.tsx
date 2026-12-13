import { InlineTag, type InlineTagTone } from "@/components/patterns/badges";
import { schemaAnnotations, schemaItems, schemaPropertyRows, schemaTypeLabel } from "@/lib/jsonSchema";

/*
 * A tool's parameters, drawn as the form the schema describes.
 *
 * The dialog used to print the raw JSON Schema, which answers "what is the
 * declaration" and not "what can I pass": `{"type":"object","properties":{...}}`
 * puts every parameter two levels down, and the one line a reader wants - the
 * name, its type, whether it is required - is spread across three of them. Here
 * each parameter is a row, nested objects and array elements are indented rows
 * under their parent, and the raw document stays behind the fold in the caller
 * for the keywords a form cannot say.
 */

type Translate = (key: string, values?: Record<string, unknown>) => string;

/*
 * A schema node the form reads. JSON Schema is free-form: the keyword values
 * are `unknown` here and narrowed where they are displayed, because the server
 * forwards whatever a provider declared and a newer keyword must not be a type
 * error.
 */
export type JsonSchemaObject = Record<string, unknown>;

// One declared parameter. `required` comes from the parent schema, which is
// where JSON Schema keeps it (jsonSchema.schemaPropertyRows reads it there).
export type SchemaPropertyRow = {
  name: string;
  schema: JsonSchemaObject;
  required: boolean;
};

export type ToolSchemaFormProps = {
  // The declaration as the trace records it: already-unwrapped schema objects
  // arrive here, but a malformed value is still possible, so it stays unknown
  // and the helpers decide how to read it.
  schema: unknown;
  t: Translate;
};

type SchemaRowProps = {
  name: string;
  schema: JsonSchemaObject;
  required: boolean;
  t: Translate;
};

const VALUE_TONES = new Map<string, InlineTagTone>([
  ["string", "accent"],
  ["number", "gold"],
  ["integer", "gold"],
  ["boolean", "green"],
  ["object", "default"],
  ["array", "default"],
]);

function typeTone(label: string): InlineTagTone {
  return VALUE_TONES.get(label) || "default";
}

export function ToolSchemaForm({ schema, t }: ToolSchemaFormProps) {
  const rows: SchemaPropertyRow[] = schemaPropertyRows(schema);
  if (!schema || (!rows.length && schemaItems(schema) === null)) {
    return <p className="tool-schema-empty m-0 font-sans text-sm text-faint">{t("traceDetail.schemaEmpty")}</p>;
  }
  // The object's own keywords belong to the form, not to a parameter: a closed
  // object and an element type describe what the caller may send as a whole.
  const annotations = schemaAnnotations(schema);
  return (
    <div className="tool-schema grid gap-3">
      {rows.map((row) => (
        <SchemaRow key={row.name} name={row.name} schema={row.schema} required={row.required} t={t} />
      ))}
      {/* An array at the top of a schema - a tool that takes one list - has no
          property to hang its element on. */}
      {!rows.length ? <SchemaRow name={t("traceDetail.schemaItems")} schema={schemaItems(schema) || {}} required={false} t={t} /> : null}
      {annotations.additionalProperties === false ? (
        <p className="tool-schema-constraint m-0 flex flex-wrap items-center gap-1.5 font-sans text-xs text-faint">
          {t("traceDetail.schemaClosed")}
        </p>
      ) : null}
    </div>
  );
}

function SchemaRow({ name, schema, required, t }: SchemaRowProps) {
  const annotations = schemaAnnotations(schema);
  // lib/jsonSchema is still JavaScript, so the keyword list arrives untyped;
  // unknown is what the renderers below can narrow safely.
  const values: unknown[] = annotations.values;
  const type = schemaTypeLabel(schema);
  const nested: SchemaPropertyRow[] = schemaPropertyRows(schema);
  const items: JsonSchemaObject | null = schemaItems(schema);
  const itemRows: SchemaPropertyRow[] = items ? schemaPropertyRows(items) : [];
  const description = typeof schema.description === "string" ? schema.description : "";
  const title = typeof schema.title === "string" ? schema.title : "";
  const constraints: string[] = [];
  if (annotations.format) {
    constraints.push(t("traceDetail.schemaFormat", { value: annotations.format }));
  }
  if (annotations.minimum !== undefined || annotations.maximum !== undefined) {
    constraints.push(t("traceDetail.schemaRange", { min: annotations.minimum ?? "-", max: annotations.maximum ?? "-" }));
  }
  if (annotations.pattern) {
    constraints.push(t("traceDetail.schemaPattern", { value: annotations.pattern }));
  }
  if (annotations.hasDefault) {
    constraints.push(t("traceDetail.schemaDefault", { value: formatScalar(annotations.defaultValue) }));
  }

  return (
    <div className="tool-schema-row grid gap-1">
      <div className="tool-schema-head flex flex-wrap items-center justify-between gap-3">
        <span className="tool-schema-name mono font-mono text-sm text-foreground">{name}</span>
        <span className="trace-tag-group flex flex-wrap items-center gap-1.5">
          {title ? <InlineTag>{title}</InlineTag> : null}
          <InlineTag tone={typeTone(type)}>{type}</InlineTag>
          <InlineTag tone={required ? "danger" : "default"}>
            {t(required ? "traceDetail.schemaRequired" : "traceDetail.schemaOptional")}
          </InlineTag>
        </span>
      </div>
      {description ? (
        <p className="tool-schema-description m-0 font-sans text-xs leading-relaxed text-muted-foreground">{description}</p>
      ) : null}
      {values.length ? (
        <p className="tool-schema-constraint m-0 flex flex-wrap items-center gap-1.5 font-sans text-xs text-faint">
          {t("traceDetail.schemaValues")}
          <span className="trace-tag-group flex flex-wrap items-center gap-1.5">
            {values.slice(0, 24).map((value, index) => (
              // biome-ignore lint/suspicious/noArrayIndexKey: an enum can repeat a value, so the position is what keeps the keys unique
              <InlineTag key={`${formatScalar(value)}-${index}`}>{formatScalar(value)}</InlineTag>
            ))}
          </span>
        </p>
      ) : null}
      {constraints.length ? (
        <p className="tool-schema-constraint m-0 flex flex-wrap items-center gap-1.5 font-sans text-xs text-faint">
          {constraints.join(" · ")}
        </p>
      ) : null}
      {/* An object parameter is a form of its own, indented under the row that
          declares it; the same goes for the object inside an array. */}
      {nested.length || itemRows.length ? (
        <div className="tool-schema-nested ml-1.5 grid gap-3 border-l border-border-subtle pl-3.5">
          {nested.map((row) => (
            <SchemaRow key={row.name} name={row.name} schema={row.schema} required={row.required} t={t} />
          ))}
          {itemRows.length ? (
            <>
              <p className="tool-schema-constraint m-0 flex flex-wrap items-center gap-1.5 font-sans text-xs text-faint">
                {t("traceDetail.schemaItems")}
              </p>
              {itemRows.map((row) => (
                <SchemaRow key={row.name} name={row.name} schema={row.schema} required={row.required} t={t} />
              ))}
            </>
          ) : null}
        </div>
      ) : null}
      {!nested.length && items && !itemRows.length ? (
        <p className="tool-schema-constraint m-0 flex flex-wrap items-center gap-1.5 font-sans text-xs text-faint">
          {t("traceDetail.schemaItemsOf", { type: schemaTypeLabel(items) })}
        </p>
      ) : null}
      {/* `additionalProperties: false` is a real constraint on the caller and a
          form that omitted it would be lying by omission. */}
      {annotations.additionalProperties === false ? (
        <p className="tool-schema-constraint m-0 flex flex-wrap items-center gap-1.5 font-sans text-xs text-faint">
          {t("traceDetail.schemaClosed")}
        </p>
      ) : null}
    </div>
  );
}

function formatScalar(value: unknown): string {
  if (value === null) {
    return "null";
  }
  // A string is quoted the way the raw schema quotes it: `default "."` says the
  // default is a string, where `default .` says nothing about it.
  if (typeof value === "string") {
    return JSON.stringify(value);
  }
  if (typeof value === "object") {
    try {
      return JSON.stringify(value);
    } catch {
      return String(value);
    }
  }
  return String(value);
}
