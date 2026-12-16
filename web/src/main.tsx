import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { BrowserRouter } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import "@fontsource-variable/inter/index.css";
import "@fontsource-variable/jetbrains-mono/index.css";
import "./styles/base.css";
import { Unlock } from "./app/Unlock";
import { App } from "./app/App";

const client = new QueryClient({
  defaultOptions: {
    queries: { retry: false, staleTime: 10000, networkMode: "always" },
    mutations: { networkMode: "always" },
  },
});
createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={client}>
      <BrowserRouter>
        <Unlock>
          <App />
        </Unlock>
      </BrowserRouter>
    </QueryClientProvider>
  </StrictMode>,
);
