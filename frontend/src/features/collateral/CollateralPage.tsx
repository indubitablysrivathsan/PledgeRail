import { useState } from "react";
import { useGet, usePost } from "../../hooks/useApi";
import { api } from "../../lib/api";
import { Badge, Btn, Card, ErrorMsg, Field, inputCls, Loading, Table, Td } from "../../components/ui";
import { formatBps, formatINR, formatUnits, parseUnits } from "../../lib/format";
import type { Asset, Org, Pledge, Position } from "../../types";

interface Preview { market_value: number; haircut_bps: number; adjusted_value: number; regulatory_limit: number; indicative_drawing_power: number }

export default function CollateralPage() {
  const pos = useGet<Position[]>("/api/v1/borrower/collateral");
  const assets = useGet<Asset[]>("/api/v1/borrower/assets");
  const lenders = useGet<Org[]>("/api/v1/lenders");
  const pledges = useGet<Pledge[]>("/api/v1/pledges", { refetchMs: 5000 });
  const create = usePost<unknown, Record<string, unknown>>(() => "/api/v1/pledges");
  const release = usePost<unknown, { id: string }>((b) => `/api/v1/pledges/${b.id}/release`);
  const [sel, setSel] = useState<Position | null>(null);
  const [units, setUnits] = useState("");
  const [lender, setLender] = useState("");
  const [preview, setPreview] = useState<Preview | null>(null);
  const [err, setErr] = useState<unknown>(null);
  const asset = (id: string) => assets.data?.find((a) => a.id === id);
  if (pos.isLoading || !pos.data) return <Loading />;

  const review = async () => {
    setErr(null);
    const u = parseUnits(units);
    if (!sel || u === null || u <= 0) return setErr(new Error("Enter a valid number of units"));
    if (u > sel.available_units) return setErr(new Error("Units exceed available units"));
    try { setPreview((await api<Preview>("/api/v1/pledges/preview", { method: "POST", body: { position_id: sel.id, units: u } })).data); } catch (e) { setErr(e); }
  };
  const confirm = async () => {
    try {
      await create.mutateAsync({ position_id: sel!.id, units: parseUnits(units), lender_id: lender || lenders.data?.[0]?.id, borrower_consent: true });
      setSel(null); setPreview(null); setUnits("");
    } catch (e) { setErr(e); }
  };

  return (
    <div className="space-y-4">
      <Card title="Your holdings">
        <Table head={["Asset", "Class", "Owned", "Pledged", "Available", "Market value", "Haircut", "Adjusted value", "Custodian", ""]}>
          {pos.data.map((p) => { const a = asset(p.asset_id); return (
            <tr key={p.id}><Td>{a?.asset_name ?? p.asset_id}</Td><Td>{a?.asset_class}</Td><Td right>{formatUnits(p.total_units)}</Td><Td right>{formatUnits(p.pledged_units)}</Td>
              <Td right>{formatUnits(p.available_units)}</Td><Td right>{formatINR(p.market_value)}</Td><Td right>{formatBps(p.haircut)}</Td><Td right>{formatINR(p.adjusted_value)}</Td>
              <Td>Custodian A</Td><Td>{p.available_units > 0 && <Btn kind="ghost" onClick={() => { setSel(p); setPreview(null); setLender(lenders.data?.[0]?.id ?? ""); }}>Pledge</Btn>}</Td></tr>); })}
        </Table>
      </Card>
      {sel && (
        <Card title={`Pledge ${asset(sel.asset_id)?.asset_name}`}>
          <div className="grid gap-3 md:grid-cols-3">
            <Field label={`Units (available ${formatUnits(sel.available_units)})`}><input aria-label="Units" className={inputCls} value={units} onChange={(e) => { setUnits(e.target.value); setPreview(null); }} /></Field>
            <Field label="Lender"><select className={inputCls} value={lender} onChange={(e) => setLender(e.target.value)}>{lenders.data?.map((l) => <option key={l.id} value={l.id}>{l.name}</option>)}</select></Field>
            <div className="flex items-end gap-2"><Btn onClick={review}>Review</Btn><Btn kind="ghost" onClick={() => setSel(null)}>Cancel</Btn></div>
          </div>
          {preview && (
            <div className="mt-4 rounded border bg-slate-50 p-3 text-sm">
              <div className="font-medium">Confirm pledge</div>
              <ul className="mt-2 space-y-1">
                <li>Market value of pledged units: {formatINR(preview.market_value)}</li>
                <li>Haircut: {formatBps(preview.haircut_bps)} → adjusted value {formatINR(preview.adjusted_value)}</li>
                <li>Regulatory LTV limit: {formatINR(preview.regulatory_limit)}</li>
                <li><strong>Indicative drawing power added: {formatINR(preview.indicative_drawing_power)}</strong> (final amount set by lender sanction and ledger validation)</li>
              </ul>
              <p className="mt-2 text-xs text-slate-500">By confirming you consent to pledge these units to the selected lender. The custodian must endorse before credit can be activated.</p>
              <div className="mt-3"><Btn onClick={confirm} disabled={create.isPending}>Confirm and give consent</Btn></div>
            </div>)}
          <ErrorMsg error={err} />
        </Card>)}
      <Card title="Pledges">
        <Table head={["Pledge", "Asset", "Units", "Status", "Credit line", ""]}>
          {pledges.data?.map((p) => (
            <tr key={p.id}><Td>{p.id.slice(0, 8)}</Td><Td>{asset(p.asset_id)?.asset_name}</Td><Td right>{formatUnits(p.units)}</Td><Td><Badge value={p.status} /></Td><Td>{p.credit_line_id?.slice(0, 8) ?? "—"}</Td>
              <Td>{p.status === "ENDORSED" && <Btn kind="ghost" onClick={() => release.mutate({ id: p.id })}>Request release</Btn>}</Td></tr>))}
        </Table>
        <ErrorMsg error={release.error} />
      </Card>
    </div>
  );
}
