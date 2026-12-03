# PledgeRail demo video (about 8 minutes)

Site: https://pledgerail-drunix.abhijith-sriram.in · password for every account: `Demo#Pass123`

Before recording: use one browser window, zoomed to 110–125%. Sign out between roles (top right).
Each take changes the shared demo data (prices, payments). To start a fresh take, run this once
(about a minute):

```
ssh -t abhijith@192.168.1.19 "sudo bash ~/pledgerail/deploy/homeserver/install.sh --reset-demo-data"
```

---

## 0:00 – 0:40 · The problem (title slide or the sign-in page)

> "Indians hold lakhs of crores in mutual funds, shares, bonds and gold. Borrowing against them still
> means paperwork, a lien that takes days, and a loan account you can't spend from directly.
> PledgeRail turns pledged investments into a UPI credit line. The custodian, the lender and the UPI
> issuer share one permissioned DRUNIX ledger, so the pledge, the credit limit and every payment are
> checked against the same live collateral value."

## 0:40 – 1:50 · Borrower: collateral becomes spendable credit

Sign in as **borrower1@demo.pledgerail** (Asha).

- **Dashboard**: ₹4,00,000 of a mutual fund pledged, ₹2,00,000 credit line, ₹1,81,000 drawn,
  ₹19,000 available, LTV 45.25%, HEALTHY.
  > "Her fund units are pledged to Lender A, endorsed by the custodian, and back a credit line she can spend with UPI."
- **Collateral**: show the pledged position and its custodian endorsement.
- **Credit lines**: sanctioned limit, drawing power, LTV.
  > "Drawing power is the lowest of three numbers: the sanctioned limit, the collateral value after
  > the haircut, and the regulatory 50% LTV cap on funds."

## 1:50 – 2:40 · The market falls: price publisher

Sign out, sign in as **publisher@demo.pledgerail**.

- Publish **MF-DEMO-EQ** at **₹91** (it is ₹100 now; a 9% fall).
  > "Prices come from an authorised, signed price feed. Stale or out-of-order prices are rejected by the ledger."

## 2:40 – 3:50 · The limit moves with the price, instantly

Sign in as **borrower1** again.

- **Dashboard**: collateral ₹3,64,000, available only about ₹1,000, state **WATCH**.
- **Pay (UPI)**: pay **₹30,000** to `shop@upi` → **REJECTED** (exceeds the revised drawing power).
  > "Nobody pressed a button at the bank. The payment is refused because the collateral is worth
  > less, checked at the moment of payment."
- Pay **₹500** → **SETTLED**. Point at the ledger transaction ID on the receipt.

## 3:50 – 5:00 · Margin call and cure

Publisher: publish **MF-DEMO-EQ** at **₹80**.

Borrower1:
- Dashboard: **MARGIN_CALL**, available ₹0, LTV about 56.7%.
- **Margin** page: the required cure amount and the 48-hour deadline.
  > "The borrower has two ways out: repay, or pledge more collateral."
- **Credit lines** → **Repay** the cure amount shown (about ₹53,500) → state returns to **HEALTHY**.

## 5:00 – 6:20 · No cure: liquidation needs two parties

Sign in as **lender@demo.pledgerail** → **Liquidations**.
- Borrower4 (Kiran) is already in LIQUIDATION: ₹6,00,000 drawn against ₹10,00,000 of gold, LTV 60%.
- **Approve** the proposal as the lender.

Sign in as **custodian@demo.pledgerail** → approve the same liquidation.

Lender → **Record instruction**. Custodian → type **333334** in **Proceeds ₹** (the rupees the sale
raised; the proposal's estimated value) → **Confirm redemption**. Kiran's LTV drops to 40%.
  > "Only the minimum needed to restore a safe LTV is sold. It needs both the lender and the
  > custodian to approve, and the proceeds repay the loan."

## 6:20 – 7:00 · One line, the whole portfolio

Sign in as **borrower6@demo.pledgerail** (Vikram).
- One line backed by a fund, Acme shares, a G-Sec, a fixed deposit and gold: ₹2,50,000 limit,
  ₹75,000 drawn. The collateral was ₹5,40,000 this morning; after the fund's fall it shows ₹5,10,000.
  > "Each asset carries its own haircut and regulatory cap. The fund fell 20% in this demo, and his
  > LTV only moved from 13.9% to 14.7%, because the fund is under a third of his collateral."

## 7:00 – 7:40 · Lender and supervisor views

- **lender@demo.pledgerail** → **Storm watch**: every line ranked by how far its prices can fall
  before a margin call, refreshing live.
- **admin@demo.pledgerail** → **Supervisor**: ledger transactions, margin events and audit trail
  across the platform.
  > "The risk engine replays real market history: Nifty 50, Sensex and AMFI fund prices."

## 7:40 – 8:30 · Proof it runs on DRUNIX (screen-record a terminal or the evidence file)

Show `network/demo/evidence/priya-pledgerail2-20261203-163941+0000.log`:
> "The same contracts run on a DRUNIX network: two organisations, Lite Peers, YugabyteDB state, and
> private data collections for borrower identity and loan terms. Every step of Priya's journey
> committed VALID in a block (blocks 6 to 20), and the over-limit payment and the payment during a
> margin call were refused by the chaincode itself. In our benchmark, 200 sequential UPI drawdowns
> all committed VALID, about 2.07 seconds from submit to commit."

Close:
> "PledgeRail: your investments, spendable over UPI, with the risk checked on a shared ledger at
> the moment you pay."
