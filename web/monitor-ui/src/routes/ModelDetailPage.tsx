import { lazy, Suspense } from "react";
import { useUiVariant } from "@/app/featureFlags";

const Legacy = lazy(() => import("@/features/legacy/ModelDetailLegacy").then((module) => ({ default: module.ModelDetailLegacy })));
const Next = lazy(() => import("@/features/models/ModelDetailPage").then((module) => ({ default: module.ModelDetailPage })));

export function ModelDetailPage() {
  const variant = useUiVariant();
  return <Suspense fallback={null}>{variant === "next" ? <Next /> : <Legacy />}</Suspense>;
}
