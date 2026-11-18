package riskclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// Client pushes attested prices to the Python risk engine over HTTP.
// The risk engine calls back POST /api/v1/margin/revalue; it never mutates ledger state.
type Client struct {
	URL    string
	Secret string
	HTTP   *http.Client
}

func New(url, secret string) *Client {
	return &Client{URL: url, Secret: secret, HTTP: &http.Client{Timeout: 5 * time.Second}}
}

func (c *Client) Enabled() bool { return c != nil && c.URL != "" }

type PricePayload struct {
	EventID   string    `json:"event_id"`
	AssetID   string    `json:"asset_id"`
	Price     int64     `json:"price"` // 1/10_000 INR per unit
	Timestamp time.Time `json:"timestamp"`
	Source    string    `json:"source"`
	Sequence  int64     `json:"sequence_number"`
}

func (c *Client) PublishPrice(ctx context.Context, p PricePayload) error {
	body, _ := json.Marshal(p)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/api/v1/prices", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Service-Key", c.Secret)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("risk engine returned %d", resp.StatusCode)
	}
	return nil
}
