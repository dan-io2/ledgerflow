import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import LoginPage from "./page";

const replace = vi.fn();
vi.mock("next/navigation", () => ({ useRouter: () => ({ replace }) }));

describe("LoginPage", () => {
  beforeEach(() => { replace.mockReset(); sessionStorage.clear(); vi.restoreAllMocks(); });
  it("stores the CSRF token and enters the dashboard", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ user: { csrf_token: "csrf-test" } }), { status: 200, headers: { "Content-Type": "application/json" } }));
    render(<LoginPage />);
    fireEvent.click(screen.getByRole("button", { name: /sign in securely/i }));
    await waitFor(() => expect(replace).toHaveBeenCalledWith("/"));
    expect(sessionStorage.getItem("csrf_token")).toBe("csrf-test");
  });
  it("shows an actionable authentication error", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ error: { message: "email or password is incorrect" } }), { status: 401, headers: { "Content-Type": "application/json" } }));
    render(<LoginPage />);
    fireEvent.click(screen.getByRole("button", { name: /sign in securely/i }));
    expect(await screen.findByRole("alert")).toHaveTextContent("email or password is incorrect");
  });
});
