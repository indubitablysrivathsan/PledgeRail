// Command signprice signs price attestations for the demo and the replay.
//
//	go run ./tools/signprice keygen key.b64            # writes a private key, prints the public key (base64)
//	go run ./tools/signprice sign key.b64 Org1MSP MF-DEMO-EQ 91.00 2
//
// sign prints one PriceAttestation as JSON, timestamped now, ready for SubmitPrice.
// Prices are in rupees; the ledger stores them in units of 1/10,000 rupee.
package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strconv"
	"time"

	"github.com/pledgerail/chaincode/contracts/priceoracle"
	"github.com/pledgerail/chaincode/models"
)

func die(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...); os.Exit(1) }

func main() {
	if len(os.Args) < 3 {
		die("usage: signprice keygen <keyfile> | signprice sign <keyfile> <publisherMSP> <asset> <rupees> <sequence>")
	}
	switch os.Args[1] {
	case "keygen":
		pub, priv, err := ed25519.GenerateKey(nil)
		if err != nil {
			die("keygen: %v", err)
		}
		if err := os.WriteFile(os.Args[2], []byte(base64.StdEncoding.EncodeToString(priv)), 0o600); err != nil {
			die("write key: %v", err)
		}
		fmt.Println(base64.StdEncoding.EncodeToString(pub))
	case "sign":
		if len(os.Args) != 7 {
			die("usage: signprice sign <keyfile> <publisherMSP> <asset> <rupees> <sequence>")
		}
		raw, err := os.ReadFile(os.Args[2])
		if err != nil {
			die("read key: %v", err)
		}
		priv, err := base64.StdEncoding.DecodeString(string(raw))
		if err != nil || len(priv) != ed25519.PrivateKeySize {
			die("bad key file")
		}
		rupees, err := strconv.ParseFloat(os.Args[5], 64)
		if err != nil || rupees <= 0 {
			die("bad price %q", os.Args[5])
		}
		seq, err := strconv.ParseInt(os.Args[6], 10, 64)
		if err != nil || seq <= 0 {
			die("bad sequence %q", os.Args[6])
		}
		a := models.PriceAttestation{
			AssetID:   os.Args[4],
			Price:     int64(math.Round(rupees * 10_000)),
			Source:    os.Args[3],
			Timestamp: time.Now().UTC().Truncate(time.Millisecond),
			Sequence:  seq,
		}
		a.Signature = ed25519.Sign(ed25519.PrivateKey(priv), priceoracle.CanonicalPrice(a))
		b, _ := json.Marshal(a)
		fmt.Println(string(b))
	default:
		die("unknown command %q", os.Args[1])
	}
}
