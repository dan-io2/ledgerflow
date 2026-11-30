"use client";
import { useQuery } from "@tanstack/react-query";
import { Activity, ArrowLeftRight, FileSearch, Gauge, LogOut, Menu, ShieldCheck, X } from "lucide-react";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { useEffect, useState } from "react";
import { api } from "@/lib/api";
import { Loading } from "./loading";

const navigation = [
  ["Overview", "/", Gauge], ["Transactions", "/transactions", ArrowLeftRight],
  ["Reconciliation", "/reconciliation", FileSearch], ["Investigations", "/investigations", ShieldCheck],
  ["Monitoring", "/monitoring", Activity],
] as const;

export function AppShell({ children }: { children: React.ReactNode }) {
  const pathname = usePathname(); const router = useRouter(); const [open, setOpen] = useState(false);
  const me = useQuery({ queryKey: ["me"], queryFn: () => api<{display_name:string;role:string}>("/auth/me"), retry: false });
  useEffect(() => { if (me.error) router.replace("/login"); }, [me.error, router]);
  if (pathname === "/login") return children;
  if (me.isLoading) return <main className="mx-auto max-w-7xl p-8"><Loading label="Securing your operations workspace" /></main>;
  const logout = async () => { await api("/auth/logout", { method: "POST" }); sessionStorage.removeItem("csrf_token"); router.replace("/login"); };
  return <div className="min-h-screen lg:grid lg:grid-cols-[252px_1fr]">
    <button aria-label="Open navigation" onClick={() => setOpen(true)} className="fixed left-4 top-4 z-40 rounded-xl border border-line bg-panel p-2 lg:hidden"><Menu /></button>
    <aside className={`${open ? "translate-x-0" : "-translate-x-full"} fixed inset-y-0 left-0 z-50 flex w-[252px] flex-col border-r border-line bg-[#0b1626] p-5 transition lg:sticky lg:top-0 lg:h-screen lg:translate-x-0`}>
      <button aria-label="Close navigation" onClick={() => setOpen(false)} className="absolute right-4 top-4 lg:hidden"><X /></button>
      <div className="mb-10 flex items-center gap-3 px-2"><div className="grid h-10 w-10 place-items-center rounded-xl bg-mint font-black text-ink">LF</div><div><p className="font-bold tracking-tight">LedgerFlow</p><p className="text-xs text-slate-500">Financial operations</p></div></div>
      <nav className="space-y-1">{navigation.map(([label, href, Icon]) => { const active = href === "/" ? pathname === href : pathname.startsWith(href); return <Link key={href} href={href} onClick={() => setOpen(false)} className={`flex items-center gap-3 rounded-xl px-3 py-2.5 text-sm font-medium transition ${active ? "bg-mint/10 text-mint" : "text-slate-400 hover:bg-white/5 hover:text-white"}`}><Icon size={18}/>{label}</Link>; })}</nav>
      <div className="mt-auto rounded-xl border border-line bg-white/[.025] p-3"><p className="truncate text-sm font-semibold">{me.data?.display_name}</p><p className="mt-0.5 text-xs capitalize text-slate-500">{me.data?.role.replace("_", " ")}</p><button onClick={logout} className="mt-3 flex items-center gap-2 text-xs font-semibold text-slate-400 hover:text-white"><LogOut size={14}/> Sign out</button></div>
    </aside>
    <main className="min-w-0 px-4 pb-12 pt-20 sm:px-8 lg:px-10 lg:pt-8">{children}</main>
  </div>;
}
