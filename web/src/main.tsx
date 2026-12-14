import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import App from "./App";
import "./index.css";
import { installSessionFetch } from "./lib/session";

installSessionFetch();

const rootEl = document.getElementById("root");
if (!rootEl) throw new Error("index.html 缺少 #root，界面没法挂载");
createRoot(rootEl).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
