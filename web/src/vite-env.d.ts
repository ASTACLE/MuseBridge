/// <reference types="vite/client" />

/* Frameless-shell runtime injected by MyGo on window. Declared
 * here so callers read window.mygo directly instead of
 * force-casting window through unknown. Absent in a plain
 * browser, hence optional. */
interface MyGoWindow {
  minimize: () => void;
  toggleMaximize: () => void;
  isMaximized: () => Promise<boolean> | boolean;
  close: () => void;
}

interface Window {
  mygo?: { window?: MyGoWindow };
}
