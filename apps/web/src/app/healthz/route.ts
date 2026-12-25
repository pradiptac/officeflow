export const dynamic = "force-dynamic";

/** Used by the container's health check. Says nothing about the API. */
export function GET() {
  return new Response(null, { status: 204 });
}
