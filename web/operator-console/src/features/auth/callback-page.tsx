import { createCallbackPage } from "@minerva/auth";
import { getAuthConfig } from "./config";

/** Renders at /auth/callback; see createCallbackPage in @minerva/auth. */
export const CallbackPage = createCallbackPage({ getAuthConfig });
