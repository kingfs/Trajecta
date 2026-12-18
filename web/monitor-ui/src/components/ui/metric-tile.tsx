import type React from "react";
import { Stat } from "@/components/patterns/stat-strip";
import { Sparkline, type SparklineTone } from "./sparkline";

/*
 * @deprecated Use `Stat` from `@/components/patterns/stat-strip`.
 *
 * `Stat` absorbed the two capabilities this tile owned (`spark` and
 * `emphasis`), so this module keeps only the export name and the prop
 * translation for one release; Task 2.23 removes it.
 */
export type MetricTileProps = {
  label: string;
  value: React.ReactNode;
  detail?: React.ReactNode;
  spark?: number[];
  tone?: "default" | "success" | "warning" | "danger" | "accent";
  emphasis?: boolean;
  title?: string;
  className?: string;
};

const SPARK_TONE: Record<NonNullable<MetricTileProps["tone"]>, SparklineTone> = {
  default: "data",
  success: "success",
  warning: "warning",
  danger: "danger",
  accent: "accent",
};

const STAT_TONE: Record<NonNullable<MetricTileProps["tone"]>, "default" | "success" | "warning" | "danger" | "brand"> = {
  default: "default",
  success: "success",
  warning: "warning",
  danger: "danger",
  accent: "brand",
};

export function MetricTile({ label, value, detail, spark, tone = "default", emphasis = false, title, className }: MetricTileProps) {
  return (
    <Stat
      label={label}
      value={value}
      detail={detail}
      tone={STAT_TONE[tone]}
      emphasis={emphasis}
      title={title}
      className={className}
      spark={spark && spark.length > 1 ? <Sparkline values={spark} tone={SPARK_TONE[tone]} width={72} height={20} /> : undefined}
    />
  );
}
