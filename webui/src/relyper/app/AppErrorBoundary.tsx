// relyper: Relyper-owned. Without a boundary an error while rendering (for
// example a page chunk of an old build that no longer exists) removed the
// whole UI and left a white page. This shows a way back instead (#129).
import React from "react";

type State = { failed: boolean };

export class AppErrorBoundary extends React.Component<
  { children: React.ReactNode },
  State
> {
  state: State = { failed: false };

  static getDerivedStateFromError(): State {
    return { failed: true };
  }

  componentDidCatch(error: unknown) {
    console.error("[relyper] UI error", error);
  }

  render() {
    if (!this.state.failed) return this.props.children;
    return (
      <div
        role="alert"
        style={{
          fontFamily: "system-ui, sans-serif",
          padding: "2rem",
          maxWidth: "32rem",
          margin: "0 auto",
        }}
      >
        <h2 style={{ fontSize: "1.25rem", fontWeight: 600 }}>
          The page could not be shown
        </h2>
        <p style={{ margin: "0.75rem 0 1.25rem" }}>
          This usually happens after an update. Loading the page again fixes it.
        </p>
        <button
          type="button"
          onClick={() => window.location.reload()}
          style={{
            padding: "0.5rem 1rem",
            borderRadius: "0.375rem",
            border: "1px solid currentColor",
            cursor: "pointer",
          }}
        >
          Reload page
        </button>
      </div>
    );
  }
}
