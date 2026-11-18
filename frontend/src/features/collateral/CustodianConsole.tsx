import { useState } from "react";
import { useGet, usePost } from "../../hooks/useApi";
import { Badge, Btn, Card, ErrorMsg, inputCls, Loading, Table, Td } from "../../components/ui";
import { formatUnits, parseINR } from "../../lib/format";
import type { Liquidation, Pledge, Position } from "../../types";

type PosB = Position & { borrower_id: string };

export default function CustodianConsole() {
  const pledges = useGet<Pledge[]>("/api/v1/pledges", { refetchMs: 4000 });
  const liqs = useGet<Liquidation[]>("/api/v1/liquidations", { refetchMs: 4000 });
  const pos = useGet<PosB[]>("/api/v1/custodian/positions");
  const approve = usePost<unknown, { id: string }>((b) => `/api/v1/pledges/${b.id}/custodian-approve`);
  const release = usePost<unknown, { id: string }>((b) => `/api/v1/pledges/${b.id}/release`);
  const approveLiq = usePost<unknown, { id: string }>((b) => `/api/v1/liquidations/${b.id}/approve`);
  const confirm = usePost<unknown, { id: string; proceeds_amount: number }>((b) => `/api/v1/liquidations/${b.id}/custodian-confirm`);
  const [q, setQ] = useState("");
  const [proceeds, setProceeds] = useState<Record<string, string>>({});
  if (!pledges.data || !liqs.data) return <Loading />;
  const err = approve.error ?? release.error ?? approveLiq.error ?? confirm.error;
  return (
    <div className="space-y-4">
      <ErrorMsg error={err} />
      <Card title="Pending pledge approvals">
        <Table head={["Pledge", "Borrower", "Units", ""]}>
          {pledges.data.filter((p) => p.status === "PENDING_CUSTODIAN").map((p) => (
            <tr key={p.id}><Td>{p.id.slice(0, 8)}</Td><Td>{p.borrower_id.slice(-4)}</Td><Td right>{formatUnits(p.units)}</Td><Td><Btn onClick={() => approve.mutate({ id: p.id })}>Endorse</Btn></Td></tr>))}
        </Table>
      </Card>
      <Card title="Pending release requests">
        <Table head={["Pledge", "Units", ""]}>
          {pledges.data.filter((p) => p.status === "RELEASE_REQUESTED").map((p) => (
            <tr key={p.id}><Td>{p.id.slice(0, 8)}</Td><Td right>{formatUnits(p.units)}</Td><Td><Btn onClick={() => release.mutate({ id: p.id })}>Release</Btn></Td></tr>))}
        </Table>
      </Card>
      <Card title="Liquidations">
        <Table head={["Id", "Units to sell", "Status", "Approvals", "Action"]}>
          {liqs.data.filter((l) => l.execution_status !== "SETTLED").map((l) => (
            <tr key={l.id}><Td>{l.id.slice(0, 8)}</Td><Td right>{formatUnits(l.units_to_sell)}</Td><Td><Badge value={l.execution_status} /></Td>
              <Td>L:{l.lender_approval ? "✓" : "–"} C:{l.custodian_approval ? "✓" : "–"}</Td>
              <Td>{l.execution_status === "PROPOSED" && !l.custodian_approval && <Btn onClick={() => approveLiq.mutate({ id: l.id })}>Approve</Btn>}
                {l.execution_status === "INSTRUCTED" && (<span className="flex gap-2"><input aria-label="Proceeds" placeholder="Proceeds ₹" className={inputCls} value={proceeds[l.id] ?? ""} onChange={(e) => setProceeds({ ...proceeds, [l.id]: e.target.value })} />
                  <Btn onClick={() => { const p = parseINR(proceeds[l.id] ?? ""); if (p) confirm.mutate({ id: l.id, proceeds_amount: p }); }}>Confirm redemption</Btn></span>)}</Td></tr>))}
        </Table>
      </Card>
      <Card title="Collateral position lookup">
        <input className={inputCls + " mb-2 max-w-xs"} placeholder="Filter by position / borrower id" value={q} onChange={(e) => setQ(e.target.value)} />
        <Table head={["Position", "Borrower", "Total", "Pledged", "Available", "Status"]}>
          {pos.data?.filter((p) => !q || p.id.includes(q) || p.borrower_id.includes(q)).map((p) => (
            <tr key={p.id}><Td>{p.id.slice(-6)}</Td><Td>{p.borrower_id.slice(-4)}</Td><Td right>{formatUnits(p.total_units)}</Td><Td right>{formatUnits(p.pledged_units)}</Td><Td right>{formatUnits(p.available_units)}</Td><Td><Badge value={p.encumbrance_status} /></Td></tr>))}
        </Table>
      </Card>
    </div>
  );
}
