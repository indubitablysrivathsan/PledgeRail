import { useGet } from "../../hooks/useApi";
import { Badge, Card, Loading, MarginBadge, Stat, Table, Td } from "../../components/ui";
import { formatBps, formatINR, formatUnits } from "../../lib/format";
import type { Dashboard } from "../../types";

export default function BorrowerDashboard() {
  const { data: d, isLoading } = useGet<Dashboard>("/api/v1/borrower/dashboard", { refetchMs: 5000 });
  if (isLoading || !d) return <Loading />;
  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
        <Stat label="Total collateral value" value={formatINR(d.total_collateral_value)} />
        <Stat label="Total pledged value" value={formatINR(d.total_pledged_value)} />
        <Stat label="Active credit limit" value={formatINR(d.active_credit_limit)} />
        <Stat label="Drawn amount" value={formatINR(d.drawn_amount)} />
        <Stat label="Available credit" value={formatINR(d.available_credit)} />
        <Stat label="Current LTV" value={formatBps(d.current_ltv)} hint="drawn ÷ market value of pledged collateral" />
        <Stat label="Margin status" value={<MarginBadge state={d.margin_state} />} />
      </div>
      <Card title="Active collateral positions">
        <Table head={["Position", "Pledged units", "Market value (total)", "Haircut", "Status"]}>
          {d.active_positions.map((p) => (
            <tr key={p.id}><Td>{p.id.slice(-6)}</Td><Td right>{formatUnits(p.pledged_units)}</Td><Td right>{formatINR(p.market_value)}</Td><Td right>{formatBps(p.haircut)}</Td><Td><Badge value={p.encumbrance_status} /></Td></tr>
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
