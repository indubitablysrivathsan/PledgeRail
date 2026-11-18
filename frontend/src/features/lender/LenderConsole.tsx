import { useMemo, useState } from "react";
import { useGet, usePost } from "../../hooks/useApi";
import { Badge, Btn, Card, ErrorMsg, inputCls, Loading, MarginBadge, Stat, Table, Td } from "../../components/ui";
import { formatBps, formatDate, formatINR, parseINR } from "../../lib/format";
import type { CreditLine, LenderDashboard, Pledge, Portability } from "../../types";

export default function LenderConsole() {
  const dash = useGet<LenderDashboard>("/api/v1/lender/dashboard", { refetchMs: 5000 });
  const lines = useGet<CreditLine[]>("/api/v1/lender/credit-lines", { refetchMs: 5000 });
  const allLines = useGet<CreditLine[]>("/api/v1/credit-lines", { refetchMs: 5000 });
  const pledges = useGet<Pledge[]>("/api/v1/pledges", { refetchMs: 5000 });
  const port = useGet<Portability[]>("/api/v1/portability", { refetchMs: 5000 });
  const createLine = usePost<unknown, { borrower_id: string; pledge_ids: string[]; sanctioned_limit: number }>(() => "/api/v1/credit-lines");
  const activate = usePost<unknown, { id: string }>((b) => `/api/v1/credit-lines/${b.id}/activate`);
  const approvePort = usePost<unknown, { id: string }>((b) => `/api/v1/portability/${b.id}/approve`);
  const [filter, setFilter] = useState("");
  const [sort, setSort] = useState<"ltv" | "drawn" | "created">("ltv");
  const [limits, setLimits] = useState<Record<string, string>>({});

  const rows = useMemo(() => {
    const r = (lines.data ?? []).filter((l) => !filter || l.margin_state === filter);
    return [...r].sort((a, b) => sort === "ltv" ? b.current_ltv - a.current_ltv : sort === "drawn" ? b.drawn_amount - a.drawn_amount : b.created_at.localeCompare(a.created_at));
  }, [lines.data, filter, sort]);
  if (!dash.data) return <Loading />;
  const d = dash.data;
  const free = (pledges.data ?? []).filter((p) => p.status === "ENDORSED" && !p.credit_line_id);
  const pending = (allLines.data ?? []).filter((l) => l.status === "PENDING");
  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
        <Stat label="Total outstanding exposure" value={formatINR(d.total_outstanding_exposure)} />
        <Stat label="Total collateral value" value={formatINR(d.total_collateral_value)} />
        <Stat label="Aggregate LTV" value={formatBps(d.aggregate_ltv)} />
        <Stat label="Liquidation cases" value={d.liquidation_cases} />
        <Stat label="Healthy lines" value={d.healthy_lines} />
        <Stat label="Watch lines" value={d.watch_lines} />
        <Stat label="Margin-call lines" value={d.margin_call_lines} />
      </div>
      <Card title="Asset-class exposure">
        <div className="flex flex-wrap gap-4 text-sm">{Object.entries(d.asset_class_exposure).map(([k, v]) => <span key={k}><Badge value={k} /> {formatINR(v)}</span>)}</div>
      </Card>
      <ErrorMsg error={createLine.error ?? activate.error ?? approvePort.error} />
      <Card title="Endorsed pledges awaiting a credit line">
        <Table head={["Pledge", "Borrower", "Units", "Sanctioned limit (₹)", ""]}>
          {free.map((p) => (
            <tr key={p.id}><Td>{p.id.slice(0, 8)}</Td><Td>{p.borrower_id.slice(-4)}</Td><Td right>{p.units / 1e6}</Td>
              <Td><input aria-label="Sanctioned limit" className={inputCls} value={limits[p.id] ?? ""} onChange={(e) => setLimits({ ...limits, [p.id]: e.target.value })} /></Td>
              <Td><Btn onClick={() => { const v = parseINR(limits[p.id] ?? ""); if (v) createLine.mutate({ borrower_id: p.borrower_id, pledge_ids: [p.id], sanctioned_limit: v }); }}>Create line</Btn></Td></tr>))}
        </Table>
        {pending.map((l) => <div key={l.id} className="mt-2 flex items-center gap-3 text-sm">Pending line {l.id.slice(0, 8)} · limit {formatINR(l.sanctioned_limit)} <Btn onClick={() => activate.mutate({ id: l.id })}>Activate</Btn></div>)}
      </Card>
      <Card title="Credit lines">
        <div className="mb-3 flex gap-3 text-sm">
          <select aria-label="Filter margin state" className={inputCls + " max-w-xs"} value={filter} onChange={(e) => setFilter(e.target.value)}><option value="">All states</option>{["HEALTHY", "WATCH", "MARGIN_CALL", "LIQUIDATION"].map((s) => <option key={s}>{s}</option>)}</select>
          <select aria-label="Sort" className={inputCls + " max-w-xs"} value={sort} onChange={(e) => setSort(e.target.value as typeof sort)}><option value="ltv">Sort by LTV</option><option value="drawn">Sort by drawn</option><option value="created">Newest</option></select>
        </div>
        <Table head={["Line", "Borrower", "Drawn", "Drawing power", "Collateral value", "State", "Cure deadline"]}>
          {rows.map((l) => <tr key={l.id}><Td>{l.id.slice(0, 8)}</Td><Td>{l.borrower_id.slice(-4)}</Td><Td right>{formatINR(l.drawn_amount)}</Td><Td right>{formatINR(l.drawing_power)}</Td><Td right>{formatINR(l.total_market_value)}</Td><Td><MarginBadge state={l.margin_state} ltv={l.current_ltv} /></Td><Td>{formatDate(l.cure_deadline)}</Td></tr>)}
        </Table>
      </Card>
      <Card title="Portability requests">
        {port.data?.map((p) => <div key={p.id} className="flex items-center gap-3 border-b py-2 text-sm">{p.id.slice(0, 8)} · {formatINR(p.outstanding_amount)} · <Badge value={p.status} />{p.status === "REQUESTED" && <Btn onClick={() => approvePort.mutate({ id: p.id })}>Approve</Btn>}</div>)}
      </Card>
      <Card title="Recent margin events">
        <Table head={["When", "Line", "Transition", "LTV"]}>
          {d.recent_events.map((e) => <tr key={e.id}><Td>{formatDate(e.event_timestamp)}</Td><Td>{e.credit_line_id.slice(0, 8)}</Td><Td>{e.previous_state} → {e.margin_state}</Td><Td right>{formatBps(e.current_ltv)}</Td></tr>)}
        </Table>
      </Card>
    </div>
  );
}
