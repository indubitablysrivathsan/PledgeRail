# PledgeRail: the full talk script

This is the long version, written to be read aloud and cut down later. Lines in quotes are what to
say; lines starting with **Click** are what to do on screen. Times are rough; the whole thing runs
25 to 35 minutes if you say everything.

- Site (mock ledger, all features): https://pledgerail-drunix.abhijith-sriram.in
- Password for every demo account: `Demo#Pass123`
- Evidence from the real DRUNIX network: `network/demo/evidence/priya-pledgerail2-20261203-163941+0000.log`
- Benchmark: `docs/DRUNIX_BENCHMARK.md` and `bench/results/`

Every take changes the shared demo data (prices, payments, approvals). To start a take from a clean
seed, run this once (about a minute) and wait for "Done":

```
ssh -t abhijith@192.168.1.19 "sudo bash ~/pledgerail/deploy/homeserver/install.sh --reset-demo-data"
```

Do the acts in the order below: the price falls in Act 3 and Act 4 change every later number.

---

## Part 1 · Opening: the problem (2–3 min)

**Screen:** the sign-in page, or a title slide.

> "Let's start with a person. Asha has four lakh rupees in an equity mutual fund. She's been
> investing for years and she doesn't want to sell: selling means tax, it means leaving the market,
> and it means breaking a habit she's proud of. But this month she needs about two lakh rupees.
>
> In India today she has two bad choices. She can redeem the fund, or she can take a loan against
> securities. And a loan against securities, as it works today, is slow and clumsy. Somebody has to
> mark a lien on her units with the registrar or the depository. That's a separate process with its
> own paperwork and its own waiting time. The lender opens a loan account. The money lands in her
> bank account as a lump sum, and she pays interest on all of it from day one, whether she spends
> it or not.
>
> Then the market moves. The lender recalculates her limit in a batch job, maybe at the end of the
> day. If the value falls too far she gets a phone call or an email: a margin call. If she can't
> respond in time, somebody sells her units, usually more than necessary, and she finds out later.
>
> Underneath all of that is a reconciliation problem. The depository or custodian knows what is
> pledged. The lender knows the loan. The bank that moves the money knows the payments. Three
> parties, three databases, and they agree with each other only after somebody reconciles them.
> That gap is where the delays, the over-lending and the over-selling come from."

---

## Part 2 · What PledgeRail is (2 min)

> "PledgeRail turns pledged investments into a UPI credit line, and keeps every party on one shared
> ledger.
>
> In one sentence: you pledge your mutual fund, shares, bonds, fixed deposits or gold; the custodian
> endorses the pledge; the lender opens a credit line on it; and you spend from that line with UPI,
> like any other payment, paying interest only on what you actually draw.
>
> The important part is what happens at the moment of payment. When Asha pays a merchant, the
> payment doesn't check a number somebody calculated last night. It checks her drawing power
> against the latest attested price of her collateral, right then, on a ledger that the custodian,
> the lender and the UPI issuer all share. If the market has fallen and her limit has shrunk, the
> payment is refused at that moment. No phone call needed.
>
> There are five kinds of participants:
> - the **borrower**, who owns the investments;
> - the **custodian**, who holds them and attests what the borrower owns;
> - the **lender**, who sanctions the credit line;
> - the **UPI issuer**, who processes the payments;
> - and an authorised **price publisher**, who signs the market prices.
>
> And there's a platform operator, us, who runs the network and the app. The rules (how much can be
> lent, when a margin call happens, who must approve a sale) live in smart contracts on the ledger.
> No single party, including us, can quietly change a number."

---

## Part 3 · Architecture in two minutes (2–3 min)

**Screen:** a diagram slide, or the README architecture section.

