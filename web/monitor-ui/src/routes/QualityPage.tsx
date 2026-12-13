import { lazy, Suspense } from "react";
import { useUiVariant } from "@/app/featureFlags";

const Legacy = lazy(() => import("@/features/legacy/QualityLegacy").then((module) => ({ default: module.QualityLegacy })));
const Next = lazy(() => import("@/features/quality/QualityPage").then((module) => ({ default: module.QualityPage })));

export function QualityPage() {
  const variant = useUiVariant();
  return <Suspense fallback={null}>{variant === "next" ? <Next /> : <Legacy />}</Suspense>;
}
