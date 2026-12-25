import type { NextConfig } from "next";

const config: NextConfig = {
  output: "standalone",
  poweredByHeader: false,
  agentRules: false, // rules for AI tools are in CLAUDE.md, not written by a package
  images: { unoptimized: true },
};

export default config;
