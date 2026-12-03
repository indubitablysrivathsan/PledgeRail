import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import PaymentPage from "./PaymentPage";

const line = { id: "line-1234567", status: "ACTIVE", available_credit: 2000000 };
function mockFetch(paymentStatus: "SETTLED" | "REJECTED", reason?: string) {
  const calls: { url: string; body?: any }[] = [];
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    const body = init?.body ? JSON.parse(init.body as string) : undefined;
    calls.push({ url, body });
    if (url.endsWith("/borrower/credit-lines")) return new Response(JSON.stringify({ data: [line] }), { status: 200 });
    if (url.endsWith("/ledger/status")) return new Response(JSON.stringify({ data: { network: "MOCK" } }), { status: 200 });
    const status = paymentStatus === "REJECTED" ? 422 : 201;
    return new Response(JSON.stringify({ data: { replayed: false, payment: { id: "p1", amount: body.amount, recipient: body.recipient, status: paymentStatus, upi_reference: "UPI123", reject_reason: reason } } }), { status });
  }));
  return calls;
}
const renderPage = () => render(<QueryClientProvider client={new QueryClient()}><PaymentPage /></QueryClientProvider>);

afterEach(() => vi.unstubAllGlobals());

test("sends integer paise and idempotency key, shows backend-approved status", async () => {
  const calls = mockFetch("SETTLED");
  renderPage();
  await screen.findByText(/Available credit/);
  await userEvent.type(screen.getByLabelText("Recipient"), "shop@upi");
  await userEvent.type(screen.getByLabelText("Amount"), "1500.50");
  await userEvent.click(screen.getByRole("button", { name: "Pay" }));
  const res = await screen.findByTestId("payment-result");
  expect(res).toHaveTextContent("SETTLED");
  const post = calls.find((c) => c.url.endsWith("/payments"))!;
  expect(post.body.amount).toBe(150050);
  expect(post.body.idempotency_key).toMatch(/[0-9a-f-]{16,}/);
});

test("displays a backend rejection and its reason (UI never approves on its own)", async () => {
  mockFetch("REJECTED", "amount exceeds available drawing power");
  renderPage();
  await screen.findByText(/Available credit/);
  await userEvent.type(screen.getByLabelText("Recipient"), "shop@upi");
  await userEvent.type(screen.getByLabelText("Amount"), "99999");
  await userEvent.click(screen.getByRole("button", { name: "Pay" }));
  const res = await screen.findByTestId("payment-result");
  await waitFor(() => expect(res).toHaveTextContent("REJECTED"));
  expect(res).toHaveTextContent("exceeds available drawing power");
});

test("validates input client-side without calling the payment API", async () => {
  const calls = mockFetch("SETTLED");
  renderPage();
  await screen.findByText(/Available credit/);
  await userEvent.type(screen.getByLabelText("Recipient"), "not-a-upi-id");
  await userEvent.type(screen.getByLabelText("Amount"), "10");
  await userEvent.click(screen.getByRole("button", { name: "Pay" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("UPI address");
  expect(calls.some((c) => c.url.endsWith("/payments"))).toBe(false);
});
