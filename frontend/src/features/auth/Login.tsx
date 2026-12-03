import { FormEvent, useState } from "react";
import { useNavigate } from "react-router-dom";
import { useAuth } from "../../hooks/useAuth";
import { Btn, Card, ErrorMsg, Field, inputCls } from "../../components/ui";
import { useLedgerStatus } from "../../components/ledger";

const DEMO = ["borrower1@demo.pledgerail", "borrower6@demo.pledgerail", "lender@demo.pledgerail", "custodian@demo.pledgerail", "publisher@demo.pledgerail", "admin@demo.pledgerail"];

export default function Login() {
  const { login } = useAuth();
  const nav = useNavigate();
  const [email, setEmail] = useState(DEMO[0]);
  const [password, setPassword] = useState("");
  const [err, setErr] = useState<unknown>(null);
  const ledger = useLedgerStatus().data;
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    try { await login(email, password); nav("/"); } catch (x) { setErr(x); }
  };
  return (
    <div className="mx-auto mt-16 max-w-md">
      <Card title="Sign in to PledgeRail">
        <form onSubmit={submit} className="space-y-3">
          <Field label="Email"><input className={inputCls} value={email} onChange={(e) => setEmail(e.target.value)} list="demo" /></Field>
          <datalist id="demo">{DEMO.map((d) => <option key={d} value={d} />)}</datalist>
          <Field label="Password"><input className={inputCls} type="password" value={password} onChange={(e) => setPassword(e.target.value)} /></Field>
          <ErrorMsg error={err} />
          <Btn type="submit">Sign in</Btn>
          {ledger?.network === "DRUNIX"
            ? <p className="text-xs text-emerald-800">Live on a DRUNIX network: channel {ledger.channel}, block height {ledger.block_height}. Every pledge, credit line, payment and price is a ledger transaction. Demo accounts, password Demo#Pass123; UPI is simulated, no real funds.</p>
            : <p className="text-xs text-slate-500">Demo accounts are listed in the README. Prototype only: mock ledger, no real funds.</p>}
        </form>
      </Card>
    </div>
  );
}
