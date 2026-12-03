import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "../lib/api";
import { formatBps, formatINR } from "../lib/format";
import { shortTx, type ChainLine, type LedgerStatus, type TxProof } from "../lib/ledger";
import type { CreditLine } from "../types";
import { Btn } from "./ui";

/** Live network status; public endpoint, polled. */
export function useLedgerStatus(refetchMs = 5000) {
  return useQuery({ queryKey: ["/api/v1/ledger/status"], queryFn: async () => (await api<LedgerStatus>("/api/v1/ledger/status")).data, refetchInterval: refetchMs });
}

/** The strip under the header: live DRUNIX status, or the original mock-ledger notice. */
export function LedgerBanner() {
  const s = useLedgerStatus().data;
  if (!s || s.network !== "DRUNIX") {
    return <div className="bg-amber-50 px-4 py-1 text-center text-xs text-amber-800">Prototype: mock ledger and mock UPI. Not for production use.</div>;
  }
  const up = s.peers?.filter((p) => p.ok).length ?? 0;
  return (
    <div className="bg-emerald-50 px-4 py-1 text-center text-xs text-emerald-900">
      <span className="mr-1 inline-block h-2 w-2 animate-pulse rounded-full bg-emerald-500 align-middle" />
      Live on <strong>DRUNIX</strong> · channel {s.channel} · chaincode {s.chaincode} · block height <strong>{s.block_height}</strong> · {up}/{s.peers?.length ?? 0} Lite Peers up · every write is endorsed by Org1MSP and Org2MSP · UPI is simulated
    </div>
  );
}

/** Asks the peers, now, which block holds a transaction. */
export function TxProofLine({ txId, label = "Ledger transaction" }: { txId?: string; label?: string }) {
  const q = useQuery({
    queryKey: ["/api/v1/ledger/tx/", txId], enabled: !!txId, retry: false,
    queryFn: async () => (await api<TxProof>(`/api/v1/ledger/tx/${txId}`)).data,
  });
  if (!txId) return null;
  if (q.isLoading) return <div className="text-xs text-slate-500">Checking {shortTx(txId)} on the DRUNIX peers…</div>;
  if (q.data) {
    return (
      <div className={`rounded border p-2 text-xs ${q.data.valid ? "border-emerald-200 bg-emerald-50 text-emerald-900" : "border-red-200 bg-red-50 text-red-800"}`}>
        <div className="font-semibold">{q.data.valid ? "✓ Committed on DRUNIX" : "✗ Committed but not valid"}: block #{q.data.block_number}, {q.data.validation_code}</div>
        <div>{label} <span className="font-mono">{q.data.tx_id}</span></div>
        <div className="text-emerald-700">Read just now from {q.data.checked_on} on channel {q.data.channel}</div>
      </div>
    );
  }
  return (
    <div className="rounded border border-slate-200 bg-slate-50 p-2 text-xs text-slate-600">
      {label} <span className="font-mono">{shortTx(txId)}</span>: not in any block. The ledger refused it during endorsement, so it was never submitted.
    </div>
  );
}

/** Reads a credit line straight from the chaincode and compares it with the platform's record. */
export function ChainCompare({ line }: { line: CreditLine }) {
  const [on, setOn] = useState(false);
  const q = useQuery({
    queryKey: ["/api/v1/ledger/credit-lines/", line.id], enabled: on, retry: false,
    queryFn: async () => (await api<{ chain: ChainLine; read_at: string; read_as: string }>(`/api/v1/ledger/credit-lines/${line.id}`)).data,
  });
  if (!on) return <Btn kind="ghost" onClick={() => setOn(true)}>Verify on DRUNIX</Btn>;
  if (q.isLoading) return <div className="text-xs text-slate-500">Reading the line from the chaincode…</div>;
  if (q.error) return <div className="text-xs text-red-700">{(q.error as Error).message}</div>;
  const c = q.data!.chain;
  const rows: [string, string, string][] = [
    ["Sanctioned limit", formatINR(line.sanctioned_limit), formatINR(c.Sanctioned)],
    ["Drawn", formatINR(line.drawn_amount), formatINR(c.Drawn)],
    ["Drawing power", formatINR(line.drawing_power), formatINR(c.DrawingPower)],
    ["Available", formatINR(line.available_credit), formatINR(c.Available)],
    ["Collateral value", formatINR(line.total_market_value), formatINR(c.TotalMV)],
    ["LTV", formatBps(line.current_ltv), formatBps(c.LTVBps)],
    ["Margin state", line.margin_state, c.Margin],
    ["Status", line.status, c.Status],
  ];
  return (
    <div className="mt-2 rounded border border-emerald-200 bg-emerald-50 p-3 text-xs">
      <div className="mb-2 font-semibold text-emerald-900">Read from the PledgeRail chaincode on DRUNIX as {q.data!.read_as}</div>
      <table className="w-full"><thead className="text-left text-emerald-800"><tr><th>Field</th><th>Platform</th><th>DRUNIX ledger</th><th /></tr></thead>
        <tbody>{rows.map(([k, a, b]) => <tr key={k}><td>{k}</td><td className="tabular-nums">{a}</td><td className="tabular-nums">{b}</td><td>{a === b ? "✓" : "≠"}</td></tr>)}</tbody></table>
      <p className="mt-2 text-emerald-800">The ledger values the line at the latest attested prices when it is read; borrower identity and the sanctioned limit live in the private loan collection, which only member organisations can read.</p>
    </div>
  );
}
