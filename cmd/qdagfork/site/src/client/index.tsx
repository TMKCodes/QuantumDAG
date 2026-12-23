import { StrictMode } from "react";
import { hydrateRoot } from "react-dom/client";
import { HelmetProvider } from "react-helmet-async";
import { BrowserRouter } from "react-router";
import App from "./App";

const start = () => hydrateRoot(
  document.getElementById("root")!,
  <StrictMode>
    <HelmetProvider>
      <BrowserRouter>
        <App />
      </BrowserRouter>
    </HelmetProvider>
  </StrictMode>
);

// The scripts are async, so they can run before the whole page is here. React would find parts missing and start over.
if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", start);
else start();
