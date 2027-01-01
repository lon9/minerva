import { createLogoutPage } from "@minerva/auth";
import { getAuthConfig } from "./config";

/** Renders at /logout; see createLogoutPage in @minerva/auth. */
export const LogoutPage = createLogoutPage({ getAuthConfig });