> "Four codebases.
>
> **The frontend** is React and TypeScript, with one console per role: borrower, lender, custodian,
> price publisher and supervisor. It never decides anything financial. It shows what the backend
> and the ledger decided.
>
> **The backend** is one Go service: a modular monolith with separate modules for collateral,
> credit lines, payments, margin, liquidation and portability. It authenticates users, checks who
> is allowed to do what, and talks to the ledger through one interface. That interface has two
> implementations: an in-process mock ledger, which this website uses, and an adapter for the real
> DRUNIX network.
>
> **The risk engine** is a separate Python FastAPI service. It watches prices, computes
> volatility, drawdown and liquidity from real market history, recommends haircuts, and asks for
> revaluations. By design it can never change financial state. It can only ask; the ledger
> decides.
>
> **The chaincode** is six smart contracts in Go: pledge, credit line, price oracle, margin,
> liquidation and portability. These run on DRUNIX, and they check every rule themselves.
>
> Two details we're proud of. First, there are no floating-point numbers anywhere near money.
> Rupees are integer paise, units are integer micro-units, prices are integer ten-thousandths of a
> rupee, and rates are basis points. Second, the database is only a projection, a fast copy for the
> screens. The ledger is the source of truth for holdings, pledges, limits, margin states, prices,
> liquidations and transfers. If the two ever disagree, the ledger wins."

---

## Part 4 · Live demo (15–20 min)

### Act 1 · From investments to a credit line (borrower5, custodian, lender) · 3–4 min

**Click:** sign in as `borrower5@demo.pledgerail` (Neha). Open **Collateral**.

> "Neha holds a thousand units of the demo equity fund and a hundred shares of Acme Industries.
> Nothing is pledged yet. These holdings were attested by the custodian, so the ledger knows she
> owns them."

**Click:** on the fund, **Pledge** → choose **Lender A** → **Units: 600** → **Review**.

> "Before anything is committed we show her the preview: the value of what she's pledging, the
> haircut, and the credit it could support."

**Click:** **Confirm and give consent**.

> "Her consent is recorded as a hash on the ledger. The units are now reserved for this pledge.
> They're still hers, but they can't be pledged to anyone else."

**Click:** try to pledge **600 units** of the same fund again.

> "Watch this: she tries to pledge the same units again, to the same or a different lender. Only 400
> are free, so the ledger refuses it: double encumbrance. On the real network this is enforced
> inside the transaction. Even two requests arriving at the same instant can't both succeed,
> because the second one conflicts on the holding record and is rejected at commit. Our seed data
> proves it: eight simultaneous pledges of sixty percent of the same fixed deposit, one accepted,
> seven rejected."

**Click:** sign out; sign in as `custodian@demo.pledgerail` → **Pending pledge approvals** → **Endorse**.

> "The custodian endorses the pledge. Only the custodian holding the asset can do this; the
> contract checks it."

**Click:** sign out; sign in as `lender@demo.pledgerail` → **Endorsed pledges awaiting a credit line**
→ enter a **Sanctioned limit** (₹25,000) → **Create line** → **Activate**.

> "Lender A sees the endorsed pledge and opens a credit line on it. Notice what the drawing power
> comes out to. It's the lowest of three numbers:
> - the sanctioned limit the lender chose;
> - the collateral value after the haircut, which is twenty percent for this fund;
> - and the regulatory cap, which in this prototype is fifty percent of market value for funds and
>   shares.
>
> Six hundred units at a hundred rupees is sixty thousand rupees. The haircut leaves forty-eight
> thousand, the regulatory cap is thirty thousand, and the limit is twenty-five thousand, so the
> line can lend twenty-five thousand. The contract computes this, not the screen."

(Optional) **Click:** sign in as `borrower5` → **Pay (UPI)** → pay ₹1,000 to `shop@upi`.

> "From investment to spendable credit: pledge, endorse, sanction, pay."

### Act 2 · Asha's healthy line (borrower1) · 2 min

**Click:** sign in as `borrower1@demo.pledgerail` (Asha). **Dashboard**.

> "This is Asha. Four lakh rupees of the fund pledged to Lender A. A two-lakh credit line. One lakh
> eighty-one thousand drawn. Nineteen thousand available. Her LTV, loan to value, is 45.25 percent,
> and she's HEALTHY."

