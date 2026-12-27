import React from "react";
import ReactDOM from "react-dom/client";
import Root from "./components/Root";
import LoginPage from "./components/auth/LoginPage";
import SignUpPage from "./components/auth/SignUpPage";
import "./style.css";

// Served by the passkey gate in server/webauthn.go; these render without Root
// so they don't open the live connection, which needs a session.
const AUTH_PAGES: Record<string, React.ComponentType> = {
  "/login": LoginPage,
  "/signup": SignUpPage,
};
const Page = AUTH_PAGES[window.location.pathname] ?? Root;

ReactDOM.createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <Page />
  </React.StrictMode>,
);
