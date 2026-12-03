import { useGet } from "../../hooks/useApi";
import { Badge, Card, Loading, MarginBadge, Stat, Table, Td } from "../../components/ui";
import { formatBps, formatDate, formatINR, formatPrice, formatUnits } from "../../lib/format";
import { isPriceOlderThan24Hours } from "../../lib/prices";
import type { Asset, CreditLine, Dashboard } from "../../types";

export default function BorrowerDashboard() {
  const { data: d, isLoading } = useGet<Dashboard>("/api/v1/borrower/dashboard", { refetchMs: 5000 });
  const { data: lines, isLoading: linesLoading } = useGet<CreditLine[]>("/api/v1/borrower/credit-lines", { refetchMs: 5000 });
  const { data: assets, isLoading: assetsLoading } = useGet<Asset[]>("/api/v1/borrower/assets", { refetchMs: 5000 });
  if (isLoading || linesLoading || assetsLoading || !d || !lines || !assets) return <Loading />;
  const assetForPosition = (assetId: string) => assets.find((asset) => asset.id === assetId);
  const staleAssets = d.active_positions
    .map((position) => assetForPosition(position.asset_id))
    .filter((asset): asset is Asset => Boolean(asset && isPriceOlderThan24Hours(asset.price_timestamp)));
  const hasActiveLine = lines.some((line) => line.status === "ACTIVE" || line.status === "FROZEN");
  const bufferPct = d.margin_call_ltv_bps > 0
    ? (1 - d.current_ltv / d.margin_call_ltv_bps) * 100
    : null;
  const stateNeedsHeadline = d.margin_state === "MARGIN_CALL" || d.margin_state === "LIQUIDATION";
  return (
    <div className="space-y-4">
      <h1 className="text-xl font-semibold">Borrower health snapshot</h1>
      <Card title="Price buffer to margin call">
        {stateNeedsHeadline ? (
          <p className="text-lg font-semibold">Current margin state: <MarginBadge state={d.margin_state} /></p>
        ) : !hasActiveLine ? (
          <p className="text-lg font-semibold">No active credit line</p>
        ) : bufferPct !== null && bufferPct >= 0 ? (
          <p className="text-lg font-semibold">Prices can fall {bufferPct.toFixed(1)}% before a margin call</p>
        ) : (
          <p className="text-lg font-semibold">No positive price-fall buffer; current LTV is at or above the threshold</p>
        )}
        <p className="mt-1 text-sm text-slate-600">
          Margin-call level: {formatBps(d.margin_call_ltv_bps)}. Buffer = 1 − (current LTV ÷ margin-call LTV), using drawn amount ÷ pledged collateral market value.
        </p>
      </Card>
      {staleAssets.length > 0 && (
        <div role="status" className="rounded border border-amber-300 bg-amber-50 p-3 text-sm text-amber-900">
          Price data is more than 24 hours old for {staleAssets.map((asset) => asset.asset_id).join(", ")}. This is an informational warning only; this screen does not approve or block actions.
        </div>
      )}
      <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
        <Stat label="Total collateral value" value={formatINR(d.total_collateral_value)} />
        <Stat label="Total pledged value" value={formatINR(d.total_pledged_value)} />
        <Stat label="Active credit limit" value={formatINR(d.active_credit_limit)} />
        <Stat label="Drawn amount" value={formatINR(d.drawn_amount)} />
        <Stat label="Available credit" value={formatINR(d.available_credit)} />
        <Stat label="Current LTV" value={formatBps(d.current_ltv)} hint="drawn ÷ market value of pledged collateral" />
        <Stat label="Margin status" value={<MarginBadge state={d.margin_state} />} />
      </div>
      <Card title="Credit line health">
        <Table head={["Line", "LTV", "Margin state", "Cure deadline", "Drawing power", "Available credit"]}>
          {lines.filter((line) => line.status === "ACTIVE" || line.status === "FROZEN").map((line) => (
            <tr key={line.id}><Td>{line.id.slice(0, 8)}</Td><Td right>{formatBps(line.current_ltv)}</Td><Td><MarginBadge state={line.margin_state} /></Td><Td>{formatDate(line.cure_deadline)}</Td><Td right>{formatINR(line.drawing_power)}</Td><Td right>{formatINR(line.available_credit)}</Td></tr>
          ))}
        </Table>
      </Card>
      <Card title="Active collateral positions">
        <Table head={["Position", "Asset", "Pledged units", "Market value (total)", "Haircut", "Price", "Price as of", "Status"]}>
          {d.active_positions.map((p) => (
            <tr key={p.id}><Td>{p.id.slice(-6)}</Td><Td>{assetForPosition(p.asset_id)?.asset_id ?? p.asset_id.slice(0, 8)}</Td><Td right>{formatUnits(p.pledged_units)}</Td><Td right>{formatINR(p.market_value)}</Td><Td right>{formatBps(p.haircut)}</Td><Td right>{formatPrice(assetForPosition(p.asset_id)?.latest_price ?? 0)}</Td><Td>{formatDate(assetForPosition(p.asset_id)?.price_timestamp)}{assetForPosition(p.asset_id) && isPriceOlderThan24Hours(assetForPosition(p.asset_id)!.price_timestamp) && <div className="text-xs text-amber-700">Over 24h old · informational</div>}</Td><Td><Badge value={p.encumbrance_status} /></Td></tr>
          ))}
        </Table>
      </Card>
      <Card title="Recent transactions">
        <Table head={["When", "Recipient", "Amount", "Status", "UPI ref"]}>
          {d.recent_transactions.map((t) => (
            <tr key={t.id}><Td>{new Date(t.timestamp).toLocaleString("en-IN")}</Td><Td>{t.recipient}</Td><Td right>{formatINR(t.amount)}</Td><Td><Badge value={t.status} /></Td><Td>{t.upi_reference}</Td></tr>
          ))}
        </Table>
      </Card>
    </div>
  );
}
