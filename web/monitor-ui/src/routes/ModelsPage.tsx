import { lazy, Suspense } from "react";
import { useUiVariant } from "@/app/featureFlags";

const Legacy = lazy(() => import("@/features/legacy/ModelsLegacy").then((module) => ({ default: module.ModelsLegacy })));
const Next = lazy(() => import("@/features/models/ModelsPage").then((module) => ({ default: module.ModelsPage })));

export function ModelsPage() {
  const variant = useUiVariant();
  return <Suspense fallback={null}>{variant === "next" ? <Next /> : <Legacy />}</Suspense>;
}
