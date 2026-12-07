import { TabbedPage } from "@/components/patterns/tabbed-page";
import { useI18n } from "../lib/i18n";
import { ConnectPanel } from "./access/ConnectPanel";
import { TokensPanel } from "./access/TokensPanel";

// 接入 groups the two halves of "let a client talk to the proxy": the protocol
// entrypoint cheat sheet, and the tokens that authenticate the client.
export function AccessPage() {
  const { t } = useI18n();
  return (
    <TabbedPage
      title={t("nav.access")}
      tabs={[
        { id: "clients", label: t("access.tabClients"), element: <ConnectPanel /> },
        { id: "tokens", label: t("access.tabTokens"), element: <TokensPanel /> },
      ]}
    />
  );
}
