import AuthPage from "./AuthPage";
import { loginWithPasskey } from "../../lib/passkey";

export default function LoginPage() {
  return (
    <AuthPage
      title="Log in to goUp"
      description="Use your passkey to continue. New here? Ask an existing user for a referral link."
      submitLabel="Log in with passkey"
      onSubmit={loginWithPasskey}
    />
  );
}
