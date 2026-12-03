import { FormEvent, useState } from "react";
import { useGet, usePost } from "../../hooks/useApi";
import { Badge, Btn, Card, ErrorMsg, Field, inputCls } from "../../components/ui";
import { formatINR, parseINR } from "../../lib/format";
import type { CreditLine, Payment } from "../../types";
import { TxProofLine, useLedgerStatus } from "../../components/ledger";

interface PayResult { payment: Payment; replayed: boolean }

/** Mock UPI. Approval is decided by the backend against ledger drawing power; the UI only displays the outcome. */
export default function PaymentPage() {
  const lines = useGet<CreditLine[]>("/api/v1/borrower/credit-lines");
  const pay = usePost<PayResult, Record<string, unknown>>(() => "/api/v1/payments");
  const [to, setTo] = useState("");
  const [amount, setAmount] = useState("");
  const [note, setNote] = useState("");
  const [localErr, setLocalErr] = useState("");
  const [result, setResult] = useState<PayResult | null>(null);
  const line = lines.data?.find((l) => l.status === "ACTIVE");
  const onDrunix = useLedgerStatus(0).data?.network === "DRUNIX";

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setLocalErr(""); setResult(null);
    const paise = parseINR(amount);
    if (!line) return setLocalErr("No active credit line");
    if (!to.includes("@")) return setLocalErr("Enter a UPI address like name@bank");
    if (!paise || paise <= 0) return setLocalErr("Enter a valid amount");
    try {
      const r = await pay.mutateAsync({ credit_line_id: line.id, recipient: to, amount: paise, note, idempotency_key: crypto.randomUUID() });
      setResult(r);
    } catch { /* shown via pay.error */ }
  };
  return (
    <div className="mx-auto max-w-lg space-y-4">
      <Card title="Pay with UPI (simulation)">
        {line && <p className="mb-3 text-sm text-slate-600">Available credit: <strong>{formatINR(line.available_credit)}</strong> on {line.id.slice(0, 8)}</p>}
        <form onSubmit={submit} className="space-y-3">
          <Field label="Recipient (UPI ID)"><input aria-label="Recipient" className={inputCls} value={to} onChange={(e) => setTo(e.target.value)} placeholder="merchant@upi" /></Field>
          <Field label="Amount (₹)"><input aria-label="Amount" className={inputCls} value={amount} onChange={(e) => setAmount(e.target.value)} inputMode="decimal" /></Field>
          <Field label="Note"><input aria-label="Note" className={inputCls} value={note} onChange={(e) => setNote(e.target.value)} /></Field>
          {localErr && <div role="alert" className="text-sm text-red-700">{localErr}</div>}
          <ErrorMsg error={pay.error} />
          <Btn type="submit" disabled={pay.isPending}>Pay</Btn>
        </form>
      </Card>
      {result && (
        <Card title="Payment receipt">
          <div data-testid="payment-result" className="space-y-1 text-sm">
            <div>Payment status returned by backend: <Badge value={result.payment.status} /></div>
            <div>Amount: {formatINR(result.payment.amount)} to {result.payment.recipient}</div>
            <div>UPI reference: {result.payment.upi_reference}</div>
            {onDrunix
              ? <div className="pt-1"><TxProofLine txId={result.payment.ledger_tx_id} label="RecordDrawdown" /></div>
              : <>{result.payment.ledger_tx_id && <div>Ledger transaction ID recorded by backend: <span className="font-mono">{result.payment.ledger_tx_id}</span></div>}
                <p className="pt-2 text-xs text-slate-500">Recorded on the simulated demo ledger</p></>}
            {result.payment.reject_reason && <div className="text-red-700">Reason: {result.payment.reject_reason}</div>}
          </div>
        </Card>)}
    </div>
  );
}
