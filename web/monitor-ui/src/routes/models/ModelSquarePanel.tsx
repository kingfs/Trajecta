/*
 * The model square is now the inventory tab's table. This module keeps the old
 * import path alive for any caller that still names the square explicitly while
 * the page renders `ModelInventoryPanel`.
 */
export { ModelInventoryPanel as ModelSquarePanel } from "@/features/models/ModelInventoryTable";
