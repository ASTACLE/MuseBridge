// theme.tsx: light / dark / system theme, AxonHub-style.
//
// The choice is stored in localStorage ("musebridge-ui-theme") and
// the effective theme is applied as data-theme on <html>, so the
// tweakcn variable set in index.css switches. "system" follows the
// OS and updates when the OS changes. The toggle is a sun/moon
// button in the header with a dropdown (浅色 / 深色 / 跟随系统）
// and a checkmark on the current choice. Accent color comes from
// the tweakcn preset; there is no separate color menu and no font
// menu.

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
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";

export type ThemeChoice = "light" | "dark" | "system";

const STORAGE_KEY = "musebridge-ui-theme";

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
};

const ThemeContext = createContext<ThemeState>({
  choice: "system",
  effective: "light",
  setChoice: () => {},
});

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [choice, setChoiceState] = useState<ThemeChoice>(loadChoice);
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

  const setChoice = (c: ThemeChoice) => {
    localStorage.setItem(STORAGE_KEY, c);
    setChoiceState(c);
  };

  return (
    <ThemeContext.Provider value={{ choice, effective, setChoice }}>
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
  const { choice, effective, setChoice } = useTheme();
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
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
