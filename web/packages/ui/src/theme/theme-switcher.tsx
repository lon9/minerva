import { Select } from "../components/select";
import { type ThemePreference, useTheme } from "./theme";

export interface ThemeSwitcherLabels {
  label: string;
  light: string;
  dark: string;
  system: string;
}

const PREFERENCES: readonly ThemePreference[] = ["light", "dark", "system"];

function ThemeSwitcher({ labels, className }: { labels: ThemeSwitcherLabels; className?: string }) {
  const { preference, setPreference } = useTheme();
  return (
    <Select
      aria-label={labels.label}
      className={className}
      value={preference}
      onValueChange={(value) => setPreference(value as ThemePreference)}
      options={PREFERENCES.map((value) => ({ value, label: labels[value] }))}
    />
  );
}

export { ThemeSwitcher };
