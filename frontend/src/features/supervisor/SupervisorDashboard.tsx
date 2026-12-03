import { ReactNode, useState } from "react";
import { Badge, Btn, Card, ErrorMsg, Field, Loading, Table, Td, inputCls } from "../../components/ui";
import { useGet, useGetPage } from "../../hooks/useApi";
import { formatBps, formatDate, formatINR } from "../../lib/format";
import type { Org, SupervisorKind, SupervisorRecord } from "../../types";

const PAGE_SIZE = 25;

function stringField(row: SupervisorRecord, key: string): string {
  const value = row[key];
  if (value === undefined || value === null || value === "") return "—";
  return typeof value === "string" ? value : String(value);
}

function numberField(row: SupervisorRecord, key: string): number {
  const value = Number(row[key]);
  return Number.isFinite(value) ? value : 0;
}

type Column = { label: string; render: (row: SupervisorRecord) => ReactNode };
const text = (key: string): Column => ({ label: key.replaceAll("_", " "), render: (row) => stringField(row, key) });
const shortID = (key: string): Column => ({ label: key.replaceAll("_", " "), render: (row) => stringField(row, key).slice(0, 8) });
const money = (key: string): Column => ({ label: key.replaceAll("_", " "), render: (row) => formatINR(numberField(row, key)) });
const rate = (key: string): Column => ({ label: key.replaceAll("_", " "), render: (row) => formatBps(numberField(row, key)) });
const date = (key: string): Column => ({ label: key.replaceAll("_", " "), render: (row) => formatDate(stringField(row, key) === "—" ? undefined : stringField(row, key)) });
const badge = (key: string): Column => ({ label: key.replaceAll("_", " "), render: (row) => <Badge value={stringField(row, key)} /> });
const transition: Column = { label: "transition", render: (row) => `${stringField(row, "previous_state")} → ${stringField(row, "margin_state")}` };

const TABLES: { kind: SupervisorKind; title: string; columns: Column[] }[] = [
  { kind: "credit-lines", title: "Credit lines", columns: [shortID("id"), shortID("borrower_id"), text("lender_id"), money("drawn_amount"), rate("current_ltv"), badge("margin_state"), badge("status")] },
  { kind: "margin-events", title: "Margin events", columns: [date("event_timestamp"), text("lender_id"), shortID("credit_line_id"), transition, rate("current_ltv"), badge("status")] },
  { kind: "liquidations", title: "Liquidations", columns: [date("created_at"), text("lender_id"), shortID("credit_line_id"), money("estimated_value"), badge("execution_status")] },
  { kind: "portability-requests", title: "Portability requests", columns: [date("created_at"), shortID("source_credit_line_id"), text("source_lender_id"), text("destination_lender_id"), money("outstanding_amount"), badge("status")] },
  { kind: "payments", title: "Payments", columns: [date("timestamp"), text("lender_id"), shortID("credit_line_id"), text("recipient"), money("amount"), badge("status"), text("reject_reason")] },
  { kind: "ledger-transactions", title: "Ledger-transaction projections", columns: [date("created_at"), text("lender_id"), text("operation"), badge("status"), text("entity_type"), shortID("tx_id")] },
];

function SupervisorSection({ kind, title, columns, lenderID }: { kind: SupervisorKind; title: string; columns: Column[]; lenderID: string }) {
  const [page, setPage] = useState(1);
  const lenderQuery = lenderID ? `&lender_id=${encodeURIComponent(lenderID)}` : "";
  const path = `/api/v1/admin/supervisor/${kind}?page=${page}&page_size=${PAGE_SIZE}${lenderQuery}`;
  const query = useGetPage<SupervisorRecord>(path);
  const records = query.data?.data ?? [];
  const meta = query.data?.meta;
  const pages = meta ? Math.max(1, Math.ceil(meta.total / meta.page_size)) : 1;

  return (
    <Card title={title}>
      <ErrorMsg error={query.error} />
      {query.isLoading && !query.data ? <Loading /> : records.length === 0 ? <p className="text-sm text-slate-500">No records for this selection.</p> : (
        <Table head={columns.map((column) => column.label)}>
          {records.map((record, index) => <tr key={`${stringField(record, "id")}-${stringField(record, "tx_id")}-${index}`}>
            {columns.map((column) => <Td key={column.label}>{column.render(record)}</Td>)}
          </tr>)}
        </Table>
      )}
      <div className="mt-3 flex items-center justify-between gap-3 text-xs text-slate-500">
        <span>{meta ? `${meta.total} records · page ${meta.page} of ${pages}` : ""}</span>
        <div className="flex gap-2">
          <Btn kind="ghost" disabled={page <= 1 || query.isFetching} onClick={() => setPage((current) => current - 1)}>Previous</Btn>
          <Btn kind="ghost" disabled={page >= pages || query.isFetching} onClick={() => setPage((current) => current + 1)}>Next</Btn>
        </div>
      </div>
    </Card>
  );
}

export default function SupervisorDashboard() {
  const lenders = useGet<Org[]>("/api/v1/lenders");
  const [lenderID, setLenderID] = useState("");

  return (
    <div className="space-y-4">
      <div>
        <h1 className="text-xl font-semibold">Supervisor (all lenders)</h1>
        <p className="mt-1 text-sm text-slate-600">Read-only, cross-organisation view for the existing ADMIN role.</p>
      </div>
      <div role="note" className="rounded border border-amber-300 bg-amber-50 p-3 text-sm text-amber-900">
        These are database projections of ledger data. They are not proof that a transaction committed.
      </div>
      <ErrorMsg error={lenders.error} />
      <Field label="Filter by lender">
        <select aria-label="Filter by lender" className={inputCls} value={lenderID} onChange={(event) => setLenderID(event.target.value)}>
          <option value="">All lenders</option>
          {lenders.data?.map((lender) => <option key={lender.id} value={lender.id}>{lender.name}</option>)}
        </select>
      </Field>
      <div className="space-y-4">
        {TABLES.map((table) => <SupervisorSection key={`${table.kind}:${lenderID}`} {...table} lenderID={lenderID} />)}
      </div>
    </div>
  );
}
