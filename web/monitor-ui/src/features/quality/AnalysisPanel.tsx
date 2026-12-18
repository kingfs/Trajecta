import { AnalysisPanel as AnalysisJobsPanel } from "@/routes/quality/AnalysisPanel";
import { DataHealthPanel } from "./DataHealthPanel";

/* Analysis = re-analysis jobs + queue health (Task 3.35). */
export function AnalysisPanel() {
  return (
    <div className="flex flex-col gap-4">
      <AnalysisJobsPanel />
      <DataHealthPanel />
    </div>
  );
}
