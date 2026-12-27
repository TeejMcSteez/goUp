import { useState, type ReactNode } from "react";
import StatusMessage from "../config/StatusMessage";
import { btnBase } from "../config/FormPanel";
import { passkeyErrorMessage } from "../../lib/passkey";

interface AuthPageProps {
  title: string;
  description: string;
  submitLabel: string;
  // resolves once the user is signed in
  onSubmit: () => Promise<void>;
  children?: ReactNode;
}

export default function AuthPage({
  title,
  description,
  submitLabel,
  onSubmit,
  children,
}: AuthPageProps) {
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  const handleSubmit = async (e: React.SubmitEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      await onSubmit();
      window.location.replace("/");
    } catch (err) {
      setError(passkeyErrorMessage(err));
      setBusy(false);
    }
  };

  return (
    <main className="flex min-h-screen items-center justify-center p-4 animate-fade-in">
      <form
        onSubmit={handleSubmit}
        className="flex w-full max-w-sm flex-col gap-4 rounded-2xl border border-border bg-surface p-6 shadow-md"
      >
        <h1 className="m-0 text-2xl font-semibold text-primary">{title}</h1>
        <p className="m-0 text-sm text-muted">{description}</p>
        {children}
        <StatusMessage message={error} isError />
        <button
          type="submit"
          disabled={busy}
          className={`${btnBase} border-primary text-primary hover:bg-primary/10`}
        >
          {busy ? "Waiting for passkey…" : submitLabel}
        </button>
      </form>
    </main>
  );
}