**Point at:** **Price buffer to margin call**.

> "This card answers the question every borrower actually has: how far can the market fall before
> I get a margin call? We compute it from her actual collateral mix and the margin-call threshold."

**Click:** **Credit lines**.

> "The margin rules have four states. HEALTHY. WATCH from 46 percent LTV. MARGIN CALL from 52
> percent. LIQUIDATION from 60 percent. To get back out of a margin call, the LTV has to come down
> to 40 percent; that gap stops a line from flickering in and out on small price moves. A margin
> call gives a 48-hour cure window. And note that LTV is measured on market value, while drawing
> power uses the haircut value. That's deliberate: the haircut protects the lender at lending time,
> and the margin rules track the real market."

### Act 3 · The market falls (publisher, borrower1) · 3 min

**Click:** sign in as `publisher@demo.pledgerail`. **Submit mock price update** → Asset
**MF-DEMO-EQ** → Price **91** → **Publish**.

> "The price publisher is an authorised organisation. Every price it publishes is signed. On the
> DRUNIX network that's an ed25519 signature, checked by the chaincode against the publisher's
> registered key. The ledger also refuses a price that's stale, more than five minutes in the
> future, older than the last accepted price, or out of sequence. Our seed data includes that
> attack: a replayed old price, rejected.
>
> The fund just fell nine percent, from a hundred to ninety-one."

**Click:** sign in as `borrower1` → **Dashboard**.

> "Look at Asha now. Her collateral is worth three lakh sixty-four thousand. Her drawing power fell
> to one lakh eighty-two thousand, because the fifty-percent regulatory cap now binds. Her
> available credit is about one thousand rupees, and her state moved to WATCH. Nobody at the bank
> did anything. The price moved, and the limit moved with it."

**Click:** **Pay (UPI)** → `shop@upi`, **₹30,000** → **Pay**.

> "She tries to pay thirty thousand. REJECTED: it exceeds the available drawing power. The reason
> comes from the ledger, and the frontend can't override it; it doesn't even know the rule."

**Click:** pay **₹500**.

> "Five hundred rupees still fits. SETTLED, with the ledger transaction recorded on the receipt.
> Each payment carries an idempotency key, so if the app retries after a network glitch, the same
> payment is returned rather than charged twice. Our seed proves that too: a duplicate payment
> replayed and recognised."

### Act 4 · Margin call and cure (publisher, borrower1) · 3 min

**Click:** publisher → publish **MF-DEMO-EQ** at **80**.

> "The market falls further, to eighty. Twenty percent down from where we started."

**Click:** borrower1 → **Dashboard**, then **Margin**.

> "Asha is in MARGIN CALL. Her LTV is about 56.7 percent, above the 52 percent threshold. Her
> available credit is now zero: in a margin call no new spending is allowed at all.
>
> The Margin page tells her exactly what to do. The required cure amount is the smallest repayment
> that brings her LTV back to the 40 percent safe level: one lakh eighty-one thousand five hundred
> drawn, minus forty percent of three lakh twenty thousand, which is fifty-three thousand five
> hundred. There's a 48-hour deadline. And there are two ways to cure: repay, or add more
> collateral."

**Click:** **Cure repayment** → **Repay (₹)** 53,500 → **Repay**.

> "She repays, and she's back to HEALTHY. The open margin event closes as CURED, and the history
> stays in the audit trail."

(Alternative) > "She could have pledged more units instead. **Add collateral** links a new endorsed
> pledge to the existing line and revalues it in the same step."

### Act 5 · No cure: liquidation needs two parties (lender, custodian) · 3–4 min

**Click:** sign in as `lender@demo.pledgerail` → **Liquidations**.

