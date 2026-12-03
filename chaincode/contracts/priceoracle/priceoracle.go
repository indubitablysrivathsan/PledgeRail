package priceoracle

import (
	"crypto/ed25519"
	"fmt"
	"strconv"
	"time"

	"github.com/pledgerail/chaincode/access"
	"github.com/pledgerail/chaincode/models"
)

type Contract struct{ MaxAge time.Duration }

func CanonicalPrice(p models.PriceAttestation) []byte {
	return []byte(fmt.Sprintf("%s|%d|%s|%d|%s", p.AssetID, p.Price, p.Timestamp.UTC().Format(time.RFC3339Nano), p.Sequence, p.Source))
}

// RegisterPublisher stores a publisher's ed25519 public key (NETWORK_OPERATOR only).
func (Contract) RegisterPublisher(s access.Stub, org string, pub ed25519.PublicKey) error {
	if _, err := access.Caller(s, "NETWORK_OPERATOR"); err != nil {
		return err
	}
	if org == "" || len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: invalid publisher org or ed25519 key", access.ErrInvalid)
	}
	return access.Put(s, models.Key("pubkey", org), []byte(pub))
}

// ValidatePriceSequence checks sequence ordering and staleness without writing state.
func (c Contract) ValidatePriceSequence(s access.Stub, p models.PriceAttestation) error {
	max := c.MaxAge
	if max == 0 {
		max = 24 * time.Hour
	}
	now := s.TxTime()
	if now.Sub(p.Timestamp) > max || p.Timestamp.After(now.Add(5*time.Minute)) {
		return fmt.Errorf("%w: stale or future-dated price", access.ErrInvalid)
	}
	if last, err := access.Get[models.PriceAttestation](s, models.Key("price", p.AssetID)); err == nil {
		if p.Sequence <= last.Sequence {
			return fmt.Errorf("%w: out-of-order sequence", access.ErrConflict)
		}
		if p.Timestamp.Before(last.Timestamp) {
			return fmt.Errorf("%w: stale price older than latest", access.ErrInvalid)
		}
	}
	return nil
}

func (c Contract) SubmitPrice(s access.Stub, p models.PriceAttestation) error {
	org, err := access.Caller(s, "PRICE_PUBLISHER")
	if err != nil || p.Source != org {
		return fmt.Errorf("%w: not an authorised publisher", access.ErrUnauthorized)
	}
	key, err := access.Get[[]byte](s, models.Key("pubkey", org))
	if err != nil || len(*key) != ed25519.PublicKeySize || !ed25519.Verify(ed25519.PublicKey(*key), CanonicalPrice(p), p.Signature) {
		return fmt.Errorf("%w: invalid price signature", access.ErrInvalid)
	}
	if p.AssetID == "" {
		return fmt.Errorf("%w: asset_id required", access.ErrInvalid)
	}
	if p.Price <= 0 {
		return fmt.Errorf("%w: price must be positive", access.ErrInvalid)
	}
	if err := c.ValidatePriceSequence(s, p); err != nil {
		return err
	}
	if err := access.Put(s, models.Key("price", p.AssetID), p); err != nil {
		return err
	}
	return access.Put(s, models.Key("pricehist", p.AssetID+":"+fmt.Sprintf("%020d", p.Sequence)), p)
}

func (Contract) GetLatestPrice(s access.Stub, asset string) (*models.PriceAttestation, error) {
	return access.Get[models.PriceAttestation](s, models.Key("price", asset))
}

func (Contract) GetPriceHistory(s access.Stub, asset string) ([]models.PriceAttestation, error) {
	ks, _ := s.GetStateByPrefix(models.Key("pricehist", asset+":"))
	var out []models.PriceAttestation
	for _, k := range ks {
		if p, err := access.Get[models.PriceAttestation](s, k); err == nil {
			out = append(out, *p)
		}
	}
	return out, nil
}

// SetAssetParams: haircut / regulatory LTV cap per asset (operator only).
func (Contract) SetAssetParams(s access.Stub, p models.AssetParams) error {
	if _, err := access.Caller(s, "NETWORK_OPERATOR"); err != nil {
		return err
	}
	if p.HaircutBps < 0 || p.HaircutBps >= 10000 || p.RegCapBps <= 0 || p.RegCapBps > 10000 {
		return access.ErrInvalid
	}
	return access.Put(s, models.Key("params", p.AssetID), p)
}

var _ = strconv.Itoa
