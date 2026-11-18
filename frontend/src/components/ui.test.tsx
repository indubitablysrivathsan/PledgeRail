import { render, screen } from "@testing-library/react";
import { MarginBadge, Stat } from "./ui";

test("MarginBadge shows state and LTV", () => {
  render(<MarginBadge state="MARGIN_CALL" ltv={5333} />);
  expect(screen.getByText("MARGIN CALL")).toBeInTheDocument();
  expect(screen.getByText("LTV 53.33%")).toBeInTheDocument();
});
test("Stat renders label and value", () => {
  render(<Stat label="Drawn amount" value="₹1.00" />);
  expect(screen.getByTestId("stat-Drawn amount")).toHaveTextContent("₹1.00");
});
