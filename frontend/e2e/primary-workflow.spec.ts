import { expect, test } from "@playwright/test";

test("operator reconciles a purchase, investigates a discrepancy, and preserves its ledger", async ({ page }) => {
  await page.goto("/login");
  await page.getByLabel("Email").fill("operator@ledgerflow.test");
  await page.getByLabel("Password").fill("ledgerflow-demo-operator");
  await page.getByRole("button", { name: "Sign in securely" }).click();
  await expect(page.getByRole("heading", { name: "Financial operations overview" })).toBeVisible();

  const key = `phase4-e2e-${Date.now()}`;
  const created = await page.request.post("/api/v1/transactions", {
    headers: { "Idempotency-Key": key },
    data: { customer_id: "00000000-0000-4000-8000-000000000001", product_id: "10000000-0000-4000-8000-000000000001", type: "game_purchase", amount_minor: 5999, currency: "USD" },
  });
  expect(created.ok()).toBeTruthy();
  const transaction = await created.json();
  await expect.poll(async () => (await (await page.request.get(`/api/v1/ops/transactions/${transaction.id}`)).json()).transaction.status).toBe("completed");

  const header = "settlement_id,transaction_id,transaction_type,amount_minor,currency,settlement_date,provider_reference\n";
  const today = new Date().toISOString().slice(0, 10);
  await page.getByRole("link", { name: "Reconciliation" }).click();
  await page.getByLabel("Settlement CSV").setInputFiles({ name: "matching.csv", mimeType: "text/csv", buffer: Buffer.from(`${header}e2e-match,${transaction.id},game_purchase,5999,USD,${today},e2e-match-ref\n`) });
  await page.getByRole("button", { name: "Upload and validate" }).click();
  await expect(page.getByRole("status")).toContainText("ingested successfully");
  await page.getByRole("button", { name: "Run reconciliation" }).click();
  await expect(page.getByRole("status")).toContainText("completed and persisted");
  await expect(page.getByRole("cell", { name: "MATCHED", exact: true })).toBeVisible();

  await page.getByLabel("Settlement CSV").setInputFiles({ name: "mismatch.csv", mimeType: "text/csv", buffer: Buffer.from(`${header}e2e-mismatch,${transaction.id},game_purchase,6000,USD,${today},e2e-mismatch-ref\n`) });
  await page.getByRole("button", { name: "Upload and validate" }).click();
  await expect(page.getByRole("status")).toContainText("ingested successfully");
  await page.getByRole("button", { name: "Run reconciliation" }).click();
  await expect(page.getByRole("cell", { name: "AMOUNT MISMATCH", exact: true })).toBeVisible();

  await page.getByRole("link", { name: "Investigations" }).click();
  const discrepancyValue = await page.getByLabel("Discrepancy result").locator("option").filter({ hasText: "AMOUNT_MISMATCH" }).first().getAttribute("value");
  expect(discrepancyValue).toBeTruthy();
  await page.getByLabel("Discrepancy result").selectOption(discrepancyValue!);
  await page.getByLabel("Investigation note").fill("Provider amount exceeds the immutable internal posting by one minor unit.");
  await page.getByRole("button", { name: "Open investigation" }).click();
  await expect(page.getByRole("status")).toContainText("note recorded");
  await page.getByRole("link", { name: "AMOUNT_MISMATCH" }).first().click();
  await expect(page.getByText(/Provider amount exceeds/)).toBeVisible();

  await page.goto(`/transactions/${transaction.id}`);
  await expect(page.getByText("Debit total")).toBeVisible();
  await expect(page.getByText("$59.99")).toHaveCount(5);
});
