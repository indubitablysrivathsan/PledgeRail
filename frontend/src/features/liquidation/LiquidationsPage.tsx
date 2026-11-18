import { useGet, usePost } from "../../hooks/useApi";
import { useAuth } from "../../hooks/useAuth";
import { Badge, Btn, Card, ErrorMsg, Loading, Table, Td } from "../../components/ui";
import { formatDate, formatINR, formatUnits } from "../../lib/format";
import type { Liquidation } from "../../types";

/** Lenders approve and record the invocation instruction; custodians confirm redemption in their console. */
export default function LiquidationsPage() {
  const { user } = useAuth();
  const liqs = useGet<Liquidation[]>("/api/v1/liquidations", { refetchMs: 4000 });
  const approve = usePost<unknown, { id: string }>((b) => `/api/v1/liquidations/${b.id}/approve`);
  const execute = usePost<unknown, { id: string }>((b) => `/api/v1/liquidations/${b.id}/execute`);
  if (!liqs.data) return <Loading />;
  return (
    <Card title="Partial liquidations">
      <ErrorMsg error={approve.error ?? execute.error} />
      <Table head={["Created", "Line", "Units to sell", "Estimated value", "Lender ✓", "Custodian ✓", "Status", ""]}>
        {liqs.data.map((l) => (
          <tr key={l.id}><Td>{formatDate(l.created_at)}</Td><Td>{l.credit_line_id.slice(0, 8)}</Td><Td right>{formatUnits(l.units_to_sell)}</Td><Td right>{formatINR(l.estimated_value)}</Td>
            <Td>{l.lender_approval ? "Yes" : "No"}</Td><Td>{l.custodian_approval ? "Yes" : "No"}</Td><Td><Badge value={l.execution_status} /></Td>
            <Td>{user?.role === "LENDER" && l.execution_status === "PROPOSED" && !l.lender_approval && <Btn onClick={() => approve.mutate({ id: l.id })}>Approve</Btn>}
              {user?.role === "LENDER" && l.execution_status === "APPROVED" && <Btn onClick={() => execute.mutate({ id: l.id })}>Record instruction</Btn>}</Td></tr>))}
      </Table>
      <p className="mt-3 text-xs text-slate-500">The ledger records the instruction only. The custodian performs the redemption externally and confirms it.</p>
    </Card>
  );
}
