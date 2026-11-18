import { useState } from "react";
import { useGet, usePost } from "../../hooks/useApi";
import { Badge, Btn, Card, ErrorMsg, Field, inputCls, Loading, MarginBadge, Stat, Table, Td } from "../../components/ui";
import { formatBps, formatDate, formatINR, parseINR } from "../../lib/format";
import type { CreditLine, MarginEvent, Pledge } from "../../types";

export default function MarginPage() {
  const lines = useGet<CreditLine[]>("/api/v1/borrower/credit-lines", { refetchMs: 4000 });
  const events = useGet<MarginEvent[]>("/api/v1/margin/events", { refetchMs: 4000 });
  const pledges = useGet<Pledge[]>("/api/v1/pledges");
  const cure = usePost<unknown, { id: string; method: string; amount?: number; pledge_id?: string }>((b) => `/api/v1/margin/${b.id}/cure`);
  const [amt, setAmt] = useState("");
  const [pledgeId, setPledgeId] = useState("");
  if (!lines.data || !events.data) return <Loading />;
  const active = lines.data.filter((l) => l.status === "ACTIVE" || l.status === "FROZEN");
  const free = pledges.data?.filter((p) => p.status === "ENDORSED" && !p.credit_line_id) ?? [];
  return (
    <div className="space-y-4">
      {active.map((l) => {
        const open = events.data!.find((e) => e.credit_line_id === l.id && e.status === "OPEN");
        const breached = l.margin_state === "MARGIN_CALL" || l.margin_state === "LIQUIDATION";
        const reduction = open ? Math.max(0, open.previous_drawing_power - open.current_drawing_power) : 0;
        return (
          <Card key={l.id} title={`Line ${l.id.slice(0, 8)}`}>
            <div className="mb-3"><MarginBadge state={l.margin_state} ltv={l.current_ltv} /></div>
            <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
              <Stat label="Current LTV" value={formatBps(l.current_ltv)} />
              <Stat label="Required cure amount" value={open ? formatINR(open.required_cure_amount) : "—"} hint="repayment to restore safe LTV" />
              <Stat label="Drawing-power reduction" value={formatINR(reduction)} />
              <Stat label="Cure deadline" value={formatDate(l.cure_deadline)} />
            </div>
            {breached && (
              <div className="mt-4 grid gap-4 md:grid-cols-2">
                <div className="flex items-end gap-2"><Field label="Repay (₹)"><input aria-label="Cure repayment" className={inputCls} value={amt} onChange={(e) => setAmt(e.target.value)} /></Field>
                  <Btn onClick={() => { const p = parseINR(amt); if (p) cure.mutate({ id: l.id, method: "REPAY", amount: p }); }}>Repay</Btn></div>
                <div className="flex items-end gap-2"><Field label="Add endorsed collateral"><select className={inputCls} value={pledgeId} onChange={(e) => setPledgeId(e.target.value)}><option value="">Select pledge…</option>{free.map((p) => <option key={p.id} value={p.id}>{p.id.slice(0, 8)}</option>)}</select></Field>
                  <Btn disabled={!pledgeId} onClick={() => cure.mutate({ id: l.id, method: "ADD_COLLATERAL", pledge_id: pledgeId })}>Add collateral</Btn></div>
              </div>)}
            {!breached && <p className="mt-3 text-sm text-slate-500">No margin call open on this line.</p>}
          </Card>);
      })}
      <ErrorMsg error={cure.error} />
      <Card title="Margin event history">
        <Table head={["When", "State", "LTV", "Drawing power", "Status"]}>
          {events.data.map((e) => (
            <tr key={e.id}><Td>{formatDate(e.event_timestamp)}</Td><Td>{e.previous_state} → <Badge value={e.margin_state} /></Td><Td right>{formatBps(e.previous_ltv)} → {formatBps(e.current_ltv)}</Td>
              <Td right>{formatINR(e.previous_drawing_power)} → {formatINR(e.current_drawing_power)}</Td><Td><Badge value={e.status} /></Td></tr>))}
        </Table>
      </Card>
    </div>
  );
}
