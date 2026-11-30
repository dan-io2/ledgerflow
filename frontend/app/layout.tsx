import "./globals.css";
import { Providers } from "./providers";
import { AppShell } from "@/components/app-shell";
export const metadata = { title: "LedgerFlow Operations", description: "Financial operations dashboard" };
export default function RootLayout({ children }: { children: React.ReactNode }) { return <html lang="en"><body><Providers><AppShell>{children}</AppShell></Providers></body></html>; }
