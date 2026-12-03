/** Shapes returned by the /api/v1/ledger endpoints (backend/internal/server/ledger_routes.go). */

export interface LedgerPeer { msp: string; peer: string; committing_peer?: string; role: string; block_height: number; ok: boolean; error?: string }

export interface LedgerStatus {
  network: "DRUNIX" | "MOCK";
  message?: string;
  channel?: string;
  chaincode?: string;
  block_height?: number;
  peers?: LedgerPeer[];
  ledger?: { bootstrapped: boolean; organisations: { id: string; type: string }[]; caller: string };
  last_commit_at?: string;
  last_commit_ms?: number;
  error?: string;
  publisher_key?: string;
  endorsing_orgs?: string[];
  commit_tracking?: string;
}

export interface LedgerTxRow {
  tx_id: string; operation: string; status: string; entity_type: string;
  network?: string; block_number?: number; validation_code?: string; created_at: string;
}

export interface TxProof { tx_id: string; channel: string; block_number: number; validation_code: string; valid: boolean; checked_on: string }

/** GetCreditLine as the chaincode returns it (Go field names, amounts in paise). */
export interface ChainLine {
  ID: string; BorrowerID: string; LenderOrg: string; PledgeIDs: string[];
  Sanctioned: number; Drawn: number; DrawingPower: number; Available: number; TotalMV: number;
  LTVBps: number; Margin: string; Status: string; CureDeadline: string;
}

export const shortTx = (id?: string) => (id ? `${id.slice(0, 10)}…${id.slice(-6)}` : "—");
