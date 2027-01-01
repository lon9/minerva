import { AuthProvider } from "@minerva/auth";
import { initializeI18n, useTranslation } from "@minerva/i18n";
import { ThemeProvider, ToastProvider } from "@minerva/ui";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ReactNode } from "react";

initializeI18n();

const queryClient = new QueryClient();

interface ProvidersProps {
  children: ReactNode;
}

export function Providers({ children }: ProvidersProps): ReactNode {
  const { t } = useTranslation();
  return (
    <ThemeProvider>
      <QueryClientProvider client={queryClient}>
        <ToastProvider closeLabel={t("common.closeNotification")}>
          <AuthProvider>{children}</AuthProvider>
        </ToastProvider>
      </QueryClientProvider>
    </ThemeProvider>
  );
}
