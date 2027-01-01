import { setupWorker } from "msw/browser";
import { createMockController, type MockController } from "./handlers";

declare global {
  interface Window {
    /** Dev/Playwright handle: window.__minervaMock.setState("<service>/<method>", "empty"). */
    __minervaMock?: MockController;
  }
}

/** Starts the MSW service worker with handlers for every generated RPC. */
export async function startMocking(): Promise<MockController> {
  const controller = createMockController();
  await setupWorker(...controller.handlers).start({
    onUnhandledFrame: "bypass",
    quiet: true,
  });
  window.__minervaMock = controller;
  return controller;
}
