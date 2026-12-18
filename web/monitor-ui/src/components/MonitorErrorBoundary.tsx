import { Component, type ReactNode } from "react";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { useI18n } from "@/lib/i18n";

/*
 * The last line of defence for a page render.
 *
 * A thrown error inside a route used to leave the shell with a blank outlet and
 * an English fallback; the fallback now names the failure in the reader's
 * language and offers the two actions that can recover: retry this page, or go
 * back to where the reader came from.
 *
 * `reset()` runs before the reload. Reloading from a crashed tree without
 * clearing the error state is the classic loop: the same route mounts, throws
 * again before the navigation paints, and the reload timer fires forever.
 */
type Props = { children: ReactNode };
type State = { error: Error | null };

export class MonitorErrorBoundary extends Component<Props, State> {
  constructor(props: Props) {
    super(props);
    this.state = { error: null };
  }

  static getDerivedStateFromError(error: unknown): State {
    return { error: error instanceof Error ? error : new Error(String(error)) };
  }

  override componentDidCatch(error: unknown) {
    // Kept for the console and for an optional reporting hook; the page-level
    // toast is not the place for a render failure.
    console.error("Monitor page render failed", error);
  }

  private reset = () => this.setState({ error: null });

  private retry = () => {
    this.reset();
    window.location.reload();
  };

  override render() {
    if (!this.state.error) {
      return this.props.children;
    }
    return <ErrorFallback message={this.state.error.message} onRetry={this.retry} onBack={() => window.history.back()} />;
  }
}

/** Function child so the copy goes through the translation hook. */
function ErrorFallback({ message, onRetry, onBack }: { message: string; onRetry: () => void; onBack: () => void }) {
  const { t } = useI18n();
  return (
    <div className="shell shell-list" data-slot="error-boundary">
      <Card as="section">
        <div className="panel-head">
          <div>
            <h2>{t("common.renderErrorTitle")}</h2>
          </div>
        </div>
        <p className="event-message">{message || t("common.renderErrorBody")}</p>
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="default" onClick={onRetry}>
            {t("common.retry")}
          </Button>
          <Button variant="subtle" onClick={onBack}>
            {t("common.back")}
          </Button>
        </div>
      </Card>
    </div>
  );
}
