import "server-only";
import { request } from "node:http";
import { request as secureRequest } from "node:https";
import { headers } from "next/headers";
import { notFound, redirect } from "next/navigation";
import type { Page } from "./types";

/**
 * Sends a GET request to the DMS API. The API decides by host name and cookie, so both
 * are passed on. fetch() cannot be used: it does not allow a different host name.
 */
export function get(path: string, host: string, cookie: string): Promise<{ status: number; body: string }> {
  const base = process.env.DMS_API_URL;
  if (!base) {
    throw new Error("DMS_API_URL is not set");
  }
  const url = new URL(path, base);
  return new Promise((resolve, reject) => {
    const send = url.protocol === "https:" ? secureRequest : request;
    // Longer than the 5 seconds the API waits for Keycloak.
    send(url, { headers: { host, cookie }, signal: AbortSignal.timeout(8000) }, (response) => {
      let body = "";
      response.setEncoding("utf8");
      response.on("data", (part: string) => (body += part));
      response.on("end", () => resolve({ status: response.statusCode ?? 0, body }));
      response.on("error", reject);
    })
      .on("error", reject)
      .end();
  });
}

/** Loads data for a page. Everything but success ends the page in the fitting way. */
export async function load<T>(path: string): Promise<T> {
  const requested = await headers();
  const { status, body } = await get(`/api/v1${path}`, requested.get("host") ?? "", requested.get("cookie") ?? "");
  if (status === 401) {
    redirect("/");
  }
  if (status === 404) {
    notFound();
  }
  if (status !== 200) {
    throw new Error(`the API answered ${status} for ${path.split("?")[0]}`);
  }
  return JSON.parse(body) as T;
}

/** Loads something that a page can do without. */
export async function tryLoad<T>(path: string): Promise<T | null> {
  const requested = await headers();
  try {
    const { status, body } = await get(`/api/v1${path}`, requested.get("host") ?? "", requested.get("cookie") ?? "");
    return status === 200 ? (JSON.parse(body) as T) : null;
  } catch {
    return null;
  }
}

/** Loads all pages of a list that has to be shown completely, such as a selection. */
export async function loadAll<K extends string, T>(path: string, key: K): Promise<T[]> {
  const items: T[] = [];
  let cursor: string | null = "";
  while (cursor !== null) {
    const page: Page<K, T> = await load(`${path}${path.includes("?") ? "&" : "?"}limit=200&cursor=${cursor}`);
    items.push(...page[key]);
    cursor = page.next_cursor;
  }
  return items;
}
