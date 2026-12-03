import { Fragment, useState } from "react";
import { useGet } from "../../hooks/useApi";
import { Badge, Card, ErrorMsg, Loading, Stat, Table, Td } from "../../components/ui";
import { TxProofLine, useLedgerStatus } from "../../components/ledger";
import { formatDate } from "../../lib/format";
import { shortTx, type LedgerTxRow } from "../../lib/ledger";

/** The DRUNIX network the platform runs on, and every ledger transaction it has sent. */
export default function LedgerPage() {
  const status = useLedgerStatus(4000);
  const txs = useGet<LedgerTxRow[]>("/api/v1/ledger/transactions?limit=60", { refetchMs: 4000 });
  const [open, setOpen] = useState<string | null>(null);
  const s = status.data;
  if (!s) return <Loading />;
  if (s.network !== "DRUNIX") return <Card title="Ledger"><p className="text-sm text-slate-600">{s.message}</p></Card>;
  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
        <Stat label="Block height" value={s.block_height ?? "—"} hint={`channel ${s.channel}`} />
        <Stat label="Chaincode" value={s.chaincode} hint="PledgeRail contracts, private loan data" />
        <Stat label="Peers up" value={`${s.peers?.filter((p) => p.ok).length}/${s.peers?.length}`} hint="Lite Peer Gateways" />
        <Stat label="Last commit" value={s.last_commit_ms ? `${(s.last_commit_ms / 1000).toFixed(2)} s` : "—"} hint={s.last_commit_at ? `submit → commit, ${formatDate(s.last_commit_at)}` : "since this server started"} />
      </div>
      <Card title="Network">
        <Table head={["Organisation", "Gateway (endorsing) peer", "Committing peer", "Ledger roles", "Block height", ""]}>
          {s.peers?.map((p) => (
            <tr key={p.msp}><Td>{p.msp}</Td><Td>{p.peer}</Td><Td>{p.committing_peer ?? "—"}</Td><Td>{p.role}</Td><Td right>{p.block_height}</Td><Td>{p.ok ? <Badge value="ACTIVE" /> : <span className="text-xs text-red-700">{p.error}</span>}</Td></tr>))}
        </Table>
        <ul className="mt-3 list-disc space-y-1 pl-5 text-xs text-slate-600">
          <li>Every write is endorsed by {s.endorsing_orgs?.join(" and ")}, ordered by the Raft orderer, and confirmed with {s.commit_tracking} before the platform shows it.</li>
          <li>The chaincode checks every rule itself: drawing power, margin state, double pledging, signed prices. A rejected request never reaches a block.</li>
          <li>Prices are ed25519-signed by the publisher organisation; the chaincode verifies the signature against the key registered on the ledger.</li>
          {s.ledger && <li>Organisations registered on the ledger: {s.ledger.organisations.map((o) => `${o.id} (${o.type.replaceAll(",", ", ")})`).join("; ")}.</li>}
        </ul>
        {s.error && <ErrorMsg error={new Error(s.error)} />}
      </Card>
      <Card title="Ledger transactions (newest first)">
        <p className="mb-2 text-xs text-slate-500">Click a row to ask the peers, right now, which block holds it.</p>
        <Table head={["Time", "Operation", "Result", "Block", "Transaction ID"]}>
          {txs.data?.map((t, i) => (
            <Fragment key={`${t.tx_id}-${i}`}>
              <tr className="cursor-pointer hover:bg-slate-50" onClick={() => setOpen(open === t.tx_id ? null : t.tx_id)}>
                <Td>{formatDate(t.created_at)}</Td><Td>{t.operation}</Td>
                <Td>{t.status === "COMMITTED" ? <Badge value={t.validation_code ?? "VALID"} /> : <Badge value="REJECTED" />}</Td>
                <Td right>{t.block_number ?? "—"}</Td><Td><span className="font-mono text-xs">{shortTx(t.tx_id)}</span></Td>
              </tr>
              {open === t.tx_id && <tr><td colSpan={5} className="px-2 pb-3"><TxProofLine txId={t.tx_id} label={t.operation} /></td></tr>}
            </Fragment>))}
        </Table>
        <ErrorMsg error={txs.error} />
      </Card>
    </div>
  );
}
