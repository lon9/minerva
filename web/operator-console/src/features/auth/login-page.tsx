import { createLoginPage } from "@minerva/auth";
import { getAuthConfig } from "./config";

/** Renders at /login; see createLoginPage in @minerva/auth. */
export const LoginPage = createLoginPage({ getAuthConfig });
