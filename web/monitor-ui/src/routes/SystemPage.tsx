import { lazy, Suspense } from "react";
import { useUiVariant } from "@/app/featureFlags";

const Legacy = lazy(() => import("@/features/legacy/SystemLegacy").then((module) => ({ default: module.SystemLegacy })));
const Next = lazy(() => import("@/features/system/SystemPage").then((module) => ({ default: module.SystemPage })));

export function SystemPage() {
  const variant = useUiVariant();
  return <Suspense fallback={null}>{variant === "next" ? <Next /> : <Legacy />}</Suspense>;
}
