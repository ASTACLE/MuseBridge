// theme.tsx: light / dark / system theme, AxonHub-style.
//
// The choice is stored in localStorage ("musebridge-ui-theme") and
// the effective theme is applied as data-theme on <html>, so the
// tweakcn variable set in index.css switches. "system" follows the
// OS and updates when the OS changes. The toggle is a sun/moon
// button in the header with a dropdown (浅色 / 深色 / 跟随系统）
// and a checkmark on the current choices. Accent presets
// override the accent token family in index.css via
// data-accent (derived tints like the user bubble follow
// --primary); bridge blue is the default.

import {
  createContext,
  useContext,
  useEffect,
  useState,
  type ReactNode,
} from "react";
import { CheckIcon, MonitorIcon, MoonIcon, SunIcon } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";

export type ThemeChoice = "light" | "dark" | "system";

/* Accent presets: values are the data-accent names whose token
 * blocks live in index.css (one place defines the colors; this
 * list only names them for the menu). "bridge" is the default
 * bridge blue and needs no override block. */
export const ACCENT_PRESETS = [
  { value: "bridge", label: "桥蓝" },
  { value: "violet", label: "紫" },
  { value: "teal", label: "青" },
  { value: "green", label: "绿" },
  { value: "amber", label: "琥珀" },
  { value: "rose", label: "玫红" },
] as const;
export type AccentPreset = (typeof ACCENT_PRESETS)[number]["value"];
export function isAccentPreset(v: string | null): v is AccentPreset {
  return ACCENT_PRESETS.some((p) => p.value === v);
}

const STORAGE_KEY = "musebridge-ui-theme";
const ACCENT_STORAGE_KEY = "musebridge-accent";

function loadAccent(): AccentPreset {
  const saved = localStorage.getItem(ACCENT_STORAGE_KEY);
  return isAccentPreset(saved) ? saved : "bridge";
}

function loadChoice(): ThemeChoice {
  const saved = localStorage.getItem(STORAGE_KEY);
  if (saved === "light" || saved === "dark" || saved === "system") {
    return saved;
  }
  return "system";
}

function systemTheme(): "light" | "dark" {
  return window.matchMedia("(prefers-color-scheme: dark)").matches
    ? "dark"
    : "light";
}

type ThemeState = {
  choice: ThemeChoice;
  effective: "light" | "dark";
  setChoice: (c: ThemeChoice) => void;
  accent: AccentPreset;
  setAccent: (a: AccentPreset) => void;
};

const ThemeContext = createContext<ThemeState>({
  choice: "system",
  effective: "light",
  setChoice: () => {},
  accent: "bridge",
  setAccent: () => {},
});

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [choice, setChoiceState] = useState<ThemeChoice>(loadChoice);
  const [accent, setAccentState] = useState<AccentPreset>(loadAccent);
  const [system, setSystem] = useState<"light" | "dark">(systemTheme);

  useEffect(() => {
    const mq = window.matchMedia("(prefers-color-scheme: dark)");
    const onChange = () => setSystem(mq.matches ? "dark" : "light");
    mq.addEventListener("change", onChange);
    return () => mq.removeEventListener("change", onChange);
  }, []);

  const effective = choice === "system" ? system : choice;

  useEffect(() => {
    document.documentElement.setAttribute("data-theme", effective);
  }, [effective]);

  useEffect(() => {
    document.documentElement.setAttribute("data-accent", accent);
  }, [accent]);

  const setChoice = (c: ThemeChoice) => {
    localStorage.setItem(STORAGE_KEY, c);
    setChoiceState(c);
  };

  const setAccent = (a: AccentPreset) => {
    localStorage.setItem(ACCENT_STORAGE_KEY, a);
    setAccentState(a);
  };

  return (
    <ThemeContext.Provider
      value={{ choice, effective, setChoice, accent, setAccent }}
    >
      {children}
    </ThemeContext.Provider>
  );
}

export function useTheme() {
  return useContext(ThemeContext);
}

const OPTIONS: { value: ThemeChoice; label: string; icon: typeof SunIcon }[] = [
  { value: "light", label: "浅色", icon: SunIcon },
  { value: "dark", label: "深色", icon: MoonIcon },
  { value: "system", label: "跟随系统", icon: MonitorIcon },
];

export function ThemeToggle() {
  const { choice, effective, setChoice, accent, setAccent } = useTheme();
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button
            variant="ghost"
            size="icon"
            aria-label="切换主题"
            title="切换主题"
            className="mb-hit mb-hit-6 size-8 shrink-0 rounded-full text-muted-foreground transition-all hover:bg-muted hover:text-foreground active:scale-95"
          />
        }
      >
        {effective === "dark" ? (
          <MoonIcon className="size-[18px]" strokeWidth={1.8} />
        ) : (
          <SunIcon className="size-[18px]" strokeWidth={1.8} />
        )}
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        {OPTIONS.map((o) => (
          <DropdownMenuItem key={o.value} onClick={() => setChoice(o.value)}>
            <o.icon />
            {o.label}
            {choice === o.value && <CheckIcon className="ml-auto" />}
          </DropdownMenuItem>
        ))}
        <DropdownMenuSeparator />
        <DropdownMenuGroup>
          <DropdownMenuLabel>强调色</DropdownMenuLabel>
          {ACCENT_PRESETS.map((p) => (
          <DropdownMenuItem
            key={p.value}
            aria-label={`强调色：${p.label}`}
            onClick={() => setAccent(p.value)}
          >
            <span className="mb-accent-swatch" data-swatch={p.value} />
            {p.label}
            {accent === p.value && <CheckIcon className="ml-auto" />}
          </DropdownMenuItem>
          ))}
        </DropdownMenuGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
