import { RequestsTable, type RequestsTableProps } from "@/features/traffic/RequestsTable";

/*
 * The request list the rest of the console mounts (overview attention, upstream
 * detail, session traces) is the same table as the traffic page now. This
 * module keeps the legacy import path and prop names so those callers keep
 * their own filtering, failure grouping, child-exchange and link behaviour
 * without a second row implementation to drift from the traffic list.
 */
export type RequestListProps = RequestsTableProps;

export function RequestList(props: RequestListProps) {
  return <RequestsTable {...props} />;
}
