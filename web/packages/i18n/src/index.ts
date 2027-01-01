import i18next from "i18next";
import { initReactI18next } from "react-i18next";
import enTranslations from "./locales/en.json";
import jaTranslations from "./locales/ja.json";

export const SUPPORTED_LOCALES = ["en", "ja"] as const;
export type Locale = (typeof SUPPORTED_LOCALES)[number];
export const DEFAULT_LOCALE: Locale = "en";
export const LOCALE_STORAGE_KEY = "minerva.locale";

function isLocale(value: string | null | undefined): value is Locale {
  return (SUPPORTED_LOCALES as readonly string[]).includes(value ?? "");
}

// Stored choice wins, then the first browser language whose primary subtag we
// support, then English (the canonical catalog).
export function detectLocale(
  browserLanguages: readonly string[] = typeof navigator === "undefined" ? [] : navigator.languages,
): Locale {
  try {
    const stored = localStorage.getItem(LOCALE_STORAGE_KEY);
    if (isLocale(stored)) return stored;
  } catch {
    // Storage may be blocked; fall through to browser detection.
  }
  for (const language of browserLanguages) {
    const primary = language.toLowerCase().split("-")[0];
    if (isLocale(primary)) return primary;
  }
  return DEFAULT_LOCALE;
}

export function currentLocale(): Locale {
  return isLocale(i18next.language) ? i18next.language : DEFAULT_LOCALE;
}

export async function setLocale(locale: Locale): Promise<void> {
  try {
    localStorage.setItem(LOCALE_STORAGE_KEY, locale);
  } catch {
    // Storage may be blocked; the choice then only lasts for this session.
  }
  await i18next.changeLanguage(locale);
  document.documentElement.lang = locale;
}

export function initializeI18n(): void {
  if (i18next.isInitialized) {
    return;
  }

  const lng = detectLocale();
  document.documentElement.lang = lng;

  i18next.use(initReactI18next).init({
    lng,
    fallbackLng: DEFAULT_LOCALE,
    supportedLngs: [...SUPPORTED_LOCALES],
    ns: ["translation"],
    defaultNS: "translation",
    resources: {
      en: { translation: enTranslations },
      ja: { translation: jaTranslations },
    },
    interpolation: {
      escapeValue: false, // React already escapes values
    },
  });
}

export { useTranslation } from "react-i18next";
export { formatDate, formatDateTime, formatNumber, formatRelativeTime } from "./format";
