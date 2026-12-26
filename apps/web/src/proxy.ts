import { NextResponse, type NextRequest } from "next/server";

/**
 * Allows only scripts that this server put into the page itself. The same website runs twice:
 * with DMS_SITE=platform it has only the pages for the people who run the platform, otherwise
 * only those for tenants.
 */
export function proxy(request: NextRequest) {
  const { pathname } = request.nextUrl;
  const ofPlatform = pathname === "/platform" || pathname.startsWith("/platform/");
  const platform = process.env.DMS_SITE === "platform";
  const nonce = crypto.randomUUID();
  const development = process.env.NODE_ENV === "development";
  const policy = [
    "default-src 'self'",
    `script-src 'self' 'nonce-${nonce}' 'strict-dynamic'${development ? " 'unsafe-eval'" : ""}`,
    `style-src 'self' ${development ? "'unsafe-inline'" : `'nonce-${nonce}'`}`,
    "img-src 'self' data:",
    "object-src 'none'",
    "base-uri 'none'",
    "form-action 'self'",
    "frame-ancestors 'none'",
  ].join("; ");
  const headers = new Headers(request.headers);
  headers.set("Content-Security-Policy", policy); // Next.js reads the nonce from here
  const to = (path: string) => NextResponse.rewrite(Object.assign(request.nextUrl.clone(), { pathname: path }), { request: { headers } });
  const response =
    platform && pathname === "/" ? to("/platform") // logins come back here
    : platform === ofPlatform ? NextResponse.next({ request: { headers } })
    : to("/not-here");
  response.headers.set("Content-Security-Policy", policy);
  return response;
}

export const config = { matcher: "/((?!_next/static|healthz).*)" };
