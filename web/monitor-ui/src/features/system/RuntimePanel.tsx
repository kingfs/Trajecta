import { HostPanel } from "@/routes/system/HostPanel";
import { ServerPanel } from "@/routes/system/ServerPanel";
import { AboutSection } from "./AboutSection";

/* Runtime = host + process, with About at the bottom (Task 3.37). */
export function RuntimePanel() {
  return (
    <div className="flex flex-col gap-4">
      <HostPanel />
      <ServerPanel />
      <AboutSection />
    </div>
  );
}
