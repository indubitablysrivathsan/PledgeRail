# The DRUNIX network on homeserver

The `pledgerail2` instance (https://pledgerail2.abhijith-sriram.in) runs PledgeRail on a real
DRUNIX test network in Docker on the same machine. The `pledgerail` instance
(https://pledgerail-drunix.abhijith-sriram.in) uses the mock ledger and does not need any of this.

## What is where

| Thing | Where |
|---|---|
| DRUNIX source | `~/drunix`, npci/drunix at `8090e0ce` (the commit of the recorded benchmark) |
| Local change | `compose/compose-test-net.yaml` and `scripts/yugabyte/compose.yaml` publish every port on `127.0.0.1` only |
| Binaries | `~/drunix/build/bin` (`make peer orderer configtxgen configtxlator osnadmin cryptogen discover ledgerutil`, Go 1.26.1 fetched by the Go toolchain) |
| Docker | Ubuntu `docker.io` + `docker-compose-v2`, data root `/srv/docker`, `docker-compose` shim (`drunix-host-setup.sh`) |
| Network | channel `mychannel`; Org1MSP and Org2MSP, each a Lite Peer, a committing peer and a VSCC server; Raft orderer; YugabyteDB state; KeyDB transient store |
| Restart | every network container has `--restart unless-stopped`, so the network comes back after a reboot |

Chaincodes on `mychannel` (each has its own state):

| Name | Source | Used by |
|---|---|---|
| `pledgerail2` | `main` at `90b7095`, with `collections_config.json` | the Priya evidence run (`network/demo/evidence/priya-pledgerail2-*.log`) |
| `pledgerail-live` | this branch (adds `LinkPledge`, `GetLedgerInfo`), with collections | the `pledgerail2` website |
| `pledgerail-test`, `pledgerail-t2` | this branch | throwaway integration tests |

## Organisations

The chaincode identifies the caller by MSP ID. Org1MSP holds CUSTODIAN, PRICE_PUBLISHER and
NETWORK_OPERATOR; Org2MSP holds LENDER and UPI_ISSUER. The backend's DRUNIX adapter
(`backend/internal/ledger/drunix.go`) connects as `User1` of each organisation, sends every write
for endorsement to both organisations, and waits for Gateway CommitStatus on both organisations'
committing peers before the next write. Portability between two lenders is refused on this
network: it needs a third organisation.

## Commands

All from `~/drunix/drunix-network/test-network`, with
`export PATH=$HOME/drunix/build/bin:$HOME/.local/go/bin:$PATH`.

Start or stop the network (keeps the ledger):

```bash
N="yugabyte-org1 yugabyte-org2 hlf_keydb_org1msp hlf_keydb_org2msp orderer.example.com lp1.org1 cp.org1 vs1.org1 lp1.org2 cp.org2 vs1.org2"
docker start $N    # databases first in the list; peers retry until they are up
docker stop  $N
```

`./network.sh down` deletes the channel and every ledger. Don't run it unless you mean to start over
(then: `./network.sh up createChannel -s yugabyte`, redeploy, and re-seed the website).

Deploy a chaincode (a new name gives a fresh, empty state):

```bash
./network.sh deployCC -ccn <name> -ccp /home/abhijith/pledgerail2/chaincode -ccl go \
  -cccg /home/abhijith/pledgerail2/chaincode/collections_config.json
```

Start the website's demo over on a fresh chaincode (the old ledger state stays where it was):

```bash
sudo bash ~/pledgerail2/deploy/homeserver/install.sh --instance pledgerail2 --reset-demo-data --chaincode <new name>
```

Run the Priya demo again (on its own chaincode, never the website's):

```bash
env -u REGISTER_PUBLISHER_TXID CC_NAME=pledgerail2 DRUNIX_TN=$PWD GO_126=$HOME/.local/go/bin/go \
  bash ~/pledgerail/network/demo/priya-on-drunix.sh
```
