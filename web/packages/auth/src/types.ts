/**
 * Shared between context.tsx (React state) and callback.ts (framework-agnostic
 * OAuth2 callback handling) so the latter does not need to depend on the former.
 */
export interface CurrentUser {
  id: string;
  email: string;
}
