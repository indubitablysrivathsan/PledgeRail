import { createContext, ReactNode, useContext, useEffect, useState } from "react";
import { api, post, tokenStore } from "../lib/api";
import type { User } from "../types";

interface Ctx { user: User | null; loading: boolean; login: (e: string, p: string) => Promise<void>; logout: () => void }
const AuthCtx = createContext<Ctx>({ user: null, loading: true, login: async () => {}, logout: () => {} });

export function AuthProvider({ children }: { children: ReactNode }) {
  const [user, setUser] = useState<User | null>(null);
  const [loading, setLoading] = useState(true);
  useEffect(() => {
    if (!tokenStore.get()) { setLoading(false); return; }
    api<User>("/api/v1/auth/me").then((r) => setUser(r.data)).catch(() => tokenStore.clear()).finally(() => setLoading(false));
  }, []);
  const login = async (email: string, password: string) => {
    const r = await post<{ token: string; user: User }>("/api/v1/auth/login", { email, password });
    tokenStore.set(r.data.token);
    setUser(r.data.user);
  };
  const logout = () => { tokenStore.clear(); setUser(null); };
  return <AuthCtx.Provider value={{ user, loading, login, logout }}>{children}</AuthCtx.Provider>;
}
export const useAuth = () => useContext(AuthCtx);
