export type Page<T> = { items: T[]; total: number; limit: number; offset: number };

export class APIError extends Error {
  constructor(public status: number, message: string) { super(message); }
}

export async function api<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  if (!(init.body instanceof FormData)) headers.set("Content-Type", "application/json");
  const csrf = typeof window !== "undefined" ? sessionStorage.getItem("csrf_token") : null;
  if (csrf && init.method && init.method !== "GET") headers.set("X-CSRF-Token", csrf);
  const response = await fetch(`/api/v1${path}`, { ...init, headers, credentials: "include" });
  if (!response.ok) {
    const body = await response.json().catch(() => ({}));
    throw new APIError(response.status, body?.error?.message ?? `Request failed (${response.status})`);
  }
  if (response.status === 204) return undefined as T;
  return response.json();
}

export const money = (minor: number | null | undefined, currency = "USD") =>
  minor == null ? "Unavailable" : new Intl.NumberFormat("en-US", { style: "currency", currency }).format(minor / 100);

export const dateTime = (value?: string | null) => value ? new Intl.DateTimeFormat("en-US", { dateStyle: "medium", timeStyle: "short" }).format(new Date(value)) : "—";
