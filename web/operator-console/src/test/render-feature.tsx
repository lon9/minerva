import { initializeI18n } from "@minerva/i18n";
import { ToastProvider } from "@minerva/ui";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { type RenderResult, render } from "@testing-library/react";
import React from "react";
import { MemoryRouter, useLocation } from "react-router-dom";

initializeI18n();

function Location(): React.ReactElement {
  const { pathname, search } = useLocation();
  return <span data-testid="location">{pathname + search}</span>;
}

/** Renders a feature with the providers the app shell supplies (query, router, toasts, i18n). */
export function renderFeature(
  ui: React.ReactElement,
  { route = "/", state }: { route?: string; state?: unknown } = {},
): RenderResult {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter
        initialEntries={[
          { pathname: route.split("?")[0], search: route.includes("?") ? `?${route.split("?")[1]}` : "", state },
        ]}
      >
        <ToastProvider closeLabel="Close notification">
          {ui}
          <Location />
        </ToastProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}
