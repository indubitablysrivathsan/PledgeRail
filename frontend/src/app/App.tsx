import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { BrowserRouter, Link, Navigate, Route, Routes, useLocation } from "react-router-dom";
import { ReactNode } from "react";
import { AuthProvider, useAuth } from "../hooks/useAuth";
import type { Role } from "../types";
import Login from "../features/auth/Login";
import BorrowerDashboard from "../features/dashboard/BorrowerDashboard";
import CollateralPage from "../features/collateral/CollateralPage";
import CustodianConsole from "../features/collateral/CustodianConsole";
import CreditLinesPage from "../features/credit-lines/CreditLinesPage";
import PaymentPage from "../features/payments/PaymentPage";
import MarginPage from "../features/margin/MarginPage";
import LiquidationsPage from "../features/liquidation/LiquidationsPage";
import LenderConsole from "../features/lender/LenderConsole";
import PublisherConsole from "../features/publisher/PublisherConsole";
import StormDashboard from "../features/storm/StormDashboard";
import SupervisorDashboard from "../features/supervisor/SupervisorDashboard";
import LedgerPage from "../features/ledger/LedgerPage";
import { LedgerBanner } from "../components/ledger";

const NAV: Record<Role, { to: string; label: string }[]> = {
  BORROWER: [{ to: "/", label: "Dashboard" }, { to: "/collateral", label: "Collateral" }, { to: "/credit-lines", label: "Credit lines" }, { to: "/pay", label: "Pay (UPI)" }, { to: "/margin", label: "Margin" }, { to: "/liquidations", label: "Liquidations" }],
  LENDER: [{ to: "/", label: "Lender console" }, { to: "/storm", label: "Storm watch" }, { to: "/liquidations", label: "Liquidations" }],
  CUSTODIAN: [{ to: "/", label: "Custodian console" }],
  PRICE_PUBLISHER: [{ to: "/", label: "Price publisher" }],
  UPI_ISSUER: [{ to: "/", label: "Overview" }],
  ADMIN: [{ to: "/supervisor", label: "Supervisor" }],
};

function Home() {
  const { user } = useAuth();
  switch (user?.role) {
    case "BORROWER": return <BorrowerDashboard />;
    case "LENDER": return <LenderConsole />;
    case "CUSTODIAN": return <CustodianConsole />;
    case "PRICE_PUBLISHER": return <PublisherConsole />;
    case "ADMIN": return <Navigate to="/supervisor" replace />;
    default: return <p className="text-sm text-slate-600">Signed in as {user?.role}. This role has no console in the prototype UI; use the API.</p>;
  }
}

function RoleRoute({ roles, children }: { roles: Role[]; children: ReactNode }) {
  const { user } = useAuth();
  return user && roles.includes(user.role) ? <>{children}</> : <Navigate to="/" replace />;
}

function Shell() {
  const { user, loading, logout } = useAuth();
  const loc = useLocation();
  if (loading) return <div className="p-8 text-sm text-slate-500">Loading…</div>;
  if (!user) return loc.pathname === "/login" ? <Login /> : <Navigate to="/login" replace />;
  return (
    <div className="min-h-screen">
      <header className="border-b bg-white">
        <div className="mx-auto flex max-w-6xl items-center gap-6 px-4 py-3">
          <span className="font-semibold text-indigo-700">PledgeRail</span>
          <nav className="flex gap-4 text-sm">{[...NAV[user.role], { to: "/ledger", label: "DRUNIX ledger" }].map((n) => <Link key={n.to} className="hover:text-indigo-700" to={n.to}>{n.label}</Link>)}</nav>
          <span className="ml-auto text-xs text-slate-500">{user.name} · {user.role}</span>
          <button className="text-xs underline" onClick={logout}>Sign out</button>
        </div>
        <LedgerBanner />
      </header>
      <main className="mx-auto max-w-6xl p-4">
        <Routes>
          <Route path="/" element={<Home />} />
          <Route path="/login" element={<Navigate to="/" replace />} />
          <Route path="/collateral" element={<RoleRoute roles={["BORROWER"]}><CollateralPage /></RoleRoute>} />
          <Route path="/credit-lines" element={<RoleRoute roles={["BORROWER"]}><CreditLinesPage /></RoleRoute>} />
          <Route path="/pay" element={<RoleRoute roles={["BORROWER"]}><PaymentPage /></RoleRoute>} />
          <Route path="/margin" element={<RoleRoute roles={["BORROWER"]}><MarginPage /></RoleRoute>} />
          <Route path="/liquidations" element={<RoleRoute roles={["BORROWER", "LENDER"]}><LiquidationsPage /></RoleRoute>} />
          <Route path="/storm" element={<RoleRoute roles={["LENDER"]}><StormDashboard /></RoleRoute>} />
          <Route path="/ledger" element={<LedgerPage />} />
          <Route path="/supervisor" element={<RoleRoute roles={["ADMIN"]}><SupervisorDashboard /></RoleRoute>} />
        </Routes>
      </main>
    </div>
  );
}

export default function App() {
  const [qc] = [new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 2000 } } })];
  return <QueryClientProvider client={qc}><BrowserRouter><AuthProvider><Shell /></AuthProvider></BrowserRouter></QueryClientProvider>;
}
