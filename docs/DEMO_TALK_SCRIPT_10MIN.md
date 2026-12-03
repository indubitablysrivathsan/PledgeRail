# PledgeRail: 10-minute talk script

Quoted lines are what to say; **Click** lines are what to do. Password for every account: `Demo#Pass123`.

- Main demo: https://pledgerail-drunix.abhijith-sriram.in
- DRUNIX segment: https://pledgerail2.abhijith-sriram.in. If it doesn't load on your network yet,
  show `network/demo/evidence/priya-pledgerail2-20261203-163941+0000.log` instead.

To start a take from fresh demo data (about a minute):

```
ssh -t abhijith@192.168.1.19 "sudo bash ~/pledgerail/deploy/homeserver/install.sh --reset-demo-data"
```

---

## 0:00 · The problem (45 s)

**Screen:** sign-in page.

> "Asha has four lakh rupees in a mutual fund and needs two lakh this month. She doesn't want to
> sell. A loan against securities today means a lien that takes days, a lump-sum loan she pays
> interest on from day one, and, when the market falls, a phone call and a forced sale. Underneath
> it, the custodian, the lender and the bank each keep their own records and reconcile them later.
> That gap is where the delays, the over-lending and the over-selling come from."

## 0:45 · What PledgeRail is (1 min)

> "PledgeRail turns pledged investments into a UPI credit line. You pledge funds, shares, bonds,
> fixed deposits or gold. The custodian endorses the pledge, the lender opens a line, and you spend
> it with UPI, paying interest only on what you use.
>
> The custodian, the lender, the UPI issuer and a signed price feed share one permissioned DRUNIX
> ledger. The rules are smart contracts every party executes: how much can be lent, when a margin
> call happens, who must approve a sale. And every payment is checked against the live value of the
> collateral at the moment of payment.
>
> Under the hood: a React app with a console per role, a Go backend, a Python risk engine that
> replays real Nifty, Sensex and AMFI price history, and six Go smart contracts. Money is never a
> float: integer paise and basis points throughout."

## 1:45 · Asha's line (45 s)

**Click:** sign in as `borrower1@demo.pledgerail` → **Dashboard**.

> "Four lakh rupees of the fund pledged, a two-lakh line, one lakh eighty-one thousand drawn,
> nineteen thousand available. LTV 45.25 percent: HEALTHY. Drawing power is the lowest of three
> numbers: the sanctioned limit, the value after a twenty percent haircut, and a fifty percent
> regulatory cap. The ledger computes it, not the screen."

## 2:30 · The market falls (1 min 30 s)

**Click:** sign in as `publisher@demo.pledgerail` → publish **MF-DEMO-EQ** at **91**.

> "The price publisher signs every price. The ledger rejects stale, future-dated or out-of-order
> prices. The fund just fell nine percent."

**Click:** `borrower1` → **Dashboard**.

> "Her collateral is now three lakh sixty-four thousand, the fifty-percent cap binds, and she has
> about a thousand rupees left. State: WATCH. Nobody at the bank did anything."

**Click:** **Pay (UPI)** → `shop@upi`, **₹30,000** → REJECTED. Then **₹500** → SETTLED.

> "Thirty thousand is refused: it exceeds her new drawing power. Five hundred goes through. The
> decision comes from the ledger at the moment of payment, and every payment is idempotent, so a
> retry can never charge twice."

## 4:00 · Margin call and cure (1 min 15 s)

**Click:** publisher → publish **80**. Then `borrower1` → **Margin**.

> "Down twenty percent from where we started. Her LTV is 56.7 percent, above the 52 percent
> threshold: MARGIN CALL. No new spending at all. The page shows exactly what to do: repay
> fifty-three thousand five hundred to get back to the 40 percent safe level, within 48 hours, or
> add more collateral."

**Click:** **Repay** 53,500.

> "She repays and she's HEALTHY again. The 40 percent safe level stops a line flickering in and out
> of margin call on small moves."

## 5:15 · Liquidation needs two parties (1 min 15 s)

**Click:** `lender@demo.pledgerail` → **Liquidations** → **Approve**. Then
`custodian@demo.pledgerail` → **Approve**.

> "Kiran didn't cure: six lakh drawn on ten lakh of gold, LTV 60 percent. The system proposes a
> partial liquidation: only the minimum that restores the safe level, about a third of his gold.
> The contract refuses any bigger sale. And the lender alone can't sell: the custodian must approve
> too, and on the ledger that's enforced by an endorsement policy that needs both organisations."

**Click:** lender → **Record instruction**; custodian → in **Proceeds ₹** type **333334** (the sale amount; the
proposal's estimated value) → **Confirm redemption**. The line drops to LTV 40%.

> "The custodian sells off-ledger and attests the proceeds; the ledger applies them to the loan in
> one transaction."

## 6:30 · One line, the whole portfolio (30 s)

**Click:** `borrower6@demo.pledgerail` → **Dashboard**.

> "Vikram's line is backed by five assets: a fund, shares, a G-Sec, a fixed deposit and gold, each
> with its own haircut and cap. The fund's twenty percent fall moved his LTV only from 13.9 to 14.7
> percent."

## 7:00 · Lender and supervisor (30 s)

**Click:** `lender` → **Storm watch**; `admin@demo.pledgerail` → **Supervisor**.

> "Storm watch ranks every line by how far prices can fall before a margin call, so the lender sees
> trouble coming. The supervisor sees every payment, margin event and ledger transaction, each
> traceable to the transaction that produced it."

## 7:30 · It runs on DRUNIX (2 min)

**Click:** open https://pledgerail2.abhijith-sriram.in → sign in as `borrower1`.

> "This is the same app running on a real DRUNIX network: two organisations, Lite Peers that
> endorse, committing peers that store blocks, YugabyteDB state, and private data collections, so
> borrower identity and loan terms are visible only to member organisations. The green bar is live:
> the current block height read from the peers."

**Click:** **Pay (UPI)** → ₹500.

> "The receipt asks the peers, right now, which block holds this payment: committed, VALID. Every
> write is endorsed by both organisations and confirmed before the app shows it."

**Click:** **Credit lines** → **Verify on DRUNIX**.

> "And this reads Asha's line straight from the smart contract and puts it next to what the app
> shows. Every field matches, because the app copies the ledger's numbers.
>
> Two things we learned on DRUNIX. Lite Peers don't send commit events, so we confirm every
> transaction through the Gateway's commit-status service instead. And a commit has to reach both
> organisations' peers before the next transaction, or it reads stale state; we wait for both.
>
> We also benchmarked it: two hundred UPI drawdowns in a row, two hundred VALID, about 2.07 seconds
> each from submit to confirmed commit, most of that the orderer's two-second block timer."

## 9:30 · Close (30 s)

> "Today, borrowing against your investments means paperwork, waiting and a phone call when the
> market falls. With PledgeRail, your investments become a UPI credit line, every payment is checked
> against the live value of what you pledged on a ledger the custodian, the lender and the payment
> network share, and when the market moves, the rules apply instantly and to the rupee. Thank you."

---

**Numbers to have ready:** thresholds WATCH 46%, MARGIN CALL 52%, LIQUIDATION 60%, safe 40%, cure
window 48 h · Asha at ₹91: ₹3,64,000 collateral, ~₹1,000 available · at ₹80: LTV 56.7%, cure
₹53,500 · Kiran: ₹6,00,000 on ₹10,00,000 gold, minimum sale ≈ ₹3,33,334 · benchmark: 200/200
VALID, mean 2,069 ms, p95 2,080 ms · Priya evidence on DRUNIX: 15 transactions VALID, blocks 6–20.
