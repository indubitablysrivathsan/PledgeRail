const BASE = (import.meta.env.VITE_API_URL as string | undefined) ?? "http://localhost:8080";
const TOKEN_KEY = "pledgerail.token";

export const tokenStore = {
  get: () => sessionStorage.getItem(TOKEN_KEY),
  set: (t: string) => sessionStorage.setItem(TOKEN_KEY, t),
  clear: () => sessionStorage.removeItem(TOKEN_KEY),
};

export class ApiError extends Error {
  constructor(public status: number, public code: string, message: string, public body?: unknown) { super(message); }
}

export interface Page<T> { data: T[]; meta?: { page: number; page_size: number; total: number } }

export async function api<T = unknown>(path: string, init: { method?: string; body?: unknown } = {}): Promise<{ data: T; meta?: Page<T>["meta"] }> {
  const token = tokenStore.get();
  const res = await fetch(`${BASE}${path}`, {
    method: init.method ?? "GET",
    headers: { "Content-Type": "application/json", ...(token ? { Authorization: `Bearer ${token}` } : {}) },
    body: init.body !== undefined ? JSON.stringify(init.body) : undefined,
  });
  const json = await res.json().catch(() => ({}));
  // Rejected payments return 422 with a payment body: surface as data so the UI can show the reason.
  if (!res.ok && !(res.status === 422 && json?.data?.payment)) {
    throw new ApiError(res.status, json?.error?.code ?? "ERROR", json?.error?.message ?? res.statusText, json);
  }
  return json;
}

export const post = <T,>(path: string, body?: unknown) => api<T>(path, { method: "POST", body: body ?? {} });
