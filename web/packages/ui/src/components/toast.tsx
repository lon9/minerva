import * as ToastPrimitive from "@radix-ui/react-toast";
import { X } from "lucide-react";
import * as React from "react";
import { cn } from "../utils/cn";

const TOAST_DURATION_MS = 5000;
/** Errors stay until dismissed: a 5 s toast is easy to miss, and the message may be needed to report the problem. */
const PERSISTENT_DURATION_MS = Number.POSITIVE_INFINITY;

export interface ToastOptions {
  title: React.ReactNode;
  description?: React.ReactNode;
  variant?: "default" | "destructive";
}

interface ToastItem extends ToastOptions {
  id: number;
}

interface ToastContextValue {
  toast: (options: ToastOptions) => void;
}

const ToastContext = React.createContext<ToastContextValue | null>(null);

export interface ToastProviderProps {
  children: React.ReactNode;
  /** Accessible name for the close button (pass a translated string). */
  closeLabel: string;
}

function ToastProvider({ children, closeLabel }: ToastProviderProps) {
  const [items, setItems] = React.useState<readonly ToastItem[]>([]);
  const nextId = React.useRef(0);

  const toast = React.useCallback((options: ToastOptions) => {
    nextId.current += 1;
    const item = { ...options, id: nextId.current };
    setItems((current) => [...current, item]);
  }, []);

  const remove = (id: number) => setItems((current) => current.filter((item) => item.id !== id));
  const value = React.useMemo(() => ({ toast }), [toast]);

  return (
    <ToastContext.Provider value={value}>
      <ToastPrimitive.Provider duration={TOAST_DURATION_MS} swipeDirection="right">
        {children}
        {items.map((item) => (
          <ToastPrimitive.Root
            key={item.id}
            duration={item.variant === "destructive" ? PERSISTENT_DURATION_MS : TOAST_DURATION_MS}
            onOpenChange={(open) => {
              if (!open) remove(item.id);
            }}
            className={cn(
              "relative flex items-start gap-3 rounded-lg border bg-popover p-4 pr-10 text-popover-foreground shadow-lg",
              item.variant === "destructive" ? "border-destructive" : "border-border",
            )}
          >
            <div className="grid gap-1">
              <ToastPrimitive.Title
                className={cn("text-sm font-semibold", item.variant === "destructive" && "text-destructive")}
              >
                {item.title}
              </ToastPrimitive.Title>
              {item.description ? (
                <ToastPrimitive.Description className="text-sm text-muted-foreground">
                  {item.description}
                </ToastPrimitive.Description>
              ) : null}
            </div>
            <ToastPrimitive.Close
              aria-label={closeLabel}
              className="absolute right-2 top-2 rounded-sm p-1 text-muted-foreground hover:text-foreground"
            >
              <X className="size-4" aria-hidden="true" />
            </ToastPrimitive.Close>
          </ToastPrimitive.Root>
        ))}
        <ToastPrimitive.Viewport className="fixed bottom-4 right-4 z-[100] flex w-96 max-w-[calc(100vw-2rem)] flex-col gap-2 outline-none" />
      </ToastPrimitive.Provider>
    </ToastContext.Provider>
  );
}

function useToast(): ToastContextValue {
  const ctx = React.useContext(ToastContext);
  if (!ctx) throw new Error("useToast must be used within a ToastProvider");
  return ctx;
}

export { ToastProvider, useToast };
