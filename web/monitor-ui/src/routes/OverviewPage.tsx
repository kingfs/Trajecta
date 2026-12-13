import { lazy, Suspense } from "react";
import { useUiVariant } from "@/app/featureFlags";

const Legacy = lazy(() => import("@/features/legacy/OverviewLegacy").then((module) => ({ default: module.OverviewLegacy })));
const Next = lazy(() => import("@/features/overview/OverviewPage").then((module) => ({ default: module.OverviewPage })));

export function OverviewPage() {
  const variant = useUiVariant();
  return <Suspense fallback={null}>{variant === "next" ? <Next /> : <Legacy />}</Suspense>;
}
