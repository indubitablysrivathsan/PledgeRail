import { useState } from "react";
import { useGet, usePost } from "../../hooks/useApi";
import { Badge, Btn, Card, ErrorMsg, Field, inputCls, Loading, MarginBadge, Stat } from "../../components/ui";
import { formatBps, formatINR, parseINR } from "../../lib/format";
import type { CreditLine, Org, Pledge, Portability } from "../../types";
import { ChainCompare, useLedgerStatus } from "../../components/ledger";

export default function CreditLinesPage() {
  const lines = useGet<CreditLine[]>("/api/v1/borrower/credit-lines", { refetchMs: 5000 });
  const lenders = useGet<Org[]>("/api/v1/lenders");
  const pledges = useGet<Pledge[]>("/api/v1/pledges");
  const port = useGet<Portability[]>("/api/v1/portability", { refetchMs: 4000 });
  const repay = usePost<unknown, { id: string; amount: number }>((b) => `/api/v1/credit-lines/${b.id}/repay`);
  const transfer = usePost<unknown, Record<string, unknown>>(() => "/api/v1/portability");
  const complete = usePost<unknown, { id: string }>((b) => `/api/v1/portability/${b.id}/complete`);
  const [amt, setAmt] = useState<Record<string, string>>({});
  const [dest, setDest] = useState("");
  const onDrunix = useLedgerStatus(0).data?.network === "DRUNIX";
  if (!lines.data) return <Loading />;
  return (
    <div className="space-y-4">
      {lines.data.map((l) => (
        <Card key={l.id} title={`Credit line ${l.id.slice(0, 8)}`}>
          <div className="mb-3 flex items-center gap-3"><Badge value={l.status} /><MarginBadge state={l.margin_state} ltv={l.current_ltv} /></div>
          <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
            <Stat label="Sanctioned limit" value={formatINR(l.sanctioned_limit)} />
            <Stat label="Drawing power" value={formatINR(l.drawing_power)} />
            <Stat label="Drawn amount" value={formatINR(l.drawn_amount)} />
            <Stat label="Available credit" value={formatINR(l.available_credit)} />
            <Stat label="LTV" value={formatBps(l.current_ltv)} />
            <Stat label="Collateral market value" value={formatINR(l.total_market_value)} />
          </div>
          {onDrunix && <div className="mt-3"><ChainCompare line={l} /></div>}
          <div className="mt-3 text-sm text-slate-600">Linked collateral: {l.pledge_ids.map((id) => { const p = pledges.data?.find((x) => x.id === id); return p ? `${id.slice(0, 6)} (${p.status})` : id.slice(0, 6); }).join(", ") || "none"}</div>
          {l.status === "ACTIVE" && l.drawn_amount > 0 && (
            <div className="mt-3 flex items-end gap-2"><Field label="Repay (₹)"><input aria-label="Repay amount" className={inputCls} value={amt[l.id] ?? ""} onChange={(e) => setAmt({ ...amt, [l.id]: e.target.value })} /></Field>
              <Btn onClick={() => { const p = parseINR(amt[l.id] ?? ""); if (p) repay.mutate({ id: l.id, amount: p }); }}>Repay</Btn></div>)}
          {l.status === "ACTIVE" && (
            <div className="mt-3 flex items-end gap-2"><Field label="Move this line to another lender"><select className={inputCls} value={dest} onChange={(e) => setDest(e.target.value)}><option value="">Select lender…</option>{lenders.data?.filter((o) => o.id !== l.lender_id).map((o) => <option key={o.id} value={o.id}>{o.name}</option>)}</select></Field>
              <Btn kind="ghost" disabled={!dest} onClick={() => transfer.mutate({ source_credit_line_id: l.id, destination_lender_id: dest })}>Request portability</Btn></div>)}
        </Card>))}
      <ErrorMsg error={repay.error ?? transfer.error ?? complete.error} />
      <Card title="Portability requests">
        {port.data?.map((p) => (
          <div key={p.id} className="flex items-center justify-between border-b py-2 text-sm"><span>{p.id.slice(0, 8)} · outstanding {formatINR(p.outstanding_amount)} · <Badge value={p.status} /></span>
            {p.status === "APPROVED" && <Btn onClick={() => complete.mutate({ id: p.id })}>Complete transfer</Btn>}</div>))}
      </Card>
    </div>
  );
}
