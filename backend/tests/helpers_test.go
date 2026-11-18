package tests

import (
	"context"

	"github.com/pledgerail/backend/internal/payments"
	"github.com/pledgerail/backend/internal/portability"
)

var testCtx = context.Background()

func payReq(line string, amt int64, key string) payments.PayRequest {
	return payments.PayRequest{CreditLineID: line, Recipient: "shop@upi", Amount: amt, Note: "t", IdempotencyKey: key}
}

func portReq(line, dest string) portability.CreateRequest {
	return portability.CreateRequest{SourceCreditLineID: line, DestinationLenderID: dest}
}
