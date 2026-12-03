import { ReactNode } from "react";
import { formatBps } from "../lib/format";
import type { MarginState } from "../types";

export const Card = ({ title, children, className = "" }: { title?: string; children: ReactNode; className?: string }) => (
  <section className={`rounded-lg border border-slate-200 bg-white p-4 shadow-sm ${className}`}>
    {title && <h2 className="mb-3 text-sm font-semibold uppercase tracking-wide text-slate-500">{title}</h2>}
    {children}
  </section>
);

export const Stat = ({ label, value, hint }: { label: string; value: ReactNode; hint?: string }) => (
  <div className="rounded-lg border border-slate-200 bg-white p-4">
    <div className="text-xs text-slate-500">{label}</div>
    <div className="mt-1 text-xl font-semibold" data-testid={`stat-${label}`}>{value}</div>
    {hint && <div className="text-xs text-slate-400">{hint}</div>}
  </div>
);

const COLORS: Record<string, string> = {
  HEALTHY: "bg-green-100 text-green-800", WATCH: "bg-yellow-100 text-yellow-800", MARGIN_CALL: "bg-orange-100 text-orange-800", LIQUIDATION: "bg-red-100 text-red-800",
  ACTIVE: "bg-green-100 text-green-800", SETTLED: "bg-green-100 text-green-800", APPROVED: "bg-green-100 text-green-800", ENDORSED: "bg-green-100 text-green-800",
  VALID: "bg-green-100 text-green-800", COMMITTED: "bg-green-100 text-green-800",
  REJECTED: "bg-red-100 text-red-800", FAILED: "bg-red-100 text-red-800", FROZEN: "bg-red-100 text-red-800",
};
export const Badge = ({ value }: { value: string }) => (
  <span className={`rounded px-2 py-0.5 text-xs font-medium ${COLORS[value] ?? "bg-slate-100 text-slate-700"}`}>{value.replaceAll("_", " ")}</span>
);
export const MarginBadge = ({ state, ltv }: { state: MarginState; ltv?: number }) => (
  <span className="inline-flex items-center gap-2"><Badge value={state} />{ltv !== undefined && <span className="text-xs text-slate-500">LTV {formatBps(ltv)}</span>}</span>
);

export const Table = ({ head, children }: { head: string[]; children: ReactNode }) => (
  <div className="overflow-x-auto"><table className="w-full text-left text-sm">
    <thead className="border-b text-xs uppercase text-slate-500"><tr>{head.map((h) => <th key={h} className="px-2 py-2 font-medium">{h}</th>)}</tr></thead>
    <tbody className="divide-y">{children}</tbody></table></div>
);
export const Td = ({ children, right }: { children: ReactNode; right?: boolean }) => <td className={`px-2 py-2 ${right ? "text-right tabular-nums" : ""}`}>{children}</td>;

export const Btn = ({ children, onClick, disabled, kind = "primary", type = "button" }: { children: ReactNode; onClick?: () => void; disabled?: boolean; kind?: "primary" | "ghost" | "danger"; type?: "button" | "submit" }) => (
  <button type={type} onClick={onClick} disabled={disabled}
    className={`rounded px-3 py-1.5 text-sm font-medium disabled:opacity-50 ${kind === "primary" ? "bg-indigo-600 text-white hover:bg-indigo-700" : kind === "danger" ? "bg-red-600 text-white" : "border border-slate-300 hover:bg-slate-100"}`}>{children}</button>
);

export const Field = ({ label, children }: { label: string; children: ReactNode }) => (
  <label className="block text-sm"><span className="mb-1 block text-slate-600">{label}</span>{children}</label>
);
export const inputCls = "w-full rounded border border-slate-300 px-2 py-1.5 text-sm";

export const ErrorMsg = ({ error }: { error: unknown }) => error ? <div role="alert" className="rounded bg-red-50 p-2 text-sm text-red-700">{(error as Error).message}</div> : null;
export const Loading = () => <div className="text-sm text-slate-500">Loading…</div>;
