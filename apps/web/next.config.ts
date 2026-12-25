import type { NextConfig } from "next";

const config: NextConfig = {
  output: "standalone",
  poweredByHeader: false,
  // Rules for AI tools are in CLAUDE.md. Without these two, "next dev" writes its own AGENTS.md.
  agentRules: false,
  experimental: { agentUpgrade: false },
  images: { unoptimized: true },
};

export default config;
