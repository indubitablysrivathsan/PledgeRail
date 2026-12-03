import { Badge, Card, ErrorMsg, Loading, MarginBadge, Stat, Table, Td } from "../../components/ui";
import { useGet } from "../../hooks/useApi";
import { formatBps, formatDate, formatINR, formatPrice } from "../../lib/format";
import { isPriceOlderThan24Hours } from "../../lib/prices";
import type { Asset, CreditLine, LenderExposure, LenderRiskSummary, MarginEvent } from "../../types";

export default function StormDashboard() {
  const risk = useGet<LenderRiskSummary>("/api/v1/lender/risk-summary", { refetchMs: 4000 });
  const lines = useGet<CreditLine[]>("/api/v1/lender/credit-lines", { refetchMs: 4000 });
  const exposures = useGet<LenderExposure[]>("/api/v1/lender/exposures", { refetchMs: 4000 });
  const events = useGet<MarginEvent[]>("/api/v1/lender/margin-events", { refetchMs: 4000 });
  const assets = useGet<Asset[]>("/api/v1/prices", { refetchMs: 4000 });

  if (risk.isLoading || lines.isLoading || exposures.isLoading || events.isLoading || assets.isLoading || !risk.data || !lines.data || !exposures.data || !events.data || !assets.data) return <Loading />;

  const staleAssets = assets.data.filter((asset) => isPriceOlderThan24Hours(asset.price_timestamp));
  const lineById = new Map(lines.data.map((line) => [line.id, line]));
  const rows = [...risk.data.rows].sort((a, b) => a.price_drop_to_margin_call_bps - b.price_drop_to_margin_call_bps);
  const recentEvents = [...events.data].sort((a, b) => b.event_timestamp.localeCompare(a.event_timestamp)).slice(0, 10);
  const lastUpdatedMs = Math.min(risk.dataUpdatedAt, lines.dataUpdatedAt, exposures.dataUpdatedAt, events.dataUpdatedAt, assets.dataUpdatedAt);
  const marginCallBps = risk.data.thresholds.MarginCallBps;

  return (
    <div className="space-y-4">
      <div>
        <h1 className="text-xl font-semibold">Storm watch</h1>
        <p className="mt-1 text-sm text-slate-600">Read-only snapshot of this lender’s reported exposures and price sensitivity. Values are backend results; this screen does not approve payments or publish prices.</p>
        <p className="mt-1 text-xs text-slate-500">Last updated {lastUpdatedMs > 0 ? new Date(lastUpdatedMs).toLocaleTimeString("en-IN") : "—"} · refreshes every 4 seconds</p>
      </div>
      {staleAssets.length > 0 && (
        <div role="status" className="rounded border border-amber-300 bg-amber-50 p-3 text-sm text-amber-900">
          Price timestamps are more than 24 hours old for {staleAssets.map((asset) => asset.asset_id).join(", ")}. Informational only; this screen does not approve or block actions.
        </div>
      )}
      <ErrorMsg error={risk.error ?? lines.error ?? exposures.error ?? events.error ?? assets.error} />
      <div className="grid grid-cols-2 gap-3 md:grid-cols-3">
        <Stat label="Lines within 10% of margin-call threshold" value={risk.data.lines_within_10pct_of_margin_call} />
        <Stat label="Borrower exposures" value={exposures.data.length} />
        <Stat label="Reported margin events" value={events.data.length} />
      </div>
      <Card title="Latest reported asset prices">
        <Table head={["Asset", "Class", "Latest price", "Price as of", "Age notice"]}>
          {assets.data.map((asset) => {
            const stale = isPriceOlderThan24Hours(asset.price_timestamp);
            return <tr key={asset.id}><Td>{asset.asset_id}</Td><Td>{asset.asset_class}</Td><Td right>{formatPrice(asset.latest_price)}</Td><Td>{formatDate(asset.price_timestamp)}</Td><Td>{stale ? <span className="text-amber-800">Over 24h · informational</span> : "—"}</Td></tr>;
          })}
        </Table>
      </Card>
      <Card title="Credit-line sensitivity reported by backend">
        <p className="mb-3 text-xs text-slate-600">Margin-call level: {formatBps(marginCallBps)}. Buffer = 1 − (current LTV ÷ margin-call LTV); the backend returns this value in its risk summary.</p>
        <Table head={["Line", "Current LTV", "Margin state", "Price-fall buffer to margin call"]}>
          {rows.map((row) => {
            const line = lineById.get(row.credit_line_id);
            const atOrPastCall = row.current_ltv >= marginCallBps || row.margin_state === "MARGIN_CALL" || row.margin_state === "LIQUIDATION";
            const nearCall = row.price_drop_to_margin_call_bps < 1000;
            const highlighted = atOrPastCall || nearCall;
            return <tr key={row.credit_line_id} className={highlighted ? "bg-amber-50" : undefined}><Td>{row.credit_line_id.slice(0, 8)}</Td><Td right>{formatBps(row.current_ltv)}</Td><Td><MarginBadge state={row.margin_state} /></Td><Td right><span className={highlighted ? "font-semibold text-amber-800" : ""}>{atOrPastCall ? "At or past threshold · " : ""}{formatBps(row.price_drop_to_margin_call_bps)}</span>{line?.status === "FROZEN" && <span className="ml-2"><Badge value="FROZEN" /></span>}</Td></tr>;
          })}
        </Table>
      </Card>
      <Card title="Borrower exposures">
        <Table head={["Borrower", "Lines", "Outstanding", "Collateral value", "LTV"]}>
          {exposures.data.map((exposure) => <tr key={exposure.borrower_id}><Td>{exposure.borrower_name}</Td><Td right>{exposure.lines}</Td><Td right>{formatINR(exposure.outstanding)}</Td><Td right>{formatINR(exposure.collateral_value)}</Td><Td right>{formatBps(exposure.ltv)}</Td></tr>)}
        </Table>
      </Card>
      <Card title="Recent margin events">
        <Table head={["When", "Line", "Transition", "LTV"]}>
          {recentEvents.map((event) => <tr key={event.id}><Td>{formatDate(event.event_timestamp)}</Td><Td>{event.credit_line_id.slice(0, 8)}</Td><Td>{event.previous_state} → {event.margin_state}</Td><Td right>{formatBps(event.current_ltv)}</Td></tr>)}
        </Table>
      </Card>
    </div>
  );
}
