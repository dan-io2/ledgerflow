import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { StatusPill } from "./status-pill";

describe("StatusPill", () => {
  it("renders normalized financial statuses", () => {
    render(<StatusPill value="AMOUNT_MISMATCH" />);
    expect(screen.getByText("AMOUNT MISMATCH")).toBeInTheDocument();
  });
});
