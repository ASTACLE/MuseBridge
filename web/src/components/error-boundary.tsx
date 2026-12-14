import { Component, type ReactNode } from "react";
import { Button } from "@/components/ui/button";

/* Last-resort boundary: a page crash shows a recoverable card
 * instead of a blank window. Keyed by page in App so switching
 * pages resets it. */
export class ErrorBoundary extends Component<
  { children: ReactNode },
  { error: Error | null }
> {
  state: { error: Error | null } = { error: null };

  static getDerivedStateFromError(error: Error) {
    return { error };
  }

  componentDidCatch(error: Error) {
    console.error("page crashed:", error);
  }

  render() {
    if (!this.state.error) return this.props.children;
    return (
      <div className="flex flex-col items-start gap-3 rounded-xl bg-card p-4 shadow-card">
        <h2 className="text-base font-semibold">这个页面出错了</h2>
        <p className="text-sm break-all text-muted-foreground">
          {this.state.error.message || "未知错误"}
        </p>
        <div className="flex gap-2">
          <Button onClick={() => this.setState({ error: null })}>重试</Button>
          <Button variant="outline" onClick={() => window.location.reload()}>
            刷新窗口
          </Button>
        </div>
      </div>
    );
  }
}
