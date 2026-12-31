import type { Finding } from "@/lib/api/schemas";

/*
 * Findings persist their English title and description; the read model carries
 * optional localized fields for the built-in detectors. The active console
 * language picks the display text, falling back to the stored English fields
 * when a custom or older finding has no translation.
 */
export type FindingText = {
  title: string;
  description: string;
};

export function localizedFindingText(
  finding: Pick<Finding, "title" | "description" | "title_zh" | "description_zh" | "category">,
  language: string,
): FindingText {
  const useChinese = language !== "en";
  const title = useChinese ? finding.title_zh || finding.title : finding.title;
  const description = useChinese ? finding.description_zh || finding.description : finding.description;
  return {
    title: title || finding.category || "",
    description: description || "",
  };
}
