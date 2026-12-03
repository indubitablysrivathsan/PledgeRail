import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, post } from "../lib/api";

/** GET list/object query; unwraps the response envelope. */
export function useGet<T>(path: string, opts: { refetchMs?: number } = {}) {
  return useQuery({ queryKey: [path], queryFn: async () => (await api<T>(path)).data, refetchInterval: opts.refetchMs });
}

/** GET a paged list while retaining the backend's pagination metadata. */
export function useGetPage<T>(path: string) {
  return useQuery({ queryKey: [path], queryFn: async () => api<T[]>(path) });
}

/** POST mutation that invalidates all cached queries on success (financial state changes widely). */
export function usePost<TData = unknown, TBody = unknown>(path: (b: TBody) => string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (b: TBody) => (await post<TData>(path(b), b)).data,
    onSuccess: () => qc.invalidateQueries(),
  });
}
