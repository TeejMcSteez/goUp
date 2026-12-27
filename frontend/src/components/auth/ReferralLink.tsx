import { useState } from "react";
import StatusMessage from "../config/StatusMessage";
import { btnBase, inputClass } from "../config/FormPanel";

interface Referral {
  link: string;
  expiresAt: string;
}

export default function ReferralLink() {
  const [referral, setReferral] = useState<Referral | null>(null);
  const [error, setError] = useState<string>();

  const handleCreate = async () => {
    setError(undefined);
    try {
      const res = await fetch("/api/auth/referral", { method: "POST" });
      if (!res.ok) throw new Error(await res.text());
      setReferral((await res.json()) as Referral);
    } catch (err) {
      setError((err as Error).message);
    }
  };

  return (
    <div className="flex flex-col gap-4 p-4">
      <p className="m-0 text-sm text-muted">
        Creates a link that lets one person register a passkey. They get full
        access, including settings.
      </p>
      <StatusMessage message={error} isError />
      {referral && (
        <label className="flex flex-col gap-1 text-[0.85rem] font-medium text-muted">
          Works once, expires {new Date(referral.expiresAt).toLocaleString()}.
          Copy it now, it won't be shown again.
          <input
            className={inputClass}
            type="text"
            readOnly
            value={referral.link}
            onFocus={(e) => e.target.select()}
          />
        </label>
      )}
      <button type="button" className={btnBase} onClick={handleCreate}>
        Create referral link
      </button>
    </div>
  );
}