> "Kiran, borrower four, didn't cure. Six lakh rupees drawn against ten lakh rupees of gold, LTV 60
> percent: LIQUIDATION. The system has already proposed a partial liquidation, and the important
> word is partial.
>
> We sell only the minimum needed to bring the LTV back to the safe level. If D is the drawn amount,
> M the market value and S the safe LTV, the sale value has to be at least D minus S times M, over
> one minus S. For Kiran that's about three lakh thirty-three thousand rupees of gold, roughly a
> third of it. After the sale, the loan is about two lakh sixty-seven thousand on six lakh
> sixty-seven thousand of gold: exactly 40 percent. The contract refuses any proposal to sell more
> than that."

**Click:** **Approve**.

> "The lender approves. But the lender alone can't sell anything."

**Click:** sign in as `custodian@demo.pledgerail` → **Liquidations** → **Approve**.

> "The custodian must approve too. On the real network this isn't only a status flag: the
> liquidation record carries a key-level endorsement policy that needs both the lender's and the
> custodian's organisations."

**Click:** lender → **Record instruction**. Custodian → in **Proceeds ₹** type **333334** (what the sale
raised; the proposal's estimated value) → **Confirm redemption**. Kiran's LTV drops to 40%.

> "The lender records the instruction. The custodian, who actually holds the gold, redeems it
> outside the ledger and confirms the proceeds. The contract never sells anything itself; it
> records an attested outcome. The proceeds are applied to the loan, the pledged units are reduced,
> and the line is revalued, all in one transaction."

### Act 6 · Portability: moving a loan to another lender (borrower2, both lenders, custodian) · 2–3 min

**Heads-up:** the custodian's approval of a portability request exists in the API but has no button
in the custodian console yet, so the transfer can't be completed from the UI. Either show only the
request and the two lender approvals and narrate the rest, or skip this act.

**Click:** sign in as `borrower2@demo.pledgerail` → **Credit lines** → **Move this line to another
lender** → **Lender B** → **Request portability**.

> "Moving a loan against securities between lenders today means closing one loan, releasing the
> lien, creating a new lien and opening a new loan, and for a while the collateral sits unprotected.
> Here the borrower asks to move her line to Lender B."

**Click:** approvals from `lender@demo.pledgerail` (**Approve**), `lender-b@demo.pledgerail`
(**Approve**), and the custodian. Then borrower2 → **Complete transfer**.

> "Three parties approve: the current lender, the new lender, and the custodian. Then the collateral
> and the debt move together, in one atomic ledger transaction. The old line closes, the new line
> opens with the same pledges, and there is never a moment when the units aren't protected."

(Alternative to Act 6) > "Or she repays in full and asks for her pledge back. Release needs the
> custodian, and the contract refuses it while any loan is outstanding."

### Act 7 · One line, the whole portfolio (borrower6) · 1–2 min

**Click:** sign in as `borrower6@demo.pledgerail` (Vikram) → **Dashboard**.

> "Vikram shows why one asset type isn't enough. One credit line backed by five: the fund, Acme
> shares, a government security, a bank fixed deposit and gold. Two lakh fifty thousand limit,
> seventy-five thousand drawn.
>
> Each asset carries its own haircut and its own regulatory cap: the fixed deposit barely any
> haircut, the shares the most. When the fund fell twenty percent today, his collateral went from
> five lakh forty thousand to five lakh ten thousand, and his LTV moved from 13.9 percent to 14.7
> percent. Diversification shows up directly in the credit line."

### Act 8 · The lender's and the supervisor's view · 2 min

**Click:** sign in as `lender@demo.pledgerail` → **Lender console**.

> "The lender sees the book: total collateral, total outstanding, aggregate LTV, how many lines
> are healthy, in watch, in margin call or in liquidation, and exposure by asset class."

**Click:** **Storm watch**.

> "Storm watch is the view for a market crash. Every line is ranked by how much prices can fall
> before it hits a margin call, refreshing every few seconds, with the lines within ten percent of
> the threshold flagged. You see trouble coming before it arrives."

**Click:** sign in as `admin@demo.pledgerail` → **Supervisor**.

> "And the supervisor view: credit lines, margin events, liquidations, portability requests,
> payments and every ledger transaction across the platform, each tied to its ledger transaction
> ID. A regulator or an auditor can trace any number back to the transaction that produced it."

---

## Part 5 · The risk engine (3 min)

> "The risk engine is a separate service in Python. Three things about it.
>
> **First, real data.** Its price history isn't random. Each demo asset is mapped to a real Indian
> market series: the fund follows the Nifty 50 index, Acme follows the BSE Sensex, the G-Sec follows
> an AMFI gilt fund NAV, the fixed deposit follows a liquid fund NAV, and gold follows the Gold BeES
> ETF with its traded volume. Each series is rescaled so its last value is the demo price, so the
> story stays simple while volatility and drawdown come from real market moves.
>
> **Second, haircuts with a method.** For each asset class it recommends a haircut: a floor for the
> class, plus 2.33 times the daily volatility scaled to the liquidation horizon (that's a 99
> percent one-sided level), plus a liquidity add-on, clamped to a regulatory maximum per class. The
> backend clamps it again before writing it to the ledger. We're explicit that this is a prototype
> methodology, not regulatory advice.
>
> **Third, it replays crashes.** We bundled two real crash windows: March 2020, the COVID crash, and
> the fourth of June 2024, when the Nifty fell nearly six percent on election-result day. The risk
> engine can replay those days through exactly the same code path as live prices and report which
> lines would have gone into margin call and when. It's a dry run by default, so nobody's line is
> touched.
>
> And it's built to be safe. Revaluation requests carry deterministic IDs, so retries can't double
> count. Failed submissions go to a durable outbox and are retried with backoff. And it can never
> change a balance: it can only ask the ledger to revalue, and the ledger checks the request
> against the latest attested price before doing anything."

---

## Part 6 · The smart contracts (3 min)

> "The chaincode is six contracts, about two thousand lines of Go including the models and access
> rules, with no dependencies beyond the Fabric contract API. Every rule you saw in the demo lives here, and it's checked on the ledger
> no matter what the app does.
>
> - **Pledge**: a custodian attests a holding; the platform creates a pledge with the borrower's
>   consent hash; units are reserved inside the transaction, so double pledging is impossible even
>   under concurrency; only the holding custodian can endorse or release.
> - **Credit line**: only the pledge's lender can open or activate a line, and only on endorsed,
>   unlinked pledges of the same borrower. Every UPI drawdown is revalued at the latest price before
>   the limit check, so one price transaction re-limits every line that holds that asset. Drawdowns
>   are idempotent by UPI reference, and only the UPI issuer can record them.
> - **Price oracle**: registered publishers only, ed25519-signed, positive, fresh, strictly
>   increasing sequence.
> - **Margin**: the four-state machine, with the 40 percent safe level for recovery and automatic
>   escalation when a cure deadline passes. And it fails closed: if a price is missing or older than
>   24 hours, new spending stops, but nobody is pushed into a margin call because of stale data.
> - **Liquidation**: the minimum-sale formula, two separate approvals, an instruction, and a
>   custodian confirmation before proceeds are applied.
> - **Portability**: approvals from both lenders and every custodian, then one atomic transfer.
>
> **Private data.** Borrower identity and loan terms don't sit on the shared ledger in plain text.
> The public record of a holding, pledge or credit line carries only the asset, units, status and
> valuation, plus a salted hash of the owner or the terms. The borrower's identity, the sanctioned
> limit and the drawdown history live in Fabric private data collections, one for holdings and one
> for loans, readable only by member organisations. The salts are derived deterministically from
> the transaction, so every endorsing peer writes identical state.
>
> **State-based endorsement.** Some records carry their own endorsement policy. A pledge needs its
> custodian's organisation to endorse any change. A liquidation needs both the lender and the
> custodian. A transfer needs every party in it. So the rule 'the custodian must agree' is
> enforced by the network itself, not only by the code.
>
> And there are 25 contract tests, covering the rules, the edge cases and the full Priya story, run
> on an in-memory ledger stub before anything is deployed."

---

## Part 7 · Running it on DRUNIX (4–5 min)

**Screen:** the evidence log, the benchmark summary, or a terminal.

> "DRUNIX is NPCI's private blockchain framework: a re-engineering of Hyperledger Fabric built to
> scale horizontally. The test network we run has two organisations. Each has a Lite Peer, which
> endorses transactions; a committing peer, which validates and stores the blocks; and a separate
> VSCC validation server. There's a Raft ordering service, YugabyteDB as the state database, and
> KeyDB for the private-data transient store.
>
> We map our roles onto the two organisations. Org1 is the custodian, the price publisher and the
> network operator. Org2 is the lender and the UPI issuer. Every write is endorsed by both.
>
> **A real discovery.** The usual way a Fabric client waits for its transaction to commit is to
> listen for commit events. On DRUNIX Lite Peers those events never arrived, even though the
> committing peers had committed the transaction. So we built a Gateway helper that submits the
> transaction and then asks the Gateway's CommitStatus service, which the Lite Peer forwards to its
> committing peer. That gives us real proof for every transaction: its ID, the block it's in, and
> its validation code. We only count a transaction as done when it's VALID in a block. A successful
> proposal response isn't proof.
>
> We found a second one while wiring the app: CommitStatus confirms the commit on one
> organisation's committing peer. If the very next transaction is endorsed before the other
> organisation's peer has that block, it reads old state. So we wait for both organisations to
> confirm before moving on.
>
> **The evidence.** Today we deployed our latest chaincode, including the private data
> collections, and ran Priya's full story on it."

**Show:** `priya-pledgerail2-20261203-163941+0000.log`.

> "Organisations registered, publisher key registered, a hundred-rupee price, the custodian attests
> four thousand units, Priya pledges them, the custodian approves. A second pledge of the same units
> is refused during endorsement: double encumbrance. The lender opens a two-lakh line, Priya pays one
> lakh eighty thousand. The fund falls nine percent, and her thirty-thousand-rupee payment is refused
> by the chaincode: exceeds available drawing power. Five hundred rupees goes through. The fund falls
> to eighty-five, and now any payment is refused: the line is in margin call. The lender records the
> margin call, Priya repays fifty thousand, and she's healthy again.
>
> Fifteen transactions, every one VALID, in blocks 6 to 20, at about 2.1 seconds each from submit to
> commit. And the two refused payments never became transactions at all: both organisations' peers
> refused to endorse them."

**Show:** `docs/DRUNIX_BENCHMARK.md` or the summary file in `bench/results/`.

> "**The benchmark.** Two hundred sequential UPI drawdowns, each waiting for its commit before the
> next. Two hundred out of two hundred VALID. Average 2.07 seconds submit to commit, median 2.06,
> p95 2.08, worst case 2.47. Blocks 21 to 220.
>
> We want to be careful about what that means. It's sequential, one line, on one laptop. The orderer
> cuts a block every two seconds, and that's most of the latency. It measures end-to-end confirmed
> commits, not chaincode speed, and it says nothing about parallel throughput, which is what DRUNIX
> is designed to scale. We published the machine, the commit hashes and the configuration with the
> numbers so anyone can reproduce them."

---

## Part 8 · The site on DRUNIX (2–3 min; only if pledgerail2 is live when you record)

**Screen:** https://pledgerail2.abhijith-sriram.in

> "Everything you saw in the demo also runs with the real network underneath. This is the same app,
> with the backend's DRUNIX adapter switched on. The green bar at the top is live: channel, chaincode,
> the current block height read from the committing peers, and the peers that are up."

**Click:** borrower1 → **Pay (UPI)** → ₹500.

> "Now when Asha pays, the receipt doesn't just show an ID. It asks the peers, right now, which
> block holds this transaction, and they answer: block so-and-so, VALID."

**Click:** pay ₹1,00,000.

> "And the refusal comes from the chaincode itself, endorsed by neither organisation. It never
> reaches a block."

**Click:** **Credit lines** → **Verify on DRUNIX**.

> "Verify on DRUNIX reads Asha's line straight from the chaincode, as the lender organisation,
> which is a member of the private loan collection, and puts it next to what the app shows. Every
> field matches, because the app copies the ledger's numbers, not the other way round."

**Click:** **DRUNIX ledger**.

> "And this page lists every ledger transaction the platform has sent, with its block. Click any
> one and the peers confirm it live."

---

## Part 9 · How it's built and run (2 min)

> "A few engineering decisions that matter in finance:
>
> - Money is never a float. Paise, micro-units, basis points, with big-integer arithmetic for
>   products.
> - Every state-changing request is idempotent. Payments carry an idempotency key, revaluation
>   events carry deterministic IDs, and UPI drawdowns are idempotent on the ledger by reference.
> - Every significant action writes an audit log entry and a ledger-transaction record.
> - Role-based access on every endpoint, JWT sessions, PBKDF2 password hashes, CORS allow-lists,
>   and request IDs in structured logs.
> - It's tested at every layer: Go backend tests including the payment, margin and liquidation
>   paths; 25 chaincode tests; 61 risk-engine tests including the real price history; and
>   frontend tests that check the UI never approves a payment on its own.
>
> And it's actually running. Not a localhost demo: it's deployed on our own server behind a
> Cloudflare tunnel, with systemd services, nginx and PostgreSQL. The DRUNIX network runs in Docker
> on the same machine."

---

## Part 10 · Honest limits and what's next (2 min)

> "What this isn't, yet:
>
> - UPI is simulated. There's no NPCI switch in the loop; the UPI issuer is a role on the ledger.
> - The custodian, the depository and the registrar are roles too. In production, holdings and
>   liens would come from their real systems.
> - The test network has two organisations, so on the live DRUNIX version every lender is the same
>   organisation, and portability between two lenders needs a third organisation on the channel.
> - Keys are files on disk; production needs HSMs and proper certificate authorities.
> - The haircut methodology is a reasoned prototype, not a calibrated regulatory model.
> - No claim of regulatory compliance or production security.
>
> What's next:
> - one organisation per real participant, so every lender and custodian endorses as itself;
> - real lien-marking integrations and a real UPI credit-line flow;
> - parallel benchmarks, to measure what DRUNIX's horizontal scaling gives us;
> - and the risk engine driving live revaluations from real-time market feeds."

---

## Part 11 · Closing (30 s)

> "Today, borrowing against your investments means paperwork, waiting, a lump-sum loan, and a phone
> call when the market falls. With PledgeRail, your investments become a UPI credit line. Every
> payment is checked against the live value of what you've pledged, on a ledger the custodian, the
> lender and the payment network share. And when the market falls, the rules apply instantly,
> fairly, and to the rupee.
>
> PledgeRail. Thank you."

---

## Appendix A · Numbers cheat sheet

| What | Value |
|---|---|
| Asha (borrower1) at start | ₹4,00,000 fund, ₹2,00,000 line, ₹1,81,000 drawn, ₹19,000 available, LTV 45.25%, HEALTHY |
| After fund at ₹91 | collateral ₹3,64,000, drawing power ₹1,82,000 (50% cap), ~₹1,000 available, WATCH |
| After fund at ₹80 (with the ₹500 payment) | ₹1,81,500 drawn on ₹3,20,000, LTV 56.7%, MARGIN_CALL, cure ₹53,500 |
| Thresholds | WATCH 46%, MARGIN CALL 52%, LIQUIDATION 60%, safe 40%, cure window 48 h |
| Kiran (borrower4) | ₹6,00,000 drawn on ₹10,00,000 gold, LTV 60%; minimum sale ≈ ₹3,33,334 → LTV 40% |
| Vikram (borrower6) | 5 assets, ₹2,50,000 limit, ₹75,000 drawn; LTV 13.9% → 14.7% after the fund's fall |
| Haircuts (seed) | fund 20%, shares 25%, G-Sec 10%, FD 5%, gold 15% |
| Regulatory caps (prototype) | funds and shares 50%, bonds 70%, gold 75%, FDs 90% of market value |
| DRUNIX evidence (today, pledgerail2) | 15 transactions VALID, blocks 6–20, ~2.1 s each, 2 refusals at endorsement |
| Benchmark | 200/200 VALID, avg 2,069 ms, median 2,061, p95 2,080, max 2,469, 0.37 tx/s sequential, blocks 21–220 |
| Orderer | block cut every 2 s (the main latency driver) |
| Tests | 61 risk engine, 25 chaincode, backend suites, 8 frontend |

## Appendix B · Questions you'll probably get

**Why a blockchain? Why not one database?**
> "Because there isn't one owner. The custodian, the lender and the payment network are different
> institutions that don't want to trust each other's database. On a permissioned ledger each runs
> its own peer, each endorses the transactions that concern it, and none can rewrite history. The
> rules are code all of them signed off on."

**Why DRUNIX rather than plain Fabric?**
> "Payments need throughput. DRUNIX splits endorsing, committing and validation into separately
> scalable roles, and uses YugabyteDB for state, which is built for horizontal scale. Our contracts
> are standard Fabric chaincode, so they run on it unchanged."

**Is 2 seconds per payment too slow for UPI?**
> "The two seconds is mostly the orderer's two-second block timer, and our benchmark is deliberately
> sequential: one transaction at a time, waiting for each commit. Batching settings and parallel
> load change that picture completely. And the refusal case, which is the safety-critical one,
> happens at endorsement in milliseconds, before ordering."

**What stops the lender from lending more than allowed?**
> "The contract computes drawing power itself, from the attested price, the haircut and the
> regulatory cap, and the UPI issuer's drawdown is checked against it inside the transaction. A
> lender can set a lower limit, never a higher one than the collateral supports."

**What if the price feed is wrong or stale?**
> "Only registered publishers can submit, every price is signed, and stale, future-dated,
> out-of-order or older prices are refused. If prices go stale, the line fails closed: no new
> spending, but no margin call either."

**What does the borrower's privacy look like on a shared ledger?**
> "Identity and loan terms live in private data collections. The shared ledger has salted hashes,
> so anyone can verify integrity, but only member organisations can see who borrowed how much."

**What happens if the risk engine goes down?**
> "Nothing breaks. It can only request revaluations. If it's unreachable, the backend revalues
> locally, and the contract revalues on every drawdown anyway."

**How do you avoid selling too much in a liquidation?**
> "The contract computes the minimum sale that restores the safe LTV and refuses any larger
> proposal, and a sale needs both the lender and the custodian."

**Is this production-ready?**
> "No, and we say so. UPI is simulated, the custodian systems are roles, and the keys aren't in
> HSMs. What is real: the contracts, the private data, running on a real DRUNIX network, with
> published evidence and a reproducible benchmark."

## Appendix C · Glossary

- **LTV (loan to value)**: drawn amount ÷ market value of the pledged collateral.
- **Haircut**: the percentage knocked off the market value before lending against it.
- **Drawing power**: the most that can be drawn: the lowest of the sanctioned limit, the haircut value and the regulatory cap.
- **Margin call**: LTV crossed 52%. No new spending until it's cured by repaying or adding collateral.
- **Cure window**: 48 hours to cure before the line escalates to liquidation.
- **Lien / pledge**: units reserved as security for a loan; still owned by the borrower.
- **Custodian**: the institution that holds the assets and attests who owns what.
- **Endorsement**: a peer executing a transaction and signing its result. Each organisation's peers endorse.
- **Lite Peer / committing peer**: DRUNIX splits a Fabric peer into an endorsing Lite Peer and a block-storing committing peer.
- **CommitStatus**: the Gateway call that reports which block a transaction is in and whether it's VALID.
- **Private data collection**: data shared only among member organisations, with a hash on the shared ledger.
- **Paise, micro-units, basis points**: the integer units used for money, holdings and rates. No floats.
