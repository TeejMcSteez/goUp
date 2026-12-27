// Passkey ceremonies against server/webauthn.go: fetch the options, let the
// browser prompt for the passkey, send its answer back. Both resolve once the
// server has set the session cookie.

async function post(url: string, body?: unknown): Promise<Response> {
  const res = await fetch(url, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (!res.ok) throw new Error((await res.text()).trim() || "Request failed");
  return res;
}

function assertSupported() {
  if (!window.isSecureContext)
    throw new Error("Passkeys need HTTPS (or localhost).");
  if (!window.PublicKeyCredential?.parseCreationOptionsFromJSON)
    throw new Error("This browser doesn't support passkeys, try updating it.");
}

export async function registerPasskey(token: string, name: string) {
  assertSupported();
  const res = await post("/api/auth/register/begin", { token, name });
  const { publicKey } = (await res.json()) as {
    publicKey: PublicKeyCredentialCreationOptionsJSON;
  };
  const credential = (await navigator.credentials.create({
    publicKey: PublicKeyCredential.parseCreationOptionsFromJSON(publicKey),
  })) as PublicKeyCredential;
  await post("/api/auth/register/finish", credential.toJSON());
}

export async function loginWithPasskey() {
  assertSupported();
  const res = await post("/api/auth/login/begin");
  const { publicKey } = (await res.json()) as {
    publicKey: PublicKeyCredentialRequestOptionsJSON;
  };
  const credential = (await navigator.credentials.get({
    publicKey: PublicKeyCredential.parseRequestOptionsFromJSON(publicKey),
  })) as PublicKeyCredential;
  await post("/api/auth/login/finish", credential.toJSON());
}

export function passkeyErrorMessage(err: unknown): string {
  // what browsers throw for both a dismissed and a timed out prompt
  if (err instanceof DOMException && err.name === "NotAllowedError")
    return "Passkey prompt was cancelled or timed out.";
  return err instanceof Error ? err.message : "Something went wrong.";
}

// Sends the user to the login page if the server says their session is gone.
// Any other outcome (server down, auth disabled) is left alone.
export async function redirectIfSignedOut() {
  try {
    const res = await fetch("/api/auth/session");
    if (res.status === 401) window.location.replace("/login");
  } catch {
    // server unreachable, the live connection keeps retrying
  }
}
