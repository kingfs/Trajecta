import { SessionsTable, type SessionsTableProps } from "@/features/traffic/SessionsTable";

/*
 * The legacy session-list import path. The traffic panel mounts SessionsTable
 * directly; this wrapper keeps the old module and prop name for any remaining
 * caller without a second session row implementation.
 */
export type SessionListProps = SessionsTableProps;

export function SessionList(props: SessionListProps) {
  return <SessionsTable {...props} />;
}
