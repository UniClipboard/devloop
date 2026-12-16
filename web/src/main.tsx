import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "./styles.css";
import { App } from "./App";
import { AgentBlocksShowcase } from "./components/AgentBlocksShowcase";

const searchParams = new URLSearchParams(window.location.search);
const previewParam = searchParams.get("preview");
const isBlocksPreview = previewParam === "agent-blocks" || previewParam === "agent-loop";
if (searchParams.get("theme") === "light") {
  document.documentElement.classList.remove("dark");
  document.documentElement.setAttribute("data-theme", "light");
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    {isBlocksPreview ? <AgentBlocksShowcase /> : <App />}
  </StrictMode>,
);
