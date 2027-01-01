// Must match e2e/web_console_test.go's webConsoleE2EGoogleEmail exactly: that
// Go harness runs an in-process mock OIDC identity provider (e2e/mock_google_test.go)
// that signs the user in with this email. Real IdP credentials aren't available
// here, the same convention as the rest of the repo's e2e/ package.
export const GOOGLE_MOCK_EMAIL = "web-console-e2e-user@example.com";
