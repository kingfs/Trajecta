import { lazy, Suspense } from "react";
import { useUiVariant } from "@/app/featureFlags";

const Legacy = lazy(() => import("@/features/legacy/ChannelDetailLegacy").then((module) => ({ default: module.ProviderDetailPage })));
const Next = lazy(() => import("@/features/channels/ChannelDetailPage").then((module) => ({ default: module.ChannelDetailPage })));

export function ChannelDetailPage() {
  const variant = useUiVariant();
  return <Suspense fallback={null}>{variant === "next" ? <Next /> : <Legacy />}</Suspense>;
}

export { ChannelDetailPage as ProviderDetailPage };
