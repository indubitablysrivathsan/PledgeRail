import { useState } from "react";
import { useGet, usePost } from "../../hooks/useApi";
import { Btn, Card, ErrorMsg, Field, inputCls, Loading, Table, Td } from "../../components/ui";
import { formatDate, formatPrice, parseINR } from "../../lib/format";
import type { Asset } from "../../types";

interface Att { id: string; price: number; timestamp: string; sequence_number: number }

export default function PublisherConsole() {
  const assets = useGet<Asset[]>("/api/v1/prices", { refetchMs: 4000 });
  const [asset, setAsset] = useState("");
  const [price, setPrice] = useState("");
  const [localErr, setLocalErr] = useState("");
  const history = useGet<Att[]>(`/api/v1/prices/${asset || "none"}/history`, { refetchMs: 4000 });
  const submit = usePost<unknown, { asset_id: string; price: number }>(() => "/api/v1/prices");
  if (!assets.data) return <Loading />;
  const send = () => {
    setLocalErr("");
    const paise = parseINR(price); // ₹ → paise; price scale is 1/10_000 INR so ×100
    if (!asset || !paise) return setLocalErr("Select an asset and enter a valid price");
    submit.mutate({ asset_id: asset, price: paise * 100 });
  };
  return (
    <div className="space-y-4">
      <Card title="Tracked assets">
        <Table head={["Asset", "Class", "Latest price", "As of"]}>
          {assets.data.map((a) => <tr key={a.id} className="cursor-pointer hover:bg-slate-50" onClick={() => setAsset(a.asset_id)}><Td>{a.asset_id}</Td><Td>{a.asset_class}</Td><Td right>{formatPrice(a.latest_price)}</Td><Td>{formatDate(a.price_timestamp)}</Td></tr>)}
        </Table>
      </Card>
      <Card title="Submit mock price update">
        <div className="flex items-end gap-3">
          <Field label="Asset"><select aria-label="Asset" className={inputCls} value={asset} onChange={(e) => setAsset(e.target.value)}><option value="">Select…</option>{assets.data.map((a) => <option key={a.id} value={a.asset_id}>{a.asset_id}</option>)}</select></Field>
          <Field label="Price (₹)"><input aria-label="Price" className={inputCls} value={price} onChange={(e) => setPrice(e.target.value)} /></Field>
          <Btn onClick={send} disabled={submit.isPending}>Publish</Btn>
        </div>
        {localErr && <div role="alert" className="mt-2 text-sm text-red-700">{localErr}</div>}
        <div className="mt-2"><ErrorMsg error={submit.error} /></div>
        <p className="mt-2 text-xs text-slate-500">Prices are attested on the ledger. Stale, out-of-order or unsigned prices are rejected by the ledger. In this demo the server signs on the publisher's behalf.</p>
      </Card>
      {asset && history.data && (
        <Card title={`Recent history: ${asset}`}>
          <Table head={["Seq", "Price", "Timestamp"]}>{history.data.map((h) => <tr key={h.id}><Td>{h.sequence_number}</Td><Td right>{formatPrice(h.price)}</Td><Td>{formatDate(h.timestamp)}</Td></tr>)}</Table>
        </Card>)}
    </div>
  );
}
