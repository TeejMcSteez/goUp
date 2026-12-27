import { useState } from "react";
import AuthPage from "./AuthPage";
import StatusMessage from "../config/StatusMessage";
import { inputClass } from "../config/FormPanel";
import { registerPasskey } from "../../lib/passkey";

export default function SignUpPage() {
  const [name, setName] = useState("");
  // in the fragment so it's never sent to the server as part of the URL
  const token = new URLSearchParams(window.location.hash.slice(1)).get("token");

  if (!token) {
    return (
      <main className="flex min-h-screen items-center justify-center p-4">
        <StatusMessage
          message="You need a referral link to sign up. Ask an existing user for one."
          isError
        />
      </main>
    );
  }

  return (
    <AuthPage
      title="Sign up for goUp"
      description="Pick a name and register a passkey. This link works once."
      submitLabel="Register passkey"
      onSubmit={() => registerPasskey(token, name)}
    >
      <label className="flex flex-col gap-1 text-[0.85rem] font-medium text-muted">
        Name
        <input
          className={inputClass}
          type="text"
          autoComplete="username"
          maxLength={64}
          required
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
      </label>
    </AuthPage>
  );
}
